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
