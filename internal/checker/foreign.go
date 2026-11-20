package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// A foreign declaration is a promise by its author that a value from another host
// has a Quill type. Nothing here can check that promise, so the checker's work is
// everything the promise must be consistent with: the host must be one this
// compiler knows, the types it names must exist, its signature holds no Effect, and
// a method or a property must have a receiver.

// jsHost is the only foreign host. A declaration says which world it is talking
// about and the compiler has to know that world before it can read anything the
// declaration promises. Which hosts exist is a decision about the world rather
// than about the shape of a declaration, so the parser reads the name and the
// checker requires it (design.md#foreign-names-its-host).
const jsHost = syntax.JSHost

// ForeignBinding records the source and declared type of one foreign member for
// emission. The checker resolves its signature before emission reads it.
//
// Host is the foreign world the member comes from; `js` is the only one a checked
// program can name (S21). Module is the package specifier, and it is empty for a
// global import: that one fact says the member is read from the global object, so
// there is no second flag to keep in step. JSName is the name on the other side,
// empty when the member names its own. Type is nil for a ForeignType, which binds
// no value, and Params is nil for every other kind, which declares no type.
//
// Type is the signature AS WRITTEN, not resolved. A use instantiates a copy, so
// resolving it here would record one use of the promise instead of the promise:
// emission wants the shape the author declared, with the author's own variables in
// it.
type ForeignBinding struct {
	Name   string
	Kind   syntax.ForeignKind
	Host   string
	Module string
	JSName string
	Type   types.Type
	Params []types.Param
	// Public is true when the member came from a `pub import foreign` block, so
	// the declaring module exports it as a Quill value (or type) and emission
	// writes the callable wrapper (design.md#foreign-export).
	// Runtime says the member is an export of the compiler's runtime, from an
	// `import runtime` block. Module is empty and the member is not a global.
	Runtime bool
	Public  bool
	// Pure says the member is marked `pure`: it reaches no host and no state outside the
	// call, so touching it does not make a function a member (design.md#foreign-is-authority).
	Pure bool
}

// bindForeignDecl brings one P19d block into scope and returns what emission must
// know about it. User declarations call collectForeignTypes before kind inference
// and bindForeignValues after, so value signatures expand with inferred row
// parameter kinds already on constructors. Core still binds types and values
// together here: its constructors' kinds do not depend on the user file.
//
// The host is required first, and the members are bound either way. A block naming
// a host this compiler does not know is a mistake worth one diagnostic, and binding
// its members anyway keeps every use of them from becoming an unbound name as well.
//
// A value member is bound like a top-level value with a written signature: the
// type goes in the environment and in the schemes table, so every use instantiates
// a copy and the member's free type variables and open rows are generalised
// exactly as a declaration's are. Nothing here infers, because there is no body to
// infer from - the signature is the whole of what the author said.
//
// A type member declares a name, its parameters and no constructor. Its
// parameters are the constructor's arity claim and nothing more: the type is
// opaque, so no value of it is built here and there is nothing for a declared
// parameter to be rigid against. The claim has to reach every use of the name, so
// the parser's constructor pass reads a foreign type head as well, and `Table<a>`
// in one member and another agree because both are the same claim.
func (c *Checker) bindForeignDecl(decl *syntax.ForeignDecl, origin string) []ForeignBinding {
	bound := c.collectForeignTypes(decl, origin)
	return append(bound, c.bindForeignValues(decl, origin)...)
}

// runtimeSpecifier is the module name the compiler's runtime answers to when an
// emitted module imports it. Only `import runtime` binds it (S28), so no foreign
// block names it.
const runtimeSpecifier = "quill/runtime"

// requireForeignHost reports S21 when the block names a host this compiler does not know.
// It reports S28 when a block binds the runtime's exports without being a runtime block
// in a module the compiler owns: the runtime's internals are not a host a program may
// declare members of (design.md#runtime-block). It reports S30 when a user module marks a
// member pure, since only the compiler may claim a host call holds no authority
// (design.md#foreign-is-authority).
func (c *Checker) requireForeignHost(decl *syntax.ForeignDecl, origin string) {
	if decl.Host != jsHost {
		c.report(decl.HostSpan, decl.Host, "S21: unknown foreign host; "+jsHost+" is the only host", nil, nil)
	}
	if decl.Runtime && origin != coreModule && !syntax.EmbeddedName(origin) {
		c.report(decl.Span, "runtime", "S28: import runtime binds the compiler's own runtime, so only the core and the standard library may write it", nil, nil)
	}
	if !decl.Runtime && decl.Path == runtimeSpecifier {
		c.report(decl.Span, decl.Path, "S28: "+runtimeSpecifier+" is the compiler's runtime, which no foreign block binds", nil, nil)
	}
	if origin != coreModule && !syntax.EmbeddedName(origin) {
		for _, member := range decl.Members {
			if member.Pure {
				c.report(member.Span, member.Name, "S30: only the core and the standard library may mark a foreign member pure; a foreign member of a user module is authority, so a function that touches it is a member of the module's service", nil, nil)
			}
		}
	}
}

// collectForeignTypes records each ForeignType in the block for kind inference.
// Value members wait for bindForeignValues so their signatures expand after
// inferParamKinds has marked row parameters on those types.
func (c *Checker) collectForeignTypes(decl *syntax.ForeignDecl, origin string) []ForeignBinding {
	c.requireForeignHost(decl, origin)
	module := decl.Path
	if decl.Global {
		module = ""
	}
	bound := make([]ForeignBinding, 0, len(decl.Members))
	for _, member := range decl.Members {
		if member.Kind != syntax.ForeignType {
			continue
		}
		binding := ForeignBinding{
			Name: member.Name, Kind: member.Kind, Host: decl.Host, Module: module,
			JSName: member.JSName, Params: member.Params, Public: decl.Public, Runtime: decl.Runtime,
		}
		c.objectFor(DeclarationID{Module: origin, Name: member.Name}).foreign = &binding
		bound = append(bound, binding)
	}
	return bound
}

// bindForeignValues elaborates each value member's written signature into env and
// schemes. Call after inferParamKinds so expandAliases sees constructor Param.Row
// flags and NormalizeRowVariables can promote free variables in those slots.
func (c *Checker) bindForeignValues(decl *syntax.ForeignDecl, origin string) []ForeignBinding {
	module := decl.Path
	if decl.Global {
		module = ""
	}
	bound := make([]ForeignBinding, 0, len(decl.Members))
	for _, member := range decl.Members {
		if member.Kind == syntax.ForeignType {
			continue
		}
		binding := ForeignBinding{Name: member.Name, Kind: member.Kind, Host: decl.Host, Module: module, JSName: member.JSName, Public: decl.Public, Runtime: decl.Runtime, Pure: member.Pure}
		typ := c.expandAliases(member.Type)
		if signature, ok := typ.(types.Func); ok {
			// A function the host returns is a Host value (design.md#foreign-host-type).
			typ = signature.WithResult(types.MarkHost(signature.Result()))
		}
		id := DeclarationID{Module: origin, Name: member.Name}
		if id != coreErr {
			c.define(member.Name).typ = typ
			c.define(member.Name).scheme = &types.Qualified{Type: typ}
		}
		// The Ref and Map rule a written top-level type already follows: a
		// member whose type mentions a mutable value shares its variables
		// rather than being instantiated afresh at each use.
		c.define(member.Name).monomorphic = containsMutableType(typ)
		binding.Type = typ
		if c.trustsDeclaredPurity(decl, member, typ) {
			c.foreignTrusted++
		}
		c.objectFor(id).foreign = &binding
		bound = append(bound, binding)
	}
	return bound
}

// trustsDeclaredPurity reports whether a member is a host function whose declared type is
// the whole evidence that a call to it is pure: pureCall reads the type and never the
// host (design.md#implication item 10). A host member cannot have an Effect result (F1),
// so every function member of a user or standard-library block counts, except an assumed
// member, which the ledger counts as `assume`. The compiler's own runtime and core
// blocks are not host code.
func (c *Checker) trustsDeclaredPurity(decl *syntax.ForeignDecl, member syntax.ForeignMember, typ types.Type) bool {
	if decl.Runtime || c.isCoreDecl(decl) || member.Assume {
		return false
	}
	if _, isFunction := typ.(types.Func); !isFunction {
		return false
	}
	_, _, _, effectful := types.EffectParts(finalResult(typ))
	return !effectful
}

// ForeignTrusted counts the host functions this module declares whose purity the checker
// takes from the declared type alone (design.md#proof-gap-ledger).
func (p *Program) ForeignTrusted() int { return p.foreignTrusted }

// checkForeignMember applies the rules a member's written signature must satisfy.
// It runs in the same pass that validates every other written type, so S11 on a
// foreign signature is the same diagnostic as S11 anywhere else.
func (c *Checker) checkForeignMember(decl *syntax.ForeignDecl, member syntax.ForeignMember) {
	if member.Kind == syntax.ForeignType {
		return
	}
	c.validateType(member.Type, member.Span)
	member.Type = c.expandAliases(member.Type)
	if c.rejectEffectInHostMember(decl, member) {
		return
	}
	if c.rejectGenericHostResult(decl, member) {
		return
	}
	if signature, ok := member.Type.(types.Func); ok {
		c.rejectHostBehindDeclaredType(member, signature)
	}
	// An assumed member states its result facts itself (design.md#assume). Any other member
	// cannot state a fact in what it returns: the host runs no check that the compiler can see
	// (design.md#no-forged-facts).
	if member.Assume {
		if !c.checkAssumedForeign(member) {
			return
		}
	} else {
		if c.checkResultFacts(member.Span, member.Name, member.Type) {
			return
		}
		if fact, found := c.effectfulResultFact(member, false); found {
			c.report(member.Span, member.Name, "a foreign signature cannot state "+types.PredicateString(fact, nil)+" in what it returns unless it is assumed: only running the check makes it true. If the host answers it, write assume on the result; the compiler lists every assume.", nil, nil)
			return
		}
	}
	if c.producesProof(member.Type) {
		c.report(member.Span, member.Name, "a foreign function cannot produce a fact", nil, nil)
		return
	}
	if result, found := c.foreignResultRefinement(member); found && !member.Assume {
		c.report(member.Span, member.Name, "a foreign member cannot return a refined value that Quill has not checked: "+types.Print(result)+". Write assume on the member to state it.", result, nil)
		return
	}
	if member.Kind == syntax.ForeignMethod || member.Kind == syntax.ForeignProperty {
		if _, isFunction := member.Type.(types.Func); !isFunction {
			c.report(member.Span, member.Name, "S20: a method or a property is read through its receiver, so its type must be a function taking one", member.Type, nil)
		}
	}
	// S23 last, so a member already refused for a stronger reason does not also
	// report a conversion it will never need.
	if hazard, found := foreignOptionOutsideResult(member.Type); found && !decl.Runtime {
		c.report(member.Span, member.Name, "S23: an Option crosses the boundary only as the member's own result, or as the value of a Promise result, because only there does the boundary convert it", hazard, nil)
	}
}

// F1. A host member describes a JavaScript value, so its type holds no Effect. A
// runtime member and a core member are the compiler's own and are exempt: their
// Effects are runtime values (design.md#runtime-block). A host call enters Effect at its use, through
// sync, trySync, promise or tryPromise (design.md#effect-members).
func (c *Checker) rejectEffectInHostMember(decl *syntax.ForeignDecl, member syntax.ForeignMember) bool {
	if decl.Runtime || c.isCoreDecl(decl) {
		return false
	}
	hazard := c.firstEffect(member.Type, map[DeclarationID]bool{})
	if hazard == nil {
		return false
	}
	c.report(member.Span, member.Name, "F1: a host member's type cannot contain Effect; declare the plain result, or a Promise, and enter Effect at the use with sync, trySync, promise or tryPromise", hazard, nil)
	return true
}

// F1, the generic case. A member whose final result is a bare type variable lets a
// caller choose the result: instantiating it at Promise or Effect yields a host value
// that F1, F2 and F3 cannot see by its declaration. The author declares the concrete
// type instead.
func (c *Checker) rejectGenericHostResult(decl *syntax.ForeignDecl, member syntax.ForeignMember) bool {
	if decl.Runtime || c.isCoreDecl(decl) {
		return false
	}
	if _, isFunction := member.Type.(types.Func); !isFunction {
		return false
	}
	if _, bare := finalResult(member.Type).(types.Var); !bare {
		return false
	}
	c.report(member.Span, member.Name, "F1: a host member's result cannot be a bare type variable, because a caller could instantiate it as a Promise or an Effect; declare the concrete result type", finalResult(member.Type), nil)
	return true
}

// firstEffect is the outermost Effect type under t, or nil. A named type is read
// through its constructors' fields: its Effect is as reachable by the host as one
// written inline. seen stops a recursive type.
func (c *Checker) firstEffect(t types.Type, seen map[DeclarationID]bool) types.Type {
	if _, _, _, isEffect := types.EffectParts(t); isEffect {
		return t
	}
	if applied, named := t.(types.Apply); named {
		if found := c.firstEffectInFields(constructorID(applied.Con), seen); found != nil {
			return found
		}
	}
	for _, child := range typeChildren(t) {
		if found := c.firstEffect(child, seen); found != nil {
			return found
		}
	}
	return nil
}

func (c *Checker) firstEffectInFields(owner DeclarationID, seen map[DeclarationID]bool) types.Type {
	if seen[owner] {
		return nil
	}
	seen[owner] = true
	cases, _ := c.casesOf(owner)
	for _, con := range cases {
		for _, field := range con.order {
			if found := c.firstEffect(con.fields[field], seen); found != nil {
				return found
			}
		}
	}
	return nil
}

// IsPromise reports whether t is the core's Promise<a>, the opaque type of a host
// call that starts work to wait for (design.md#effect-members).
func IsPromise(t types.Type) bool {
	applied, ok := t.(types.Apply)
	return ok && applied.Con.Name == "Promise" && applied.Con.Module == coreModule && len(applied.Args) == 1
}

// foreignOptionOutsideResult reports whether a member's signature holds an Option
// the boundary cannot convert, and the outermost one it found.
//
// Two positions convert. The member's own RESULT is one, because that is the value
// Quill receives and a declared Option is a promise that it may be absent. The
// value of a Promise result is the same promise one step later, converted when the
// Promise settles. Everywhere else an Option crosses as a tagged node where
// JavaScript has no such shape, or a host null arrives where Quill expects a node,
// and the boundary has no conversion for either.
//
// So the test is a count and a position: a signature with no Option needs nothing,
// one with exactly one at the result needs the one conversion there is, and
// anything else needs a conversion that does not exist. A nested
// `Option<Option<a>>` is refused by that count, which is the same reason design.md#nullable-option
// keeps Option tagged rather than nullable.
//
// The walk covers every position a type can sit in: a position this walk cannot
// read is a position where a hidden Option could not be found either.
func foreignOptionOutsideResult(t types.Type) (types.Type, bool) {
	sites := optionSites(t)
	if sites == 0 {
		return nil, false
	}
	if sites == 1 && OptionAtResult(t) {
		return nil, false
	}
	return firstOption(t), true
}

// OptionAtResult reports whether a member's own result is the one Option the
// boundary converts, as it stands or as the value of a Promise. S23 is what
// guarantees that a member answering true needs that conversion and nothing else,
// so emission asks this rather than walking the signature again.
func OptionAtResult(t types.Type) bool {
	result := DeclaredResult(t)
	if isOptionType(result) {
		return true
	}
	return IsPromise(result) && isOptionType(result.(types.Apply).Args[0])
}

func isOptionType(t types.Type) bool {
	_, ok := types.OptionElement(t)
	return ok
}

// firstOption is the outermost Option application in a type, or nil.
func firstOption(t types.Type) types.Type {
	if isOptionType(t) {
		return t
	}
	for _, child := range typeChildren(t) {
		if found := firstOption(child); found != nil {
			return found
		}
	}
	return nil
}

// optionSites counts the Options in a type. It is the count S23 compares with the
// one conversion the boundary performs.
func optionSites(t types.Type) int {
	count := 0
	if isOptionType(t) {
		count = 1
	}
	for _, child := range typeChildren(t) {
		count += optionSites(child)
	}
	return count
}

// HoldsCase reports whether a row names the case a name. The declared error row of
// a foreign member is read for one thing by emission: whether a host failure is a
// typed failure or a defect (design.md#js-error), which it decides by asking exactly this.
func HoldsCase(errorRow types.Type, name string) bool {
	switch row := errorRow.(type) {
	case types.RowCase:
		return caseLabel(row) == name || HoldsCase(row.Tail(), name)
	case types.RowExtend:
		return row.Label == name || HoldsCase(row.Tail(), name)
	}
	return false
}

// resolvedForeign is what emission reads: each member in source order, with its
// Type resolved.
//
// P26 leaves one row-variable hole per union it reads, and the union loop binds
// each hole by unifying it with the union the writer actually wrote. That is what
// makes `(JsError)` in an error slot the closed JsError row rather than a promise
// about a row nobody named: the hole IS the author's union, and after the loop it
// has been filled in. So a binding recorded before the loop carries a hole where
// the author wrote a case, and a reader cannot tell that hole from the `e` they
// wrote on purpose. Resolving after the loop substitutes the union holes and
// nothing else, because they are the only thing the loop binds here: a signature's
// own variables stay variables, which is what a generalisation at each use needs.
//
// A ForeignType has no value signature, so its Type remains nil.
func (c *Checker) resolvedForeign() []ForeignBinding {
	out := make([]ForeignBinding, len(c.foreign))
	for i, binding := range c.foreign {
		if binding.Type != nil {
			binding.Type = c.u.Resolve(binding.Type)
		}
		out[i] = binding
	}
	return out
}

// DeclaredParams are the parameters a member's written signature names. A
// signature is a parameter list (design.md#parameter-lists), so the list is the function's own
// parameters rather than the stages of an arrow chain.
func DeclaredParams(declared types.Type) []types.Type {
	if fn, isFunction := declared.(types.Func); isFunction {
		return fn.Parameters()
	}
	return nil
}

// DeclaredResult is a member's own result: the value after its parameter list. A
// declaration is a promise, and this is where the promise keeps its answer. A
// result that is itself a function is returned as that function, not stripped to
// its codomain, so a caller that must judge a returned function sees it.
func DeclaredResult(declared types.Type) types.Type {
	if fn, isFunction := declared.(types.Func); isFunction {
		return fn.Result()
	}
	return declared
}

// producesProof reports whether a foreign member's result holds a Proof anywhere,
// in a record field, a union case, a collection or an Effect value, not only at
// the top. A Proof is the unit refinement `unit where _ -> P`. A Proof the
// compiler did not build is evidence nothing checked (design.md#no-forged-facts).
func (c *Checker) producesProof(declared types.Type) bool {
	active := map[namedTypeVisit]bool{}
	finished := map[namedTypeVisit]bool{}
	var walk func(types.Type, *namedTypeShape) bool
	walk = func(t types.Type, resolver *namedTypeShape) bool {
		if types.ContainsUnitRefinement(t) {
			return true
		}
		if applied, ok := t.(types.Apply); ok {
			id := constructorID(applied.Con)
			if id != (DeclarationID{}) {
				key := namedTypeVisitFor(id, applied.Args)
				// Only unit-ness of a type argument can turn a substituted inline
				// refinement into Proof. Contained unit refinements are caught above.
				// Repeating this finite state closes both ordinary and argument-changing
				// cycles without treating a growing concrete type as a new state.
				if !active[key] && !finished[key] {
					if shape := c.namedTypeShapeForApply(id, resolver); shape != nil {
						replacements := map[string]types.Type{}
						for i, param := range shape.params {
							if i < len(applied.Args) {
								replacements[rigidParamName(shape.identity, param.Name)] = applied.Args[i]
							}
						}
						active[key] = true
						for _, field := range shape.fields {
							if walk(c.u.Substitute(field, replacements), shape) {
								delete(active, key)
								return true
							}
						}
						delete(active, key)
						finished[key] = true
					}
				}
			}
		}
		for _, child := range typeChildren(t) {
			if walk(child, resolver) {
				return true
			}
		}
		return false
	}
	return walk(foreignMemberResult(declared), nil)
}

// foreignResultRefinement finds a refinement anywhere in a value a foreign
// member returns. A host result has no checked Quill body, so its declared
// predicate cannot establish a fact. Function parameters describe later calls,
// not values produced by this boundary, so a returned function is followed only
// through its result type.
func (c *Checker) foreignResultRefinement(member syntax.ForeignMember) (types.Type, bool) {
	active := map[DeclarationID]bool{}
	var found types.Type
	var walk func(types.Type, *namedTypeShape) bool
	walk = func(t types.Type, resolver *namedTypeShape) bool {
		switch value := t.(type) {
		case types.Slotted:
			if _, inlineBase, isInline := types.WhereOuter(value); isInline && types.Equal(inlineBase, types.Unit) {
				break
			}
			found = value
			return true
		case types.Func:
			return walk(value.Result(), resolver)
		case types.Apply:
			if _, _, result, isEffect := types.EffectParts(value); isEffect {
				return walk(result, resolver)
			}
			identity := constructorID(value.Con)
			if identity != (DeclarationID{}) && !active[identity] {
				if shape := c.namedTypeShapeForApply(identity, resolver); shape != nil {
					replacements := map[string]types.Type{}
					for i, param := range shape.params {
						if i < len(value.Args) {
							replacements[rigidParamName(shape.identity, param.Name)] = value.Args[i]
						}
					}
					active[identity] = true
					for _, field := range shape.fields {
						if walk(c.u.Substitute(field, replacements), shape) {
							delete(active, identity)
							return true
						}
					}
					delete(active, identity)
				}
			}
		}
		for _, child := range typeChildren(t) {
			if walk(child, resolver) {
				return true
			}
		}
		return false
	}
	return found, walk(foreignMemberResult(member.Type), nil)
}

type namedTypeVisit struct {
	identity DeclarationID
	unitArgs string
}

func namedTypeVisitFor(identity DeclarationID, args []types.Type) namedTypeVisit {
	states := make([]byte, len(args))
	for i, arg := range args {
		if types.Equal(arg, types.Unit) {
			states[i] = 'u'
		} else {
			states[i] = 'o'
		}
	}
	return namedTypeVisit{identity: identity, unitArgs: string(states)}
}

func (c *Checker) namedTypeShapeForApply(identity DeclarationID, resolver *namedTypeShape) *namedTypeShape {
	if resolver != nil {
		if shape := resolver.dependencies[identity]; shape != nil {
			return shape
		}
	}
	if shape := c.namedTypeShapes[identity]; shape != nil {
		return shape
	}
	if !c.adtNames[identity] {
		return nil
	}
	return c.buildNamedTypeShape(identity, map[DeclarationID]*namedTypeShape{})
}

// foreignMemberResult follows the declared arrow chain to the final codomain. It
// is the member's own result only for a method or a property, whose type is
// `Receiver -> signature`: every arrow below the receiver is a parameter, so the
// result is the end of the chain, and there is no returned function to preserve.
func foreignMemberResult(declared types.Type) types.Type {
	for {
		fn, isFunction := declared.(types.Func)
		if !isFunction {
			return declared
		}
		declared = fn.Result()
	}
}

// effectfulResultFact finds a fact a foreign member's result states that only a
// check could establish (design.md#no-forged-facts): an inline refinement whose
// predicate, after predicate-alias expansion, names a call, or names a parameter
// whose type is an Effect returning bool. It returns the first such fact's
// predicate and whether one exists.
func (c *Checker) effectfulResultFact(member syntax.ForeignMember, factsStated bool) (types.PredicateExpr, bool) {
	// A fact naming a parameter of Effect<..., bool> type is effectful: only
	// running that parameter makes it true.
	effectParams := map[string]bool{}
	var skip func(types.PredCall) bool
	if factsStated {
		skip = c.callsFact
	}
	if function, ok := member.Type.(types.Func); ok {
		names := function.ParameterNames()
		for i, parameter := range function.Parameters() {
			if i < len(names) && c.isEffectBool(parameter) {
				effectParams[names[i]] = true
			}
		}
	}
	result := DeclaredResult(member.Type)
	var found types.PredicateExpr
	var walk func(types.Type) bool
	walk = func(t types.Type) bool {
		if inline, inlineBase, ok := types.WhereOuter(t); ok {
			if fact, ok := inlineFactPred(inline, inlineBase); ok && predicateHasCheck(c.expandPredicateAliasExpr(fact), effectParams, skip) {
				found = fact
				return true
			}
		}
		for _, child := range typeChildren(t) {
			if walk(child) {
				return true
			}
		}
		return false
	}
	if walk(result) {
		return found, true
	}
	return nil, false
}

// predicateHasCheck reports whether a predicate names a check atom: a call, or a
// name that stands for an Effect-returning parameter (design.md#fact-atoms). Only running
// the check makes either true.
func predicateHasCheck(pred types.PredicateExpr, effectParams map[string]bool, skip func(types.PredCall) bool) bool {
	switch p := pred.(type) {
	case types.PredCall:
		return skip == nil || !skip(p)
	case types.PredName:
		return effectParams[p.Name]
	case types.PredUnary:
		return predicateHasCheck(p.Operand, effectParams, skip)
	case types.PredBinary:
		return predicateHasCheck(p.Left, effectParams, skip) || predicateHasCheck(p.Right, effectParams, skip)
	case types.PredSelect:
		return predicateHasCheck(p.Value, effectParams, skip)
	case types.PredRecord:
		for _, field := range p.Fields {
			if predicateHasCheck(field.Value, effectParams, skip) {
				return true
			}
		}
	case types.PredArray:
		for _, element := range p.Elements {
			if predicateHasCheck(element, effectParams, skip) {
				return true
			}
		}
	case types.PredImplies:
		return predicateHasCheck(p.Left, effectParams, skip) || predicateHasCheck(p.Right, effectParams, skip)
	}
	return false
}
