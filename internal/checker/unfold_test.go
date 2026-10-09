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

func TestUnfoldWorkCapStopsAt64Calls(t *testing.T) {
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
	checker.unfoldEntailment(demand, nil)
	if checker.unfoldCapHits != 1 {
		t.Fatalf("work cap hits = %d, want 1", checker.unfoldCapHits)
	}
}
