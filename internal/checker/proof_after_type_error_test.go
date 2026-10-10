package checker

import (
	"quill/internal/syntax"
	"strings"
	"testing"
)

// A module with a type error reports that error and not its unmet call demands, and a
// module with only a proof failure reports it (design.md#implication).
func TestProofFailureHiddenByTypeError(t *testing.T) {
	// The lemma makes the module need imported unfolding, which runs the final pass
	// that skips proofs after a type error.
	const unmetDemand = `
reflexive : (x: int) -> Proof<x == x>
reflexive = x -> proof

positive : (j: int) -> int requires 0 < j
positive = j -> j

caller : (i: int) -> int
caller = i -> positive(i)
`
	proofOnly := parseModule(t, "proof.quill", unmetDemand)
	_, diagnostics := CheckAll([]*syntax.File{proofOnly})
	if !strings.Contains(joinDiagnostics(diagnostics), "which is not known here") {
		t.Fatalf("a module with only a proof failure must report it, got %v", diagnostics)
	}

	both := parseModule(t, "both.quill", unmetDemand+`
bad : int
bad = "text"
`)
	_, diagnostics = CheckAll([]*syntax.File{both})
	text := joinDiagnostics(diagnostics)
	if !strings.Contains(text, "do not unify") {
		t.Fatalf("the type error must be reported, got %v", diagnostics)
	}
	if strings.Contains(text, "which is not known here") {
		t.Fatalf("a proof failure must not be reported beside a type error, got %v", diagnostics)
	}
}

func joinDiagnostics(diagnostics []Diagnostic) string {
	var lines []string
	for _, d := range diagnostics {
		lines = append(lines, d.Error())
	}
	return strings.Join(lines, "\n")
}
