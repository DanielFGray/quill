package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/syntax"
)

// The shipped examples define the checker boundary: nine fragments/programs
// must infer successfully, while each intentionally invalid example has its
// own named semantic diagnostic.
func TestExampleCorpus(t *testing.T) {
	files, err := filepath.Glob("../../examples/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range files {
		t.Run(filepath.Base(path), func(t *testing.T) {
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			parsed, parseErrors := syntax.Parse(path, string(source))
			if len(parseErrors) > 0 {
				t.Fatalf("parse errors: %v", parseErrors)
			}
			_, diagnostics := Check(parsed)
			base := filepath.Base(path)
			if base == "g-rejected.quill" {
				if !hasDiagnostic(diagnostics, "main", "S4") {
					t.Fatalf("expected main boundary diagnostic, got %v", diagnostics)
				}
				return
			}
			if base == "h-non-exhaustive-match.quill" {
				if !hasDiagnostic(diagnostics, "Rect", "non-exhaustive") {
					t.Fatalf("expected missing Rect diagnostic, got %v", diagnostics)
				}
				return
			}
			if len(diagnostics) > 0 {
				t.Fatalf("unexpected diagnostics: %v", diagnostics)
			}
		})
	}
}

func hasDiagnostic(ds []Diagnostic, name, part string) bool {
	for _, d := range ds {
		if d.Name == name && strings.Contains(d.Message, part) {
			return true
		}
	}
	return false
}
