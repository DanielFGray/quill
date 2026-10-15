package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"reflect"
	"testing"
)

func TestArraySpreadUnderNode(t *testing.T) {
	program := checkSource(t, "array-spread.quill", `
type Out = SpreadResult { copy: Array<int>, prepend: Array<int>, append: Array<int>, concat: Array<int> }
main = ok(SpreadResult {
  copy: [...[2, 3]],
  prepend: [1, ...[2, 3]],
  append: [...[1, 2], 3],
  concat: [...[1, 2], ...[3, 4]]
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('array spread program failed');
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
	delete(got, "_tag")
	want := map[string]any{
		"copy":    []any{float64(2), float64(3)},
		"prepend": []any{float64(1), float64(2), float64(3)},
		"append":  []any{float64(1), float64(2), float64(3)},
		"concat":  []any{float64(1), float64(2), float64(3), float64(4)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// An array match reads a length and an index, and a rest binding is a copy from
// its own index on. This runs it: a literal, both pattern positions, and every
// Array function against a value the program computes.
func TestArrayLiteralsPatternsAndFunctionsUnderNode(t *testing.T) {
	program := checkSource(t, "array.quill", `
import "quill/prelude"
type Out = Result { literal: int, empty: int, mapped: Array<int>, length: int,
  first: Option<int>, past: Option<int>, negative: Option<int>, head: Option<int>, headEmpty: Option<int>,
  shape: string, fixed: string, nested: int, tail: Array<int> }
shape = xs -> match xs { [] -> "empty", [x] -> "one", [x, y, ...rest] -> "many" }
nested = xs -> match xs { [] -> 0, [[], ...rest] -> -1, [[a], ...rest] -> 1, [[a, b, ...more], ...rest] -> a + b }
tail = xs -> match xs { [x, ...rest] -> rest, [] -> [] }
main = do {
  xs <- ok([1, 2, 3]),
  ok(Result {
    literal: Array.length([7, 8, 9]),
    empty: Array.length([]),
    mapped: Array.map(xs, x -> x * x),
    length: Array.length(xs),
    first: Array.get(xs, 0),
    past: Array.get(xs, 3),
    negative: Array.get(xs, -1),
    head: Array.head(xs),
    headEmpty: Array.head([]),
    shape: shape(xs),
    fixed: shape([9]),
    nested: nested([[4, 5], []]),
    tail: tail([1, 2, 3])
  })
}
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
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
	delete(got, "_tag")
	want := map[string]any{
		"literal": float64(3), "empty": float64(0), "mapped": []any{float64(1), float64(4), float64(9)},
		"length": float64(3),
		"first":  map[string]any{"_tag": "Some", "value": float64(1)},
		"past":   map[string]any{"_tag": "None"},
		// A negative index is not an index, so it is absent rather than counted
		// from the end.
		"negative":  map[string]any{"_tag": "None"},
		"head":      map[string]any{"_tag": "Some", "value": float64(1)},
		"headEmpty": map[string]any{"_tag": "None"},
		"shape":     "many", "fixed": "one", "nested": float64(9),
		"tail": []any{float64(2), float64(3)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestNestedArrayPatternsInArraysAndConstructorFields(t *testing.T) {
	program := checkSource(t, "nested-array-patterns.quill", `
import "quill/prelude"
type Box = BoxValue { items: Array<Array<int>> }
type Result = ResultValue { nestedSpecific: int, nestedEmpty: int, nestedOther: int,
  fieldSpecific: int, fieldEmpty: int, fieldOther: int }
nested = arrays -> match arrays {
  [[a, b, ...innerRest], ...outerRest] -> a + b,
  [[], ...outerRest] -> 100,
  _ -> 200
}
boxed = box -> match box {
  BoxValue { items: [[a, b, ...innerRest], ...outerRest] } -> a + b,
  BoxValue { items: [[], ...outerRest] } -> 100,
  BoxValue { items: arrays } -> nested(arrays)
}
main = ok(ResultValue {
  nestedSpecific: nested([[4, 5], []]),
  nestedEmpty: nested([[], [1]]),
  nestedOther: nested([[4]]),
  fieldSpecific: boxed(BoxValue { items: [[2, 3], [4]] }),
  fieldEmpty: boxed(BoxValue { items: [[], [4]] }),
  fieldOther: boxed(BoxValue { items: [[2]] })
})
`)
	got := runEmittedResult(t, program)
	want := map[string]any{
		"nestedSpecific": float64(9), "nestedEmpty": float64(100), "nestedOther": float64(200),
		"fieldSpecific": float64(5), "fieldEmpty": float64(100), "fieldOther": float64(200),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("nested array match returned %#v, want %#v", got, want)
	}
}

// Array.fold compiles to a loop, so folding an array far longer than the native
// stack allows must finish. The host builds the array: a program cannot grow one
// element at a time without a cons, and the size of the array is not what fold
// has to prove. The accumulator and element types differ in the second fold,
// which a monomorphic builtin would reject.
func TestArrayFoldUnderNode(t *testing.T) {
	program := checkSource(t, "array-fold.quill", `
import foreign js global { range : int -> Array<int> }
type Out = Result { count: int, sum: int, joined: string, mapped: int }
count : int -> int = n -> Array.fold(range(n), 0, (a, x) -> a + 1)
sum : int -> int = n -> Array.fold(range(n), 0, (a, x) -> a + x)
joined : int -> string = n -> Array.fold(range(n), "", (a, x) -> a ++ "x")
mapped : int -> int = n -> Array.length(Array.map(range(n), x -> x * 2))
main = do {
  big <- ok(count(1000000)),
  total <- ok(sum(1000000)),
  text <- ok(joined(100)),
  squares <- ok(mapped(3)),
  ok(Result { count: big, sum: total, joined: text, mapped: squares })
}
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`globalThis.range = (n) => Array.from({ length: n }, (_, i) => i);
const { $run } = await import('./program.mjs');
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('array fold program failed');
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
	delete(got, "_tag")
	want := map[string]any{
		"count": float64(1000000), "sum": float64(999999 * 1000000 / 2),
		"joined": repeatX(100), "mapped": float64(3),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func repeatX(n int) string {
	out := make([]byte, n)
	for i := range out {
		out[i] = 'x'
	}
	return string(out)
}

// An element pattern that is a constructor emits a test of its own, so an arm is
// reached only by the value that matches it: a length test alone would take the
// first arm of a length and ignore what the element is. The tag is read through
// the type's own representation, so an all-nullary type compares as a string and a
// tagged object through `_tag`.
func TestArrayElementArmsAreSkippedWhenTheTagDiffers(t *testing.T) {
	program := checkSource(t, "array-elements.quill", `
import "quill/prelude"
type Colour = Red | Green
type Out = Result { some: int, none: int, two: int, empty: int, flag: int, inner: int, colour: string, red: string }
pick : Array<Option<int>> -> int = xs -> match xs {
  [] -> 0,
  [None] -> 1,
  [Some { value: v }] -> v,
  [x, y, ...rest] -> 2
}
flag : Array<bool> -> int = xs -> match xs {
  [true, ...rest] -> 1,
  [] -> -1,
  [false, ...rest] -> 0
}
nested : Array<Array<int>> -> int = xs -> match xs {
  [] -> 0,
  [[], ...rest] -> 1,
  [[a], ...rest] -> 2,
  [[a, b, ...more], ...rest] -> a + b
}
paint : Array<Colour> -> string = xs -> match xs {
  [] -> "none",
  [Red, ...rest] -> "red",
  [Green, ...rest] -> "green"
}
main = do {
  some <- ok(pick([Some { value: 7 }])),
  none <- ok(pick([None])),
  two <- ok(pick([None, None])),
  empty <- ok(pick([])),
  yes <- ok(flag([1 == 1])),
  no <- ok(flag([1 == 2])),
  inner <- ok(nested([[1, 2, 3], []])),
  colour <- ok(paint([Green])),
  red <- ok(paint([Red])),
  ok(Result { some: some, none: none, two: two, empty: empty, flag: yes + no, inner: inner, colour: colour, red: red })
}
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('array element program failed');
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
	delete(got, "_tag")
	// The first arm of length one names None, and a Some must not reach it.
	want := map[string]any{
		"some": float64(7), "none": float64(1), "two": float64(2), "empty": float64(0),
		"flag": float64(1), "inner": float64(3), "colour": "green", "red": "red",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// An array literal is an atom, so it cannot be a whitespace-applied argument and
// cannot take a payload suffix; both would be a second way to write the same
// value. The emitter's only job here is to agree with the parser about the forms
// that do exist, and to spend a rest copy only where an arm reads the rest.
func TestArrayMatchInExpressionPositionRuns(t *testing.T) {
	program := checkSource(t, "array-expression.quill", `
type Result = ResultValue { emptyLabel: string, oneLabel: string, emptySize: int, manySize: int }
label : Array<int> -> string = xs -> "n=" ++ (match xs { [] -> "0", [x, ...rest] -> "1" })
sizes : Array<int> -> int = xs -> match xs { [] -> 0, [x, ...rest] -> Array.length(rest) }
main = ok(ResultValue {
  emptyLabel: label([]), oneLabel: label([7]),
  emptySize: sizes([]), manySize: sizes([7, 8])
})
`)
	got := runEmittedResult(t, program)
	want := map[string]any{"emptyLabel": "n=0", "oneLabel": "n=1", "emptySize": float64(0), "manySize": float64(1)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("array expression matches returned %#v, want %#v", got, want)
	}
}

// Side effects make repeated evaluation of an array match scrutinee observable.
func TestArrayMatchEvaluatesItsScrutineeOnceInBothPositions(t *testing.T) {
	program := checkSource(t, "array-scrutinee.quill", `
import foreign js global { tick : Array<int> -> Array<int> }
type Result = ResultValue { inExpression: string, inBody: int }
inExpression : unit -> string = unitValue -> "n=" ++ (match tick([]) { [] -> "0", [x, ...rest] -> "1" })
inBody : unit -> int = unitValue -> match tick([4]) { [] -> 0, [x, ...rest] -> x }
main = ok(ResultValue { inExpression: inExpression(()), inBody: inBody(()) })
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`globalThis.calls = 0;
globalThis.tick = values => { globalThis.calls += 1; return values; };
const { $run } = await import('./program.mjs');
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('array match program failed');
const { _tag, ...fields } = value;
process.stdout.write(JSON.stringify({ fields, calls: globalThis.calls }));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got struct {
		Fields map[string]any `json:"fields"`
		Calls  float64        `json:"calls"`
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	want := map[string]any{"inExpression": "n=0", "inBody": float64(4)}
	if !reflect.DeepEqual(got.Fields, want) || got.Calls != 2 {
		t.Fatalf("got fields %#v after %v scrutinee calls, want %#v after 2", got.Fields, got.Calls, want)
	}
}
