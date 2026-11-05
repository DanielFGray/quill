package program_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

// unifierLemmasSource is the concatenated program the lemmas are checked in: the shipped
// type constructors, the pure unifier whose functions the lemmas name, and the lemmas.
// compiler_types_test.go globs compiler/types/*.quill and does not enter lemmas/.
func unifierLemmasSource(t *testing.T) string {
	t.Helper()
	var parts []string
	for _, path := range []string{
		"compiler/types/types.quill",
		"compiler/types/pure_unifier.quill",
		"compiler/types/lemmas/unifier.quill",
	} {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, string(source))
	}
	return strings.Join(parts, "\n")
}

func checkUnifierLemmas(t *testing.T, source string) []string {
	t.Helper()
	file, parseErrors := syntax.Parse("unifier-lemmas.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse: %v", parseErrors)
	}
	_, diagnostics := checker.Check(file)
	messages := make([]string, len(diagnostics))
	for i, diagnostic := range diagnostics {
		messages[i] = diagnostic.Error()
	}
	return messages
}

// TestUnifierLemmasCheck holds the union-find lemmas to the checker: every lemma is
// proved by unfolding the pure unifier's own functions (design.md#lemmas). The expected
// diagnostics are none.
func TestUnifierLemmasCheck(t *testing.T) {
	if diagnostics := checkUnifierLemmas(t, unifierLemmasSource(t)); len(diagnostics) != 0 {
		t.Fatalf("%d diagnostics:\n%s", len(diagnostics), strings.Join(diagnostics, "\n"))
	}
}

// TestUnifierLemmasRejectAFalseStatement drops the hypothesis of keepsOldLink. The lemma
// is then false for x == a, where the new link replaces the old one, so the checker must
// reject it. This is the control that the proofs above are not vacuous.
func TestUnifierLemmasRejectAFalseStatement(t *testing.T) {
	source := unifierLemmasSource(t)
	const hypothesis = "\n  requires x != a\nkeepsOldLink ="
	if !strings.Contains(source, hypothesis) {
		t.Fatal("keepsOldLink no longer has the hypothesis this test removes")
	}
	mutated := strings.Replace(source, hypothesis, "\nkeepsOldLink =", 1)
	diagnostics := strings.Join(checkUnifierLemmas(t, mutated), "\n")
	if !strings.Contains(diagnostics, "this proof must establish pParent(pJoin(links, a, b), x) == pParent(links, x)") {
		t.Fatalf("the false lemma was accepted; diagnostics:\n%s", diagnostics)
	}
}

// BenchmarkUnifierLemmas measures the check of the whole lemma file, which unfolds the
// pure unifier's functions in every lemma. Run it with -benchmem: unfolding builds new
// syntax trees, and the allocation it adds is the cost this benchmark exists to watch.
func BenchmarkUnifierLemmas(b *testing.B) {
	var parts []string
	for _, path := range []string{
		"compiler/types/types.quill",
		"compiler/types/pure_unifier.quill",
		"compiler/types/lemmas/unifier.quill",
	} {
		source, err := os.ReadFile(path)
		if err != nil {
			b.Fatal(err)
		}
		parts = append(parts, string(source))
	}
	source := strings.Join(parts, "\n")
	b.ReportAllocs()
	for b.Loop() {
		file, parseErrors := syntax.Parse("unifier-lemmas.quill", source)
		if len(parseErrors) != 0 {
			b.Fatalf("parse: %v", parseErrors)
		}
		checker.Check(file)
	}
}

// unifierLemmaRun calls four of the union-find lemmas on a small input, from a main that
// the test appends to the shipped sources.
const unifierLemmaRun = `

main =
  let links = pJoin(pJoin(PNoLinks, 1, 2), 3, 2) in
  let p1 = keepsOldLink(links, 1, 2, 3) in
  let p2 = mergedParent(links, 1, 2) in
  let p3 = mergedNotRoot(links, 1, 2) in
  let p4 = emptyForestRoot(4, 5) in
  ok(pParent(links, 3))
`

// TestUnifierLemmasHoldInACheckedRun builds the lemma program with -checked, and runs lemma
// calls on a union-find input. Each lemma's claim is tested where the lemma returns
// (design.md#lemmas item 6), so a claim that fails at run time fails the run. The program
// has no entry of its own: the main is the test's.
func TestUnifierLemmasHoldInACheckedRun(t *testing.T) {
	runUnifierLemmas(t, true)
}

// TestUnifierLemmasAreErasedInADefaultRun builds the same program without -checked: the
// emitted code calls no lemma, and the run prints the same result (design.md#lemmas item 7).
func TestUnifierLemmasAreErasedInADefaultRun(t *testing.T) {
	runUnifierLemmas(t, false)
}

func runUnifierLemmas(t *testing.T, checked bool) {
	t.Helper()
	source := unifierLemmasSource(t) + unifierLemmaRun
	file, parseErrors := syntax.Parse("unifier-lemmas.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("check: %v", diagnostics)
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	module := emit.EmitModule(program, runtime, emit.Origin{Name: "unifier-lemmas.quill", Source: source}, emit.Options{Checked: checked})
	if len(module.Refused) != 0 {
		t.Fatalf("a build refused: %v", module.Refused)
	}
	called := regexp.MustCompile(`keepsOldLink\(links, 1, 2, 3\)`).MatchString(module.JS)
	if checked {
		if !strings.Contains(module.JS, "keepsOldLink claims") {
			t.Fatal("the checked build does not test keepsOldLink's claim")
		}
		if !called {
			t.Fatal("the checked build erased the call of keepsOldLink")
		}
	} else if called {
		t.Fatal("the default build calls keepsOldLink")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(module.JS), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from "./program.mjs";
const exit = await $run();
const [value, ok] = exit.value();
if (!ok) { console.error(String(exit.cause()[0].name ?? exit.cause()[0])); process.exit(1); }
process.stdout.write(String(value));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "2" {
		t.Fatalf("the run printed %q, want 2", got)
	}
}
