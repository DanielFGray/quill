package emit

import (
	"testing"
)

// A named refinement over a record emits holds and check over the base object:
// field reads in the predicate are ordinary property access
// (design.md#refined-types-are-nominal).
func TestRefinedRecordCheckUnderNode(t *testing.T) {
	program := checkSource(t, "refine-record.quill", `
import "quill/prelude"
type Range = { start: int, end: int } where r -> r.start < r.end

type Out = | Result { ok: Option<Range>, bad: Option<Range> }

main = ok(Result {
  ok: Range.check({ start: 1, end: 4 }),
  bad: Range.check({ start: 4, end: 1 })
})
`)
	got := runEmittedResult(t, program)
	ok, isOk := got["ok"].(map[string]any)
	if !isOk || ok["_tag"] != "Some" {
		t.Fatalf("Range.check(valid) = %v, want Some", got["ok"])
	}
	value, _ := ok["value"].(map[string]any)
	if value["start"] != float64(1) || value["end"] != float64(4) {
		t.Fatalf("Range.check(valid) value = %v, want {start:1, end:4}", ok["value"])
	}
	bad, isBad := got["bad"].(map[string]any)
	if !isBad || bad["_tag"] != "None" {
		t.Fatalf("Range.check(inverted) = %v, want None", got["bad"])
	}
}

// A refined type's check function is the only place the predicate runs: a value
// that satisfies it wraps in Some, one that does not is None, and the refined
// value is its base, with no wrapper (design.md#no-silent-casts, design.md#speed-and-size-first).
func TestRefinedCheckUnderNode(t *testing.T) {
	program := checkSource(t, "refine.quill", `
import "quill/prelude"
type Port = int where p -> p >= 0 and p < 65536

type Out = | Result { low: Option<Port>, high: Option<Port> }

main = ok(Result {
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

// These float expressions preserve binary64 rounding through the emitted
// refinement checks (design.md#numbers-and-conditions).
func TestBinary64RefinementChecksAgreeWithRuntime(t *testing.T) {
	program := checkSource(t, "refine-binary64.quill", `
import "quill/prelude"
type One = float where p -> p == 1.0
type Positive = float where p -> p > 0.0

x : float
x = (9007199254740991.0 + 2.0) - 9007199254740991.0
b : float
b = 9223372036854775807.0 + 1.0

type Out = | Result { one: Option<One>, big: Option<Positive> }

main = ok(Result {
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

// Float operations keep their source grouping because + and * are not
// associative in binary64 (design.md#numbers-and-conditions).
func TestBinary64RefinementChecksPreserveGrouping(t *testing.T) {
	program := checkSource(t, "refine-grouping.quill", `
import "quill/prelude"
type Zero = float where p -> p == 0.0
type Product = float where p -> p == 243194379878006752.0

z : float
z = 9007199254740992.0 + (-9007199254740992.0 + -1.0)
m : float
m = 9007199254740991.0 * (9.0 * 3.0)

type Out = | Result { z: Option<Zero>, m: Option<Product> }

main = ok(Result {
  z: Zero.check(z),
  m: Product.check(m)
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
