package emit

import (
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"strings"
	"testing"
)

// TestEffectDescriptionsInValuePositionsUnderNode reads the value-position
// regression the way a host does: every Effect-typed value in a value position
// is stored and used, and selecting it twice runs the description twice. Under
// design.md#type-directed-emission an Effect value is a plain value, so nothing lifts it early.
func TestEffectDescriptionsInValuePositionsUnderNode(t *testing.T) {
	program := checkFile(t, "../../regress/effect-value-positions.quill")
	dir := t.TempDir()
	source := Emit(program, absRuntime(t))
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := `import { $run } from "./program.mjs";
let reads = 0;
const events = [];
const host = new Map([
 ["left", { find() { reads++; events.push("read:" + reads); return reads; } }],
 ["observer", { snapshot(label) { events.push(label + ":" + reads); return null; } }]
]);
const exit = await $run(host);
const [, ok] = exit.value();
if (!ok) { const [cause] = exit.cause(); console.error(cause.toString(), JSON.stringify(events)); process.exit(1); }
console.log(JSON.stringify(events));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, output, source)
	}
	want := `["ready:0","read:1","read:2","read:3","read:4","read:5","read:6","read:7","read:8","read:9","read:10","done:10"]`
	if got := strings.TrimSpace(string(output)); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

// A pure binding is a plain JavaScript value and an Effect-typed binding is an
// Effect description. That is the shape a JS consumer sees when it imports an
// emitted module, and it is what design.md#plain-js-for-pure-code fixes: before, every binding carried a
// program property, so a consumer could not tell a value from an Effect.
func TestPureBindingIsAPlainValueAndAnEffectBindingIsNot(t *testing.T) {
	program := checkSource(t, "shapes.quill", `
pure = "a plain string"
number = 42
lambda = x -> x + 1
described = ok(1)
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "probe.mjs")
	probe := `import * as m from "./program.mjs";
import { IsEffect } from "file://` + absRuntime(t) + `";
const shape = (name) => {
  const value = m[name];
  const isEffect = IsEffect(value);
  console.log(name + ":" + (isEffect ? "effect" : "value"));
};
for (const name of ["pure", "number", "lambda", "described"]) shape(name);
`
	if err := os.WriteFile(runner, []byte(probe), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := "pure:value\nnumber:value\nlambda:value\ndescribed:effect\n"
	if string(out) != want {
		t.Fatalf("binding shapes = %q, want %q", out, want)
	}
}

// An unannotated generic carries an Effect description through unchanged: the
// case this pins is a generic function running the description it was handed
// one level too early, so the host read never reached its do step.
func TestGenericFunctionsCarryAnEffectUnchanged(t *testing.T) {
	program := checkFile(t, "../../regress/emit-effect-through-generic.quill")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	script := `import { $run } from "./program.mjs";
const lines = [];
const host = new Map([
  ["console", { log(s) { lines.push(s); return null; } }],
  ["reader", { read() { lines.push("read"); return 5; } }],
]);
const [value, ok] = (await $run(host)).value();
if (!ok) throw new Error("program failed: " + String((await $run(host)).cause()[0]));
process.stdout.write(JSON.stringify([value, lines]));`
	if err := os.WriteFile(runner, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	// The descriptions pass through unchanged: "start" runs first, the reader's
	// description runs exactly when its own step runs (once), and ok(7)
	// runs last. A generic that lifted and ran its argument would read the host
	// before "start" and run ok(7) twice.
	want := `[{"got":0},["start","read"]]`
	if strings.TrimSpace(string(out)) != want {
		t.Fatalf("result = %s, want %s", strings.TrimSpace(string(out)), want)
	}
}
