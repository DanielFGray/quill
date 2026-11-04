package checker

import (
	"strings"
	"testing"

	"quill/internal/types"
)

// factPrelude declares a user protocol with a fact and the two implementations the tests
// call: Rational demands a nonzero numerator, float defines the fact as `true`.
const factPrelude = `
type Rational = Frac { num: int, den: int }

protocol Quotient<a> {
  fact nonzero(y: a),
  quot: (x: a, y: a) -> a requires nonzero(y)
}

implement Quotient<Rational> {
  fact nonzero(y) = y.num != 0,
  quot = (x, y) -> x
}

implement Quotient<float> {
  fact nonzero(y) = true,
  quot = (x, y) -> x / y
}
`

func checkFactSource(t *testing.T, source string) []Diagnostic {
	t.Helper()
	_, diagnostics := Check(parseModule(t, "facts.quill", source+"\nmain = ok(())\n"))
	return diagnostics
}

func TestProtocolFactRules(t *testing.T) {
	tests := []struct {
		name, source string
		// want is a substring of a diagnostic; empty means the source is accepted.
		want string
	}{
		{
			name: "concrete call is accepted when the implementation's fact is proven",
			source: factPrelude + `
safe : (a: Rational, b: Rational) -> Rational
safe = (a, b) -> if b.num != 0 then Quotient.quot(a, b) else a`,
		},
		{
			name: "concrete call is rejected when the implementation's fact is not proven",
			source: factPrelude + `
unsafe : (a: Rational, b: Rational) -> Rational
unsafe = (a, b) -> Quotient.quot(a, b)`,
			want: "Quotient.quot requires b.num != 0, which is not known here",
		},
		{
			name: "generic wrapper that states the fact is accepted",
			source: factPrelude + `
wrap : Quotient<a> => (x: a, y: a) -> a requires Quotient.nonzero(y)
wrap = (x, y) -> Quotient.quot(x, y)`,
		},
		{
			name: "generic wrapper that omits the fact is rejected",
			source: factPrelude + `
wrap : Quotient<a> => (x: a, y: a) -> a
wrap = (x, y) -> Quotient.quot(x, y)`,
			want: "Quotient.nonzero(y), which is not known here",
		},
		{
			name: "a call of the generic wrapper at a type demands the expanded body",
			source: factPrelude + `
wrap : Quotient<a> => (x: a, y: a) -> a requires Quotient.nonzero(y)
wrap = (x, y) -> Quotient.quot(x, y)
use : (a: Rational, b: Rational) -> Rational
use = (a, b) -> wrap(a, b)`,
			want: "wrap requires b.num != 0, which is not known here",
		},
		{
			name: "a call of the generic wrapper at a type is accepted when the body is proven",
			source: factPrelude + `
wrap : Quotient<a> => (x: a, y: a) -> a requires Quotient.nonzero(y)
wrap = (x, y) -> Quotient.quot(x, y)
use : (a: Rational, b: Rational) -> Rational
use = (a, b) -> if b.num != 0 then wrap(a, b) else a`,
		},
		{
			name: "a fact defined as true needs no proof",
			source: factPrelude + `
divide : (a: float, b: float) -> float
divide = (a, b) -> Quotient.quot(a, b)
wrap : Quotient<a> => (x: a, y: a) -> a requires Quotient.nonzero(y)
wrap = (x, y) -> Quotient.quot(x, y)
useFloat : (a: float, b: float) -> float
useFloat = (a, b) -> wrap(a, b)`,
		},
		{
			name: "a method value at a type whose fact is true unifies with a function that has no requires",
			source: factPrelude + `
twice : ((float, float) -> float, float) -> float
twice = (f, v) -> f(v, v)
viaMethod : (v: float) -> float
viaMethod = v -> twice(Quotient.quot, v)`,
		},
		{
			name: "a method value keeps its demand where the fact is not true",
			source: factPrelude + `
twice : ((Rational, Rational) -> Rational, Rational) -> Rational
twice = (f, v) -> f(v, v)
viaMethod : (v: Rational) -> Rational
viaMethod = v -> twice(Quotient.quot, v)`,
			want: "one function has a requires clause and the other does not",
		},
		{
			name: "two constraints that both match a fact use are ambiguous",
			source: `
protocol Pair<a, b> {
  fact ok(x: a),
  m: (x: a, y: b) -> a requires ok(x)
}
ambiguous : (Pair<t, u>, Pair<t, v>) => (x: t, y: u, z: v) -> t requires Pair.ok(x)
ambiguous = (x, y, z) -> x`,
			want: "Pair.ok is ambiguous: both Pair<t,u> and Pair<t,v> match",
		},
		{
			name: "two constraints are not ambiguous when only one matches",
			source: `
protocol Pair<a, b> {
  fact ok(x: a),
  m: (x: a, y: b) -> a requires ok(x)
}
distinct : (Pair<t, u>, Pair<w, v>) => (x: t, y: u, z: v, q: w) -> t requires Pair.ok(x)
distinct = (x, y, z, q) -> x`,
		},
		{
			name: "an implementation without a body for a fact is an error",
			source: `
protocol Q<a> { fact nz(y: a), q: (x: a, y: a) -> a requires nz(y) }
implement Q<int> { q = (x, y) -> x }`,
			want: "missing implementation fact nz in Q<int>",
		},
		{
			name: "an implementation of a fact the protocol does not declare is an error",
			source: `
protocol Q<a> { fact nz(y: a), q: (x: a, y: a) -> a requires nz(y) }
implement Q<int> { fact nz(y) = y != 0, fact extra(y) = true, q = (x, y) -> x }`,
			want: "Q declares no fact extra",
		},
		{
			name: "a fact that expands through itself is an error",
			source: `
protocol Cyc<a> { fact c(x: a), d: (x: a) -> a requires c(x) }
implement Cyc<int> { fact c(x) = Cyc.c(x), d = x -> x }`,
			want: "the fact Cyc.c expands through itself",
		},
		{
			name: "a fact argument must be a parameter",
			source: factPrelude + `
shifted : (a: Rational, b: int) -> Rational requires Quotient.nonzero(Frac { num: b, den: 1 })
shifted = (a, b) -> a`,
			want: "each argument must be a parameter of the function",
		},
		{
			name: "a fact is not a value",
			source: factPrelude + `
value = Quotient.nonzero`,
			want: "Quotient.nonzero is a fact: name it in requires, not as a value",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			diagnostics := checkFactSource(t, test.source)
			if test.want == "" {
				if len(diagnostics) != 0 {
					t.Fatalf("diagnostics: %v", diagnostics)
				}
				return
			}
			for _, diagnostic := range diagnostics {
				if strings.Contains(diagnostic.Message, test.want) {
					return
				}
			}
			t.Fatalf("want a diagnostic containing %q, got %v", test.want, diagnostics)
		})
	}
}

// types.Equal compares preconditions as written and cannot see implementations, so it is
// finer than the unifier: two function types the unifier treats as one demand (a fact that
// expands to `true` against no demand) are not Equal. The finer answer never accepts
// what the unifier rejects.
func TestEqualIsFinerThanUnificationOfExpandedFacts(t *testing.T) {
	source := factPrelude + `
guarded : (x: float, y: float) -> float requires Quotient.nonzero(y)
guarded = (x, y) -> x
plain : (x: float, y: float) -> float
plain = (x, y) -> x
viaGuard : (x: float, y: float) -> float
viaGuard = guarded
`
	program, diagnostics := Check(parseModule(t, "facts.quill", source+"\nmain = ok(())\n"))
	if len(diagnostics) != 0 {
		t.Fatalf("the unifier should treat a fact that expands to true as no demand: %v", diagnostics)
	}
	var guarded, plain types.Type
	for _, b := range program.Bindings {
		switch b.Name {
		case "guarded":
			guarded = b.Type
		case "plain":
			plain = b.Type
		}
	}
	if guarded == nil || plain == nil {
		t.Fatal("bindings not found")
	}
	if types.Equal(guarded, plain) {
		t.Fatal("Equal should keep the demand as written")
	}
}
