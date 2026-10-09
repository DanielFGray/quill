package emit

import (
	"os"
	"path/filepath"
	"testing"

	"quill/internal/testutil"
)

// A binding, parameter or pattern variable whose name is a JavaScript reserved
// word must emit as a renamed identifier at its definition and every use, or
// the module fails to load as an ES module. This pins every category the
// emitter renames - a top-level function name, a parameter, top-level and
// constructor- and array-pattern variables, and a rest - and runs the result
// under node, so a leak is a SyntaxError and a wrong rename is a wrong value.
func TestReservedWordBindingsEmitValidIdentifiers(t *testing.T) {
	program := checkSource(t, "reserved.quill", `
type Out = | Result { got: int }
type Shape = | Circle { static: int } | Square { yield: int }

-- a function name and a parameter
public = arguments -> arguments + 1

-- a top-level value binding
eval : int = 10

-- constructor-pattern variables captured by a lambda, so they bind as consts,
-- and record fields static and yield stay property reads
area = shape -> match shape {
  Circle { static: private } -> Array.fold([1], 0, (a, x) -> a + private),
  Square { yield: r } -> Array.fold([1], 0, (a, x) -> a + r)
}

-- an array-pattern variable and a rest
tail = xs -> match xs {
  [static, ...enum] -> static + Array.length(enum),
  [] -> 0
}

main = ok(Result { got: area(Circle { static: 7 }) + public(3) + eval + tail([9, 9, 9]) })
`)

	emitted := Emit(program, absRuntime(t))
	dir := t.TempDir()
	module := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(module, []byte(emitted), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", "--check", module).CombinedOutput()
	if err != nil {
		t.Fatalf("emitted module does not parse as an ES module: %v\n%s\n%s", err, out, emitted)
	}

	got := runEmittedResult(t, program)
	if want := float64(32); got["got"] != want {
		t.Fatalf("got %v, want got: %v", got, want)
	}
}
