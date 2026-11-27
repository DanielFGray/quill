package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/inspect"
	"quill/internal/testutil"
)

// A checked build tests the facts an assumed layer states of its members, as it tests an
// assumed Effect's: the members a provide builds from the layer are guarded, so a false
// result fact fails the run at the call through the provide. Both forms a store module
// writes are covered, a layer constant and a function that returns a layer
// (design.md#checked-run).
func TestCheckedRunGuardsAnAssumedLayer(t *testing.T) {
	requireNode(t)
	dir := t.TempDir()
	sources := map[string]string{
		"store.quill": `import "quill/layer" as Layer

pub fact small(n) = n < 10

pub get : unit -> Effect<never, never, int where n -> small(n)>

pub assume constant : Layer<never, never, Self>
pub constant = Layer.succeed({ get: u -> ok(50) })

pub assume seeded : (seed: int) -> Layer<never, never, Self>
pub seeded = seed -> Layer.effect({ let n = seed * 10; ok({ get: u -> ok(n) }) })
`,
		"app.quill": `import "./store.quill" as Store

pub viaConstant : Effect<never, never, int>
pub viaConstant = provide { Store: Store.constant } in Store.get(())

pub viaSeeded : (seed: int) -> Effect<never, never, int>
pub viaSeeded = seed -> provide { Store: Store.seeded(seed) } in Store.get(())

main = ok(())
`,
	}
	for name, source := range sources {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := build(filepath.Join(dir, "app.quill"), inspect.Input{Runtime: runtime, Checked: true}, out); err != nil {
		t.Fatal(err)
	}
	probe := `import { Run } from ` + mustJSON(t, runtime) + `;
import { viaConstant, viaSeeded } from "./app.js";
const outcome = async (effect) => {
  const exit = await Run(effect, new Map());
  if (exit.isSuccess()) return "ok";
  const [cause] = exit.cause();
  return cause.isDefect() ? cause.defect()[0].name + ": " + cause.defect()[0].message : "failed";
};
console.log(JSON.stringify([await outcome(viaConstant), await outcome(viaSeeded(5)), await outcome(viaSeeded(0))]));
`
	writeDriveModule(t, out)
	if err := os.WriteFile(filepath.Join(out, "probe.mjs"), []byte(probe), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "probe.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	var got []string
	if err := json.Unmarshal(stdout, &got); err != nil {
		t.Fatalf("probe output %q: %v", stdout, err)
	}
	want := []string{
		"RefinementViolation: constant was assumed to return a value with small(n); result 50",
		"RefinementViolation: seeded was assumed to return a value with small(n); result 50",
		"ok",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("guarded layer calls:\ngot  %q\nwant %q", got, want)
	}
}
