package decider

import (
	"testing"

	"quill/internal/syntax"
)

// markSelections names the constructor every selection in x reads through.
func markSelections(x syntax.Expr, constructor string) {
	switch n := x.(type) {
	case *syntax.Select:
		n.Constructor = constructor
		markSelections(n.Value, constructor)
	case *syntax.Binary:
		markSelections(n.Left, constructor)
		markSelections(n.Right, constructor)
	}
}

// A field of a union value exists per constructor: `m.size` read through A and
// through B are two terms, and projection joins each with the field of its own
// constructor only.
func TestUnionSelectionsAreOneTermPerConstructor(t *testing.T) {
	bindings := Bindings{}
	ask := func(demandConstructor string, demand string) bool {
		fact := pred(t, "m == A { size: 1 }")
		goal := pred(t, demand)
		setName(t, fact, "m", bindings, 1)
		setName(t, goal, "m", bindings, 1)
		markSelections(goal, demandConstructor)
		return Entails(goal, []syntax.Expr{fact}, bindings, intTyping)
	}
	if !ask("A", "m.size == 1") {
		t.Error("m == A { size: 1 } must give m.size read through A")
	}
	if ask("B", "m.size == 1") {
		t.Error("m == A { size: 1 } must not give m.size read through B")
	}
	if ask("", "m.size == 1") != true {
		t.Error("a selection that names no constructor meets any construction's field")
	}
}

// Two selections of one value that name different constructors are different terms.
func TestUnionSelectionKeysDiffer(t *testing.T) {
	a, b := pred(t, "m.size == m.size"), pred(t, "m.size == m.size")
	markSelections(a, "A")
	markSelections(b.(*syntax.Binary).Left, "A")
	markSelections(b.(*syntax.Binary).Right, "B")
	bindings := Bindings{}
	for _, goal := range []syntax.Expr{a, b} {
		setName(t, goal, "m", bindings, 1)
	}
	cc := newCongruence(bindings, intTyping)
	same := b.(*syntax.Binary)
	if cc.equal(same.Left, same.Right) {
		t.Error("m.size through A and through B must not be one term")
	}
	left := a.(*syntax.Binary)
	if !cc.equal(left.Left, left.Right) {
		t.Error("m.size through A twice must be one term")
	}
}
