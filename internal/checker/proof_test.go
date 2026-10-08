package checker

import (
	"testing"

	"quill/internal/types"
)

// A Proof result holds its body to the fact: a tail path that establishes
// nothing is rejected, so `proof` builds a Proof only where P is known
// (design.md#proof-values).
func TestProofResultRequiresFactKnown(t *testing.T) {
	_, diagnostics := checkSource(t, `
service policy : { owns: (user: string) -> bool }
alias mayRead(user) = policy.owns(user)

ensure : (check: Effect<r, e, bool>, err: f) -> Effect<r, e, Proof<check>>
ensure = (check, err) -> do {
  succeed(proof)
}
`)
	if !hasDiagnostic(diagnostics, "ensure", "result must imply check") {
		t.Fatalf("a Proof result whose fact is not established must be rejected: %v", diagnostics)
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

alias PolicyRows = { policy: { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool } }
alias ReadRows = { file: { readFile: (user: string, path: string) -> string requires mayRead(user, path) }, count: { countChars: string -> int } }

ensure : (check: Effect<r, e, bool>, err: f) -> Effect<r, (e | f), Proof<check>>
ensure = (check, err) -> do {
  ok <- check,
  if ok then succeed(proof) else fail(err)
}

canRead : (user: string, path: string) -> Effect<PolicyRows, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  isPublic <- policy.isPublic(path),
  if isPublic then succeed(true) else policy.owns(user, path)
}

measure : (user: string, path: string) -> Effect<ReadRows, never, int> requires mayRead(user, path)
measure = (user, path) -> do {
  text <- file.readFile(user, path),
  count.countChars(text)
}

report = (user, path) -> do {
  ensure(canRead(user, path), Denied { user: user, path: path }),
  n <- measure(user, path),
  succeed(n)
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

alias PolicyRows = { policy: { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool } }
alias ReadRows = { file: { readFile: (user: string, path: string) -> string requires mayRead(user, path) }, count: { countChars: string -> int } }

ensure : (check: Effect<r, e, bool>, err: f) -> Effect<r, (e | f), Proof<check>>
ensure = (check, err) -> do {
  ok <- check,
  if ok then succeed(proof) else fail(err)
}

canRead : (user: string, path: string) -> Effect<PolicyRows, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  isPublic <- policy.isPublic(path),
  if isPublic then succeed(true) else policy.owns(user, path)
}

measure : (user: string, path: string) -> Effect<ReadRows, never, int> requires mayRead(user, path)
measure = (user, path) -> do {
  text <- file.readFile(user, path),
  count.countChars(text)
}

report = (path) -> do {
  ensure(canRead("ana", path), Denied { user: "ana", path: path }),
  n <- measure("bo", path),
  succeed(n)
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

alias PolicyRows = { policy: { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool } }
alias ReadRows = { file: { readFile: (user: string, path: string) -> string requires mayRead(user, path) }, count: { countChars: string -> int } }

ensure : (check: Effect<r, e, bool>, err: f) -> Effect<r, (e | f), Proof<check>>
ensure = (check, err) -> do {
  ok <- check,
  if ok then succeed(proof) else fail(err)
}

canRead : (user: string, path: string) -> Effect<PolicyRows, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  isPublic <- policy.isPublic(path),
  if isPublic then succeed(true) else policy.owns(user, path)
}

measure : (user: string, path: string) -> Effect<ReadRows, never, int> requires mayRead(user, path)
measure = (user, path) -> do {
  text <- file.readFile(user, path),
  count.countChars(text)
}

report = (user, path) -> do {
  ensure(canRead(user, path), Denied { user: user, path: path }),
  n <- measure(user, path),
  succeed(n)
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
