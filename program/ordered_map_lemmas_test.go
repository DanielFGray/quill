package program_test

import (
	"testing"

	"quill/internal/inspect"
	"quill/internal/modulepath"
)

// TestOrderedMapLemmasCheck checks the proofs about stdlib/ordered_map.quill.
// ordered_map_laws.quill imports each headline law, so one check covers every
// lemma file the laws rest on. The files import each other and the standard
// library, so they load with their imports as `quill check` loads them.
func TestOrderedMapLemmasCheck(t *testing.T) {
	parsed, err := modulepath.Load("compiler/types/lemmas/ordered_map_laws.quill")
	if err != nil {
		t.Fatal(err)
	}
	files := make([]inspect.SourceFile, len(parsed))
	for i, file := range parsed {
		files[i] = inspect.SourceFile{Name: file.Name, Source: file.Source}
	}
	result := inspect.Compile(inspect.Input{Files: files})
	if len(result.Diagnostics) != 0 {
		t.Fatalf("%d diagnostics:\n%s", len(result.Diagnostics), inspect.Render(result.Diagnostics, files))
	}
}
