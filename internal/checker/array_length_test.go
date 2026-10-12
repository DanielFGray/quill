package checker

import (
	"testing"

	"quill/internal/syntax"
)

func TestArrayLengthFactsUseEstablishedEquationsOnly(t *testing.T) {
	checker := newChecker("array-length-facts.quill")
	xs := &syntax.Name{Text: "xs"}
	empty := &syntax.Array{}
	length := &syntax.Call{
		Function:  &syntax.Select{Value: &syntax.Name{Text: "Array"}, Field: "length"},
		Arguments: []syntax.Expr{xs},
	}
	equation := &syntax.Binary{Operator: syntax.Equal, Left: xs, Right: empty}
	reversed := &syntax.Binary{Operator: syntax.Equal, Left: empty, Right: xs}
	zero := &syntax.Binary{Operator: syntax.Equal, Left: length, Right: &syntax.Literal{Kind: syntax.IntLit, Value: "0"}}
	other := &syntax.Binary{Operator: syntax.Equal, Left: &syntax.Name{Text: "n"}, Right: &syntax.Literal{Kind: syntax.IntLit, Value: "0"}}
	demand := &syntax.Binary{Operator: syntax.Or, Left: equation, Right: zero}

	// With no equation the only fact is `0 <= Array.length(xs)`.
	const bareFacts = 1
	cases := []struct {
		name        string
		established []syntax.Expr
		derived     bool
	}{
		{"nothing established", nil, false},
		{"under not", []syntax.Expr{&syntax.Unary{Operator: syntax.Not, Operand: equation}}, false},
		{"under or", []syntax.Expr{&syntax.Binary{Operator: syntax.Or, Left: equation, Right: other}}, false},
		{"in an unselected branch", []syntax.Expr{&syntax.IfExpr{Condition: other, Then: equation, Else: other}}, false},
		{"top-level fact", []syntax.Expr{equation}, true},
		{"literal on the left", []syntax.Expr{reversed}, true},
		{"conjunct of a fact", []syntax.Expr{&syntax.Binary{Operator: syntax.And, Left: other, Right: equation}}, true},
	}
	for _, tc := range cases {
		facts := checker.arrayLengthFacts([]syntax.Expr{demand}, tc.established)
		if derived := len(facts) > bareFacts; derived != tc.derived {
			t.Errorf("%s: derived a literal length = %v, want %v (facts: %d)", tc.name, derived, tc.derived, len(facts))
		}
	}
}
