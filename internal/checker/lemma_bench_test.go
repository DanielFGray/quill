package checker

import (
	"path/filepath"
	"testing"

	"quill/internal/syntax"
)

// BenchmarkCheckLemmaFiles checks the proof-heavy ordered-map lemma files, which
// are almost all of the corpus's checking cost (proof unfolding dominates them).
// Run it with -benchmem: the checker is allocation-bound, so allocated bytes
// predict garbage-collection cost.
func BenchmarkCheckLemmaFiles(b *testing.B) {
	_, accepted, err := enumerateCorpus(&testing.T{})
	if err != nil {
		b.Fatal(err)
	}
	var roots []*syntax.File
	for _, file := range accepted {
		switch filepath.Base(file.Name) {
		case "ordered_map_laws.quill", "ordered_map_remove.quill", "ordered_map_avl_remove.quill", "ordered_map_lookup.quill", "ordered_map_insert.quill":
			roots = append(roots, file)
		}
	}
	if len(roots) != 5 {
		b.Fatalf("found %d lemma files, want 5", len(roots))
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, root := range roots {
			if _, diagnostics := CheckAllCached(&ModuleCache{}, enumerateDependencies(root, accepted)); len(diagnostics) != 0 {
				b.Fatalf("%s: %d diagnostics", root.Name, len(diagnostics))
			}
		}
	}
}
