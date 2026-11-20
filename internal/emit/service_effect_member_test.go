package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"testing"
)

// TestServiceMemberReturningEffectIsRun pins that a service member declared to
// return Effect is run at the call, not bound as a value. The layer implements
// the member in Quill, so it answers with a runtime Effect.
func TestServiceMemberReturningEffectIsRun(t *testing.T) {
	program := checkSource(t, "member.quill", `
service adder : { add: int -> Effect<never, never, int> }
service out : { putInt: int -> unit }

adderLayer : Effect<never, never, { adder: { add: int -> Effect<never, never, int> } }>
adderLayer = ok({ adder: { add: x -> ok(x + 1) } })

main = provide { adderLayer } in do {
  v <- adder.add(1),
  out.putInt(v)
}
`)
	src := Emit(program, absRuntime(t))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const lines = [];
const host = new Map([['out', { putInt(n) { lines.push(n); return null; } }]]);
const exit = await $run(host);
const [, ok] = exit.value();
if (!ok) throw new Error('program failed');
process.stdout.write(JSON.stringify(lines));
`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, src)
	}
	var lines []int
	if err := json.Unmarshal(out, &lines); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	if len(lines) != 1 || lines[0] != 2 {
		t.Fatalf("lines = %v, want [2]\n%s", lines, src)
	}
}

// A pub service's default layer lives in the module that declares the service. The
// importer's default table names it, so the emitted importer imports it from there.
func TestImportedServiceDefaultIsBuiltFromItsOwnModule(t *testing.T) {
	dir := emitModules(t, map[string]string{
		"lib.quill": `pub service gauge : { read: unit -> int } default gaugeDefault
pub gaugeDefault : Effect<never, never, { gauge: { read: unit -> int } }>
gaugeDefault = ok({ gauge: { read: ignored -> 7 } })`,
		"app.quill": `import "lib.quill" { gauge }
main = do {
  n <- gauge.read(()),
  ok(n)
}`,
	})
	runner := `import { $run } from './app.js';
const exit = await $run(new Map());
process.stdout.write(JSON.stringify(exit.value()));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := runNode(t, dir)
	if err != nil || output != "[7,true]" {
		t.Fatalf("result = %q, error = %v, want [7,true]", output, err)
	}
}
