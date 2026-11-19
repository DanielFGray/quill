package checker

import (
	"reflect"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

func TestLetProofFactsDoNotEscape(t *testing.T) {
	c := checkerWithProofFunction(false)
	before := append([]fact(nil), c.state.knownFacts...)
	proofCall := proofCall("lemma")
	let := &syntax.LetExpr{
		Bindings: []syntax.LetBinding{{Name: "evidence", Value: proofCall}},
		Body:     intLiteral("0"),
	}
	c.infer(let, map[string]localBinding{}, nil)
	assertKnownFactsEqual(t, c.state.knownFacts, before)
}

func TestDoProofFactsDoNotEscape(t *testing.T) {
	c := checkerWithProofFunction(true)
	before := append([]fact(nil), c.state.knownFacts...)
	do := &syntax.DoExpr{Steps: []syntax.Step{{Value: proofCall("ensure")}}}
	c.infer(do, map[string]localBinding{}, nil)
	assertKnownFactsEqual(t, c.state.knownFacts, before)
}

func TestLambdaDoesNotInheritDoStepFactTail(t *testing.T) {
	c := newChecker("lambda-do-fact-scope.quill")
	predicate := types.PredCall{
		Function:  types.PredName{Name: "approved"},
		Arguments: []types.PredicateExpr{types.PredName{Name: "n"}},
	}
	proof := types.InlineWhere(types.Unit, "_", predicate)
	file, parseErrors := syntax.Parse("lambda-do-fact-scope.quill", "value = n -> proof")
	if len(parseErrors) != 0 {
		t.Fatalf("parse lambda: %v", parseErrors)
	}
	lambda := file.Declarations[0].(*syntax.ValueDecl).Body.(*syntax.Lambda)
	c.state.factTail = &syntax.Call{
		Function: &syntax.Name{Text: "approved"},
		Arguments: []syntax.Expr{
			&syntax.Name{Text: "n"},
		},
	}
	c.inferLambda(lambda, nil, types.NamedFunction([]types.Type{types.Int}, []string{"n"}, proof), nil)
	if !hasDiagnostic(c.diagnostics, "proof", "this proof must establish approved(n)") {
		t.Fatalf("lambda inherited its enclosing do-step fact: %v", c.diagnostics)
	}
}

func checkerWithProofFunction(effect bool) *Checker {
	c := newChecker("lemma-scope-test.quill")
	predicate := types.PredCall{
		Function:  types.PredName{Name: "approved"},
		Arguments: []types.PredicateExpr{types.PredName{Name: "n"}},
	}
	proof := types.InlineWhere(types.Unit, "_", predicate)
	result := types.Type(proof)
	name := "lemma"
	if effect {
		result = types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, proof)
		name = "ensure"
	}
	c.scope.bind(name, DeclarationID{Module: c.file, Name: name})
	c.define(name).typ = types.Function([]types.Type{types.Int}, result)
	return c
}

func proofCall(name string) *syntax.Call {
	return &syntax.Call{
		Function:  &syntax.Name{Text: name},
		Arguments: []syntax.Expr{intLiteral("1")},
	}
}

func intLiteral(value string) *syntax.Literal {
	return &syntax.Literal{
		ExprInfo: syntax.ExprInfo{Type: types.Int},
		Kind:     syntax.IntLit,
		Value:    value,
	}
}

func assertKnownFactsEqual(t *testing.T, got, want []fact) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("known fact count after scoped proof = %d, before = %d", len(got), len(want))
	}
	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("known fact %d changed across scope: got %#v, want %#v", i, got[i], want[i])
		}
	}
}
