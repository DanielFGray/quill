package inspect

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEveryPlaygroundExampleCompilesWithoutDiagnostics(t *testing.T) {
	entries, err := filepath.Glob(filepath.Join("..", "..", "examples", "*", "main.quill"))
	if err != nil || len(entries) == 0 {
		t.Fatalf("playground examples: %v %v", entries, err)
	}
	// These examples teach the two checker diagnostics displayed by the Playground.
	expectedRejections := map[string]string{
		"rejected-main":  "S4",
		"rejected-match": "non-exhaustive match",
	}
	for _, entry := range entries {
		directory := filepath.Dir(entry)
		name := filepath.Base(directory)
		t.Run(name, func(t *testing.T) {
			paths, err := filepath.Glob(filepath.Join(directory, "*.quill"))
			if err != nil {
				t.Fatal(err)
			}
			files := make([]SourceFile, 0, len(paths))
			for _, path := range paths {
				source, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				files = append(files, SourceFile{
					Name:   filepath.Base(path),
					Source: string(source),
				})
			}
			result := Compile(Input{Files: files, Runtime: "./rt.js"})
			wantDiagnostic := expectedRejections[name]
			if wantDiagnostic == "" && len(result.Diagnostics) != 0 {
				t.Fatalf("Playground compilation produced diagnostics: %+v", result.Diagnostics)
			}
			if wantDiagnostic != "" && (len(result.Diagnostics) != 1 || !strings.Contains(result.Diagnostics[0].Message, wantDiagnostic)) {
				t.Fatalf("Playground compilation diagnostics = %+v, want one containing %q", result.Diagnostics, wantDiagnostic)
			}
		})
	}
}
