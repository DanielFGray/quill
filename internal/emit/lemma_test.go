package emit

import (
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// A lemma is ghost code: its definition and every call to it compile to
// nothing (design.md#lemmas). The byte-identical check here proves that a
// program with two lemmas (one recursive) emits the same module as the same
// program with the lemmas and their uses deleted. One call sits in a let
// binding, whose binding is dropped; the other is an argument, which erases to
// the Proof value null (here widened to unit, whose literal is ()). The
// recursive lemma's self call is erased with its definition.
func TestLemmaCallsEraseByteIdentically(t *testing.T) {
	withLemmas := `
lemma1 : (n: int) -> Proof<0 <= 0>
lemma1 = n -> proof

type Nat = | Zero | Succ { previous: Nat }

let rec lemma2 : (n: Nat) -> Proof<0 <= 0> = n -> match n {
  Zero -> proof,
  Succ { previous: previous } -> lemma2(previous)
}

consumeUnit : (u: unit) -> unit
consumeUnit = u -> ()

useLet = n -> let evidence = lemma1(n) in consumeUnit(evidence)

useArg = n -> consumeUnit(lemma2(Zero))

`
	withoutLemmas := `
consumeUnit : (u: unit) -> unit
consumeUnit = u -> ()

useLet = n -> consumeUnit(())

useArg = n -> consumeUnit(())

`
	withProgram := checkSource(t, "lemma-erased-with.quill", withLemmas)
	withoutProgram := checkSource(t, "lemma-erased-without.quill", withoutLemmas)
	withJS := Emit(withProgram, absRuntime(t))
	withoutJS := Emit(withoutProgram, absRuntime(t))
	if withJS != withoutJS {
		t.Fatalf("lemma erasure changed the bundle:\n--- with lemmas ---\n%s\n--- without ---\n%s", withJS, withoutJS)
	}
}

// A lemma call in a conditional branch uses letIIFE. The binding disappears,
// while the IIFE remains to preserve the branch's evaluation boundary.
func TestLemmaCallBindingInBranchDoesNotEmitInitializer(t *testing.T) {
	program := checkSource(t, "lemma-let-branch.quill", `
lemma : (n: int) -> Proof<0 <= 0>
lemma = n -> proof
consume : unit -> unit
consume = u -> ()
use = flag -> if flag then let evidence = lemma(1) in consume(evidence) else consume(())
`)
	emitted := Emit(program, absRuntime(t))
	if strings.Contains(emitted, " = null") || strings.Contains(emitted, "evidence") || !strings.Contains(emitted, "(() => { return consume(null); })()") {
		t.Fatalf("lemma letIIFE binding was not erased:\n%s", emitted)
	}
}

// An imported lemma must not remain in an import clause when no expression
// calls it. The exporting module erased both its definition and its export.
func TestUnusedImportedLemmaDoesNotEmitImport(t *testing.T) {
	lib, libErr := syntax.Parse("lib.quill", "pub myLemma : (n: int) -> Proof<0 <= 0>\nmyLemma = n -> proof\n")
	if len(libErr) != 0 {
		t.Fatal(libErr)
	}
	app, appErr := syntax.Parse("app.quill", "import \"lib.quill\" { myLemma }\nconsume = u -> ()\nuse = n -> consume(())\n")
	if len(appErr) != 0 {
		t.Fatal(appErr)
	}
	programs, diags := checker.CheckAll([]*syntax.File{lib, app})
	if len(diags) != 0 {
		t.Fatal(diags)
	}
	src := Emit(programs["app.quill"], absRuntime(t))
	if strings.Contains(src, "myLemma") || strings.Contains(src, `from "./lib.quill"`) {
		t.Fatalf("unused lemma import leaked into the bundle:\n%s", src)
	}
}

// A local function parameter can return a Proof but is not a top-level lemma.
// Its ordinary call still evaluates its argument, which catches erasure based
// only on the callee's function type.
func TestProofReturningParameterCallKeepsArgumentEvaluation(t *testing.T) {
	source := `consume : Proof<0 <= 0> -> unit
consume = proof -> ()

apply : (f: int -> Proof<0 <= 0>, g: unit -> int) -> unit
apply = (f, g) -> consume(f(g()))
`
	program := checkSource(t, "proof-parameter-call.quill", source)
	emitted := Emit(program, absRuntime(t))
	if !strings.Contains(emitted, "f(g(null))") {
		t.Fatalf("ordinary proof-returning parameter call did not evaluate its argument:\n%s", emitted)
	}
}

// A lemma imported from another module is erased at the call site in the
// importing module by the same type rule (design.md#lemmas). The importing
// module never defines the lemma and drops the name from its import clause, so
// no name of it may survive emission.
func TestImportedLemmaCallErasesAtCallSite(t *testing.T) {
	lib, libErr := syntax.Parse("lib.quill", "pub myLemma : (n: int) -> Proof<0 <= 0>\nmyLemma = n -> proof\n")
	if len(libErr) != 0 {
		t.Fatal(libErr)
	}
	app, appErr := syntax.Parse("app.quill", "import \"lib.quill\" { myLemma }\nconsume = u -> ()\nuse = n -> consume(myLemma(n))\n")
	if len(appErr) != 0 {
		t.Fatal(appErr)
	}
	programs, diags := checker.CheckAll([]*syntax.File{lib, app})
	if len(diags) != 0 {
		t.Fatal(diags)
	}
	src := Emit(programs["app.quill"], absRuntime(t))
	if strings.Contains(src, "myLemma") {
		t.Fatalf("imported lemma call leaked into the bundle:\n%s", src)
	}
}
