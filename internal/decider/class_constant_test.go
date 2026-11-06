package decider

import "testing"

// An equation `n == -5` merges n with -5 in the closure and adds no comparison, so an
// expression over n takes its interval from the class constant. An int only: a
// float class has no exact value.
func TestClassConstantBoundsAnExpression(t *testing.T) {
	cases := []struct {
		demand string
		facts  []string
		want   bool
	}{
		{"-n == 5", []string{"n == -5"}, true},
		{"-n >= 5", []string{"n == -5"}, true},
		{"-n == 6", []string{"n == -5"}, false},
		{"-n >= 6", []string{"n == -5"}, false},
		{"-n == -5", []string{"n == 5"}, true},
		{"-n == 5", nil, false},
	}
	for _, c := range cases {
		if got := entailsBound(t, c.demand, c.facts...); got != c.want {
			t.Errorf("%v entail %q = %v, want %v", c.facts, c.demand, got, c.want)
		}
	}
}

// A bool equals `true` exactly when it holds, and `false` exactly when its negation
// does. The literal `true` is a demand every set of facts meets, and `false` none.
func TestBoolLiteralDemandsAndEqualities(t *testing.T) {
	cases := []struct {
		demand string
		facts  []string
		want   bool
	}{
		{"true", nil, true},
		{"false", nil, false},
		{"n > 3 == true", []string{"n >= 5"}, true},
		{"true == (n > 3)", []string{"n >= 5"}, true},
		{"n > 3 == true", []string{"n >= 3"}, false},
		{"n > 3 == false", []string{"n <= 3"}, true},
		{"n > 3 == false", []string{"n >= 3"}, false},
	}
	for _, c := range cases {
		if got := entailsBound(t, c.demand, c.facts...); got != c.want {
			t.Errorf("%v entail %q = %v, want %v", c.facts, c.demand, got, c.want)
		}
	}
}
