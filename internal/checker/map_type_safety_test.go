package checker

import "testing"

func TestInferredMapCannotChangeItsValueType(t *testing.T) {
	_, diagnostics := checkSource(t, `
table = Map.new(())
write = Map.set(table, 1, 7)
read : string = Map.get(table, 1, "absent")
`)
	if !hasDiagnostic(diagnostics, "call", "do not unify") {
		t.Fatalf("expected an incompatible value-type diagnostic for the same inferred map, got %v", diagnostics)
	}
}

func TestForwardInferredMapCannotChangeItsValueType(t *testing.T) {
	_, diagnostics := checkSource(t, `
write = Map.set(table, 1, 7)
table = Map.new(())
read : string = Map.get(table, 1, "absent")
`)
	if !hasDiagnostic(diagnostics, "call", "do not unify") {
		t.Fatalf("expected an incompatible value-type diagnostic for a forward inferred map, got %v", diagnostics)
	}
}

func TestInferredRefCannotChangeItsValueType(t *testing.T) {
	_, diagnostics := checkSource(t, `
cell = Ref.new(1)
write : unit = Ref.set(cell, "wrong")
`)
	if !hasDiagnostic(diagnostics, "call", "do not unify") {
		t.Fatalf("expected an incompatible value-type diagnostic for the same inferred Ref, got %v", diagnostics)
	}
}

func TestPureBindingStillInstantiatesAtEachUse(t *testing.T) {
	_, diagnostics := checkSource(t, `
identity = value -> value
number : int = identity(1)
text : string = identity("value")
`)
	if len(diagnostics) != 0 {
		t.Fatalf("ordinary pure binding did not remain polymorphic at its uses: %v", diagnostics)
	}
}

func TestFunctionTypeContainingRefIsRestricted(t *testing.T) {
	_, diagnostics := checkSource(t, `
make = value -> Ref.new(value)
number = make(1)
text = make("value")
`)
	if !hasDiagnostic(diagnostics, "call", "do not unify") {
		t.Fatalf("expected the Ref inside an inferred function type to restrict its binding, got %v", diagnostics)
	}
}
