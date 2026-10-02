package emit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// List.fold compiles to a loop, so folding a list far longer than the native
// stack allows must finish. The accumulator and element types differ in the
// second fold, which a monomorphic builtin would reject.
func TestListFoldUnderNode(t *testing.T) {
	program := checkSource(t, "list.quill", `
type Out = | Result { sum: int, joined: string, count: int, empty: int, mapped: int, long: int }
small = Cons { head: 1, tail: Cons { head: 2, tail: Cons { head: 3, tail: Nil } } }
let rec build = n -> acc -> match n == 0 { true -> acc, false -> build(n - 1, Cons { head: n, tail: acc }) }
long = build(200000, Nil)
add = a -> x -> a + x
reverse = List.fold(acc -> x -> Cons { head: x, tail: acc }, Nil)
main = succeed(Result {
  sum: List.fold(add, 0, small),
  joined: List.fold(a -> x -> a ++ "-", "", small),
  count: List.fold(a -> x -> a + 1, 0, long),
  empty: List.fold(add, 7, Nil),
  mapped: List.fold(add, 0, reverse(small)),
  long: List.fold(add, 0, long)
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
const [value, ok] = run().value();
if (!ok) throw new Error('list program failed');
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
	want := map[string]any{"tag": "Result", "fields": map[string]any{"sum": float64(6), "joined": "---", "count": float64(200000), "empty": float64(7), "mapped": float64(6), "long": float64(200000) * 200001 / 2}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
