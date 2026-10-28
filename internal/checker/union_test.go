package checker

import "testing"

// The regress corpus pins a message, not a count, so the number of Distinct
// diagnostics is pinned here. One fault met from several sites is reported
// once, where it arrives; two faults are two diagnostics, even on one line.
func TestDistinctDiagnosticCount(t *testing.T) {
	for name, test := range map[string]struct {
		source string
		want   int
	}{
		"written union": {"f : (int | float) -> int = v -> 1", 1},
		"union growth": {`g : (int | e) -> (int | e) = v -> v
h : (float | f) -> (float | f) = v -> v
x = h(g(1))`, 1},
		"alias of a union": {`alias U<e> = (int | e)
f : Effect<{}, e, int> -> U<e> = w -> 1
x = f(err(1.5))`, 1},
		"two faults on one line": {"f : (int | float) -> (string | (bool -> int)) -> int = v -> w -> 1", 2},
		"a refused constraint is not woken again": {`lift : Effect<{}, e, int> -> (string | e) = w -> "s"
take : string -> int = v -> 1
bad = v -> let u = lift(err(v)) in let a = take(v) in take(v)`, 1},
		"a refused constraint met through a determined type": {`protocol P<a,b> | a -> b { use: a -> b }
lift : Effect<{}, e, int> -> (int | e) = w -> 1
take : float -> int = v -> 1
bad = n -> let v = P.use(n) in let u = lift(err(v)) in let x = take(P.use(n)) in let y = take(P.use(n)) in 1`, 1},
	} {
		t.Run(name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			if len(diagnostics) != test.want {
				t.Fatalf("got %d diagnostics, want %d: %v", len(diagnostics), test.want, diagnostics)
			}
		})
	}
}
