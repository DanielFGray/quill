package decider

import (
	"fmt"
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

// A chain of bounds `x_i <= x_(i+1) + w_i` around a cycle is a cycle of
// difference edges. The cycle is infeasible exactly when its weights sum to a
// negative int. The sums here pass 2^53, where float64 drops the low bit.
func cycleFacts(weights ...int64) []string {
	facts := make([]string, len(weights))
	for i, w := range weights {
		next := (i + 1) % len(weights)
		if w < 0 {
			facts[i] = fmt.Sprintf("x%d <= x%d - %d", i, next, -w)
		} else {
			facts[i] = fmt.Sprintf("x%d <= x%d + %d", i, next, w)
		}
	}
	return facts
}

// Path sums are exact ints. In each cycle below, float64 rounds a partial sum
// past 2^53 and gets the sign of the cycle wrong. The first cycle sums to -1, so
// its facts are contradictory; float64 misses the contradiction and proves
// nothing. The second sums to 0, so its facts hold with every bound tight; a
// float64 sum that reads it as negative would prove the false bound below.
func TestDifferenceSumsAreExactNearSafeInt(t *testing.T) {
	const m = 9007199254740991 // 2^53 - 1
	missed := cycleFacts(m-2, m, -(m - 1), -m)
	if !entailsFrom(t, intTyping, "x0 <= x1", missed...) {
		t.Error("contradictory facts summing to -1 must entail any bound")
	}
	phantom := cycleFacts(m, 4, -(m - 1), -1, m-5, -(m - 1))
	if entailsFrom(t, intTyping, "x0 <= x1 + 9007199254740990", phantom...) {
		t.Error("facts summing to 0 must not entail x0 - x1 <= 2^53 - 2")
	}
}

// An offset chain sums inner step first, and each partial sum must be an int.
// `(y + M) + 2` is 2^53 + 1 on its own, outside the exact range, so the chain
// `((y + M) + 2) - M` is not rewritten to `y + 2`; a float sum that rounds it to
// `y + 1` would prove `x <= y + 1` from `x <= y + 2`, which is false. The chain
// `((y + M) - M) + 1` stays in range at every step and does prove `x <= y + 1`.
func TestOffsetSumsAreExactNearSafeInt(t *testing.T) {
	if entailsFrom(t, intTyping, "x <= y + 1", "x <= ((y + 9007199254740991) + 2) - 9007199254740991") {
		t.Error("a chain whose partial sum leaves 2^53 - 1 must not be read as a smaller offset")
	}
	if !entailsFrom(t, intTyping, "x <= y + 1", "x <= ((y + 9007199254740991) - 9007199254740991) + 1") {
		t.Error("a chain whose partial sums stay in range must entail its exact bound")
	}
}

// The moved constant must be an exact int: a bound beyond ±(2^53 - 1) does not
// move, and a bound at ±(2^53 - 1) never proves a tighter one.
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

// A float == is IEEE equality: -0.0 == 0.0, yet 1.0 / -0.0 differs from 1.0 / 0.0.
// A stated float equality, or two order facts that meet, is not an identity, so
// it must not make applications of one function equal. For an int it must.
func TestFloatEqualityIsNotIdentity(t *testing.T) {
	pureFloat, pureInt := floatTyping, intTyping
	pureFloat.Pure = func(*syntax.Call) bool { return true }
	// The calls return something that equals itself and holds no float.
	pureFloat.NoFloat = func(e syntax.Expr) bool { _, call := e.(*syntax.Call); return call }
	pureInt.Pure = pureFloat.Pure
	for _, facts := range [][]string{{"a == b"}, {"a <= b", "b <= a"}} {
		if entailsFrom(t, pureFloat, "f(a) == f(b)", facts...) {
			t.Errorf("%v must not entail f(a) == f(b) for floats", facts)
		}
		if !entailsFrom(t, pureInt, "f(a) == f(b)", facts...) {
			t.Errorf("%v must entail f(a) == f(b) for ints", facts)
		}
	}
	// A float equal to a nonzero number is that number's value.
	if !entailsFrom(t, pureFloat, "f(a) == f(b)", "a == 2.0", "b == 2.0") {
		t.Error("a == 2.0 and b == 2.0 must entail f(a) == f(b)")
	}
	if entailsFrom(t, pureFloat, "f(a) == f(b)", "a == 0.0", "b == 0.0") {
		t.Error("a == 0.0 and b == 0.0 must not entail f(a) == f(b)")
	}
	// The order facts survive: a == b still bounds both ways.
	if !entailsFrom(t, pureFloat, "a <= b", "a == b") {
		t.Error("a == b must still entail a <= b")
	}
}
