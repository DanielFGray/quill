package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuildWritesEachModuleWithItsRuntimeImport(t *testing.T) {
	out := t.TempDir()
	if err := build("../../testdata/j-do-failure.quill", "/rt/index.js", out); err != nil {
		t.Fatal(err)
	}
	js, err := os.ReadFile(filepath.Join(out, "j-do-failure.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(js), `from "/rt/index.js"`) {
		t.Fatalf("the runtime specifier is not the one given:\n%s", js)
	}
	if _, err := os.Stat(filepath.Join(out, "j-do-failure.js.map")); err != nil {
		t.Fatal(err)
	}
}

func TestBuildReportsDiagnosticsWithTheirPosition(t *testing.T) {
	err := build("../../testdata/g-rejected.quill", "rt", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "g-rejected.quill:21:8: S4") {
		t.Fatalf("want the S4 diagnostic at its position, got %v", err)
	}
}
