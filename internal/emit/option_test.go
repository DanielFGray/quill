package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"reflect"
	"testing"
)

// Option.getOrElse, map and andThen are conditionals, not loops. Each call here
// is the shape a caller writes, and the Result fields are the literal values the
// methods must produce.
func TestOptionMethodsUnderNode(t *testing.T) {
	program := checkSource(t, "option.quill", `
import "quill/prelude"
type Out = Result {
  noneFallback: int,
  someValue: int,
  mappedSome: int,
  mappedNone: int,
  andThenSome: int,
  andThenNone: int
}
double : int -> int = x -> x + x
halve = n -> match n == 0 { true -> None, false -> Some { value: n } }
main = ok(Result {
  noneFallback: Option.getOrElse(None, 0),
  someValue: Option.getOrElse(Some { value: 7 }, 0),
  mappedSome: Option.getOrElse(Option.map(Some { value: 3 }, x -> x + x), -1),
  mappedNone: Option.getOrElse(Option.map(None, double), -1),
  andThenSome: Option.getOrElse(Option.andThen(Some { value: 4 }, halve), -1),
  andThenNone: Option.getOrElse(Option.andThen(None, halve), -1)
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('option program failed');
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
	want := map[string]any{
		"noneFallback": float64(0),
		"someValue":    float64(7),
		"mappedSome":   float64(6),
		"mappedNone":   float64(-1),
		"andThenSome":  float64(4),
		"andThenNone":  float64(-1),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// Option.orFail succeeds with the value of a Some and fails with the given value
// on a None. The match handles the failure, so each run shows one path's result.
func TestOptionOrFailUnderNode(t *testing.T) {
	for _, tc := range []struct{ name, argument, want string }{
		{"some", "Some { value: 7 }", `"found 7"`},
		{"none", "None", `"missing gone"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			program := checkSource(t, "orfail.quill", `
import "quill/prelude"
error Missing { what: string }
pick : Option<int> -> Effect<never, Missing, string>
pick = o -> do {
  n <- Option.orFail(o, Missing { what: "gone" }),
  ok("found " ++ Int.toString(n))
}
main = match pick(`+tc.argument+`) {
  Missing { what: w } -> ok("missing " ++ w)
}
`)
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
				t.Fatal(err)
			}
			runner := filepath.Join(dir, "run.mjs")
			if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('orFail program failed');
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
				t.Fatal(err)
			}
			out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
			if err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
			if string(out) != tc.want {
				t.Fatalf("got %s, want %s", out, tc.want)
			}
		})
	}
}
