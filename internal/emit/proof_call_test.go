package emit

import (
	"strings"
	"testing"
)

// A call to a function that returns a Proof is emitted and runs like any call when the callee is
// not a known lemma: a function value could be any function, and a call of one may not return.
// A direct call of a lemma is erased in a default build (lemma_erasure_test.go).
func TestProofReturningFunctionValueCallsAreEmitted(t *testing.T) {
	source := `zeroIsSmall : (n: int) -> Proof<0 <= 0>
zeroIsSmall = n -> proof

consume : Proof<0 <= 0> -> unit
consume = p -> ()

direct = n -> consume(zeroIsSmall(n))

apply : (f: int -> Proof<0 <= 0>, g: unit -> int) -> unit
apply = (f, g) -> consume(f(g()))
`
	emitted := Emit(checkSource(t, "proof-calls.quill", source), absRuntime(t))
	if !strings.Contains(emitted, "f(g(null))") {
		t.Fatalf("the emitted module does not call f(g(null)):\n%s", emitted)
	}
	if strings.Contains(emitted, "zeroIsSmall(n)") {
		t.Fatalf("the emitted module calls the lemma zeroIsSmall:\n%s", emitted)
	}
}
