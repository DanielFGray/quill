package decider

import "testing"

// An entailed strict order proves the disequality of its operands, in either
// direction. A weak order does not: `q <= k` allows q == k.
func TestOrderEntailsDisequality(t *testing.T) {
	if !entailsFrom(t, intTyping, "q != k", "q < k") {
		t.Error("q < k must entail q != k for ints")
	}
	if !entailsFrom(t, intTyping, "q != k", "q > k") {
		t.Error("q > k must entail q != k for ints")
	}
	if !entailsFrom(t, intTyping, "not (q == k)", "q < k") {
		t.Error("q < k must entail not (q == k) for ints")
	}
	if entailsFrom(t, intTyping, "q != k", "q <= k") {
		t.Error("q <= k alone must not entail q != k: q may equal k")
	}
	if entailsFrom(t, intTyping, "q != k") {
		t.Error("q != k must not hold without a fact")
	}
}

// The order may be derived through a third term, not stated directly.
func TestOrderThroughChainEntailsDisequality(t *testing.T) {
	if !entailsFrom(t, intTyping, "q != k", "q < m", "m < k") {
		t.Error("q < m and m < k must entail q != k for ints")
	}
	if entailsFrom(t, intTyping, "q != k", "q <= m", "m <= k") {
		t.Error("q <= m and m <= k must not entail q != k")
	}
}

// Bounds that meet make the operands equal, so no disequality follows.
func TestMeetingBoundsDoNotEntailDisequality(t *testing.T) {
	if entailsFrom(t, intTyping, "q != k", "q <= k", "k <= q") {
		t.Error("q <= k and k <= q must not entail q != k: they make q == k")
	}
}

// A float order is a true comparison in emitted code, so it still rules out
// equality: a NaN makes both orders false, and two distinct floats are the
// only case in which `<` is true.
func TestFloatOrderEntailsDisequality(t *testing.T) {
	if !entailsFrom(t, floatTyping, "q != k", "q < k") {
		t.Error("q < k must entail q != k for floats")
	}
	if entailsFrom(t, floatTyping, "q != k", "q <= k") {
		t.Error("q <= k must not entail q != k for floats: q may equal k")
	}
}

// A weak bound and a disequality give the strict bound, in either direction. The
// facts must state the disequality: it is a tightening, not a case split.
func TestWeakBoundAndDisequalityEntailStrictBound(t *testing.T) {
	if !entailsFrom(t, intTyping, "a > b", "a >= b", "a != b") {
		t.Error("a >= b and a != b must entail a > b for ints")
	}
	if !entailsFrom(t, intTyping, "a < b", "a <= b", "a != b") {
		t.Error("a <= b and a != b must entail a < b for ints")
	}
	if !entailsFrom(t, intTyping, "a > b", "b <= a", "not (a == b)") {
		t.Error("b <= a and not (a == b) must entail a > b for ints")
	}
	if entailsFrom(t, intTyping, "a > b", "a != b") {
		t.Error("a != b alone must not entail a > b")
	}
	if entailsFrom(t, intTyping, "a > b", "a >= b") {
		t.Error("a >= b alone must not entail a > b")
	}
}

// For floats the weak bound already rules out NaN, so the disequality leaves the
// strict order. Without the weak bound a NaN would satisfy `a != b` alone.
func TestWeakBoundAndDisequalityEntailStrictBoundForFloats(t *testing.T) {
	if !entailsFrom(t, floatTyping, "a > b", "a >= b", "a != b") {
		t.Error("a >= b and a != b must entail a > b for floats")
	}
	if entailsFrom(t, floatTyping, "a > b", "a != b") {
		t.Error("a != b alone must not entail a > b for floats: a may be NaN")
	}
}

// The refuted equality may be written in the other operand order.
func TestRefutedEqualityEntailsStrictBoundEitherOrder(t *testing.T) {
	if !entailsFrom(t, intTyping, "0 < n", "0 <= n", "not (n == 0)") {
		t.Error("0 <= n and not (n == 0) must entail 0 < n for ints")
	}
}

// The strict bound follows from either orientation of the weak bound, and from a
// refuted strict order that reads as the weak bound for ints.
func TestDisequalityTightensEitherOrientation(t *testing.T) {
	if !entailsFrom(t, intTyping, "key < query", "key <= query", "query != key") {
		t.Error("key <= query and query != key must entail key < query")
	}
	if !entailsFrom(t, intTyping, "key < query", "query != key", "not (query < key)") {
		t.Error("query != key and not (query < key) must entail key < query for ints")
	}
	if !entailsFrom(t, intTyping, "a < c", "a <= b", "b <= c", "a != c") {
		t.Error("a <= b, b <= c and a != c must entail a < c")
	}
	if entailsFrom(t, intTyping, "key < query", "key <= query") {
		t.Error("the weak bound alone must not entail the strict bound")
	}
	if entailsFrom(t, intTyping, "key < query", "query != key") {
		t.Error("the disequality alone must not entail the strict bound")
	}
}

// A NaN float makes both `a < b` and `a >= b` false, so `not (a < b)` does not
// give `b <= a` for floats, and the disequality has nothing to tighten.
func TestRefutedStrictOrderDoesNotTightenFloats(t *testing.T) {
	if entailsFrom(t, floatTyping, "key < query", "query != key", "not (query < key)") {
		t.Error("query != key and not (query < key) must not entail key < query for floats: either may be NaN")
	}
}

// A constructed value compares with DataEqual, which holds a NaN equal to itself,
// so it equals itself whatever its fields hold; a float scalar does not.
func TestConstructedValueEqualsItselfWithFloatField(t *testing.T) {
	if !entailsFrom(t, floatTyping, "Box { x: q } == Box { x: q }") {
		t.Error("a constructed value with a float field must equal itself")
	}
	if entailsFrom(t, floatTyping, "q == q") {
		t.Error("a float scalar must not equal itself: NaN")
	}
}
