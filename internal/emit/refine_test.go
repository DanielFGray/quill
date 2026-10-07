package emit

import (
	"testing"
)

// A refined type's check function is the only place the predicate runs: a value
// that satisfies it wraps in Some, one that does not is None, and the refined
// value is its base, with no wrapper (design.md#no-silent-casts, design.md#speed-and-size-first).
func TestRefinedCheckUnderNode(t *testing.T) {
	program := checkSource(t, "refine.quill", `
type Port = int where p -> p >= 0 and p < 65536

type Out = | Result { low: Option<Port>, high: Option<Port> }

main = succeed(Result {
  low: Port.check(80),
  high: Port.check(70000)
})
`)
	got := runEmittedResult(t, program)
	low, ok := got["low"].(map[string]any)
	if !ok || low["_tag"] != "Some" || low["value"] != float64(80) {
		t.Fatalf("Port.check(80) = %v, want Some 80", got["low"])
	}
	high, ok := got["high"].(map[string]any)
	if !ok || high["_tag"] != "None" {
		t.Fatalf("Port.check(70000) = %v, want None", got["high"])
	}
}

// A proof the checker admits must hold at run time: the decider folds with the
// same binary64 arithmetic the emitted JavaScript runs, so a value admitted
// into a refined type passes its own check under node. The two expressions are
// precision loss with safe literals and a value beyond the int64 range
// (design.md#numbers-and-conditions).
func TestBinary64ProofAgreesWithRuntime(t *testing.T) {
	program := checkSource(t, "refine-binary64.quill", `
type One = int where p -> p == 1
type Positive = int where p -> p > 0

x : One
x = (9007199254740991 + 2) - 9007199254740991
b : Positive
b = 9223372036854775807 + 1

type Out = | Result { one: Option<One>, big: Option<Positive> }

main = succeed(Result {
  one: One.check(x),
  big: Positive.check(b)
})
`)
	got := runEmittedResult(t, program)
	one, ok := got["one"].(map[string]any)
	if !ok || one["_tag"] != "Some" || one["value"] != float64(1) {
		t.Fatalf("One.check((9007199254740991 + 2) - 9007199254740991) = %v, want Some 1", got["one"])
	}
	big, ok := got["big"].(map[string]any)
	value, _ := big["value"].(float64)
	if !ok || big["_tag"] != "Some" || !(value > 0) {
		t.Fatalf("Positive.check(9223372036854775807 + 1) = %v, want Some positive", got["big"])
	}
}

// A proof holds only if the emitted JavaScript runs the operations in the same
// order: + and * are not associative in binary64, so a parenthesised operand
// must keep its grouping (design.md#numbers-and-conditions). A value admitted
// into a refined type passes its own check under node only when the emitter
// preserves the grouping the decider folded.
func TestBinary64GroupingAgreesWithRuntime(t *testing.T) {
	program := checkSource(t, "refine-grouping.quill", `
type Zero = int where p -> p == 0
type Mul = int where p -> p == 243194379878006752

z : Zero
z = 9007199254740992 + (-9007199254740992 + -1)
m : Mul
m = 9007199254740991 * (9 * 3)

type Out = | Result { z: Option<Zero>, m: Option<Mul> }

main = succeed(Result {
  z: Zero.check(z),
  m: Mul.check(m)
})
`)
	got := runEmittedResult(t, program)
	z, ok := got["z"].(map[string]any)
	if !ok || z["_tag"] != "Some" || z["value"] != float64(0) {
		t.Fatalf("Zero.check(9007199254740992 + (-9007199254740992 + -1)) = %v, want Some 0", got["z"])
	}
	m, ok := got["m"].(map[string]any)
	if !ok || m["_tag"] != "Some" || m["value"] != float64(243194379878006752) {
		t.Fatalf("Mul.check(9007199254740991 * (9 * 3)) = %v, want Some 243194379878006752", got["m"])
	}
}
