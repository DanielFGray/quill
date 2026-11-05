package program_test

import (
	"os"
	"strings"
	"testing"

	"quill/internal/checker"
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
