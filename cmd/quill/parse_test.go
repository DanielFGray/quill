package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"

	"quill/internal/inspect"
	"quill/internal/modulepath"
	"quill/internal/testutil"
)

// TestEmittedModulesParseUnderNode builds every accepted corpus entry and loads
// each emitted module under node with --check, so a binding name that JavaScript
// reserves in strict-mode modules - `public`, `static`, `yield` and the rest -
// fails as a syntax error here rather than first being met at run time. The
// check is syntax only: node parses the module as an ES module and does not run
// it or resolve its imports.
func TestEmittedModulesParseUnderNode(t *testing.T) {
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range corpusEntries(t) {
		entry := entry
		t.Run(entry, func(t *testing.T) {
			files, err := inspect.LoadFiles(entry)
			if err != nil {
				t.Fatal(err)
			}
			result := inspect.Compile(inspect.Input{Files: files, Runtime: runtime})
			if len(result.Diagnostics) > 0 {
				t.Skipf("rejected, nothing emitted: %v", result.Diagnostics[0].Message)
				return
			}
			outputNames, err := moduleOutputNames(files)
			if err != nil {
				t.Fatal(err)
			}
			outDir := t.TempDir()
			for _, file := range result.Files {
				if file.Emitted == "" {
					continue
				}
				path := filepath.Join(outDir, modulepath.Stem(outputNames[file.Name])+".js")
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				// A .js file needs a package boundary to parse as an ES module.
				if err := os.WriteFile(filepath.Join(filepath.Dir(path), "package.json"), []byte(`{"type":"module"}`), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(file.Emitted), 0o644); err != nil {
					t.Fatal(err)
				}
				out, err := testutil.NodeCommand(nil, "node", "--check", path).CombinedOutput()
				if err != nil {
					t.Errorf("%s: node --check rejected the emitted module:\n%s\n%s", file.Name, out, file.Emitted)
				}
			}
		})
	}
}

// corpusEntries lists every accepted entry the emitter can build: an ACCEPTED
// regress file, or any program file, recursively. A candidate the checker
// rejects is skipped at compile time, not here.
func corpusEntries(t *testing.T) []string {
	t.Helper()
	outcome := regexp.MustCompile(`(?m)^-- outcome: ACCEPTED$`)
	regress, err := filepath.Glob("../../regress/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	var entries []string
	for _, file := range regress {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if outcome.Match(source) {
			entries = append(entries, file)
		}
	}
	err = filepath.WalkDir("../../program", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() && filepath.Ext(path) == ".quill" {
			entries = append(entries, path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(entries)
	return entries
}
