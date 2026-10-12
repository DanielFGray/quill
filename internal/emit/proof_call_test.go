package emit

import (
	"strings"
	"testing"
)

// A call to a function that returns a Proof is emitted and runs like any call
// (design.md#let-equations): the checker does not prove such a function
// terminates, so erasing the call could run code under a fact that a call that
// never returns did not establish.
func TestProofReturningCallsAreEmitted(t *testing.T) {
	source := `zeroIsSmall : (n: int) -> Proof<0 <= 0>
zeroIsSmall = n -> proof

consume : Proof<0 <= 0> -> unit
consume = p -> ()

direct = n -> consume(zeroIsSmall(n))

apply : (f: int -> Proof<0 <= 0>, g: unit -> int) -> unit
apply = (f, g) -> consume(f(g()))
`
	emitted := Emit(checkSource(t, "proof-calls.quill", source), absRuntime(t))
	for _, call := range []string{"zeroIsSmall(n)", "f(g(null))"} {
		if !strings.Contains(emitted, call) {
			t.Fatalf("the emitted module does not call %s:\n%s", call, emitted)
		}
	}
}
