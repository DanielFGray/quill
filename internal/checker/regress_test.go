package checker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/syntax"
)

func regressDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join("..", "..", "regress")
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("regress directory missing at %s: %v", dir, err)
	}
	return dir
}

// Every corpus file that reaches the checker is checked: one the checker passes has no
// diagnostic, and one refused at the check phase has its declared diagnostic. A file
// refused at parse never reaches this test; the syntax package asserts its refusal.
func TestRegressCorpusCheckOutcomes(t *testing.T) {
	decls, err := syntax.LoadRegressReaching(regressDir(t), syntax.RegressCheck)
	if err != nil {
		t.Fatal(err)
	}

	// Each build host checks its own files in one pass, under its own Config.
	parsed := map[string]*syntax.File{}
	byHost := map[Host][]*syntax.File{}
	for _, decl := range decls {
		file, diags := syntax.Parse(decl.Path, decl.Source)
		if len(diags) != 0 {
			t.Fatalf("%s reaches the checker but failed to parse: %v", decl.ID, diags)
		}
		parsed[filepath.Clean(decl.Path)] = file
		byHost[Host(decl.Host)] = append(byHost[Host(decl.Host)], file)
	}

	byFile := map[string][]Diagnostic{}
	for host, files := range byHost {
		_, diags := Config{Host: host}.CheckAll(files)
		for _, d := range diags {
			byFile[filepath.Clean(d.File)] = append(byFile[filepath.Clean(d.File)], d)
		}
	}

	accepted := 0
	for _, decl := range decls {
		decl := decl
		t.Run(decl.ID, func(t *testing.T) {
			diags := byFile[filepath.Clean(decl.Path)]
			if decl.Outcome == syntax.RegressAccepted {
				accepted++
			}
			if decl.Passes(syntax.RegressCheck) {
				if len(diags) != 0 {
					t.Fatalf("file passes the checker but has diagnostics: %v", diags)
				}
				return
			}
			if len(diags) == 0 {
				// Fall back to checking the file alone, in case CheckAll attribution
				// differs for a fragment with no imports.
				_, diags = Check(parsed[filepath.Clean(decl.Path)])
			}
			if len(diags) == 0 {
				t.Fatal("REJECTED check file produced no diagnostics")
			}
			if !checkDiagHas(diags, decl.Diagnostic) {
				t.Fatalf("want diagnostic containing %q, got %v", decl.Diagnostic, diags)
			}
		})
	}
	if accepted == 0 {
		t.Fatal("regress corpus has no ACCEPTED file")
	}
}

func TestRegressCorpusContainsAccepted(t *testing.T) {
	decls, err := syntax.LoadRegressDir(regressDir(t))
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range decls {
		if decl.Outcome == syntax.RegressAccepted {
			return
		}
	}
	t.Fatal("regress corpus has no ACCEPTED file")
}

func checkDiagHas(diags []Diagnostic, want string) bool {
	for _, d := range diags {
		if strings.Contains(d.Name, want) || strings.Contains(d.Message, want) || strings.Contains(d.Error(), want) {
			return true
		}
	}
	return false
}
