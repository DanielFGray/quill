package checker

import (
	"fmt"
	"testing"
)

// freshCounter supplies fresh names in test order, so the test pins which
// binding each reference followed rather than any particular naming scheme.
func freshCounter() func(string) string {
	next := 0
	return func(string) string {
		name := fmt.Sprintf("$t%d", next)
		next++
		return name
	}
}

// TestUniquifyLocalsKeepsBindingIdentity pins what text substitution alone
// cannot: a later local reusing a member's name keeps its own references under
// its new name, while a reference that meant the member still does.
func TestUniquifyLocalsKeepsBindingIdentity(t *testing.T) {
	members := map[string]bool{"count": true}
	// let next = count in let count = (x) -> 42 in next(n - 1): the inner
	// count shadows, and next means the outer member throughout.
	body := &Let{
		Bindings: []LetBinding{{Name: "next", Value: &Name{Text: "count"}}},
		Body: &Let{
			Bindings: []LetBinding{{Name: "count", Value: &Lambda{Parameters: []string{"x"}, Body: &Name{Text: "x"}}}},
			Body:     &Call{Function: &Name{Text: "next"}, Arguments: []Expr{&Binary{Operator: 0, Left: &Name{Text: "n"}, Right: &Literal{Value: "1"}}}},
		},
	}
	renamed, ok := UniquifyLocals(body, members, freshCounter()).(*Let)
	if !ok {
		t.Fatalf("uniquified let is a let, got %T", renamed)
	}
	inner, ok := renamed.Body.(*Let)
	if !ok {
		t.Fatalf("uniquified body is a let, got %T", renamed.Body)
	}
	if inner.Bindings[0].Name == "count" {
		t.Errorf("the shadowing local kept the member's name: %+v", inner.Bindings[0])
	}
	call, ok := inner.Body.(*Call)
	if !ok {
		t.Fatalf("uniquified call is a call, got %T", inner.Body)
	}
	if fn, ok := call.Function.(*Name); !ok || fn.Text != "next" {
		t.Errorf("the alias reference was renamed or lost: %+v", call.Function)
	}
	// The shadowed reference inside the local's own value is untouched: x was
	// never a member.
	lambda, ok := inner.Bindings[0].Value.(*Lambda)
	if !ok {
		t.Fatalf("uniquified binding value is a lambda, got %T", inner.Bindings[0].Value)
	}
	if param, ok := lambda.Body.(*Name); !ok || param.Text != "x" {
		t.Errorf("the local's own parameter reference changed: %+v", lambda.Body)
	}
	// The input tree is not modified: the caller still owns it.
	outer, ok := body.Body.(*Let)
	if !ok || outer.Bindings[0].Name != "count" {
		t.Errorf("uniquify mutated its input's inner binding: %+v", body.Body)
	}
}

// TestUniquifyLocalsLeavesStrangersAlone pins the other half: locals that do
// not reuse a member's name keep their names, so ordinary emission is
// untouched.
func TestUniquifyLocalsLeavesStrangersAlone(t *testing.T) {
	members := map[string]bool{"count": true}
	body := &Let{
		Bindings: []LetBinding{{Name: "a", Value: &Name{Text: "n"}}},
		Body:     &Call{Function: &Name{Text: "count"}, Arguments: []Expr{&Name{Text: "a"}}},
	}
	renamed, ok := UniquifyLocals(body, members, freshCounter()).(*Let)
	if !ok {
		t.Fatalf("uniquified let is a let, got %T", renamed)
	}
	if renamed.Bindings[0].Name != "a" {
		t.Errorf("an unrelated local was renamed: %+v", renamed.Bindings[0])
	}
	if call, ok := renamed.Body.(*Call); !ok {
		t.Fatalf("uniquified body is a call, got %T", renamed.Body)
	} else if fn, ok := call.Function.(*Name); !ok || fn.Text != "count" {
		t.Errorf("the direct member call changed: %+v", call.Function)
	}
}
