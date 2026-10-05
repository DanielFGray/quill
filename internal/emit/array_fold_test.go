package emit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// Array.fold compiles to a loop, so folding an array far longer than the native
// stack allows must finish. The accumulator and element types differ in the
// second fold, which a monomorphic builtin would reject.
func TestArrayFoldAcrossAccumulatorsUnderNode(t *testing.T) {
	program := checkSource(t, "array-fold.quill", `
import foreign js global { range : int -> Array<int> }
type Out = | Result { sum: int, joined: string, count: int, empty: int, mapped: int, long: int }
small = [1, 2, 3]
long = range(200000)
add = a -> x -> a + x
main = succeed(Result {
  sum: Array.fold(add, 0, small),
  joined: Array.fold(a -> x -> a ++ "-", "", small),
  count: Array.fold(a -> x -> a + 1, 0, long),
  empty: Array.fold(add, 7, []),
  mapped: Array.fold(add, 0, Array.map(x -> x, small)),
  long: Array.fold(add, 0, long)
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`globalThis.range = (n) => Array.from({ length: n }, (_, i) => i + 1);
const { run } = await import('./program.mjs');
const [value, ok] = (await run()).value();
if (!ok) throw new Error('array program failed');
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
	want := map[string]any{"_tag": "Result", "sum": float64(6), "joined": "---", "count": float64(200000), "empty": float64(7), "mapped": float64(6), "long": float64(200000) * 200001 / 2}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
