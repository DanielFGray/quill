package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenerateRefusesMissingExample(t *testing.T) {
	root := t.TempDir()
	regress := filepath.Join(root, "regress")
	if err := os.MkdirAll(regress, 0o755); err != nil {
		t.Fatal(err)
	}
	src := strings.Join([]string{
		"-- quill-regress",
		"-- id: sample",
		"-- outcome: REJECTED",
		"-- phase: parse",
		"-- diagnostic: P44 Atom",
		"-- feature: boolean-literals",
		"-- role: known-defect",
		"x = true",
		"",
	}, "\n")
	if err := os.WriteFile(filepath.Join(regress, "sample.quill"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}

	examples := map[string]string{
		"boolean-literals": "examples/does-not-exist.quill",
	}
	_, err := generate(root, "regress", examples)
	if err == nil {
		t.Fatal("generator accepted a tree with a missing example file")
	}
	if !strings.Contains(err.Error(), "refusing") || !strings.Contains(err.Error(), "does-not-exist.quill") {
		t.Fatalf("want refusal naming the missing example, got %v", err)
	}
}

func TestGenerateEmitsStableTable(t *testing.T) {
	root := repoRoot(t)
	first, err := generate(root, "regress", featureExample)
	if err != nil {
		t.Fatal(err)
	}
	second, err := generate(root, "regress", featureExample)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatal("regenerating the feature table produced a diff with nothing changed")
	}
	if !strings.Contains(first, "| feature | example that must compile | must be rejected | known defects |") {
		t.Fatalf("table header missing from:\n%s", first)
	}
	if !strings.Contains(first, "grammar-paren-fn-arg.quill") {
		t.Fatal("known defect grammar-paren-fn-arg missing from table")
	}
	onDisk, err := os.ReadFile(filepath.Join(root, "doc", "features.md"))
	if err != nil {
		t.Fatalf("doc/features.md missing; run go run ./cmd/quill-features -o doc/features.md: %v", err)
	}
	if string(onDisk) != first {
		t.Fatal("doc/features.md is stale; run go run ./cmd/quill-features -o doc/features.md")
	}
}

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Clean(filepath.Join(wd, "..", ".."))
	if _, err := os.Stat(filepath.Join(root, "regress")); err != nil {
		t.Fatalf("regress not found from %s: %v", wd, err)
	}
	return root
}
