package decider

import (
	"testing"

	"quill/internal/syntax"
)

// bindNames assigns every occurrence of one spelling to a binding id, as the
// checker records it, so two expressions compare the names by identity.
func bindNames(t *testing.T, bindings Bindings, id int, text string, exprs ...syntax.Expr) {
	t.Helper()
	for _, expr := range exprs {
		setName(t, expr, text, bindings, id)
	}
}

// A case-split lemma proves one disjunct in each branch of its `if`
// (design.md#implication, A gives `A or B`): the then-branch knows `n <= 0`, the
// else-branch knows the condition it denies, `not (n <= 0)`, and each must meet
// `n <= 0 or 1 <= n`. A conjunction is met when both facts are known, and a
// disjunction nests: the winning disjunct may sit a level in.
func TestEntailsDisjunctionFromOneBranch(t *testing.T) {
	demand := val(t, "n <= 0 or 1 <= n")
	bindings := Bindings{}
	bindNames(t, bindings, 1, "n", demand)

	thenFacts := []syntax.Expr{val(t, "n <= 0")}
	bindNames(t, bindings, 1, "n", thenFacts...)
	if !Entails(demand, thenFacts, bindings, intTyping) {
		t.Error("n <= 0 must entail n <= 0 or 1 <= n")
	}

	elseFacts := []syntax.Expr{val(t, "not (n <= 0)")}
	bindNames(t, bindings, 1, "n", elseFacts...)
	if !Entails(demand, elseFacts, bindings, intTyping) {
		t.Error("not (n <= 0) must entail n <= 0 or 1 <= n")
	}
	inner := val(t, "1 <= n")
	bindNames(t, bindings, 1, "n", inner)
	if !Entails(inner, elseFacts, bindings, intTyping) {
		t.Error("not (n <= 0) must entail 1 <= n")
	}

	deep := val(t, "1 <= n or (0 <= n or n <= 0)")
	bindNames(t, bindings, 1, "n", deep)
	if !Entails(deep, thenFacts, bindings, intTyping) {
		t.Error("a disjunction nested one level must still meet from its inner disjunct")
	}

	// A conjunction is met when both facts are known, at the comparison level
	// rather than as atoms, and it nests: the winning conjunct may sit a level in.
	bothFacts := []syntax.Expr{val(t, "0 <= n"), val(t, "n <= 5")}
	conjunction := val(t, "0 <= n and n <= 5")
	bindNames(t, bindings, 1, "n", append(bothFacts, conjunction)...)
	if !Entails(conjunction, bothFacts, bindings, intTyping) {
		t.Error("both comparison conjuncts known must entail their conjunction")
	}
	if Entails(conjunction, []syntax.Expr{bothFacts[1]}, bindings, intTyping) {
		t.Error("a conjunction with one conjunct unknown must not be entailed")
	}

	deepBoth := val(t, "(0 <= n or 9 <= n) and (0 <= n and n <= 5)")
	bindNames(t, bindings, 1, "n", deepBoth)
	if !Entails(deepBoth, bothFacts, bindings, intTyping) {
		t.Error("a conjunction nested one level must meet from its parts")
	}
}

// A disjunction nobody proves stays unproved: x <= 0 leaves x free at 0, which
// fails x <= -1, and free below 0, which fails x >= 5.
func TestEntailsDisjunctionStaysUnproved(t *testing.T) {
	facts := []syntax.Expr{val(t, "x <= 0")}
	demand := val(t, "x <= -1 or x >= 5")
	alone := []syntax.Expr{val(t, "x <= -1"), val(t, "x >= 5")}
	bindings := Bindings{}
	bindNames(t, bindings, 1, "x", append([]syntax.Expr{facts[0], demand}, alone...)...)
	if Entails(demand, facts, bindings, intTyping) {
		t.Error("x <= 0 must not entail x <= -1 or x >= 5")
	}
	for _, disjunct := range alone {
		if Entails(disjunct, facts, bindings, intTyping) {
			t.Errorf("%s must not be entailed by x <= 0", showExpr(disjunct))
		}
	}
}

// Each alternative of an assumed pattern disjunction must establish the goal.
// Keeping the disjunction intact catches a regression that drops the facts when
// the checker lowers an or-pattern for the decider.
func TestEntailsFromAssumedDisjunction(t *testing.T) {
	fact := val(t, "x == 1 or x == 2")
	demand := val(t, "x >= 1")
	bindings := Bindings{}
	bindNames(t, bindings, 1, "x", fact, demand)
	if !Entails(demand, []syntax.Expr{fact}, bindings, intTyping) {
		t.Fatal("both alternatives of x == 1 or x == 2 must entail x >= 1")
	}
}

// The fact `false` holds in no state, so facts that include it entail every
// demand: the vacuous case of `b => P` for a value b that is `false`.
func TestFalseFactEntailsEveryDemand(t *testing.T) {
	demand := val(t, "n > 0")
	bindings := Bindings{}
	bindNames(t, bindings, 1, "n", demand)
	if !Entails(demand, []syntax.Expr{val(t, "false")}, bindings, intTyping) {
		t.Error("the fact false must entail n > 0")
	}
	if Entails(demand, []syntax.Expr{val(t, "true")}, bindings, intTyping) {
		t.Error("the fact true must not entail n > 0")
	}
}
