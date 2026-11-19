package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// TestTupleLiteralChecksAndUnifies accepts a tuple value against its annotation
// and rejects one whose elements disagree.
func TestTupleLiteralChecksAndUnifies(t *testing.T) {
	_, diagnostics := checkSource(t, `
pair : (int, string) = (1, "one")
triple : (int, int, int) = (1, 2, 3)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("tuple literals were refused: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
pair : (int, string) = (1, 2)
`)
	if !hasDiagnostic(diagnostics, "tuple element", "expects string, but 2 has type int") {
		t.Fatalf("a tuple with the wrong element type was accepted: %v", diagnostics)
	}
}

// TestTupleMismatchNamesTheTuple pins that a mismatch against a tuple type
// reports `(int, string)` by its printed form, so a user reads the type they
// wrote, not Tuple2 (design.md#tuples).
func TestTupleMismatchNamesTheTuple(t *testing.T) {
	_, diagnostics := checkSource(t, `
x : int = (1, "one")
`)
	for _, d := range diagnostics {
		if strings.Contains(d.Message, "(int, string)") {
			return
		}
	}
	t.Fatalf("no diagnostic names (int, string): %v", diagnostics)
}

// TestTupleMatchIsExhaustive reports the missing combination a two-arm tuple
// match leaves open.
func TestTupleMatchIsExhaustive(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Color = Red | Green
pick = (pair) -> match pair {
  (Red, Red) -> 1,
  (Green, Green) -> 2
}
`)
	found := false
	for _, d := range diagnostics {
		if strings.Contains(d.Message, "non-exhaustive match") {
			found = true
		}
		if strings.Contains(d.Message, "missing (Red, Green)") || strings.Contains(d.Message, "missing (Green, Red)") {
			return
		}
	}
	if !found {
		t.Fatalf("a partial tuple match was accepted: %v", diagnostics)
	}
	t.Fatalf("the missing tuple combination was not named: %v", diagnostics)
}

// TestTupleMatchBindsByPosition checks a tuple pattern against a tuple-typed
// value and binds each element by position.
func TestTupleMatchBindsByPosition(t *testing.T) {
	_, diagnostics := checkSource(t, `
pair : (int, int) = (1, 2)
total : int = match pair {
  (a, b) -> a + b
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a tuple pattern was refused: %v", diagnostics)
	}
}

// TestTuplePatternArityMismatch refuses a pattern whose element count differs
// from the scrutinee tuple type. A tuple has a fixed arity
// (design.md#tuples), so a pattern of another count matches no value of it.
func TestTuplePatternArityMismatch(t *testing.T) {
	_, diagnostics := checkSource(t, `
pair : (int, int) = (1, 2)
bad : int = match pair {
  (a, b, true) -> a + b
}
`)
	if !hasDiagnostic(diagnostics, "tuple pattern", "S5") {
		t.Fatalf("a pattern with more elements than the tuple type was accepted: %v", diagnostics)
	}
	if len(diagnostics) != 1 {
		t.Fatalf("an arity mismatch cascaded into other errors: %v", diagnostics)
	}

	_, diagnostics = checkSource(t, `
triple : (int, int, int) = (1, 2, 3)
bad : int = match triple {
  (a, b) -> a + b
}
`)
	if !hasDiagnostic(diagnostics, "tuple pattern", "S5") {
		t.Fatalf("a pattern with fewer elements than the tuple type was accepted: %v", diagnostics)
	}
	if len(diagnostics) != 1 {
		t.Fatalf("an arity mismatch cascaded into other errors: %v", diagnostics)
	}
}

// TestTupleCaseRefusesAnotherArity pins the coverage half of the rule. Checking
// refuses a pattern of another element count before the walk over the arms, so
// this guards the walk itself: a tuple column's one case must not accept a
// pattern whose count differs, or that case reads as covering the tuple.
func TestTupleCaseRefusesAnotherArity(t *testing.T) {
	ints := func(arity int) types.Type {
		elements := make([]types.Type, arity)
		for i := range elements {
			elements[i] = types.Int
		}
		return types.TupleOf(elements...)
	}
	pattern := func(arity int) syntax.Pattern {
		elements := make([]syntax.Pattern, arity)
		for i := range elements {
			elements[i] = syntax.Pattern{Kind: syntax.VariablePattern}
		}
		return syntax.Pattern{Kind: syntax.TuplePattern, Elements: elements}
	}
	caseOf := func(arity int) matchCase {
		return tupleCases(matchColumn{typ: ints(arity), tuple: true})[0]
	}
	pair, triple := pattern(2), pattern(3)
	c := newChecker("tuple-cases.quill")
	if c.accepts(caseOf(2), &triple) {
		t.Fatal("the case of a 2-tuple accepted a pattern of three elements")
	}
	if c.accepts(caseOf(3), &pair) {
		t.Fatal("the case of a 3-tuple accepted a pattern of two elements")
	}
	if !c.accepts(caseOf(3), &triple) {
		t.Fatal("the case of a 3-tuple refused a pattern of three elements")
	}
}

// TestTupleInArrayElementGetsACoverageColumn pins that a tuple nested in an
// array element position gets its own tuple column in the coverage walk: the
// witness names the missing tuple combination rather than a wildcard element,
// and a redundant arm is caught (design.md#tuples).
func TestTupleInArrayElementGetsACoverageColumn(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Color = Red | Green
xs : Array<(Color, Color)> = [(Red, Red)]
total : int = match xs {
  [(Red, Red)] -> 1
}
`)
	if !hasDiagnosticContaining(diagnostics, "(Red, Green)") {
		t.Fatalf("a tuple inside an array pattern lost its tuple column: %v", diagnostics)
	}

	_, diagnostics = checkSource(t, `
type Color = Red | Green
xs : Array<(Color, Color)> = [(Red, Red)]
total : int = match xs {
  [(a, b)] -> 1,
  [(Red, Red)] -> 2
}
`)
	if !hasDiagnosticContaining(diagnostics, "unreachable arm") {
		t.Fatalf("a redundant tuple arm inside an array was not caught: %v", diagnostics)
	}
}

// TestTupleParameterFunction pins the parenthesised spelling of a function that
// takes a tuple as its one argument: `((int, int)) -> int` is one tuple
// parameter, where `(int, int) -> int` is two (design.md#tuples).
func TestTupleParameterFunction(t *testing.T) {
	_, diagnostics := checkSource(t, `
sumPair : ((int, int)) -> int
sumPair = (pair) -> match pair {
  (a, b) -> a + b
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a tuple-parameter function was refused: %v", diagnostics)
	}
}

// TestTupleNamesAreReserved pins that Tuple2 and Tuple3 are compiler-declared
// constructors, so a user type of either name is a duplicate declaration, as
// Array is (design.md#tuples).
func TestTupleNamesAreReserved(t *testing.T) {
	_, diagnostics := checkSource(t, `type Tuple2<a, b> = Empty`)
	if !hasDiagnostic(diagnostics, "Tuple2", "S7") {
		t.Fatalf("declaring Tuple2 was not a duplicate: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `type Tuple3<a, b, c> = Empty`)
	if !hasDiagnostic(diagnostics, "Tuple3", "S7") {
		t.Fatalf("declaring Tuple3 was not a duplicate: %v", diagnostics)
	}
}
