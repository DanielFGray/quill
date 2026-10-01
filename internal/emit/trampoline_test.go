package emit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestTrampolinePreservesEffectOrder pins that routing pure calls through the
// FlatMap trampoline does not reorder host effects around them. A trampoline
// that reorders effects is a different program, not an optimisation.
func TestTrampolinePreservesEffectOrder(t *testing.T) {
	program := checkSource(t, "order.quill", `
let rec bump = n -> match n == 0 {
  true -> 0,
  false -> bump(n - 1)
}
main = do {
  printLine("a"),
  succeed(bump(50)),
  printLine("b"),
  succeed(bump(50)),
  printLine("c")
}
foreign printLine : string -> { out: printLine: string -> unit }
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, "FlatMap") || !strings.Contains(src, "$app") {
		t.Fatalf("pure recursion must take the trampoline path:\n%s", src)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
const lines = [];
const host = new Map([['out', { printLine(s) { lines.push(s); return null; } }]]);
const exit = run(host);
const [value, ok] = exit.value();
if (!ok) throw new Error('effect order program failed');
process.stdout.write(JSON.stringify(lines));
`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var lines []string
	if err := json.Unmarshal(out, &lines); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	want := []string{"a", "b", "c"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %#v, want %#v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines = %#v, want %#v", lines, want)
		}
	}
}

// TestTrampolineIsActuallyTaken is the negative control. Plain non-tail descent
// overflowed at depth 3211 before this emit change. Depth 5000 with pending work
// after the recursive call (go(n-1) + 1) must complete and return 5000. A
// direct-call emit would RangeError; completion proves the trampoline is taken.
// The emitted body must also contain FlatMap/$app (arranged so a source that
// only named FlatMap in a comment would not satisfy the run assertion).
func TestTrampolineIsActuallyTaken(t *testing.T) {
	program := checkSource(t, "depth.quill", `
let rec go = n -> match n == 0 {
  true -> 0,
  false -> go(n - 1) + 1
}
main = succeed(go(5000))
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, "FlatMap") || !strings.Contains(src, "$app") {
		t.Fatalf("expected trampoline emit, got:\n%s", src)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
function measureStack() {
  let frames = 0;
  for (const line of new Error().stack.split('\n')) {
    if (/^\s+at /.test(line)) frames++;
  }
  return frames;
}
const exit = run();
const [value, ok] = exit.value();
if (!ok) throw new Error('depth program failed');
process.stdout.write(JSON.stringify({ value, frames: measureStack() }));
`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, src)
	}
	var got struct {
		Value  int `json:"value"`
		Frames int `json:"frames"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if got.Value != 5000 {
		t.Fatalf("go(5000) = %d, want 5000", got.Value)
	}
	// After Run returns, frames are the harness baseline. Recorded for the report;
	// the RangeError-or-5000 assertion is the negative control against direct calls.
	t.Logf("non-tail pure go(5000)=%d; post-run frames=%d", got.Value, got.Frames)
}
