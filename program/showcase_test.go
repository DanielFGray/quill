package program_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

// TestShowcase builds every program/showcase/*.quill file and holds it to the
// status its first line declares, which is one of
//
//	-- showcase: compiles
//	-- showcase: rejects <diagnostic substring>
//	-- showcase: blocked
//
// The declaration is the source of truth in both directions: a `compiles` file
// that stops building is a regression, and a `blocked` file that starts building
// is progress the status line must record. A `rejects` file fails unless some
// diagnostic contains its declared substring.
func TestShowcase(t *testing.T) {
	files, err := filepath.Glob("showcase/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	var failures []string
	for _, path := range files {
		name := filepath.Base(path)
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		declared, err := parseShowcaseStatus(string(source))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		diagnostics := buildShowcase(name, string(source))
		t.Logf("%s: declared %s, actual %s", name, declared, describeActual(diagnostics))
		if message := declared.mismatch(diagnostics); message != "" {
			failures = append(failures, fmt.Sprintf("%s: %s", name, message))
		}
	}
	if len(failures) > 0 {
		t.Fatalf("showcase status mismatch:\n%s", strings.Join(failures, "\n"))
	}
}

// showcaseStatus is the directive a file's first line declares.
type showcaseStatus struct {
	kind   string // "compiles", "rejects", or "blocked"
	substr string // the diagnostic substring a "rejects" file must produce
}

func (s showcaseStatus) String() string {
	if s.kind == "rejects" {
		return "rejects " + strconv.Quote(s.substr)
	}
	return s.kind
}

// mismatch returns a description of how the built file differs from its declared
// status, or "" when the two agree.
func (s showcaseStatus) mismatch(diagnostics []string) string {
	switch s.kind {
	case "compiles":
		if len(diagnostics) != 0 {
			return "declared compiles but stopped building: " + strings.Join(diagnostics, "; ")
		}
	case "rejects":
		if len(diagnostics) == 0 {
			return "declared rejects " + strconv.Quote(s.substr) + " but compiled"
		}
		for _, diagnostic := range diagnostics {
			if strings.Contains(diagnostic, s.substr) {
				return ""
			}
		}
		return "declared rejects " + strconv.Quote(s.substr) + " but no diagnostic contains it"
	case "blocked":
		if len(diagnostics) == 0 {
			return "now compiles: change the status line to compiles"
		}
	}
	return ""
}

// parseShowcaseStatus reads the status a file's first line declares.
func parseShowcaseStatus(source string) (showcaseStatus, error) {
	first, _, _ := strings.Cut(source, "\n")
	first = strings.TrimSpace(first)
	const prefix = "-- showcase:"
	if !strings.HasPrefix(first, prefix) {
		return showcaseStatus{}, fmt.Errorf("first line %q does not declare a showcase status", first)
	}
	rest := strings.TrimSpace(strings.TrimPrefix(first, prefix))
	switch {
	case rest == "compiles":
		return showcaseStatus{kind: "compiles"}, nil
	case rest == "blocked":
		return showcaseStatus{kind: "blocked"}, nil
	case strings.HasPrefix(rest, "rejects "):
		return showcaseStatus{kind: "rejects", substr: strings.TrimSpace(strings.TrimPrefix(rest, "rejects "))}, nil
	default:
		return showcaseStatus{}, fmt.Errorf("first line %q has an unknown showcase status", first)
	}
}

// buildShowcase runs the full build entry — parse, check, emit — on one file and
// returns the diagnostics that stopped it, or nil when it built cleanly.
func buildShowcase(name, source string) []string {
	file, parseDiagnostics := syntax.Parse(name, source)
	if len(parseDiagnostics) != 0 {
		messages := make([]string, 0, len(parseDiagnostics))
		for _, diagnostic := range parseDiagnostics {
			messages = append(messages, diagnostic.Error())
		}
		return messages
	}
	program, checkDiagnostics := checker.Check(file)
	if len(checkDiagnostics) != 0 {
		messages := make([]string, 0, len(checkDiagnostics))
		for _, diagnostic := range checkDiagnostics {
			messages = append(messages, diagnostic.Error())
		}
		return messages
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		return []string{err.Error()}
	}
	_ = emit.Emit(program, runtime)
	return nil
}

func describeActual(diagnostics []string) string {
	if len(diagnostics) == 0 {
		return "compiles"
	}
	return "does not build"
}
