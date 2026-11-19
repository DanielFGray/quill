package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// refinementHolds reports whether a refined type's predicate holds of value at this point
// (design.md#precondition-discharge). The predicate with its binder replaced by the value is a
// demand, and it is proven by demandHolds, the function that proves each conjunct of a
// `requires`: the same facts in hand, the same decider, the same strict-bound and
// chained-fact reasoning.
func (c *Checker) refinementHolds(r types.Named, value syntax.Expr) bool {
	info, ok := c.declaredRefinements[FactKey{r.Module, r.Name}]
	if !ok || value == nil {
		return false
	}
	return c.demandHolds(substituteName(info.predicate, info.binder, value))
}

// refinedParameterFacts lists, for each parameter, the refinements its type holds: the type's
// predicate over that parameter, with the other parameters its condition names bound to their
// own bindings, not to a name of the same spelling. Every value of a refined type meets its predicate
// (design.md#guarantee), so the body may rely on it like a `requires`.
func (c *Checker) refinedParameterFacts(names []string, parameterTypes []types.Type, scope map[string]localBinding) []fact {
	var facts []fact
	for i, name := range names {
		use := &syntax.Name{Text: name}
		c.bindings[use] = scope[name].id
		parameterType := tagResultNames(parameterTypes[i], scope, names)
		facts = append(facts, c.refinementFacts(use, parameterType, selectionDepth)...)
	}
	return facts
}

// substituteName returns predicate with each occurrence of the name `binder` replaced by
// value. The result is a new tree; value keeps its own bindings, so the decider compares
// names by binding, not spelling.
func substituteName(predicate syntax.Expr, binder string, value syntax.Expr) syntax.Expr {
	switch n := predicate.(type) {
	case *syntax.Name:
		if n.Text == binder && n.Module == "" {
			return value
		}
		return n
	case *syntax.Unary:
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: substituteName(n.Operand, binder, value)}
	case *syntax.Binary:
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: substituteName(n.Left, binder, value), Right: substituteName(n.Right, binder, value), Identity: n.Identity}
	case *syntax.Select:
		inner := substituteName(n.Value, binder, value)
		if field := literalRecordField(inner, n.Field); field != nil {
			return field
		}
		return &syntax.Select{ExprInfo: n.ExprInfo, Value: inner, Field: n.Field, Constructor: n.Constructor}
	case *syntax.Call:
		arguments := make([]syntax.Expr, len(n.Arguments))
		for i, argument := range n.Arguments {
			arguments[i] = substituteName(argument, binder, value)
		}
		return &syntax.Call{ExprInfo: n.ExprInfo, Function: substituteName(n.Function, binder, value), Arguments: arguments}
	default:
		return predicate
	}
}
