package decider

import (
	"testing"

	"quill/internal/syntax"
)

// entailsFrom parses the facts and the demand and asks the decider under typing.
func entailsFrom(t *testing.T, typing Typing, demand string, facts ...string) bool {
	t.Helper()
	parsed := make([]syntax.Expr, len(facts))
	for i, fact := range facts {
		parsed[i] = pred(t, fact)
	}
	return Entails(pred(t, demand), parsed, nil, typing)
}

// Two int bounds that meet are an equality. A float may be NaN, and bounds one
// apart do not meet.
func TestIntBoundsThatMeetProveEquality(t *testing.T) {
	if !entailsFrom(t, intTyping, "a == b", "a <= b", "b <= a") {
		t.Error("a <= b and b <= a must entail a == b for ints")
	}
	if entailsFrom(t, intTyping, "a == b", "a <= b", "b <= a + 1") {
		t.Error("bounds one apart must not entail a == b")
	}
	if entailsFrom(t, Typing{}, "a == b", "a <= b", "b <= a") {
		t.Error("bounds on terms of unknown type must not entail a == b")
	}
}

// A bound on a difference, `n - j <= k`, is an edge between n and j + k.
func TestDifferenceBoundWithLiteral(t *testing.T) {
	if !entailsFrom(t, intTyping, "n - j <= 0", "n <= j") {
		t.Error("n <= j must entail n - j <= 0")
	}
	if !entailsFrom(t, intTyping, "0 <= n - j", "j <= n") {
		t.Error("j <= n must entail 0 <= n - j")
	}
	if entailsFrom(t, intTyping, "n - j <= -1", "n <= j") {
		t.Error("n <= j must not entail n - j <= -1")
	}
	if entailsFrom(t, Typing{}, "n - j <= 0", "n <= j") {
		t.Error("a difference of terms of unknown type must not be moved")
	}
}

// The constant side of a difference bound may be a class that holds an int
// literal: m == 0 makes `m <= n - j` the bound `j <= n`.
func TestDifferenceBoundWithClassConstant(t *testing.T) {
	if !entailsFrom(t, intTyping, "m <= n - j", "m == 0", "j <= n") {
		t.Error("m == 0 and j <= n must entail m <= n - j")
	}
	if entailsFrom(t, intTyping, "m <= n - j", "m == 0", "j <= n + 1") {
		t.Error("j <= n + 1 must not entail m <= n - j when m == 0")
	}
	if entailsFrom(t, Typing{}, "m <= n - j", "m == 0", "j <= n") {
		t.Error("terms of unknown type must not use the class constant")
	}
}

// `n - (j + 1)` and `n - j - 1` are one int, so a fact written one way meets a
// demand written the other.
func TestSubtrahendOffsetMovesOut(t *testing.T) {
	if !entailsFrom(t, intTyping, "a + 1 == n - j", "a == n - (j + 1)") {
		t.Error("a == n - (j + 1) must entail a + 1 == n - j")
	}
	if !entailsFrom(t, intTyping, "a == n - (j + 1)", "a + 1 == n - j") {
		t.Error("a + 1 == n - j must entail a == n - (j + 1)")
	}
	if entailsFrom(t, intTyping, "a + 1 == n - j", "a == n - (j + 2)") {
		t.Error("an offset of 2 must not entail an offset of 1")
	}
	if entailsFrom(t, Typing{}, "a + 1 == n - j", "a == n - (j + 1)") {
		t.Error("terms of unknown type must not move the offset")
	}
}

// floatTyping makes every term a float: not an int, and possibly NaN.
var floatTyping = Typing{IsInt: func(syntax.Expr) bool { return false }, NoFloat: func(syntax.Expr) bool { return false }}

// Bounds that meet through a third term are an equality only by antisymmetry:
// the congruence closure merges a direct `a <= b` with `b <= a`, but not a chain.
func TestIntBoundsThatMeetThroughAChainProveEquality(t *testing.T) {
	if !entailsFrom(t, intTyping, "a == b", "a <= c", "c <= b", "b <= a") {
		t.Error("a <= c, c <= b and b <= a must entail a == b for ints")
	}
	if entailsFrom(t, intTyping, "a == b", "a <= c", "c <= b", "b <= a + 1") {
		t.Error("a chain one apart must not entail a == b")
	}
	if entailsFrom(t, floatTyping, "a == b", "a <= c", "c <= b", "b <= a") {
		t.Error("float bounds that meet must not entail a == b: a NaN is not equal to itself")
	}
}

// A float difference is not moved: inf - inf is NaN, so `n - j <= 0` is no edge.
func TestFloatDifferenceIsNotMoved(t *testing.T) {
	if entailsFrom(t, floatTyping, "n - j <= 0", "n <= j") {
		t.Error("n <= j must not entail n - j <= 0 for floats")
	}
	if entailsFrom(t, floatTyping, "a + 1 == n - j", "a == n - (j + 1)") {
		t.Error("a float subtrahend offset must not move out of the difference")
	}
}

// The moved constant must be an exact int: a bound beyond ±(2^53 - 1) does not
// move, and a bound at ±(2^53 - 1) never proves a tighter one. The decider may
// refuse a proof at the extreme (the shortest-path sums leave the exact range),
// so the boundary asserts soundness, not completeness.
func TestMovedDifferenceConstantIsBoundedBySafeInt(t *testing.T) {
	if !entailsFrom(t, intTyping, "n <= j + 4503599627370496", "n - j <= 4503599627370496") {
		t.Error("a difference bound inside the exact range must move")
	}
	for _, k := range []string{"9007199254740992", "9007199254740993"} {
		if entailsFrom(t, intTyping, "n <= j + "+k, "n - j <= "+k) {
			t.Errorf("a difference bound of %s must not move", k)
		}
		if entailsFrom(t, intTyping, "n <= j - "+k, "n - j <= -"+k) {
			t.Errorf("a difference bound of -%s must not move", k)
		}
	}
	if entailsFrom(t, intTyping, "n <= j + 9007199254740990", "n - j <= 9007199254740991") {
		t.Error("a bound of 2^53 - 1 must not prove a tighter one")
	}
	if entailsFrom(t, intTyping, "n <= j - 9007199254740992", "n - j <= -9007199254740991") {
		t.Error("a bound of -(2^53 - 1) must not prove a tighter one")
	}
}
