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
