package program_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// Every Quill file under geometry/ must parse with zero diagnostics. That is the
// gate for this slice: there is no checker yet, and type-correctness is not claimed.
func TestGeometrySourcesParse(t *testing.T) {
	paths, err := filepath.Glob("geometry/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no program/geometry/*.quill files; the port is missing")
	}
	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(path)
		_, diagnostics := syntax.Parse(name, string(source))
		if len(diagnostics) != 0 {
			var b strings.Builder
			for _, d := range diagnostics {
				b.WriteString(d.Error())
				b.WriteByte('\n')
			}
			t.Fatalf("%s: %d diagnostics:\n%s", name, len(diagnostics), b.String())
		}
	}
}

func TestGeometrySourcesCheck(t *testing.T) {
	paths, err := filepath.Glob("geometry/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, parseDiagnostics := syntax.Parse(path, string(source))
		if len(parseDiagnostics) != 0 {
			t.Fatalf("%s: parser returned diagnostics: %v", path, parseDiagnostics)
		}
		_, diagnostics := checker.Check(file)
		if len(diagnostics) != 0 {
			var b strings.Builder
			for _, d := range diagnostics {
				b.WriteString(d.Error())
				b.WriteByte('\n')
			}
			t.Errorf("%s: %d checker diagnostics:\n%s", filepath.Base(path), len(diagnostics), b.String())
		}
	}
}
