package checker

import "quill/internal/syntax"

// foldClosedCalls replaces each call in a demand whose arguments are all literals by the
// value it computes, so the decider reads a closed term (design.md#closed-evaluation):
// `String.length("hello")` becomes `5`, and `isCalendarDay("2026-02-30")` becomes `false`.
// A call that cannot be evaluated, or whose value is not a bool, an int or a string, stays
// a call, so the demand stays unproved. A name is never folded.
func (c *Checker) foldClosedCalls(x syntax.Expr) syntax.Expr {
	switch n := x.(type) {
	case *syntax.Unary:
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: c.foldClosedCalls(n.Operand)}
	case *syntax.Binary:
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: c.foldClosedCalls(n.Left), Right: c.foldClosedCalls(n.Right), Identity: n.Identity}
	case *syntax.Call:
		arguments := make([]syntax.Expr, len(n.Arguments))
		closed := true
		for i, argument := range n.Arguments {
			arguments[i] = c.foldClosedCalls(argument)
			if _, literal := closedArgument(arguments[i]); !literal {
				closed = false
			}
		}
		folded := &syntax.Call{ExprInfo: n.ExprInfo, Function: n.Function, Arguments: arguments}
		if closed {
			if value, ok := c.evalClosedCall(folded); ok {
				return value
			}
		}
		return folded
	default:
		return x
	}
}

// refusedCall finds the call in a demand that evaluates to false: the call a refusal
// names. It returns "" when no closed call in the demand is false.
func (c *Checker) refusedCall(x syntax.Expr) string {
	switch n := x.(type) {
	case *syntax.Unary:
		return c.refusedCall(n.Operand)
	case *syntax.Binary:
		if left := c.refusedCall(n.Left); left != "" {
			return left
		}
		return c.refusedCall(n.Right)
	case *syntax.Call:
		for _, argument := range n.Arguments {
			if text := c.refusedCall(argument); text != "" {
				return text
			}
		}
		folded := &syntax.Call{ExprInfo: n.ExprInfo, Function: n.Function, Arguments: make([]syntax.Expr, len(n.Arguments))}
		for i, argument := range n.Arguments {
			folded.Arguments[i] = c.foldClosedCalls(argument)
			if _, literal := closedArgument(folded.Arguments[i]); !literal {
				return ""
			}
		}
		if value, ok := c.runClosed(folded); ok && value == false {
			return c.closedCallText(folded)
		}
	}
	return ""
}
