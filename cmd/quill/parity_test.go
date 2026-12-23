package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"quill/internal/inspect"
)

// The wasm entry returns the JSON encoding of inspect.Compile's Result, so this
// test compares the CLI's diagnostics with that encoding, computed natively. It
// does not run the wasm module. playground/src/compiler/wasm-parity.test.ts
// calls the real quillCompile export against fixtures that
// TestWasmParityFixturesMatchNativeCompile keeps current.
func TestCheckJSONDiagnosticsMatchInspectCompile(t *testing.T) {
	entries, err := filepath.Glob("../../regress/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("no regress files found")
	}
	for _, entry := range entries {
		t.Run(filepath.Base(entry), func(t *testing.T) {
			t.Parallel()
			files, err := inspect.LoadFiles(entry)
			if err != nil {
				t.Fatal(err)
			}
			compileJSON, err := json.Marshal(inspect.Compile(inspect.Input{Files: files}))
			if err != nil {
				t.Fatal(err)
			}
			var compiled struct {
				Diagnostics json.RawMessage `json:"diagnostics"`
			}
			if err := json.Unmarshal(compileJSON, &compiled); err != nil {
				t.Fatal(err)
			}

			results, err := check([]string{entry})
			if err != nil {
				t.Fatal(err)
			}
			cliDiagnostics := allDiagnostics(results)
			if string(compiled.Diagnostics) == "[]" {
				if len(cliDiagnostics) != 0 {
					t.Fatalf("CLI reported diagnostics for a clean compile: %+v", cliDiagnostics)
				}
				return
			}
			if len(cliDiagnostics) == 0 {
				t.Fatal("CLI reported no diagnostics for a failing compile")
			}
			cliJSON, err := json.Marshal(cliDiagnostics)
			if err != nil {
				t.Fatal(err)
			}
			if string(cliJSON) != string(compiled.Diagnostics) {
				t.Fatalf("CLI diagnostics differ from inspect.Compile diagnostics:\nCLI:     %s\nCompile: %s", cliJSON, compiled.Diagnostics)
			}
		})
	}
}
