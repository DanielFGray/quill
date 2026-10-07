package checker

import "testing"

// TestOrderSeesAReferenceInsideALocalLet covers the case the order graph missed.
// `let a = base in a + 1` names another top-level binding from inside a local
// binding, and a walk without a LetExpr case never records the edge, so the
// module read the name before its line (design.md#top-level-order).
func TestOrderSeesAReferenceInsideALocalLet(t *testing.T) {
	program, diagnostics := checkSource(t, "derive = let a = base in a + 1\nbase = 41\n")
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if base, derive := orderPosition(program, "base"), orderPosition(program, "derive"); base > derive {
		t.Errorf("base is emitted at %d and derive at %d: base must come first", base, derive)
	}
}

// TestOrderSeesARecursiveCallInsideALocalLet covers the same gap where it costs a
// promise. A bounded binding whose group is joined from inside a local let was
// checked as a group of one, so the promise was accepted on a chain the driver
// cannot make (design.md#stack-safe-recursion).
func TestOrderSeesARecursiveCallInsideALocalLet(t *testing.T) {
	program, diagnostics := checkSource(t, `
let bounded outer = n -> if n == 0 then 0 else let a = 1 in inner(n - 1)
let bounded inner = n -> if n == 0 then 0 else outer(n - 1)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if len(program.Order) != 1 || len(program.Order[0]) != 2 {
		t.Fatalf("Order = %v, want one group holding outer and inner", program.Order)
	}
}

// TestOrderDoesNotSeeAShadowedLocalName keeps the fix from over-reading: a local
// binding that shadows a top-level name is not a reference to it.
func TestOrderDoesNotSeeAShadowedLocalName(t *testing.T) {
	program, diagnostics := checkSource(t, "derive = let base = 1 in base\nbase = 41\n")
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if position := orderPosition(program, "base"); position != 1 {
		t.Errorf("a shadowed local name moved base to position %d, want 1 (source order)", position)
	}
}

// orderPosition is where a name falls in the emission order.
func orderPosition(program *Program, name string) int {
	for i, group := range program.Order {
		for _, member := range group {
			if member == name {
				return i
			}
		}
	}
	return -1
}
