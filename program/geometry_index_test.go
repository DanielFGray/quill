package program_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

func TestGeometryArrayAtKernelRuns(t *testing.T) {
	source, err := os.ReadFile("geometry/index.quill")
	if err != nil {
		t.Fatal(err)
	}
	file, diagnostics := syntax.Parse("geometry/index.quill", string(source))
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
if (!ok) throw new Error('geometry array kernel failed');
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
	var got float64
	if err := json.Unmarshal(output, &got); err != nil {
		t.Fatalf("decode result %q: %v", output, err)
	}
	if got != 15 {
		t.Fatalf("kernel returned %v, want 15", got)
	}
}
