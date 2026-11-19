package checker

import (
	"strconv"
	"unicode/utf16"

	"quill/internal/syntax"
)

// foldStringLengths replaces each `String.length(literal)` in a demand with the int
// literal it computes, so the decider reads a closed number (design.md#string-length-fold).
// The emitted `s.length` counts UTF-16 code units, so a literal's length is its code
// units, not its bytes or runes. Only a literal is folded: a name stays a term.
func (c *Checker) foldStringLengths(x syntax.Expr) syntax.Expr {
	switch n := x.(type) {
	case *syntax.Unary:
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: c.foldStringLengths(n.Operand)}
	case *syntax.Binary:
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: c.foldStringLengths(n.Left), Right: c.foldStringLengths(n.Right), Identity: n.Identity}
	case *syntax.Call:
		if literal, ok := c.stringLengthOfLiteral(n); ok {
			return literal
		}
		arguments := make([]syntax.Expr, len(n.Arguments))
		for i, argument := range n.Arguments {
			arguments[i] = c.foldStringLengths(argument)
		}
		return &syntax.Call{ExprInfo: n.ExprInfo, Function: n.Function, Arguments: arguments}
	default:
		return x
	}
}

// stringLengthOfLiteral reads `String.length("...")`, where String is the core
// module and not a binding of the same spelling.
func (c *Checker) stringLengthOfLiteral(call *syntax.Call) (*syntax.Literal, bool) {
	member, ok := call.Function.(*syntax.Select)
	if !ok || member.Field != "length" || len(call.Arguments) != 1 {
		return nil, false
	}
	qualifier, ok := member.Value.(*syntax.Name)
	if !ok || qualifier.Text != "String" || c.bindings[qualifier] != 0 {
		return nil, false
	}
	text, ok := call.Arguments[0].(*syntax.Literal)
	if !ok || text.Kind != syntax.StringLit {
		return nil, false
	}
	units := len(utf16.Encode([]rune(text.Value)))
	return &syntax.Literal{ExprInfo: call.ExprInfo, Kind: syntax.IntLit, Value: strconv.Itoa(units)}, true
}
