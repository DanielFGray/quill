package decider

import (
	"testing"

	"quill/internal/syntax"
)

// entailsBound parses the demand and facts, binds every `n` to one binding, and
// asks the decider under intTyping.
func entailsBound(t *testing.T, demand string, facts ...string) bool {
	t.Helper()
	bindings := Bindings{}
	goal := val(t, demand)
	bindNames(t, bindings, 1, "n", goal)
	known := make([]syntax.Expr, len(facts))
	for i, fact := range facts {
		known[i] = val(t, fact)
		bindNames(t, bindings, 1, "n", known[i])
	}
	return Entails(goal, known, bindings, intTyping)
}

// A selection of a bound name is keyed by the name's binding and the field path:
// the same path is one term, another field or another base is not.
func TestKeyOfSelectionIsBaseAndPath(t *testing.T) {
	bindings := Bindings{}
	a, b, other := val(t, "n.a.b"), val(t, "n.a.b"), val(t, "n.b")
	bindNames(t, bindings, 1, "n", a, b, other)
	ka, _ := KeyOf(a, bindings)
	kb, _ := KeyOf(b, bindings)
	ko, _ := KeyOf(other, bindings)
	if ka != kb || ka == ko || (ka != Key{ID: 1, Path: "a.b"}) {
		t.Errorf("keys %+v %+v %+v: equal paths must share a key and n.b must differ", ka, kb, ko)
	}
	unbound := val(t, "m.a")
	if _, ok := KeyOf(unbound, bindings); ok {
		t.Error("a selection of an unbound name has no key")
	}
}

// An int selection takes part in branch facts and linear arithmetic as an int
// name does, including the whole-number step of a strict bound.
func TestSelectionIsATermLikeAName(t *testing.T) {
	cases := []struct {
		demand string
		facts  []string
		want   bool
	}{
		{"0 <= -n.acc", []string{"not (n.acc > 0)"}, true},
		{"0 <= 0 - n.acc", []string{"n.acc < 0"}, true},
		{"1 <= n.acc", []string{"n.acc > 0"}, true},
		{"1 <= n.a.b", []string{"n.a.b > 0"}, true},
		{"1 <= n.acc", []string{"n.acc >= 0"}, false},
		{"0 <= n.other", []string{"n.acc > 0"}, false},
		{"0 <= n.b", []string{"n.a.b > 0"}, false},
	}
	for _, c := range cases {
		if got := entailsBound(t, c.demand, c.facts...); got != c.want {
			t.Errorf("%v entail %q = %v, want %v", c.facts, c.demand, got, c.want)
		}
	}
}
