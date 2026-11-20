package checker

import (
	"strings"
	"testing"
)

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
f : Effect<never, e, int> -> U<e> = w -> 1
x = f(err(1.5))`, 1},
		"two faults on one line": {"f : (int | float) -> (string | (bool -> int)) -> int = v -> w -> 1", 2},
		"a refused constraint is not woken again": {`lift : Effect<never, e, int> -> (int | e) = w -> 1
take : float -> int = v -> 1
bad = v -> let u = lift(err(v)) in let a = take(v) in take(v)`, 1},
		"a refused constraint met through a determined type": {`protocol P<a,b> | a -> b { use: a -> b }
lift : Effect<never, e, int> -> (int | e) = w -> 1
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

// A join's branch origins belong to that join. Two generalised functions that
// each join their branches name their own branches at a refusing call, not the
// other's (design.md#union-joins).
func TestJoinOriginsBelongToOneJoin(t *testing.T) {
	_, diagnostics := checkSource(t, `
first = f -> if f then 1 else "a"
second = f -> if f then true else 2.5
need : int -> int = n -> n
x = need(first(false))
y = need(second(false))
`)
	if len(diagnostics) != 2 {
		t.Fatalf("want two refusals, got %v", diagnostics)
	}
	if message := diagnostics[0].Message; !strings.Contains(message, "branches: int from 2:") || strings.Contains(message, "bool from") {
		t.Errorf("the call of first names the wrong branches: %s", message)
	}
	if message := diagnostics[1].Message; !strings.Contains(message, "bool from 3:") || strings.Contains(message, "int from") {
		t.Errorf("the call of second names the wrong branches: %s", message)
	}
}

// Joining an annotated closed union with an inferred open one names, for each
// case, a real branch. A case whose join recorded no origin takes its operand's
// span, never a zero position.
func TestJoinOriginsOfClosedBesideOpenUnion(t *testing.T) {
	_, diagnostics := checkSource(t, `
error A { x: int }
a : (int | string) = 1
first = flag -> if flag then A { x: 1 } else true
second = flag -> if flag then a else first(false)
need : int -> int = x -> x
bad = need(second(false))
`)
	if len(diagnostics) != 1 {
		t.Fatalf("want one refusal, got %v", diagnostics)
	}
	message := diagnostics[0].Message
	for _, want := range []string{"int from 5:", "string from 5:", "A from 4:", "bool from 4:"} {
		if !strings.Contains(message, want) {
			t.Errorf("the note lacks %q: %s", want, message)
		}
	}
	if strings.Contains(message, " from 0:0") {
		t.Errorf("the note names a zero position: %s", message)
	}
}
