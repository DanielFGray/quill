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

// Constructions of different shape are disequal with no fact: arrays of different
// lengths, different constructors, and constructions with a pair of distinct fields.
func TestDistinctShapesEntailDisequality(t *testing.T) {
	for _, demand := range []string{
		"[1] != []",
		"[] != [1]",
		"[1, 2] != [1]",
		"[1] != [2]",
		"[x, 1] != [x, 2]",
		"Pair { a: 1, b: 2 } != Pair { a: 1, b: 3 }",
		"Wrap { value: 1 } != Wrap { value: 0 }",
		"not ([1] == [])",
		"{ a: 1 } != { a: 2 }",
	} {
		if !entailsFrom(t, intTyping, demand) {
			t.Errorf("%s must hold by shape", demand)
		}
	}
	for _, demand := range []string{
		"[x] != [y]",
		"[1] != [1]",
		"Wrap { value: x } != Wrap { value: 0 }",
		"[1.0] != [-1.0]",
		"[0.0] != [-0.0]",
	} {
		if entailsFrom(t, intTyping, demand) {
			t.Errorf("%s must not hold by shape", demand)
		}
	}
}

// A fact that equates a name with a construction makes the name distinct from a
// construction of another shape.
func TestDistinctShapeThroughEquality(t *testing.T) {
	if !entailsFrom(t, intTyping, "xs != []", "xs == [1]") {
		t.Error("xs == [1] must entail xs != []")
	}
	if entailsFrom(t, intTyping, "xs != [1]", "xs == [1]") {
		t.Error("xs == [1] must not entail xs != [1]")
	}
}

// A bool name known true meets `b == true`, and a name known false meets `b == false`.
func TestBoolNameFactMeetsEqualityWithLiteral(t *testing.T) {
	if !entailsFrom(t, intTyping, "b == true", "b") {
		t.Error("b must entail b == true")
	}
	if !entailsFrom(t, intTyping, "b == false", "not b") {
		t.Error("not b must entail b == false")
	}
	if entailsFrom(t, intTyping, "b == false", "b") {
		t.Error("b must not entail b == false")
	}
	if entailsFrom(t, intTyping, "b == true") {
		t.Error("b == true must not hold with no fact")
	}
}

// A disequality is a linear fact: both sides move through the same offset
// normalisation the difference bounds use, so a constant shifts across `-` and `+`.
func TestDisequalityShiftsThroughOffsets(t *testing.T) {
	cases := []struct {
		demand, fact string
		want         bool
	}{
		{"n - 1 != 0", "n != 1", true},
		{"n + 2 != 3", "n != 1", true},
		{"n != 1", "n - 1 != 0", true},
		{"n + 2 != 3", "n - 1 != 0", true},
		{"n - 1 != 0", "n != 2", false},
		{"n + 2 != 3", "n != 2", false},
		{"n - 1 != 0", "n != 0", false},
	}
	for _, c := range cases {
		if got := entailsFrom(t, intTyping, c.demand, c.fact); got != c.want {
			t.Errorf("%s from %s: got %v, want %v", c.demand, c.fact, got, c.want)
		}
	}
	if entailsFrom(t, intTyping, "n - 1 > 0", "n != 1") || entailsFrom(t, intTyping, "n - 1 < 0", "n != 1") {
		t.Error("n != 1 must give no bound")
	}
}

// A disequality between two terms reads in both orders and through a difference.
func TestDisequalityBetweenTerms(t *testing.T) {
	cases := []struct {
		demand, fact string
		want         bool
	}{
		{"n - m != 0", "n != m", true},
		{"m - n != 0", "n != m", true},
		{"x - y != 0", "x != y", true},
		{"x - y != 0", "y != x", true},
		{"x != y", "x - y != 0", true},
		{"y != x", "x - y != 0", true},
		{"x - y != 1", "x != y + 1", true},
		{"y - x != 1", "x != y + 1", false},
		{"x - y != 1", "x != y", false},
		{"x - y != 0", "x != z", false},
	}
	for _, c := range cases {
		if got := entailsFrom(t, intTyping, c.demand, c.fact); got != c.want {
			t.Errorf("%s from %s: got %v, want %v", c.demand, c.fact, got, c.want)
		}
	}
}

// One base at two offsets is a disequality without a fact; equal offsets are not.
func TestDisequalityOfOffsetsOfOneTerm(t *testing.T) {
	if !entailsFrom(t, intTyping, "n + 1 != n") {
		t.Error("n + 1 != n must hold for ints")
	}
	if entailsFrom(t, intTyping, "n + 1 != n + 1") {
		t.Error("n + 1 != n + 1 must not hold")
	}
}

// A float disequality is not shifted: `x + 1` rounds, so `x != 1` says nothing
// of `x - 1 != 0` by rational arithmetic.
func TestDisequalityDoesNotShiftOverFloats(t *testing.T) {
	if entailsFrom(t, floatTyping, "n - 1 != 0", "n != 1") {
		t.Error("a float disequality must not shift through a subtraction")
	}
	if entailsFrom(t, floatTyping, "n + 2 != 3", "n != 1") {
		t.Error("a float disequality must not shift through an addition")
	}
}
