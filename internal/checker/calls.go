package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// calleeType is the declared type of a top-level function named by a call.
func (c *Checker) calleeType(name *syntax.Name) types.Type {
	// A name marked with another module is that module's value (qualifiedPredicate); this
	// module's environment says nothing of it, so its call stays an opaque term.
	if name.Module != "" && name.Module != c.file {
		return nil
	}
	t, _ := c.valueType(name.Text)
	return t
}

// pureCall reports whether a call is pure: its value has a type other than
// Effect (design.md#refinement-decider). The type is the call expression's own
// type after unification (callTypes / inferPredicateCall), not the callee's
// declared result alone: a result m<a> or a generic apply(f, x) can be Effect
// once the arguments are applied, and a declared-only shortcut disagreed with
// that (council 2026-10-09). A result that is still a type variable is opaque:
// it could be an Effect. The test is the same for every call, a foreign function
// and a function value included: a foreign member's declared type is the
// contract, and the checker trusts it (design.md#implication item 10).
func (c *Checker) pureCall(call *syntax.Call) bool {
	result := c.callResultType(call)
	if result == nil {
		return false
	}
	resolved := c.u.Resolve(result)
	if _, unresolved := resolved.(types.Var); unresolved {
		return false
	}
	_, _, _, effectful := types.EffectParts(resolved)
	return !effectful
}

// callResultType is the type of the call expression, or nil when it has none.
// Inference records the type of each call it visits. A call built from a
// declared predicate (`requires f(x)`) is typed the same way when it is first
// asked about: the callee is instantiated and unified with the argument types.
func (c *Checker) callResultType(call *syntax.Call) types.Type {
	if typ, ok := c.callTypes[call]; ok {
		return typ
	}
	typ := c.inferPredicateCall(call)
	if typ != nil {
		c.callTypes[call] = typ
	}
	return typ
}

// inferPredicateCall infers a call that no body contains. An argument whose
// type is not at hand leaves its parameter free, so a generic result stays a
// type variable and the call is opaque.
func (c *Checker) inferPredicateCall(call *syntax.Call) types.Type {
	var callee types.Type
	switch function := call.Function.(type) {
	case *syntax.Name:
		if con, constructor := c.constructorNamed(function.Text); constructor {
			result, _ := c.instantiateConstructor(con)
			return result
		}
		if id := c.bindings[function]; id != 0 {
			callee = c.bindingTypes[id]
		} else if declared := c.calleeType(function); declared != nil {
			callee = declared
			if !c.isMonomorphic(function.Text) {
				callee = c.u.Instantiate(declared)
			}
		}
	case *syntax.Select:
		callee = c.memberFunctionType(function)
	}
	if callee == nil {
		return nil
	}
	function, ok := c.u.Resolve(callee).(types.Func)
	if !ok || len(function.Parameters()) != len(call.Arguments) {
		return nil
	}
	for i, parameter := range function.Parameters() {
		if argument := c.termType(call.Arguments[i]); argument != nil {
			// A mismatch leaves this argument unconstrained; flow rules, not purity, report it.
			_ = c.u.Unify(parameter, argument)
		}
	}
	return function.Result()
}

// termType is the type of a predicate argument when the checker has it: a bound
// name, a declared function, a literal or a call. It is nil otherwise.
func (c *Checker) termType(x syntax.Expr) types.Type {
	switch n := x.(type) {
	case *syntax.Name:
		if id := c.bindings[n]; id != 0 {
			return c.bindingTypes[id]
		}
		if declared := c.calleeType(n); declared != nil && !c.isMonomorphic(n.Text) {
			return c.u.Instantiate(declared)
		} else {
			return declared
		}
	case *syntax.Literal:
		return n.Type
	case *syntax.Call:
		return c.callResultType(n)
	case *syntax.Select:
		return c.selectedFieldType(n)
	}
	return nil
}

// copyCallType gives a copy of a call node the type recorded for the original.
func (c *Checker) copyCallType(from, to *syntax.Call) *syntax.Call {
	if typ, ok := c.callTypes[from]; ok {
		c.callTypes[to] = typ
	}
	return to
}

func (c *Checker) callName(function syntax.Expr) string {
	switch function := function.(type) {
	case *syntax.Name:
		return function.Text
	case *syntax.Select:
		return function.Field
	default:
		if text := c.sourceSlice(function.Info().Span); text != "" {
			return text
		}
		return "this function"
	}
}

// memberFunctionType is the declared type of `value.member` when value has a
// record type that declares member as a function, such as `Array.length` on a
// foreign record or a field of a record parameter. It is nil otherwise.
func (c *Checker) memberFunctionType(member *syntax.Select) types.Type {
	qualifier, ok := member.Value.(*syntax.Name)
	if !ok {
		return nil
	}
	var holder types.Type
	if id := c.bindings[qualifier]; id != 0 {
		holder = c.bindingTypes[id]
	} else {
		holder, _ = c.valueType(qualifier.Text)
	}
	if holder == nil {
		return nil
	}
	record, ok := c.u.Resolve(holder).(types.RecordType)
	if !ok {
		return nil
	}
	for row := record.Row(); ; {
		extend, ok := row.(types.RowExtend)
		if !ok {
			return nil
		}
		if extend.Label == member.Field {
			return c.u.Instantiate(extend.Value())
		}
		row = extend.Tail()
	}
}
