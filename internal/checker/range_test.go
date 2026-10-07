package checker

import "testing"

// A closed range is a loop form: Seq.fold is its only consumer, so a range
// bound to a name or used anywhere else is rejected. The fold's step index is
// an int.
func TestRangeFoldChecks(t *testing.T) {
	_, diagnostics := checkSource(t, `
sum = Seq.fold(0..5, 0, (acc, i) -> acc + i)
main = do { succeed(sum) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a range fold must check: %v", diagnostics)
	}
}

func TestRangeAsValueRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
r = 0..5
main = do { succeed(0) }
`)
	if len(diagnostics) == 0 {
		t.Fatal("a range bound to a name must be rejected: only Seq.fold may consume one")
	}
	if !hasDiagnostic(diagnostics, "range", "loop form") {
		t.Fatalf("want the loop-form diagnostic, got %v", diagnostics)
	}
}

func TestRangeOperandsMustBeInt(t *testing.T) {
	_, diagnostics := checkSource(t, `
sum = Seq.fold(0..n, 0, (acc, i) -> acc + i)
n : string
n = "x"
main = do { succeed(sum) }
`)
	if len(diagnostics) == 0 {
		t.Fatal("a string range bound must be rejected")
	}
}

func TestRangeInFoldUsesIntIndex(t *testing.T) {
	// The index parameter i must be an int inside the step, so a step that
	// treats it as a string is a type error.
	_, diagnostics := checkSource(t, `
sum = Seq.fold(0..5, 0, (acc, i) -> acc + i)
bad = Seq.fold(0..5, 0, (acc, i) -> acc + i + 1)
main = do { succeed(bad) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("an int-index step must check: %v", diagnostics)
	}
}
