package decider

import (
	"testing"

	"quill/internal/syntax"
)

// A context answers each demand as Entails does, however many facts it took
// and demands it answered before.
func TestContextMatchesEntails(t *testing.T) {
	facts := []string{"a == b", "b < c", "c <= d"}
	demands := []string{"a == b", "a < c", "a < d", "d < a", "a != d", "c == d"}
	context := NewContext(nil, intTyping)
	var assumed []syntax.Expr
	for _, fact := range facts {
		parsed := pred(t, fact)
		assumed = append(assumed, parsed)
		context.Assume(parsed)
		for _, demand := range demands {
			want := Entails(pred(t, demand), assumed, nil, intTyping)
			if got := context.Entails(pred(t, demand)); got != want {
				t.Errorf("after %q, %q: context %v, Entails %v", fact, demand, got, want)
			}
		}
	}
}

// Equalities answers each candidate from one closure.
func TestContextEqualities(t *testing.T) {
	context := NewContext(nil, intTyping)
	context.Assume(pred(t, "x == y"), pred(t, "y == z"))
	answers := context.Equalities(pred(t, "x"), []syntax.Expr{pred(t, "z"), pred(t, "w")})
	if !answers[0] || answers[1] {
		t.Errorf("x == z should hold and x == w should not: %v", answers)
	}
}
