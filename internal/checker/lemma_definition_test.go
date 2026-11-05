package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

// A lemma is a function with one parameter list whose result is a Proof (design.md#lemmas). A
// function that returns a function ending in a Proof is an ordinary function: the totality check
// does not read it, so a loop in it is not reported against a lemma.
func TestFunctionReturningAProofFunctionIsNotALemma(t *testing.T) {
	check := func(source string) string {
		file, parseErrors := syntax.Parse("lemma-definition.quill", source)
		if len(parseErrors) != 0 {
			t.Fatalf("parse: %v", parseErrors)
		}
		_, diagnostics := Check(file)
		messages := make([]string, len(diagnostics))
		for i, d := range diagnostics {
			messages[i] = d.Error()
		}
		return strings.Join(messages, "\n")
	}
	lemma := check("let rec bad : (x: int) -> Proof<x == x + 1> = (x) -> let r = bad(x) in proof\n")
	if !strings.Contains(lemma, "does not terminate") {
		t.Fatalf("control: a looping lemma is not reported:\n%s", lemma)
	}
	curried := check("let rec mk : (x: int) -> ((y: int) -> Proof<y == y + 1>) = (x) -> let r = mk(x) in (y) -> proof\n")
	if strings.Contains(curried, "does not terminate") {
		t.Errorf("a function that returns a Proof function was checked as a lemma:\n%s", curried)
	}
}
