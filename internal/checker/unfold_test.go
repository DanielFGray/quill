package checker

import (
	"fmt"
	"os"
	"testing"

	"quill/internal/syntax"
)

func TestUnfoldRoundCapCountsAliasPasses(t *testing.T) {
	source, err := os.ReadFile("../../regress/lemma-unfold-round-cap-rejected.quill")
	if err != nil {
		t.Fatal(err)
	}
	file, parseDiagnostics := syntax.Parse("lemma-unfold-round-cap-rejected.quill", string(source))
	if len(parseDiagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", parseDiagnostics)
	}

	first := newChecker(file.Name)
	first.check(file)
	second := newChecker(file.Name)
	second.unfoldingEnabled = true
	second.unfoldDefinitions = first.verifiedUnfolding
	second.check(file)
	if second.unfoldCapHits != 2 {
		t.Fatalf("round cap hits = %d, want 2", second.unfoldCapHits)
	}
}

func TestUnfoldWorkCapStopsAtTheStepLimit(t *testing.T) {
	checker := newChecker("unfold-work-cap.quill")
	checker.unfoldingEnabled = true
	var demand syntax.Expr
	for i := 0; i < maxUnfoldSteps+1; i++ {
		name := fmt.Sprintf("f%d", i)
		id := DeclarationID{Module: checker.file, Name: name}
		checker.identities[name] = id
		checker.unfoldDefinitions[id] = unfoldFunction{
			id: id, name: name, module: checker.file,
			body:       &syntax.Literal{Kind: syntax.IntLit, Value: "0"},
			identities: map[string]DeclarationID{name: id},
		}
		call := &syntax.Call{Function: &syntax.Name{Text: name}}
		fact := &syntax.Binary{Operator: syntax.Equal, Left: call, Right: &syntax.Literal{Kind: syntax.IntLit, Value: "0"}}
		if demand == nil {
			demand = fact
		} else {
			demand = &syntax.Binary{Operator: syntax.And, Left: demand, Right: fact}
		}
	}
	checker.unfoldEntailment(demand, nil, "test")
	if checker.unfoldCapHits != 1 {
		t.Fatalf("work cap hits = %d, want 1", checker.unfoldCapHits)
	}
}

// A term has the length of an array literal only when an established fact
// equates them: a top-level fact, or a conjunct of one. The demand, and an
// equation under `not`, `or` or an unselected `if` branch, establish nothing.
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
