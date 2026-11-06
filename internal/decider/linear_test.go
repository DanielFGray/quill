package decider

import (
	"testing"

	"quill/internal/syntax"
)

// Two int sums are equal when they reduce to one linear form, however the atoms
// associate or commute and however often an atom repeats.
func TestLinearFormEquality(t *testing.T) {
	proved := []string{
		"a + (a + 5) == (a + 5) + a",
		"a + b + a == b + 2 * a",
		"4 * a == a + a + a + a",
		"(a + 1) * 3 == 3 * a + 3",
		"a - b == -(b - a)",
		"a - a == 0",
		"a + a - a == a",
		"2 * a - a == a",
		"a + 5 == 5 + a",
		"(a + 1) - 1 == a",
		"a * b + a * b == 2 * (a * b)",
		"a - (b + 2) == a - b - 2",
	}
	for _, demand := range proved {
		if !entailsFrom(t, intTyping, demand) {
			t.Errorf("%s must hold for ints", demand)
		}
	}
}

// A different coefficient, a product of two atoms, a float and an unknown type
// are not a linear identity.
func TestLinearFormRefusals(t *testing.T) {
	refused := []string{
		"a + a == a + 5",
		"a + (a + 5) == (a + 5) + 1",
		"a * b == a * a",
		"2 * a == 3 * a",
		"a - b == b - a",
	}
	for _, demand := range refused {
		if entailsFrom(t, intTyping, demand) {
			t.Errorf("%s must not hold", demand)
		}
	}
	if entailsFrom(t, Typing{}, "a + (a + 5) == (a + 5) + a") {
		t.Error("terms of unknown type must not be reassociated")
	}
}

// A coefficient or constant past the safe range keeps the expression whole, so
// the form never proves what a run could break.
func TestLinearFormStaysInSafeRange(t *testing.T) {
	if entailsFrom(t, intTyping, "9007199254740991 * a * 2 == a * 18014398509481982") {
		t.Error("a coefficient past 2^53 - 1 must not be folded")
	}
	if entailsFrom(t, intTyping, "a + 9007199254740991 + 9007199254740991 == a + 18014398509481982") {
		t.Error("a constant past 2^53 - 1 must not be folded")
	}
}

// Facts bound a repeated atom through its linear form.
func TestLinearFormInFacts(t *testing.T) {
	if !entailsFrom(t, intTyping, "a + a + 1 <= b + 1", "a + a <= b") {
		t.Error("a + a <= b must entail a + a + 1 <= b + 1")
	}
	if !entailsFrom(t, intTyping, "2 * a <= 6", "a + a <= 6") {
		t.Error("a + a <= 6 must entail 2 * a <= 6")
	}
}

// One reader of linear structure feeds the difference graph, so a bound on a sum
// with a repeated atom meets a bound on a multiple of that atom.
func TestLinearFormDifferenceEdges(t *testing.T) {
	if !entailsFrom(t, intTyping, "c < d", "a + (a + 5) <= b", "b <= 2 * a + 4") {
		t.Error("a + (a + 5) <= b with b <= 2 * a + 4 is a contradiction and proves any goal")
	}
	if entailsFrom(t, intTyping, "c < d", "a + (a + 5) <= b", "b <= 2 * a + 5") {
		t.Error("a + (a + 5) <= b with b <= 2 * a + 5 is consistent")
	}
	if !entailsFrom(t, intTyping, "a + a + 5 == b", "a + (a + 5) <= b", "b <= 2 * a + 5") {
		t.Error("the two bounds meet at 2 * a + 5")
	}
}

// ClosedValue reads only int and float literals. A literal with a BigInt suffix is
// no number to it (BigInt is outside the int contract, design.md#numbers-and-conditions),
// and neither is a string.
func TestClosedValueRejectsNonNumberLiterals(t *testing.T) {
	for _, literal := range []*syntax.Literal{
		{Kind: syntax.IntLit, Value: "123n"},
		{Kind: syntax.StringLit, Value: "1"},
	} {
		if value, ok := ClosedValue(literal); ok {
			t.Errorf("ClosedValue(%s %q) = %v, want it rejected", literal.Kind, literal.Value, value)
		}
	}
}
