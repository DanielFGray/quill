package main

import (
	"path/filepath"
	"quill/internal/inspect"
	"slices"
	"strings"
	"testing"
)

// A file the entry imports can have a syntax error. Gathering keeps that file, so
// the compiler reports the parse diagnostic under the imported file's own name, from
// both commands. The entry itself is well formed, so the diagnostic is the only one.
func TestImportedFileParseErrorIsReportedByCheckAndBuild(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "lib.quill"), "pub value = 1 +\n")
	entry := filepath.Join(src, "entry.quill")
	writeFixture(t, entry, "import \"lib.quill\" { value }\n\nmain = ok(value)\n")
	wantAt := filepath.Join(src, "lib.quill") + ":2:1"

	results, checkErr := check([]string{entry})
	if checkErr != nil {
		t.Fatal(checkErr)
	}
	if len(allDiagnostics(results)) == 0 {
		t.Fatal("check accepted a program whose import does not parse")
	}
	requireDiagnostic(t, results, "lib.quill", 2, 1, "")

	buildErr := build(entry, inspect.Input{Runtime: "./runtime.js"}, t.TempDir())
	if buildErr == nil {
		t.Fatal("build accepted a program whose import does not parse")
	}
	if !strings.Contains(buildErr.Error(), wantAt) {
		t.Fatalf("build did not report the parse error at %s:\n%v", wantAt, buildErr)
	}
}

// Gathering is depth-first: the entry's imports are followed in declaration order,
// each with its own imports before the next. The diagnostics of several broken
// files come out in that order, so `quill check` output does not depend on how the
// loader walks the graph. Here main imports a, which imports c, then b.
func TestCheckReportsBrokenImportsDepthFirst(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), "import \"c.quill\" { z }\n\npub x = 1 +\n")
	writeFixture(t, filepath.Join(src, "b.quill"), "pub y = 1 +\n")
	writeFixture(t, filepath.Join(src, "c.quill"), "pub z = 1 +\n")
	entry := filepath.Join(src, "main.quill")
	writeFixture(t, entry, "import \"a.quill\" { x }\nimport \"b.quill\" { y }\n\nmain = ok(x)\n")

	results, err := check([]string{entry})
	if err != nil {
		t.Fatal(err)
	}
	var order []string
	for _, d := range allDiagnostics(results) {
		order = append(order, filepath.Base(d.File))
	}
	if want := []string{"a.quill", "c.quill", "b.quill"}; !slices.Equal(order, want) {
		t.Fatalf("diagnostics in files %v, want depth-first order %v", order, want)
	}
}
