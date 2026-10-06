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
