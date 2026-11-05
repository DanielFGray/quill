package decider

import (
	"testing"

	"quill/internal/syntax"
)

// namesTyping types exactly the named variables as ints that hold no float. Every
// other name stands for a float scalar or a bare type variable: the types show it
// neither an int nor float-free.
func namesTyping(names ...string) Typing {
	listed := func(x syntax.Expr) bool {
		name, ok := x.(*syntax.Name)
		if !ok {
			return false
		}
		for _, n := range names {
			if n == name.Text {
				return true
			}
		}
		return false
	}
	return Typing{IsInt: listed, NoFloat: listed}
}

// The checker rewrites a bare constructor name to an empty construction, so the
// tests write `Ok {}`. Two different constructors never build equal values,
// whatever their fields hold
// (design.md#lemmas item 4).
func TestDifferentConstructorsAreDistinct(t *testing.T) {
	cases := []string{
		"Ok {} != Mismatch { reason: s, path: p }",
		"PNoLinks {} != PLink { a: x }",
		"A { f: x } != B { f: x }",
		"not (A { f: x } == B { f: x })",
		"A { f: x } != B { f: y, g: z }",
	}
	for _, demand := range cases {
		if !entailsFrom(t, Typing{}, demand) {
			t.Errorf("%s must hold", demand)
		}
	}
	if entailsFrom(t, Typing{}, "A { f: x } != A { f: y }") {
		t.Error("one constructor with different field names must not be distinct")
	}
	if entailsFrom(t, Typing{}, "{ f: x } != { f: y }") {
		t.Error("a plain record has no distinctness rule")
	}
}

// A fact that equates a value to one constructor refutes every other.
func TestKnownConstructorRefutesAnother(t *testing.T) {
	if !entailsFrom(t, namesTyping("r"), "r != Ok {}", "r == Mismatch { reason: s, path: p }") {
		t.Error("r == Mismatch {..} must entail r != Ok {}")
	}
	if entailsFrom(t, namesTyping("r"), "r != Ok {}", "r == Ok {}") {
		t.Error("r == Ok {} must not entail r != Ok {}")
	}
}

// Two constructors in one class make the facts false, and false facts entail any demand.
func TestEqualDifferentConstructorsIsAContradiction(t *testing.T) {
	typing := namesTyping("p", "q", "r")
	if !entailsFrom(t, typing, "p < q", "r == Ok {}", "r == Mismatch { reason: s, path: t }") {
		t.Error("r equal to two constructors must prove any goal")
	}
	if !entailsFrom(t, typing, "p < q", "Ok {} == Mismatch { reason: s, path: t }") {
		t.Error("a known Ok {} == Mismatch {..} must prove any goal")
	}
	if entailsFrom(t, typing, "p < q", "r == Ok {}", "r == Ok {}") {
		t.Error("one constructor twice must not be a contradiction")
	}
}

// One constructor on both sides gives each field equation, when its type compares
// the same way in the checker and at run time.
func TestInjectivityDerivesFloatFreeFields(t *testing.T) {
	typing := namesTyping("x", "y", "u", "v", "s", "w")
	if !entailsFrom(t, typing, "x == u", "C { f: x, g: y } == C { f: u, g: v }") {
		t.Error("C {f: x, g: y} == C {f: u, g: v} must give x == u")
	}
	if !entailsFrom(t, typing, "y == v", "C { f: x, g: y } == C { f: u, g: v }") {
		t.Error("C {f: x, g: y} == C {f: u, g: v} must give y == v")
	}
	if !entailsFrom(t, typing, `x == u`, `C { f: x, g: "a" } == C { f: u, g: "a" }`) {
		t.Error("a string field beside an int field must not block the int field")
	}
	if !entailsFrom(t, typing, `s == "b"`, `C { f: s } == C { f: "b" }`) {
		t.Error("a string literal field must give the string equation")
	}
	if !entailsFrom(t, typing, "x == u", "w == C { f: x }", "w == C { f: u }") {
		t.Error("two constructions in one class through a name must give the field equation")
	}
}

func TestInjectivityReachesNestedData(t *testing.T) {
	typing := namesTyping("x", "u")
	facts := []string{"Outer { in: Box { n: x } } == Outer { in: Box { n: u } }"}
	if !entailsFrom(t, typing, "x == u", facts...) {
		t.Error("an int inside nested data must be derived")
	}
	if !entailsFrom(t, typing, "Box { n: x } == Box { n: u }", facts...) {
		t.Error("the nested data field equation must be derived")
	}
	if !entailsFrom(t, namesTyping("x", "u", "p", "q"), "p == q", "W { in: p } == W { in: q }") {
		t.Error("a data-typed field value must be derived")
	}
	if entailsFrom(t, floatTyping, "x == u", facts...) {
		t.Error("a float inside nested data must not be derived")
	}
}

// A float scalar compares with ===, and data with DataEqual, so a field equation
// from a data equation holds only for a field with no float.
func TestInjectivityStopsAtFloatAndTypeVariableFields(t *testing.T) {
	fact := "C { f: x } == C { f: u }"
	if entailsFrom(t, Typing{}, "x == u", fact) {
		t.Error("a field of unknown type (a float or a bare type variable) must give no field equation")
	}
	if entailsFrom(t, floatTyping, "x == u", fact) {
		t.Error("a float field must give no field equation")
	}
	if entailsFrom(t, floatTyping, "u == x", fact) {
		t.Error("a float field must give no field equation in the other order")
	}
	if entailsFrom(t, namesTyping("x"), "x == u", fact) {
		t.Error("one float-free side is not enough")
	}
	if entailsFrom(t, namesTyping("u"), "x == u", fact) {
		t.Error("one float-free side is not enough, in the other order")
	}
}

// The other direction: equal fields give the constructor equation, but NaN and
// -0.0 mean a float field equation is no identity.
func TestFieldEquationsGiveTheConstructorEquation(t *testing.T) {
	if !entailsFrom(t, namesTyping("x", "u"), "C { f: x } == C { f: u }", "x == u") {
		t.Error("x == u over ints must give C {f: x} == C {f: u}")
	}
	if entailsFrom(t, floatTyping, "C { f: x } == C { f: u }", "x == u") {
		t.Error("x == u over floats must not give C {f: x} == C {f: u}: -0.0 equals 0.0 only as a scalar")
	}
}

func TestInjectivityOfPlainRecords(t *testing.T) {
	typing := namesTyping("x", "u")
	if !entailsFrom(t, typing, "x == u", "{ f: x } == { f: u }") {
		t.Error("a plain record must give its field equation")
	}
	if entailsFrom(t, floatTyping, "x == u", "{ f: x } == { f: u }") {
		t.Error("a plain record with a float field must give no field equation")
	}
}

// Injectivity can equate two different literals, which makes the facts false.
func TestInjectivityCanContradict(t *testing.T) {
	typing := namesTyping("p", "q")
	if !entailsFrom(t, typing, "p < q", "C { f: 1 } == C { f: 2 }") {
		t.Error("C {f: 1} == C {f: 2} must prove any goal over ints")
	}
	if entailsFrom(t, Typing{}, "p < q", "C { f: x } == C { f: y }") {
		t.Error("an equation with no field rule must not prove an unrelated goal")
	}
}

// A selection of a value that equals a construction is the construction's field, when the
// field holds no float. Another field, or a float field, gives nothing.
func TestProjectionOfAKnownConstruction(t *testing.T) {
	if !entailsBound(t, "n.f == x", "n == C { f: x, g: y }") {
		t.Error("n == C {f: x, g: y} must give n.f == x")
	}
	if !entailsBound(t, "n.g == y", "n == C { f: x, g: y }") {
		t.Error("n == C {f: x, g: y} must give n.g == y")
	}
	if entailsBound(t, "n.f == y", "n == C { f: x, g: y }") {
		t.Error("n.f is x, not y")
	}
	// The guard reads the construction's field, so it shows through a consequence of the
	// merge: congruence gives h(n.f) == h(x) for a pure, float-free h only when n.f and x
	// are one term.
	project := func(floatFree ...string) bool {
		named := namesTyping(floatFree...)
		typing := Typing{
			Pure:    func(*syntax.Call) bool { return true },
			IsInt:   func(syntax.Expr) bool { return false },
			NoFloat: func(x syntax.Expr) bool { _, isCall := x.(*syntax.Call); return isCall || named.NoFloat(x) },
		}
		bindings := Bindings{}
		goal, fact := val(t, "h(n.f) == h(x)"), val(t, "n == C { f: x, g: y }")
		bindNames(t, bindings, 1, "n", goal)
		bindNames(t, bindings, 1, "n", fact)
		return Entails(goal, []syntax.Expr{fact}, bindings, typing)
	}
	if !project("n", "x", "y") {
		t.Error("with x float-free, n == C {f: x, g: y} must give h(n.f) == h(x)")
	}
	if project("n", "y") {
		t.Error("x holds a float, so n.f must not merge with x")
	}
}
