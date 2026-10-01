package syntax_test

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

func TestRegressCorpusParseOutcomes(t *testing.T) {
	decls, err := syntax.LoadRegressDir(regressDir(t))
	if err != nil {
		t.Fatal(err)
	}
	accepted := 0
	for _, decl := range decls {
		decl := decl
		t.Run(decl.ID, func(t *testing.T) {
			file, diags := syntax.Parse(decl.Path, decl.Source)
			switch decl.Outcome {
			case syntax.RegressAccepted:
				accepted++
				if len(diags) != 0 {
					t.Fatalf("ACCEPTED file failed to parse: %v", diags)
				}
				if file == nil {
					t.Fatal("ACCEPTED file produced a nil AST")
				}
			case syntax.RegressRejected:
				if decl.Phase == syntax.RegressParse {
					if len(diags) == 0 {
						t.Fatalf("REJECTED parse file was accepted")
					}
					if !parseDiagHas(diags, decl.Diagnostic) {
						t.Fatalf("want diagnostic containing %q, got %v", decl.Diagnostic, diags)
					}
					return
				}
				if len(diags) != 0 {
					t.Fatalf("REJECTED check file must parse, got %v", diags)
				}
			}
		})
	}
	if accepted == 0 {
		t.Fatal("regress corpus has no ACCEPTED file; open bugs would stop being pinned")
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

func TestParseRegressHeaderRequiresOutcome(t *testing.T) {
	_, err := syntax.ParseRegressHeader("-- feature: x\n-- role: must-compile\nx = 1\n")
	if err == nil {
		t.Fatal("expected error for missing outcome")
	}
}

func parseDiagHas(diags []syntax.Diagnostic, want string) bool {
	for _, d := range diags {
		if strings.Contains(d.Production, want) || strings.Contains(d.Message, want) || strings.Contains(d.Error(), want) {
			return true
		}
	}
	return false
}
