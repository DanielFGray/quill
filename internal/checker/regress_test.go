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

func TestRegressCorpusCheckOutcomes(t *testing.T) {
	decls, err := syntax.LoadRegressDir(regressDir(t))
	if err != nil {
		t.Fatal(err)
	}

	parsed := map[string]*syntax.File{}
	var all []*syntax.File
	for _, decl := range decls {
		if decl.Outcome == syntax.RegressRejected && decl.Phase == syntax.RegressParse {
			continue
		}
		file, diags := syntax.Parse(decl.Path, decl.Source)
		if len(diags) != 0 {
			if decl.Outcome == syntax.RegressAccepted {
				t.Fatalf("%s: ACCEPTED file failed to parse: %v", decl.ID, diags)
			}
			continue
		}
		parsed[filepath.Clean(decl.Path)] = file
		all = append(all, file)
	}

	_, allDiags := CheckAll(all)
	byFile := map[string][]Diagnostic{}
	for _, d := range allDiags {
		byFile[filepath.Clean(d.File)] = append(byFile[filepath.Clean(d.File)], d)
	}

	accepted := 0
	for _, decl := range decls {
		decl := decl
		t.Run(decl.ID, func(t *testing.T) {
			switch decl.Outcome {
			case syntax.RegressAccepted:
				accepted++
				diags := byFile[filepath.Clean(decl.Path)]
				if len(diags) != 0 {
					t.Fatalf("ACCEPTED file has diagnostics: %v", diags)
				}
			case syntax.RegressRejected:
				if decl.Phase == syntax.RegressParse {
					_, diags := syntax.Parse(decl.Path, decl.Source)
					if len(diags) == 0 {
						t.Fatal("REJECTED parse file was accepted by the parser")
					}
					if !parseDiagHas(diags, decl.Diagnostic) {
						t.Fatalf("want parse diagnostic containing %q, got %v", decl.Diagnostic, diags)
					}
					return
				}
				diags := byFile[filepath.Clean(decl.Path)]
				if len(diags) == 0 {
					// Fall back to checking the file alone, in case CheckAll
					// attribution differs for a fragment with no imports. A file that
					// does not parse was never added to `parsed`, and Check(nil) panics,
					// which would take the whole corpus run with it instead of naming
					// the one malformed file.
					alone := parsed[filepath.Clean(decl.Path)]
					if alone == nil {
						t.Fatalf("%s declares phase check but does not parse, so it has no checked form: the corpus file is malformed", decl.ID)
					}
					_, diags = Check(alone)
				}
				if len(diags) == 0 {
					t.Fatal("REJECTED check file produced no diagnostics")
				}
				if !checkDiagHas(diags, decl.Diagnostic) {
					t.Fatalf("want diagnostic containing %q, got %v", decl.Diagnostic, diags)
				}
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

func parseDiagHas(diags []syntax.Diagnostic, want string) bool {
	for _, d := range diags {
		if strings.Contains(d.Production, want) || strings.Contains(d.Message, want) || strings.Contains(d.Error(), want) {
			return true
		}
	}
	return false
}

func checkDiagHas(diags []Diagnostic, want string) bool {
	for _, d := range diags {
		if strings.Contains(d.Name, want) || strings.Contains(d.Message, want) || strings.Contains(d.Error(), want) {
			return true
		}
	}
	return false
}
