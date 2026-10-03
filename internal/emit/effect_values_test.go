package emit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEffectDescriptionsInValuePositionsUnderNode(t *testing.T) {
	program := checkFile(t, "../../regress/effect-value-positions.quill")
	dir := t.TempDir()
	source := Emit(program, absRuntime(t))
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := `import { run } from "./program.mjs";
let reads = 0;
const events = [];
const host = new Map([
 ["left", { find() { reads++; events.push("read:" + reads); return reads; } }],
 ["observer", { snapshot(label) { events.push(label + ":" + reads); return null; } }]
]);
const exit = run(host);
const [, ok] = exit.value();
if (!ok) { const [cause] = exit.cause(); console.error(cause.toString(), JSON.stringify(events)); process.exit(1); }
console.log(JSON.stringify(events));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, output, source)
	}
	want := `["ready:0","read:1","read:2","read:3","read:4","read:5","read:6","read:7","read:8","read:9","read:10","done:10"]`
	if got := strings.TrimSpace(string(output)); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
