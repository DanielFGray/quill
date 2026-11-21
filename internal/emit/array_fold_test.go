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

// Array.fold compiles to a loop, so folding an array far longer than the native
// stack allows must finish. The accumulator and element types differ in the
// second fold, which a monomorphic builtin would reject.
func TestArrayFoldAcrossAccumulatorsUnderNode(t *testing.T) {
	program := checkSource(t, "array-fold.quill", `
import foreign js global { range : int -> Array<int> }
type Out = Result { sum: int, joined: string, count: int, empty: int, mapped: int, long: int }
small = [1, 2, 3]
long <- sync(() -> range(200000))
add : (int, int) -> int = (a, x) -> a + x
main = ok(Result {
  sum: Array.fold(small, 0, add),
  joined: Array.fold(small, "", (a, x) -> a ++ "-"),
  count: Array.fold(long, 0, (a, x) -> a + 1),
  empty: Array.fold([], 7, add),
  mapped: Array.fold(Array.map(small, x -> x), 0, add),
  long: Array.fold(long, 0, add)
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`globalThis.range = (n) => Array.from({ length: n }, (_, i) => i + 1);
const { $run } = await import('./program.mjs');
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('array program failed');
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
	want := map[string]any{"sum": float64(6), "joined": "---", "count": float64(200000), "empty": float64(7), "mapped": float64(6), "long": float64(200000) * 200001 / 2}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestArrayAtUsesDirectIndexUnderNode(t *testing.T) {
	program := checkSource(t, "array-at.quill", `
sum : Array<int> -> int
sum = xs -> Seq.fold(0..Array.length(xs), 0, (acc, i) -> acc + Array.at(xs, i))
main = ok(sum([4, 5, 6]))
`)
	source := Emit(program, absRuntime(t))
	if strings.Contains(source, "Array.at(") || strings.Contains(source, "Array.get(") {
		t.Fatalf("Array.at must lower to a direct index, emitted:\n%s", source)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('Array.at program failed');
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if string(out) != "15" {
		t.Fatalf("got %s, want 15", out)
	}
}

// An alias `get = Array.at` is a value use, so it references the first-class
// runtime Array.at rather than lowering to a direct index, and it still runs
// through the alias with a proved index (design.md#preconditions).
func TestArrayAtAliasReferencesRuntimeFunctionUnderNode(t *testing.T) {
	program := checkSource(t, "array-at-alias.quill", `
get = Array.at
sum : Array<int> -> int
sum = xs -> Seq.fold(0..Array.length(xs), 0, (acc, i) -> acc + get(xs, i))
main = ok(sum([4, 5, 6]))
`)
	source := Emit(program, absRuntime(t))
	if !strings.Contains(source, "export const get = $Array.at;") {
		t.Fatalf("the alias must reference the runtime Array.at, emitted:\n%s", source)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(source), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('Array.at alias program failed');
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if string(out) != "15" {
		t.Fatalf("got %s, want 15", out)
	}
}
