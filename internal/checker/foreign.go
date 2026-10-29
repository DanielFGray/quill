package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// A foreign declaration is a promise by its author that a value from another host
// has a Quill type. Nothing here can check that promise, so the checker's work is
// everything the promise must be consistent with: the host must be one this
// compiler knows, the types it names must exist, the callbacks it hands across must
// not fail in a typed way, and a method or a property must have a receiver.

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
// declare members of (design.md#runtime-block).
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
		bound = append(bound, ForeignBinding{
			Name: member.Name, Kind: member.Kind, Host: decl.Host, Module: module,
			JSName: member.JSName, Params: member.Params, Public: decl.Public, Runtime: decl.Runtime,
		})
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
		binding := ForeignBinding{Name: member.Name, Kind: member.Kind, Host: decl.Host, Module: module, JSName: member.JSName, Public: decl.Public, Runtime: decl.Runtime}
		typ := c.expandAliases(member.Type)
		if signature, ok := typ.(types.Func); ok {
			// A function the host returns is a Host value (design.md#foreign-host-type).
			typ = signature.WithResult(types.MarkHost(signature.Result()))
		}
		id := DeclarationID{Module: origin, Name: member.Name}
		if id != coreErr {
			c.env[member.Name] = typ
			c.schemes[member.Name] = types.Qualified{Type: typ}
		}
		// The Ref and Map rule a written top-level type already follows: a
		// member whose type mentions a mutable value shares its variables
		// rather than being instantiated afresh at each use.
		c.monomorphic[member.Name] = containsMutableType(typ)
		c.foreignMembers[member.Name] = binding
		binding.Type = typ
		bound = append(bound, binding)
	}
	return bound
}

// checkForeignMember applies the rules a member's written signature must satisfy.
// It runs in the same pass that validates every other written type, so S11 on a
// foreign signature is the same diagnostic as S11 anywhere else.
func (c *Checker) checkForeignMember(member syntax.ForeignMember) {
	if member.Kind == syntax.ForeignType {
		return
	}
	c.validateType(member.Type, member.Span)
	member.Type = c.expandAliases(member.Type)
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
	// S22 comes before S19 because it is the stronger claim: a PURE member has no
	// boundary to register the callback through, so a callback there cannot be
	// emitted at all, whether or not its Effect could fail.
	if !memberCrossesAndRuns(member.Type, member.Kind) {
		if hazard, found := foreignEffectCallbackParameter(member.Type); found {
			c.report(member.Span, member.Name, "S22: a pure member cannot take a function returning Effect, because registering that callback is itself an effect; declare the member so it performs", hazard, nil)
			return
		}
	}
	// S23 last, so a member already refused for a stronger reason does not also
	// report a conversion it will never need.
	if hazard, found := foreignOptionOutsideResult(member.Type); found {
		c.report(member.Span, member.Name, "S23: an Option crosses the boundary only as the member's own result, or as the value of an Effect result, because only there does the boundary convert it", hazard, nil)
		return
	}
	// The member's own result is the value Quill receives, so a typed error there
	// is a promise about how the boundary reports a failure, not a function that
	// crossed to the host. Every arrow below the outermost one is a function the
	// host does call: a callback the member takes, or a function it hands back for
	// someone else to call.
	//
	// An `effect` member is the exception, and it is the exception design.md#effect-members is for. It
	// returns a runtime Effect VALUE rather than performing, which is what lets the
	// runtime operations declare functions whose callbacks Quill's runtime calls. A
	// callback there is called by us, so its typed error is ordinary and travels in
	// the member's own E like any other.
	if member.Kind != syntax.ForeignEffect {
		if hazard, found := foreignCallbackInMember(member.Type); found {
			c.report(member.Span, member.Name, "S19: a function JavaScript calls cannot leave a typed error, so its Effect must have E never", hazard, nil)
			return
		}
	}
	// The boundary adapts only the member's own result. A function nested in
	// that result, or the result itself being a function, crosses as a plain
	// host function, so its Effect result would promise a runtime value the host
	// does not return. Run this after S19 so a nested function with a typed
	// error keeps the existing callback diagnostic.
	//
	// The member's own result is DeclaredResult for a plain member, whose result
	// can itself be a function and must stay visible rather than be stripped to
	// its codomain. A method or property is read through its receiver, which is
	// the first arrow, so its own result is the final codomain after the receiver
	// and its parameters: reading only past the receiver would take the method's
	// own signature for a returned function and flag it.
	result := DeclaredResult(member.Type)
	if member.Kind == syntax.ForeignMethod || member.Kind == syntax.ForeignProperty {
		result = foreignMemberResult(member.Type)
	}
	if hazard, found := foreignCallbackHazard(result, func(types.Type) bool { return true }); found {
		c.report(member.Span, member.Name, "S25: foreign member "+member.Name+" has a result-embedded function that cannot return Effect; the boundary does not wrap result-embedded functions", hazard, nil)
	}
}

// memberCrossesAndRuns reports whether a member returns a crossing Effect, which
// is what gives an Effect-valued callback somewhere to be registered. The emitter
// puts the registration inside the boundary, so a member qualifies when its own
// result is an Effect: that boundary is the thing running when the host calls
// back. An `effect` member always qualifies, because the callbacks it takes are
// called by Quill's own runtime (design.md#effect-members) and its result crosses as a value.
func memberCrossesAndRuns(memberType types.Type, kind syntax.ForeignKind) bool {
	if kind == syntax.ForeignEffect {
		return true
	}
	return IsEffectResult(memberType)
}

// foreignOptionOutsideResult reports whether a member's signature holds an Option
// the boundary cannot convert, and the outermost one it found.
//
// Two positions convert. The member's own RESULT is one, because that is the value
// Quill receives and a declared Option is a promise that it may be absent. The
// value of an Effect result is the same promise one step later, because the host
// answers with a thenable of a value that may be absent. Everywhere else an Option
// crosses as a tagged node where JavaScript has no such shape, or a host null
// arrives where Quill expects a node, and the boundary has no conversion for
// either. An `effect` member gets no exemption: its result crosses as a value, so
// an Option under it is in no position to be converted.
//
// So the test is a count and a position: a signature with no Option needs nothing,
// one with exactly one at the result needs the one conversion there is, and
// anything else needs a conversion that does not exist. A nested
// `Option<Option<a>>` is refused by that count, which is the same reason design.md#nullable-option
// keeps Option tagged rather than nullable.
//
// The walk covers every position a type can sit in, which is the same set of cases
// foreignCallbackHazard visits: a position this walk cannot read is a position
// where a hidden Option could not be found either.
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
// boundary converts, either as it stands or as the value of an Effect. S23 is
// what guarantees that a member answering true needs that conversion and nothing
// else, so emission asks this rather than walking the signature again.
func OptionAtResult(t types.Type) bool {
	result := DeclaredResult(t)
	if isOptionType(result) {
		return true
	}
	_, _, value, isEffect := types.EffectParts(result)
	return isEffect && isOptionType(value)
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

// foreignEffectCallbackParameter finds the first PARAMETER of a member whose type
// holds a function returning an Effect. It walks the arrow chain exactly as
// foreignCallbackInMember does, and then judges each domain for an Effect result
// rather than for a typed error: every domain along the chain is a parameter the
// callee receives, and a function there is one the callee calls.
//
// The chain's final codomain is not walked, because a function a member RETURNS
// is a value Quill holds, and the caller decides what to do with it.
func foreignEffectCallbackParameter(t types.Type) (types.Type, bool) {
	fn, isFunction := t.(types.Func)
	if !isFunction {
		return nil, false
	}
	for _, parameter := range fn.Parameters() {
		if ReturnsEffect(parameter) {
			return parameter, true
		}
	}
	return foreignEffectCallbackParameter(fn.Result())
}

// foreignCallee names the member a call calls, when it calls one. A local binding
// of the same name is not that member: the call passes the local, and only the
// member's own arguments cross to the host.
func (c *Checker) foreignCallee(function syntax.Expr, local map[string]localBinding) (ForeignBinding, bool) {
	name, isName := function.(*syntax.Name)
	if !isName {
		return ForeignBinding{}, false
	}
	if _, shadowed := local[name.Text]; shadowed {
		return ForeignBinding{}, false
	}
	member, isForeign := c.foreignMembers[name.Text]
	if !isForeign {
		return ForeignBinding{}, false
	}
	return member, true
}

// foreignCallbackHazard finds the first arrow under t whose result is an Effect
// that isHazard refuses, and every arrow the walk reaches is one the host calls.
// An arrow's result is judged, and both of its argument positions are walked: a
// callback's own parameter is a callback the callee calls, and its result can hold
// another one.
func foreignCallbackHazard(t types.Type, isHazard func(errorRow types.Type) bool) (types.Type, bool) {
	if x, ok := t.(types.Func); ok {
		if _, errorRow, _, ok := types.EffectParts(x.Result()); ok && isHazard(errorRow) {
			return x.Result(), true
		}
	}
	for _, child := range typeChildren(t) {
		if hazard, found := foreignCallbackHazard(child, isHazard); found {
			return hazard, true
		}
	}
	return nil, false
}

// foreignCallbackInMember walks the functions the host calls in a member's
// signature. It walks the ARROW CHAIN, because that is where a member's own result
// sits: P22 is right-associative, so `A -> B -> C` is one chain of two arrows whose
// two domains are parameters and whose final codomain is what Quill receives.
//
// Every domain along the chain is therefore a parameter the callee gets, and a
// function there is one the callee calls. Only the chain's final codomain is
// exempt, and only as an Effect: a member whose own result carries a typed error is
// design.md#js-error's shape, which is the whole point of declaring E. A callback nested inside
// that result is still judged, because a record or an argument the member returns
// hands it back for someone to call.
//
// The parentheses in `A -> (B -> C)` are grouping, not a claim about arity: the
// parser erases them, so this chain and `A -> B -> C` are one type and are walked
// the same way.
func foreignCallbackInMember(t types.Type) (types.Type, bool) {
	fn, isFunction := t.(types.Func)
	if !isFunction {
		// The chain's end: the member's own result, or a value type. It is not called
		// by anyone, so it is not judged as a function; what it holds is.
		return foreignCallbackHazard(t, writesOtherThanNever)
	}
	for _, parameter := range fn.Parameters() {
		if hazard, found := foreignCallbackHazard(parameter, writesOtherThanNever); found {
			return hazard, true
		}
	}
	return foreignCallbackInMember(fn.Result())
}

// writesOtherThanNever accepts the empty row and nothing else. A signature is a
// promise about a value the compiler cannot see, so the error row of a function the
// host calls is written `never`: a row variable there is a promise about an error
// set nobody has named, which is the same hole with a stranger's name on it.
func writesOtherThanNever(errorRow types.Type) bool {
	_, isEmpty := errorRow.(types.RowEmpty)
	return !isEmpty
}

// holdsTag reports whether a row already names a case. An unresolved row variable
// does not: it is a row that may yet be closed to never, and never is the row of a
// computation that cannot fail.
func holdsTag(errorRow types.Type) bool {
	switch errorRow.(type) {
	case types.RowExtend, types.RowCase:
		return true
	}
	return false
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

// ReturnsEffect reports whether t holds a function whose result is an Effect.
//
// Emission asks this of a foreign member's parameters, and the checker asks it of
// the same shapes, so it is written once here: a callback the host calls is one
// whose result is an Effect, and that is what makes handing it over an effect.
func ReturnsEffect(t types.Type) bool {
	_, found := foreignCallbackHazard(t, func(types.Type) bool { return true })
	return found
}

// IsEffectResult reports whether t's own result is an Effect. The result is the end
// of an arrow chain, so the walk follows codomains until the type is not a function
// any more. A plain member whose result is one PERFORMS when called (design.md#effect-members), which
// is what gives it a boundary.
//
// This walks a chain because a DECLARATION is a chain. It is not the emitter's
// isEffectType, which asks about one already-lowered expression type that is
// never a chain.
func IsEffectResult(t types.Type) bool {
	for {
		fn, isFunction := t.(types.Func)
		if !isFunction {
			_, _, _, ok := types.EffectParts(t)
			return ok
		}
		t = fn.Result()
	}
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
		case types.Inline:
			if !types.Equal(value.Base, types.Unit) {
				found = value
				return true
			}
		case types.Refined:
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
		if inline, ok := t.(types.Inline); ok {
			if fact, ok := inlineFactPred(inline); ok && predicateHasCheck(c.expandPredicateAliasExpr(fact), effectParams, skip) {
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
