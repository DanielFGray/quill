package checker

import (
	"strings"
	"testing"

	"quill/internal/types"
)

func TestProofDoesNotAuthorizeAnotherPath(t *testing.T) {
	for _, tc := range []struct {
		name         string
		path         string
		wantRejected bool
	}{
		{"same path", `"notes.txt"`, false},
		{"different path", `"private.txt"`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, `
error Denied {}
service policy : { owns: (user: string, path: string) -> bool }
service file : { read: (user: string, path: string) -> string requires policy.owns(user, path) }
ensure : (check: Effect<r, e, bool>) -> Effect<r, (e | Denied), Proof<check>>
ensure = check -> do { allowed <- check, if allowed then ok(proof) else err(Denied) }
read = ignored -> do {
  ensure(policy.owns("ana", "notes.txt")),
  file.read("ana", `+tc.path+`)
}
`)
			if tc.wantRejected {
				if len(diagnostics) != 1 || !hasDiagnostic(diagnostics, "call", `requires policy.owns("ana", "private.txt")`) {
					t.Fatalf("proof for another path must not permit a read: %v", diagnostics)
				}
			} else if len(diagnostics) != 0 {
				t.Fatalf("proof for the same path must permit a read: %v", diagnostics)
			}
		})
	}
}

func TestArrayBoundsProofNamesItsArray(t *testing.T) {
	for _, tc := range []struct {
		name         string
		array        string
		wantRejected bool
	}{
		{"original array", "xs", false},
		{"another array", "ys", true},
		{"empty replacement", "[]", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, `
first : (xs: Array<int>, ys: Array<int>) -> int requires 0 < Array.length(xs)
first = (xs, ys) -> Array.at(`+tc.array+`, 0)
`)
			if tc.wantRejected {
				if len(diagnostics) != 1 || !hasDiagnostic(diagnostics, "call", "Array.at requires") {
					t.Fatalf("bounds for xs must not authorize another array: %v", diagnostics)
				}
			} else if len(diagnostics) != 0 {
				t.Fatalf("bounds must authorize the original array: %v", diagnostics)
			}
		})
	}
}

// A Proof result holds its body to the fact: a tail path that establishes
// nothing is rejected, so `proof` builds a Proof only where P is known
// (design.md#proof-values).
func TestProofResultRequiresFactKnown(t *testing.T) {
	_, diagnostics := checkSource(t, `
service policy : { owns: (user: string) -> bool }
alias mayRead(user) = policy.owns(user)

ensure : (check: Effect<r, e, bool>, failure: f) -> Effect<r, e, Proof<check>>
ensure = (check, failure) -> do {
  ok(proof)
}
`)
	if !hasDiagnostic(diagnostics, "proof", "this proof must establish check") {
		t.Fatalf("a Proof result whose fact is not established must be rejected: %v", diagnostics)
	}
}

func TestOrdinaryProofResultReportsOneTypeDiagnostic(t *testing.T) {
	_, diagnostics := checkSource(t, `
lemma : (n: int) -> Proof<0 <= n> requires 1 <= n
lemma = n -> 0
main = ok(())
`)
	if len(diagnostics) != 1 {
		t.Fatalf("ordinary Proof result body must produce one diagnostic, got %v", diagnostics)
	}
	if !strings.Contains(diagnostics[0].Message, "declared Proof result") || !strings.Contains(diagnostics[0].Message, "body of type int") {
		t.Fatalf("diagnostic must name the declared Proof result and body type: %v", diagnostics[0])
	}
}

// A do step whose result is a Proof makes its fact known for the rest of the
// block, bound or not (design.md#proof-values). Here the bare ensure step establishes
// canRead(user, path), and canRead's result fact implies mayRead, so measure's
// demand is met.
func TestProofStepIntroducesFactUnbound(t *testing.T) {
	_, diagnostics := checkSource(t, `
error Denied { user: string, path: string }

service policy : { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool }
alias mayRead(user, path) = policy.isPublic(path) or policy.owns(user, path)
service file : { readFile: (user: string, path: string) -> string requires mayRead(user, path) }
service count : { countChars: string -> int }


ensure : (check: Effect<r, e, bool>, failure: f) -> Effect<r, (e | f), Proof<check>>
ensure = (check, failure) -> do {
  checked <- check,
  if checked then ok(proof) else err(failure)
}

canRead : (user: string, path: string) -> Effect<{ policy: { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool } | r }, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  isPublic <- policy.isPublic(path),
  if isPublic then ok(true) else policy.owns(user, path)
}

measure : (user: string, path: string) -> Effect<{ file: { readFile: (user: string, path: string) -> string requires mayRead(user, path) }, count: { countChars: string -> int } | r }, never, int> requires mayRead(user, path)
measure = (user, path) -> do {
  text <- file.readFile(user, path),
  count.countChars(text)
}

report = (user, path) -> do {
  ensure(canRead(user, path), Denied { user: user, path: path }),
  n <- measure(user, path),
  ok(n)
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("the proof step must establish the fact for the rest of the block: %v", diagnostics)
	}
}

// Atom identity survives substitution: ensure(canRead("ana", path)) establishes
// the structural call canRead("ana", path), which implies mayRead("ana", path)
// but not mayRead("bo", path) (design.md#proof-values, TARGET.md variant 2).
func TestProofAtomIdentitySurvivesSubstitution(t *testing.T) {
	_, diagnostics := checkSource(t, `
error Denied { user: string, path: string }

service policy : { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool }
alias mayRead(user, path) = policy.isPublic(path) or policy.owns(user, path)
service file : { readFile: (user: string, path: string) -> string requires mayRead(user, path) }
service count : { countChars: string -> int }


ensure : (check: Effect<r, e, bool>, failure: f) -> Effect<r, (e | f), Proof<check>>
ensure = (check, failure) -> do {
  checked <- check,
  if checked then ok(proof) else err(failure)
}

canRead : (user: string, path: string) -> Effect<{ policy: { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool } | r }, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  isPublic <- policy.isPublic(path),
  if isPublic then ok(true) else policy.owns(user, path)
}

measure : (user: string, path: string) -> Effect<{ file: { readFile: (user: string, path: string) -> string requires mayRead(user, path) }, count: { countChars: string -> int } | r }, never, int> requires mayRead(user, path)
measure = (user, path) -> do {
  text <- file.readFile(user, path),
  count.countChars(text)
}

report = (path) -> do {
  ensure(canRead("ana", path), Denied { user: "ana", path: path }),
  n <- measure("bo", path),
  ok(n)
}
`)
	if !hasDiagnostic(diagnostics, "call", "The users differ") {
		t.Fatalf("a proof for one user must not discharge a demand for another: %v", diagnostics)
	}
}

// An inline refinement does not widen in a contravariant position: a callback
// demanded to return a Proof is not satisfiable by one returning plain unit
// (design.md#refined-types-are-nominal).
func TestProofWideningRespectsContravariance(t *testing.T) {
	_, diagnostics := checkSource(t, `
service policy : { owns: (user: string) -> bool }
import foreign js global {
  consume : (make: unit -> Proof<policy.owns("ana")>) -> unit as "consume"
}
widened : (make: unit -> unit) -> unit = consume
`)
	if !hasDiagnostic(diagnostics, "widened", "inline refinement") {
		t.Fatalf("a refinement in a contravariant position must not widen: %v", diagnostics)
	}
}

// A foreign member must not state an effectful fact that names a parameter of
// Effect type: Proof<check> claims the check ran, and a foreign body runs none
// (design.md#no-forged-facts).
func TestForeignForgedFactNamesParameter(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global {
  forge : (check: Effect<r, e, bool>) -> Effect<r, e, Proof<check>> as "forge"
}
`)
	if !hasDiagnostic(diagnostics, "forge", "cannot state check") {
		t.Fatalf("a foreign fact naming an Effect parameter must be rejected: %v", diagnostics)
	}
}

// The do block composes errors into a fresh row, so a generic function's result
// row holds its case once, not once per extension (design.md#e-scoped-labels).
func TestProofCompositionDoesNotDuplicateErrorCase(t *testing.T) {
	program, diagnostics := checkSource(t, `
error Denied { user: string, path: string }

service policy : { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool }
alias mayRead(user, path) = policy.isPublic(path) or policy.owns(user, path)
service file : { readFile: (user: string, path: string) -> string requires mayRead(user, path) }
service count : { countChars: string -> int }


ensure : (check: Effect<r, e, bool>, failure: f) -> Effect<r, (e | f), Proof<check>>
ensure = (check, failure) -> do {
  checked <- check,
  if checked then ok(proof) else err(failure)
}

canRead : (user: string, path: string) -> Effect<{ policy: { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool } | r }, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  isPublic <- policy.isPublic(path),
  if isPublic then ok(true) else policy.owns(user, path)
}

measure : (user: string, path: string) -> Effect<{ file: { readFile: (user: string, path: string) -> string requires mayRead(user, path) }, count: { countChars: string -> int } | r }, never, int> requires mayRead(user, path)
measure = (user, path) -> do {
  text <- file.readFile(user, path),
  count.countChars(text)
}

report = (user, path) -> do {
  ensure(canRead(user, path), Denied { user: user, path: path }),
  n <- measure(user, path),
  ok(n)
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("the chain must compile: %v", diagnostics)
	}
	var reportType types.Type
	for _, binding := range program.Bindings {
		if binding.Name == "report" {
			reportType = binding.Type
		}
	}
	if reportType == nil {
		t.Fatal("report binding not found")
	}
	function, ok := reportType.(types.Func)
	if !ok {
		t.Fatalf("report type is %s, want a function", types.Print(reportType))
	}
	_, errorRow, _, _ := types.EffectParts(function.Result())
	denied := 0
	for row := errorRow; row != nil; {
		switch x := row.(type) {
		case types.RowCase:
			if caseLabel(x) == "Denied" {
				denied++
			}
			row = x.Tail()
		case types.RowVar:
			row = nil
		default:
			row = nil
		}
	}
	if denied != 1 {
		t.Fatalf("report's error row holds %d Denied cases, want 1", denied)
	}
}
