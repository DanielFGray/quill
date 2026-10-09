package checker

import (
	"reflect"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

func TestLetProofFactsDoNotEscape(t *testing.T) {
	c := checkerWithProofFunction(false)
	before := append([]fact(nil), c.knownFacts...)
	proofCall := proofCall("lemma")
	let := &syntax.LetExpr{
		Bindings: []syntax.LetBinding{{Name: "evidence", Value: proofCall}},
		Body:     intLiteral("0"),
	}
	c.infer(let, map[string]localBinding{})
	assertKnownFactsEqual(t, c.knownFacts, before)
}

func TestDoProofFactsDoNotEscape(t *testing.T) {
	c := checkerWithProofFunction(true)
	before := append([]fact(nil), c.knownFacts...)
	do := &syntax.DoExpr{Steps: []syntax.Step{{Value: proofCall("ensure")}}}
	c.infer(do, map[string]localBinding{})
	assertKnownFactsEqual(t, c.knownFacts, before)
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
	c.env[name] = types.Function([]types.Type{types.Int}, result)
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
