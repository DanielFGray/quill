package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/testutil"
)

// TestSingleTupleMatchArmEmits verifies that a match with a single tuple arm
// emits valid JavaScript (no leading } else {) and executes to the correct value.
func TestSingleTupleMatchArmEmits(t *testing.T) {
	program := checkSource(t, "tuple-single-arm.quill", `
pair : (int, int) = (1, 2)
total : int = match pair {
  (a, b) -> a + b
}
main = ok(total)
`)

	// Verify the emitted JS passes node --check (parses as valid ES module).
	dir := t.TempDir()
	module := filepath.Join(dir, "program.mjs")
	emitted := Emit(program, absRuntime(t))
	if err := os.WriteFile(module, []byte(emitted), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", "--check", module).CombinedOutput()
	if err != nil {
		t.Fatalf("emitted module does not parse as an ES module: %v\n%s\n%s", err, out, emitted)
	}

	// Verify compiled execution returns 3.
	// The main returns ok(int), so the value is a plain int, not an object.
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('emitted program failed');
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err = testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got float64
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("invalid node output %q: %v", out, err)
	}
	if got != 3 {
		t.Fatalf("got %v, want 3", got)
	}
}

// TestSingleTupleMatchArmEmitsNoElseWrapper verifies the emitted JS does not
// contain a leading } else { wrapper for a single-arm tuple match.
func TestSingleTupleMatchArmEmitsNoElseWrapper(t *testing.T) {
	program := checkSource(t, "tuple-single-arm.quill", `
pair : (int, int) = (1, 2)
total : int = match pair {
  (a, b) -> a + b
}
main = ok(total)
`)

	emitted := Emit(program, absRuntime(t))

	// The single arm must not be wrapped in } else {.
	// The body should start directly with the bindings.
	if strings.Contains(emitted, `} else {
    const a = pair[0];`) {
		t.Fatalf("single-arm tuple match emitted invalid leading } else { wrapper:\n%s", emitted)
	}

	// The bindings should appear directly in the IIFE body.
	if !strings.Contains(emitted, `const a = pair[0];`) {
		t.Fatalf("expected binding for a not found in emitted JS:\n%s", emitted)
	}
	if !strings.Contains(emitted, `const b = pair[1];`) {
		t.Fatalf("expected binding for b not found in emitted JS:\n%s", emitted)
	}
}
