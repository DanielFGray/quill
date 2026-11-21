package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"reflect"
	"strings"
	"testing"
)

func TestMapDataEqualityUnderNode(t *testing.T) {
	program := checkSource(t, "map.quill", `
type Key = KeyValue { label: string, cell: Ref<int> }
type Names = DataEqual | MapNew | MapOps
type Out = Result { before: int, after: int, absent: int, equal: bool, distinct: bool, present: bool, missing: bool, different: bool, ctorEqual: bool }
cell <- sync(() -> Ref.new(1))
left <- sync(() -> KeyValue { label: "a", cell: cell })
equal <- sync(() -> KeyValue { cell: cell, label: "a" })
distinct <- sync(() -> KeyValue { label: "a", cell: Ref.new(1) })
table : Map<Key,int>
table <- sync(() -> Map.new(()))
held <- sync(() -> Ref.new(table))
write <- sync(() -> Map.set(Ref.get(held), left, 7))
before <- sync(() -> Map.get(table, equal, -1))
mutate <- sync(() -> Ref.set(cell, 2))
overwrite <- sync(() -> Map.set(table, equal, 9))
main = ok(Result {
  before: before, after: Map.get(table, left, -1), absent: Map.get(table, distinct, -1),
  equal: left == equal, distinct: left == distinct, different: left != distinct,
  present: Map.has(table, equal), missing: Map.has(table, distinct), ctorEqual: DataEqual == DataEqual
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('map program failed');
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"before": float64(7), "after": float64(9), "absent": float64(-1), "equal": true, "distinct": false, "different": true, "present": true, "missing": false, "ctorEqual": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Map.remove reports whether the key was there, and Map.values lists the values in the
// order their keys were first inserted. The emitted program calls the runtime's
// MapRemove and MapValues.
func TestMapRemoveAndValuesUnderNode(t *testing.T) {
	program := checkSource(t, "map_remove.quill", `
type Key = KeyValue { label: string }
type Out = Result { removed: bool, again: bool, kept: bool, values: Array<int> }
table : Map<Key,int>
table <- sync(() -> Map.new(()))
a = KeyValue { label: "a" }
b = KeyValue { label: "b" }
c = KeyValue { label: "c" }
fill <- sync(() -> Map.set(table, a, 1))
fill2 <- sync(() -> Map.set(table, b, 2))
fill3 <- sync(() -> Map.set(table, c, 3))
removed <- sync(() -> Map.remove(table, KeyValue { label: "b" }))
again <- sync(() -> Map.remove(table, b))
main = ok(Result { removed: removed, again: again, kept: Map.has(table, c), values: Map.values(table) })
`)
	source := Emit(program, absRuntime(t))
	for _, name := range []string{"$MapRemove", "$MapValues"} {
		if !strings.Contains(source, name) {
			t.Errorf("emitted program does not call %s:\n%s", name, source)
		}
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('map program failed');
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"removed": true, "again": false, "kept": true, "values": []any{float64(1), float64(3)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
