package emit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMapDataEqualityUnderNode(t *testing.T) {
	program := checkSource(t, "map.quill", `
type Key = | KeyValue { label: string, cell: Ref[int] }
type Names = | DataEqual | MapNew | MapOps
type Out = | Result { before: int, after: int, absent: int, equal: bool, distinct: bool, present: bool, missing: bool, different: bool, ctorEqual: bool }
cell = Ref.new(1)
left = KeyValue { label: "a", cell: cell }
equal = KeyValue { cell: cell, label: "a" }
distinct = KeyValue { label: "a", cell: Ref.new(1) }
table : Map[Key,int] = Map.new(())
held = Ref.new(table)
write = Map.set(Ref.get(held), left, 7)
before = Map.get(table)(equal)(-1)
mutate = Ref.set(cell, 2)
overwrite = Map.set(table)(equal)(9)
reader = Map.get(table)
main = succeed(Result {
  before: before, after: reader(left)(-1), absent: reader(distinct)(-1),
  equal: left == equal, distinct: left == distinct, different: left != distinct,
  present: Map.has(table, equal), missing: Map.has(table, distinct), ctorEqual: DataEqual == DataEqual
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
const [value, ok] = run().value();
if (!ok) throw new Error('map program failed');
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"tag": "Result", "fields": map[string]any{"before": float64(7), "after": float64(9), "absent": float64(-1), "equal": true, "distinct": false, "different": true, "present": true, "missing": false, "ctorEqual": true}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
