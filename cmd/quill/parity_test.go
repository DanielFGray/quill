package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"quill/internal/inspect"
)

// The wasm entry returns the JSON encoding of inspect.Compile's Result, so this
// test compares the CLI's diagnostics with that encoding, computed natively. It
// does not run the wasm module, and no test here calls the quillCompile export.
// playground/src/compiler/contract.test.ts decodes a hand-written sample of the
// response schema; it does not call the real export.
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
			files, err := withImports(entry)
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

			cliErr := check([]string{entry}, true)
			if string(compiled.Diagnostics) == "[]" {
				if cliErr != nil {
					t.Fatalf("CLI reported diagnostics for a clean compile: %v", cliErr)
				}
				return
			}
			if cliErr == nil {
				t.Fatal("CLI reported no diagnostics for a failing compile")
			}
			var cliJSON []byte
			cliJSON = []byte(cliErr.Error())
			if string(cliJSON) != string(compiled.Diagnostics) {
				t.Fatalf("CLI diagnostics differ from inspect.Compile diagnostics:\nCLI:     %s\nCompile: %s", cliJSON, compiled.Diagnostics)
			}
		})
	}
}
