package checker

import (
	"strings"
	"testing"
)

// TestBoundedAcceptsATailCall is the promise holding: a self tail call is a jump,
// so the binding runs in constant stack and the checker says nothing.
func TestBoundedAcceptsATailCall(t *testing.T) {
	_, diagnostics := checkSource(t, `
let bounded count = n -> if n == 0 then 0 else count(n - 1)
`)
	assertNoDiagnostics(t, diagnostics)
}

// TestBoundedRejectsPostWorkRecursion is the rejection: a call whose result is
// used needs a frame held across it, so the promise cannot hold. This is the
// check that makes the keyword worth writing.
//
// The last case is here because it looks like a rejection and is not: the closure
// is the base case and the recursive call is the tail of the other branch, so the
// member is a tail call and the promise holds.
func TestBoundedRejectsPostWorkRecursion(t *testing.T) {
	tests := []struct {
		name     string
		source   string
		diagnose bool
	}{
		{"negated", `let bounded depth = n -> if n == 0 then 0 else -depth(n - 1)`, true},
		{"a field read from", `let bounded wrap = n -> if n == 0 then { value: 0 } else { value: wrap(n - 1) }.value`, true},
		{"a binary operand", `let bounded depth = n -> if n == 0 then 0 else depth(n - 1) + 1`, true},
		{"bound by a let", `let bounded depth = n -> if n == 0 then 0 else let x = depth(n - 1) in x`, true},
		{"a call inside a returned closure", `let bounded f = n -> if n == 0 then (m -> f(m)) else 0`, true},
		{"a recursive call in a base branch", `let bounded f = n -> if n == 0 then (m -> m) else f(n - 1)`, false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			if got := hasDiagnostic(diagnostics, "bounded", "must be a direct tail call"); got != test.diagnose {
				t.Errorf("tail-call diagnostic = %v, want %v: %v", got, test.diagnose, diagnostics)
			}
		})
	}
}

// TestBoundedAcceptsTailModuloNothingYet records that a tail-modulo-constructor
// call is refused rather than promised. The emitter has no machine for it, so
// accepting it would promise constant stack for a group that still calls.
func TestBoundedAcceptsTailModuloNothingYet(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Chain = | End | Link { next: Chain }
let bounded repeat = n -> if n == 0 then End else Link { next: repeat(n - 1) }
`)
	if !hasDiagnostic(diagnostics, "bounded", "must be a direct tail call") {
		t.Errorf("a tail-modulo-constructor call was accepted: %v", diagnostics)
	}
}

// TestBoundedPromisesTheWholeGroup covers the promise's scope. A group member the
// author left as `let rec` puts a call the loop cannot make inside the promised
// chain, so it is rejected and named.
func TestBoundedPromisesTheWholeGroup(t *testing.T) {
	_, diagnostics := checkSource(t, `
let bounded isEven = n -> if n == 0 then 1 else isOdd(n - 1)
let rec isOdd = n -> if n == 0 then 0 else isEven(n - 1)
`)
	if !hasDiagnostic(diagnostics, "bounded", "isOdd must be let bounded too") {
		t.Errorf("a mixed group was accepted: %v", diagnostics)
	}
}

// TestBoundedAcceptsAMutualTailGroup is the case the promise is for: two members,
// each calling the other in tail position, which is one loop.
func TestBoundedAcceptsAMutualTailGroup(t *testing.T) {
	_, diagnostics := checkSource(t, `
let bounded isEven = n -> if n == 0 then 1 else isOdd(n - 1)
let bounded isOdd = n -> if n == 0 then 0 else isEven(n - 1)
`)
	assertNoDiagnostics(t, diagnostics)
}

// TestBoundedAcceptsATransparentAlias covers the safe side of aliasing. A let
// binding whose value is a bare reference to a member is the same function
// under another name, so a direct tail call through it is the same direct
// call, and the emitter resolves it to the member before planning.
func TestBoundedAcceptsATransparentAlias(t *testing.T) {
	tests := []struct {
		name   string
		source string
	}{
		{"one step", `let bounded count = n -> if n == 0 then 0 else let next = count in next(n - 1)`},
		{"a chain of two", `let bounded count = n -> if n == 0 then 0 else let a = count in let b = a in b(n - 1)`},
		{"sequential siblings", `let bounded count = n -> if n == 0 then 0 else let next = count, step = next in step(n - 1)`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			assertNoDiagnostics(t, diagnostics)
		})
	}
}

// TestBoundedRejectsAnIndirectUseOfAMember is the other side: a member stored
// as a value cannot be proven to become a jump, wherever the value stands. A
// record field, a call argument, a returned or array-held value and a
// condition are all the same use, so all carry the same diagnostic.
func TestBoundedRejectsAnIndirectUseOfAMember(t *testing.T) {
	tests := []struct {
		name   string
		source string
	}{
		{"in a record", `let bounded count = n -> if n == 0 then 0 else let box = { next: count } in box.next(n - 1)`},
		{"as an argument", `let bounded count = n -> if n == 0 then 0 else other(count, n - 1)`},
		{"as a result", `let bounded choose = n -> if n == 0 then 0 else choose`},
		{"in an array", `let bounded count = n -> if n == 0 then 0 else [count]`},
		{"through an alias", `let bounded count = n -> if n == 0 then 0 else let next = count in [next]`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			if !hasDiagnostic(diagnostics, "bounded", "must be a direct tail call") {
				t.Errorf("an indirect use of a member was accepted: %v", diagnostics)
			}
		})
	}
}

// TestBoundedAcceptsASelfNamedAlias covers the alias the old rule refused. A
// binding that reuses its member's own name is still the same function under
// lexical scope: the initializer reads the outer member, never itself. The
// emitter renames the local before resolving aliases, so the outer-function
// semantics survive; execution proves it in
// TestBoundedSelfNamedAliasKeepsOuterSemantics.
func TestBoundedAcceptsASelfNamedAlias(t *testing.T) {
	_, diagnostics := checkSource(t, `
let bounded count = n -> if n == 0 then 0 else let count = count in count(n - 1)
`)
	assertNoDiagnostics(t, diagnostics)
}

// TestBoundedAcceptsALocalThatShadowsAMember covers the other side of the same
// rule. A local function is not the member, so calling it is not a call inside the
// group and the promise is untouched. Both members still call each other, so the
// group is a genuine mutual cycle with a local call in it.
func TestBoundedAcceptsALocalThatShadowsAMember(t *testing.T) {
	_, diagnostics := checkSource(t, `
let bounded f = n -> if n == 0 then 0 else g(n - 1)
let bounded g = n -> if n == 0 then let f = (x) -> 42 in f(n) else f(n - 1)
`)
	assertNoDiagnostics(t, diagnostics)
}

// TestBoundedAcceptsANonTailLocalCall keeps the local rule from over-reaching:
// the shadowed call is not a group call at all, so work after it is fine.
func TestBoundedAcceptsANonTailLocalCall(t *testing.T) {
	_, diagnostics := checkSource(t, `
let bounded f = n -> if n == 0 then 0 else g(n - 1)
let bounded g = n -> if n == 0 then let f = (x) -> 42 in 1 + f(n) else f(n - 1)
`)
	assertNoDiagnostics(t, diagnostics)
}

// TestBoundedRejectsAMemberCallInsideAShadowedBinding keeps the shadowing rule from
// over-reaching. The local shadows the member, so its own body may call the member,
// and that call is still a call inside the group.
func TestBoundedRejectsAMemberCallInsideAShadowedBinding(t *testing.T) {
	_, diagnostics := checkSource(t, `
let bounded f = (n) -> if n == 0 then 0 else let h = (x) -> f(x) in h(n) + 1
let bounded g = (n) -> f(n)
`)
	if !hasDiagnostic(diagnostics, "bounded", "must be a direct tail call") {
		t.Errorf("a member call under a shadowing local was accepted: %v", diagnostics)
	}
}

// TestBoundedDoesNotDisturbLetRec checks the other direction: a promise is
// opt-in, so an unbounded binding keeps the fragment it has always had.
func TestBoundedDoesNotDisturbLetRec(t *testing.T) {
	_, diagnostics := checkSource(t, `
let rec depth = n -> if n == 0 then 0 else 1 + depth(n - 1)
`)
	assertNoDiagnostics(t, diagnostics)
}

// TestBoundedRejectsANestedCallInAMutualGroup pins the diagnostic to the call and
// names the group member it sits in, so a report points at the line to change.
func TestBoundedRejectsANestedCallInAMutualGroup(t *testing.T) {
	_, diagnostics := checkSource(t, `
let bounded isEven = n -> if n == 0 then 1 else isOdd(n - 1)
let bounded isOdd = n -> if n == 0 then 0 else 1 + isEven(n - 1)
`)
	found := false
	for _, diagnostic := range diagnostics {
		if strings.Contains(diagnostic.Error(), "must be a direct tail call") &&
			strings.Contains(diagnostic.Error(), "in isOdd") {
			found = true
		}
	}
	if !found {
		t.Errorf("the diagnostic does not name the member the call sits in: %v", diagnostics)
	}
}

func assertNoDiagnostics(t *testing.T, diagnostics []Diagnostic) {
	t.Helper()
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
}
