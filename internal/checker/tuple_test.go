package checker

import (
	"strings"
	"testing"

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
	if !hasDiagnostic(diagnostics, "pair", "do not unify") {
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
		if types.Print(d.Left) == "(int, string)" || types.Print(d.Right) == "(int, string)" {
			return
		}
	}
	t.Fatalf("no diagnostic names (int, string): %v", diagnostics)
}

// TestTupleMatchIsExhaustive reports the missing combination a two-arm tuple
// match leaves open.
func TestTupleMatchIsExhaustive(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Color = | Red | Green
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
	_, diagnostics := checkSource(t, `type Tuple2<a, b> = | Empty`)
	if !hasDiagnostic(diagnostics, "Tuple2", "S7") {
		t.Fatalf("declaring Tuple2 was not a duplicate: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `type Tuple3<a, b, c> = | Empty`)
	if !hasDiagnostic(diagnostics, "Tuple3", "S7") {
		t.Fatalf("declaring Tuple3 was not a duplicate: %v", diagnostics)
	}
}
