package main

import (
	"path/filepath"
	"testing"

	"quill/internal/inspect"
)

// deterministicRuns is how many times each program is compiled. Go randomises
// map iteration order on every range, so a map-ordered emission shows up as a
// byte difference between two runs of one process; a fixed-point diff of the
// self-hosted compiler's output needs every run to match. Two runs of one entry
// can miss it: a map of two keys ranges in the same order twice half the time.
// The test relies on the corpus instead, where one emission path runs in many
// entries, so each entry pays for one comparison and not two.
const deterministicRuns = 2

// TestEmittedOutputIsDeterministic compiles every regress and program entry
// twice, in plain and checked emission, and compares the emitted JavaScript and
// source maps byte for byte.
func TestEmittedOutputIsDeterministic(t *testing.T) {
	var entries []string
	for _, pattern := range []string{"../../regress/*.quill", "../../program/*/*.quill"} {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, matches...)
	}
	if len(entries) == 0 {
		t.Fatal("no entries found")
	}
	for _, entry := range entries {
		t.Run(entry, func(t *testing.T) {
			t.Parallel()
			files, err := inspect.LoadFiles(entry)
			if err != nil {
				t.Skipf("not a standalone entry: %v", err)
			}
			for _, checked := range []bool{false, true} {
				first := inspect.Compile(inspect.Input{Files: files, Checked: checked})
				if len(first.Diagnostics) > 0 {
					return // rejected programs emit nothing
				}
				for run := 1; run < deterministicRuns; run++ {
					again := inspect.Compile(inspect.Input{Files: files, Checked: checked})
					if len(again.Files) != len(first.Files) {
						t.Fatalf("run %d: %d files, first run %d", run, len(again.Files), len(first.Files))
					}
					for i, f := range first.Files {
						g := again.Files[i]
						if f.Module != g.Module || f.Emitted != g.Emitted || f.SourceMap != g.SourceMap {
							t.Fatalf("checked=%v run %d: module %s differs from the first run", checked, run, f.Module)
						}
					}
				}
			}
		})
	}
}
