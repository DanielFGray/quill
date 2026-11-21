package checker

// A value-restricted binding (one whose type contains Ref or Map) cannot
// generalize, so a free type variable in its type must be pinned by an
// annotation or by a use. One that survives to the end of checking is an
// undetermined type the user must be told to annotate: `r = Ref.new([])` has no
// element type and today it compiles silently, which hides the decision from
// the author. A pure value (`xs = []`) is generalizable and needs no annotation.
import "testing"

func TestRefOfUndeterminedTypeIsRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
r = Ref.new([])
main = do { ok(0) }
`)
	if len(diagnostics) == 0 {
		t.Fatal("Ref.new([]) leaves r's element type undetermined and must be rejected")
	}
	if !hasDiagnostic(diagnostics, "r", "not") {
		t.Fatalf("want a diagnostic naming r and the undetermined type, got %v", diagnostics)
	}
	if !hasDiagnostic(diagnostics, "r", "?") {
		t.Fatalf("the undetermined element type must print as a hole, got %v", diagnostics)
	}
}

func TestRefTypePinnedByAUseIsAccepted(t *testing.T) {
	_, diagnostics := checkSource(t, `
r <- sync(() -> Ref.new([]))
seed <- sync(() -> Ref.set(r, [1]))
main = do { ok(0) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a use that pins the element type must be accepted: %v", diagnostics)
	}
}

func TestPurePolymorphicValueNeedsNoAnnotation(t *testing.T) {
	_, diagnostics := checkSource(t, `
xs = []
main = do { ok(0) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a generalizable array needs no annotation: %v", diagnostics)
	}
}
