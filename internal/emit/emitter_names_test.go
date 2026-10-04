package emit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"quill/internal/checker"
)

// Each candidate is a real match binding run through the generated module. The
// two bindings used as the scrutinee callback's own parameter get dedicated
// sites as well: v for ordinary value matches and err for caught errors.
func TestEmitterChosenNamesCannotCollideWithMatchBindings(t *testing.T) {
	names := []string{
		"v", "opt", "map", "key", "f", "r", "l", "fn", "fallback", "cap",
		"value", "list", "init", "err", "c", "arg",
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			program := checkSource(t, "emitter-name.quill", `
type Out = | Result { got: int }
unwrap = opt -> match opt { None -> -1, Some { value: `+name+` } -> `+name+` }
main = succeed(Result { got: unwrap(Some { value: 7 }) })
`)
			got := runEmittedResult(t, program)
			if got["got"] != float64(7) {
				t.Fatalf("got %v, want literal got: 7", got)
			}
		})
	}

	t.Run("Some { value: v } returns ok:true with got:7", func(t *testing.T) {
		program := checkSource(t, "emitter-v-reproduction.quill", `
type Out = | Result { got: int }
unwrap = opt -> match opt { None -> -1, Some { value: v } -> v }
main = succeed(Result { got: unwrap(Some { value: 7 }) })
`)
		got := runEmittedResult(t, program)
		if got["got"] != float64(7) {
			t.Fatalf("got %v, want literal got: 7", got)
		}
	})

	t.Run("caught error field err", func(t *testing.T) {
		program := checkSource(t, "emitter-err-reproduction.quill", `
error Oops { value: int }
work : Effect<{}, (Oops), int>
work = fail(Oops { value: 7 })
type Out = | Result { got: int }
main = match work {
  Oops { value: err } -> succeed(Result { got: err })
}
`)
		got := runEmittedResult(t, program)
		if got["got"] != float64(7) {
			t.Fatalf("got %v, want literal got: 7", got)
		}
	})
}

func runEmittedResult(t *testing.T, program *checker.Program) map[string]any {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
const [value, ok] = (await run()).value();
if (!ok) throw new Error('emitted program failed');
const { _tag, ...fields } = value;
process.stdout.write(JSON.stringify(fields));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("invalid node output %q: %v", out, err)
	}
	return got
}
