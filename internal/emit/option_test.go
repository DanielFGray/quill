package emit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

// Option.getOrElse, map and andThen are conditionals, not loops. Each call here
// is the shape a caller writes, and the Result fields are the literal values the
// methods must produce.
func TestOptionMethodsUnderNode(t *testing.T) {
	program := checkSource(t, "option.quill", `
type Out = | Result {
  noneFallback: int,
  someValue: int,
  mappedSome: int,
  mappedNone: int,
  andThenSome: int,
  andThenNone: int
}
unwrap = opt -> match opt { None -> -1, Some { value: n } -> n }
halve = n -> match n == 0 { true -> None, false -> Some { value: n } }
main = succeed(Result {
  noneFallback: Option.getOrElse(None, 0),
  someValue: Option.getOrElse(Some { value: 7 }, 0),
  mappedSome: unwrap(Option.map(x -> x + x, Some { value: 3 })),
  mappedNone: unwrap(Option.map(x -> x + x, None)),
  andThenSome: unwrap(Option.andThen(halve, Some { value: 4 })),
  andThenNone: unwrap(Option.andThen(halve, None))
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
const [value, ok] = run().value();
if (!ok) throw new Error('option program failed');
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
	want := map[string]any{"tag": "Result", "fields": map[string]any{
		"noneFallback": float64(0),
		"someValue":    float64(7),
		"mappedSome":   float64(6),
		"mappedNone":   float64(-1),
		"andThenSome":  float64(4),
		"andThenNone":  float64(-1),
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
