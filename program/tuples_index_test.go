package program_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

// TestTuplesRun runs the door-lock program: a match on (state, key) pairs, a
// tuple-typed swap, and structural equality, compiled to JavaScript and run
// under node. It pins the emitted behaviour, not just that the program checks.
func TestTuplesRun(t *testing.T) {
	source, err := os.ReadFile("tuples/index.quill")
	if err != nil {
		t.Fatal(err)
	}
	file, diagnostics := syntax.Parse("tuples/index.quill", string(source))
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	program, checkDiagnostics := checker.Check(file)
	if len(checkDiagnostics) != 0 {
		t.Fatalf("check: %v", checkDiagnostics)
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	module := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(module, []byte(emit.Emit(program, runtime)), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('tuple program failed');
process.stdout.write(JSON.stringify(value));
`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	want := `{"locked":"Closed","same":true,"swapped":["two",2],"unlocked":"Open"}`
	if string(output) != want {
		t.Fatalf("run returned %q, want %q", output, want)
	}
}
