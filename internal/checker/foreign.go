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
// checker requires it (D66).
const jsHost = "js"

// ForeignBinding is one member of an `import foreign` block, recorded as the
// facts emission needs and as nothing else. The way 22c4477 recorded a
// constructor's representation, this is decided once here and read later by a
// component that does no inference.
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
}

// bindForeignDecl brings one P19d block into scope and returns what emission must
// know about it.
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
func (c *Checker) bindForeignDecl(decl *syntax.ForeignDecl) []ForeignBinding {
	if decl.Host != jsHost {
		c.report(decl.HostSpan, decl.Host, "S21: unknown foreign host; "+jsHost+" is the only host", nil, nil)
	}
	module := decl.Path
	if decl.Global {
		module = ""
	}
	bound := make([]ForeignBinding, 0, len(decl.Members))
	for _, member := range decl.Members {
		binding := ForeignBinding{Name: member.Name, Kind: member.Kind, Host: decl.Host, Module: module, JSName: member.JSName}
		c.declare(member.Name, member.Span)
		switch member.Kind {
		case syntax.ForeignType:
			c.typeParams[member.Name] = member.Params
			c.typeOwners[member.Name] = c.file
			binding.Params = member.Params
		default:
			c.env[member.Name] = member.Type
			// The Ref and Map rule a written top-level type already follows: a
			// member whose type mentions a mutable value shares its variables
			// rather than being instantiated afresh at each use.
			c.monomorphic[member.Name] = types.ContainsConstructor(member.Type, "Ref", "Map")
			c.schemes[member.Name] = types.Qualified{Type: member.Type}
			c.foreignMembers[member.Name] = binding
			binding.Type = member.Type
		}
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
	if member.Kind == syntax.ForeignMethod || member.Kind == syntax.ForeignProperty {
		if _, isFunction := member.Type.(types.Func); !isFunction {
			c.report(member.Span, member.Name, "S20: a method or a property is read through its receiver, so its type must be a function taking one", member.Type, nil)
		}
	}
	// The member's own result is the value Quill receives, so a typed error there
	// is a promise about how the boundary reports a failure, not a function that
	// crossed to the host. Every arrow below the outermost one is a function the
	// host does call: a callback the member takes, or a function it hands back for
	// someone else to call.
	//
	// An `effect` member is the exception, and it is the exception D64.1 is for. It
	// returns a runtime Effect VALUE rather than performing, which is what lets the
	// runtime prelude declare operations whose callbacks QUILL'S runtime calls. A
	// callback there is called by us, so its typed error is ordinary and travels in
	// the member's own E like any other.
	if member.Kind != syntax.ForeignEffect {
		if hazard, found := foreignCallbackInMember(member.Type); found {
			c.report(member.Span, member.Name, "S19: a function JavaScript calls cannot leave a typed error, so its Effect must have E never", hazard, nil)
		}
	}
}

// foreignCallee names the member a call calls, when it calls one. A local binding
// of the same name is not that member: the call passes the local, and only the
// member's own arguments cross to the host.
func (c *Checker) foreignCallee(function syntax.Expr, local map[string]types.Type) (ForeignBinding, bool) {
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
	switch x := t.(type) {
	case types.Func:
		if _, errorRow, _, ok := types.EffectParts(x.Codomain()); ok && isHazard(errorRow) {
			return x.Codomain(), true
		}
		if hazard, found := foreignCallbackHazard(x.Domain(), isHazard); found {
			return hazard, true
		}
		return foreignCallbackHazard(x.Codomain(), isHazard)
	case types.Apply:
		for _, arg := range x.Args {
			if hazard, found := foreignCallbackHazard(arg, isHazard); found {
				return hazard, true
			}
		}
	case types.ApplyVar:
		for _, arg := range x.Args {
			if hazard, found := foreignCallbackHazard(arg, isHazard); found {
				return hazard, true
			}
		}
	case types.RecordType:
		return foreignCallbackHazard(x.Row(), isHazard)
	case types.RowExtend:
		if hazard, found := foreignCallbackHazard(x.Value(), isHazard); found {
			return hazard, true
		}
		return foreignCallbackHazard(x.Tail(), isHazard)
	case types.RowCase:
		if hazard, found := foreignCallbackHazard(x.Value(), isHazard); found {
			return hazard, true
		}
		return foreignCallbackHazard(x.Tail(), isHazard)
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
// D42.4's shape, which is the whole point of declaring E. A callback nested inside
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
	if hazard, found := foreignCallbackHazard(fn.Domain(), writesOtherThanNever); found {
		return hazard, true
	}
	return foreignCallbackInMember(fn.Codomain())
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
