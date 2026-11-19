package checker

import (
	"math"
	"slices"

	"quill/internal/decider"
	"quill/internal/syntax"
)

func copyBounds(src map[decider.Key]decider.Interval) map[decider.Key]decider.Interval {
	dst := make(map[decider.Key]decider.Interval, len(src)+1)
	for id, bounds := range src {
		dst[id] = bounds
	}
	return dst
}

// narrowBranch adds interval facts from a pure integer predicate. A term is
// bounded when it has a decider key (a name, or a field selection of one) and the
// checker's types make it an int; a refined int is an int.
func (c *Checker) narrowBranch(predicate syntax.Expr, truth bool) {
	switch n := predicate.(type) {
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			c.narrowBranch(n.Operand, !truth)
		}
	case *syntax.Binary:
		if (n.Operator == syntax.And && truth) || (n.Operator == syntax.Or && !truth) {
			c.narrowBranch(n.Left, truth)
			c.narrowBranch(n.Right, truth)
			return
		}
		if (n.Operator == syntax.Or && truth) || (n.Operator == syntax.And && !truth) {
			return
		}
		term, literal, operator := n.Left, n.Right, n.Operator
		key, keyed := decider.KeyOf(term, c.bindings)
		if !keyed {
			term, literal, operator = n.Right, n.Left, reverseComparison(operator)
			key, keyed = decider.KeyOf(term, c.bindings)
		}
		if !keyed || c.termKind(term)&kindInt == 0 {
			return
		}
		value, constant := decider.ClosedValue(literal)
		if !constant {
			return
		}
		if !truth {
			operator = negateComparison(operator)
		}
		var bound decider.Interval
		switch operator {
		case syntax.Greater:
			bound = decider.Interval{Lo: value, LoOpen: true, Hi: math.Inf(1)}
		case syntax.GreaterEqual:
			bound = decider.Interval{Lo: value, Hi: math.Inf(1)}
		case syntax.Less:
			bound = decider.Interval{Lo: math.Inf(-1), Hi: value, HiOpen: true}
		case syntax.LessEqual:
			bound = decider.Interval{Lo: math.Inf(-1), Hi: value}
		case syntax.Equal:
			bound = decider.Interval{Lo: value, Hi: value}
		default:
			return
		}
		c.intersectBound(key, bound)
	}
}

func (c *Checker) intersectBound(id decider.Key, next decider.Interval) {
	if prior, ok := c.state.bounds[id]; ok {
		if next.Lo > prior.Lo || next.Lo == prior.Lo && next.LoOpen {
			prior.Lo, prior.LoOpen = next.Lo, next.LoOpen
		}
		if next.Hi < prior.Hi || next.Hi == prior.Hi && next.HiOpen && !prior.HiOpen {
			prior.Hi, prior.HiOpen, prior.HiExpr = next.Hi, next.HiOpen, next.HiExpr
		}
		next = prior
	}
	c.state.bounds[id] = next
}

func reverseComparison(operator syntax.Kind) syntax.Kind {
	switch operator {
	case syntax.Greater:
		return syntax.Less
	case syntax.GreaterEqual:
		return syntax.LessEqual
	case syntax.Less:
		return syntax.Greater
	case syntax.LessEqual:
		return syntax.GreaterEqual
	default:
		return operator
	}
}

func negateComparison(operator syntax.Kind) syntax.Kind {
	switch operator {
	case syntax.Greater:
		return syntax.LessEqual
	case syntax.GreaterEqual:
		return syntax.Less
	case syntax.Less:
		return syntax.GreaterEqual
	case syntax.LessEqual:
		return syntax.Greater
	case syntax.Equal:
		return syntax.NotEqual
	case syntax.NotEqual:
		return syntax.Equal
	default:
		return operator
	}
}

func (c *Checker) closedRangeBounds(expression syntax.Expr) (decider.Interval, bool) {
	rangeExpr, ok := expression.(*syntax.RangeExpr)
	if !ok {
		return decider.Interval{}, false
	}
	lo, lok := decider.ExpressionInterval(rangeExpr.Lo, c.state.bounds, c.bindings)
	if !lok || math.IsInf(lo.Lo, 0) {
		return decider.Interval{}, false
	}
	if _, closed := decider.ClosedValue(rangeExpr.Hi); !closed {
		return decider.Interval{Lo: lo.Lo, Hi: math.Inf(1), LoOpen: lo.LoOpen, HiOpen: true, HiExpr: rangeExpr.Hi}, true
	}
	hi, hik := decider.ExpressionInterval(rangeExpr.Hi, c.state.bounds, c.bindings)
	if !lok || !hik || math.IsInf(lo.Lo, 0) || math.IsInf(hi.Hi, 0) || lo.Lo >= hi.Hi {
		return decider.Interval{}, false
	}
	// Seq.fold uses a half-open range, so its largest index is strictly below hi.
	return decider.Interval{Lo: lo.Lo, Hi: hi.Hi, HiOpen: true}, true
}

// withBranchFact returns the facts of a branch after the condition `expression` is known
// to have the given truth value. Where the condition is `a and b` that holds, or `a or b`
// that fails, or a `not`, each part is a fact of its own, because the decider takes a
// compound as one opaque atom (design.md#narrowing).
func withBranchFact(prior []branchFact, expression syntax.Expr, value bool) []branchFact {
	facts := append(slices.Clone(prior), branchFact{expression: expression, value: value})
	switch n := expression.(type) {
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			return withBranchFact(facts, n.Operand, !value)
		}
	case *syntax.Binary:
		if (n.Operator == syntax.And && value) || (n.Operator == syntax.Or && !value) {
			return withBranchFact(withBranchFact(facts, n.Left, value), n.Right, value)
		}
	}
	return facts
}
