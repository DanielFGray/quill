package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"quill/internal/checker"
	"quill/internal/testutil"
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
import "quill/prelude"
type Out = Result { got: int }
unwrap = opt -> match opt { None -> -1, Some { value: `+name+` } -> `+name+` }
main = ok(Result { got: unwrap(Some { value: 7 }) })
`)
			got := runEmittedResult(t, program)
			if got["got"] != float64(7) {
				t.Fatalf("got %v, want literal got: 7", got)
			}
		})
	}

	t.Run("Some { value: v } returns ok:true with got:7", func(t *testing.T) {
		program := checkSource(t, "emitter-v-reproduction.quill", `
import "quill/prelude"
type Out = Result { got: int }
unwrap = opt -> match opt { None -> -1, Some { value: v } -> v }
main = ok(Result { got: unwrap(Some { value: 7 }) })
`)
		got := runEmittedResult(t, program)
		if got["got"] != float64(7) {
			t.Fatalf("got %v, want literal got: 7", got)
		}
	})

	t.Run("caught error field err", func(t *testing.T) {
		program := checkSource(t, "emitter-err-reproduction.quill", `
error Oops { value: int }
work : Effect<never, (Oops), Out>
work = err(Oops { value: 7 })
type Out = Result { got: int }
main = match work {
  Oops { value: err } -> ok(Result { got: err })
}
`)
		got := runEmittedResult(t, program)
		if got["got"] != float64(7) {
			t.Fatalf("got %v, want literal got: 7", got)
		}
	})
}

// A nested match evaluates its scrutinee before it introduces its pattern
// bindings. The emitted names must preserve the outer binding when both arms
// use the same source name.
func TestNestedMatchScrutineeKeepsOuterPatternBinding(t *testing.T) {
	program := checkSource(t, "nested-match-shadow.quill", `
type Probe = ProbeValue { value: int }
type Result = ResultValue { got: int }
first = ProbeValue { value: 7 }
same = value -> ProbeValue { value: value }
main = ok(ResultValue { got: match first {
  ProbeValue { value: seen } -> match same(seen) {
    ProbeValue { value: seen } -> seen
  }
} })
`)
	got := runEmittedResult(t, program)
	if got["got"] != float64(7) {
		t.Fatalf("nested match returned %v, want outer scrutinee value 7", got["got"])
	}
}

func TestNestedConstructorPatternDispatchesThroughRecordedRepresentations(t *testing.T) {
	program := checkSource(t, "nested-constructor-pattern.quill", `
type Inner = Left { value: int } | Right { value: int }
type Shape = ShapeValue { inner: Inner } | ShapeNone
type Box = BoxValue { item: Shape }
type Result = ResultValue { got: int }
box = BoxValue { item: ShapeValue { inner: Left { value: 7 } } }
main = ok(ResultValue { got: match box {
  BoxValue { item: ShapeValue { inner: Left { value: left } } } -> left,
  BoxValue { item: ShapeValue { inner: Right { value: right } } } -> right,
  BoxValue { item: ShapeNone } -> -1
} })
`)
	got := runEmittedResult(t, program)
	if got["got"] != float64(7) {
		t.Fatalf("nested constructor match returned %v, want 7", got["got"])
	}
}

func TestLiteralPatternMatchesUseIEEEEqualityAndCatchAllBindings(t *testing.T) {
	program := checkSource(t, "literal-pattern-match.quill", `
import foreign js global { nan : float as "Number.NaN" }
type Result = ResultValue { jpg: int, png: int, matched: int, fallback: int, zero: int, notANumber: int }
imageType = value -> match value {
  "jpg" -> 1,
  "png" -> 2,
  _ -> 3
}
integer = value -> match value {
  7 -> 70,
  other -> other
}
floatZero = value -> match value {
  -0.0 -> 1,
  _ -> 2
}
main = ok(ResultValue {
  jpg: imageType("jpg"),
  png: imageType("png"),
  matched: integer(7),
  fallback: integer(9),
  zero: floatZero(0.0),
  notANumber: floatZero(nan)
})
`)
	got := runEmittedResult(t, program)
	want := map[string]any{
		"jpg": float64(1), "png": float64(2), "matched": float64(70), "fallback": float64(9),
		"zero": float64(1), "notANumber": float64(2),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("literal match returned %#v, want %#v", got, want)
	}
}

// A let in argument position lifts its bindings to the enclosing scope, and the
// lifted const keeps the SOURCE name. A later top-level binding of that name is
// then a second declaration of the same module-scope identifier, and node rejects
// the module before main ever runs.
//
// The IIFE form has no such problem, because its bindings are self-contained. That
// is why this case sits beside the emitter-name cases: both are the emitter
// inventing a name in a scope the source did not choose.
func TestHoistedLetBindingsCannotCollideWithTopLevelBindings(t *testing.T) {
	program := checkSource(t, "hoist-collision.quill", `
type Out = Result { got: int }
double = n -> n + n
first : int = double(let shared = 4 in shared)
shared : int = 99
main = ok(Result { got: first + shared })
`)
	// The value alone proves the const was not silently unified: a hoisted
	// `const shared = 4` shadowing the later `const shared = 99` settles on a
	// different number, and a module that fails to parse reports nothing at all.
	got := runEmittedResult(t, program)
	if got["got"] != float64(107) {
		t.Fatalf("got %v, want literal got: 107", got)
	}
}

func runEmittedResult(t *testing.T, program *checker.Program) map[string]any {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('emitted program failed');
const { _tag, ...fields } = value;
process.stdout.write(JSON.stringify(fields));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("invalid node output %q: %v", out, err)
	}
	return got
}
