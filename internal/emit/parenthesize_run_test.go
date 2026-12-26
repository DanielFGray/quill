package emit

import (
	"reflect"
	"testing"
)

// Each case is a program whose printed value depends on operator precedence. The
// emitter must parenthesise an operand that JavaScript would otherwise bind
// differently, so Node prints the value the Quill source denotes.
func TestParenthesizedOperandsRunInNode(t *testing.T) {
	cases := []struct {
		name    string
		source  string
		checked bool // the `quill build -checked` emit, which asserts demands at run time
		print   string
		want    string
	}{
		{
			name: "conditional operand of ++",
			source: `import "quill/prelude"
pub value : string
value = "" ++ (if false then "" else "b")
`,
			print: "m.value",
			want:  `"b"`,
		},
		{
			name: "conditional as the condition of another conditional",
			source: `import "quill/prelude"
pub value : int
value = if (match true { true -> false, false -> false }) then 1 else 2
`,
			print: "m.value",
			want:  `2`,
		},
		{
			name: "field read on a conditional receiver",
			source: `import "quill/prelude"
type Pair = { a: int }
pub value : int
value = (if true then { a: 3 } else { a: 4 }).a
`,
			print: "m.value",
			want:  `3`,
		},
		{
			// A kernel template places its receiver bare, so a compound
			// receiver keeps its parentheses (design.md#core-kernels).
			name: "string kernel on a compound receiver",
			source: `import "quill/prelude"
pub value : int
value = String.length("ab" ++ "cde")
`,
			print: "m.value",
			want:  `5`,
		},
		{
			name: "int kernel over a conditional argument",
			source: `import "quill/prelude"
pub value = Int.fromFloat(if true then 2.5 else 0.5)
`,
			print: "m.value",
			want:  `{"_tag":"Some","value":2}`,
		},
		{
			name: "not over a conjunction and over a comparison",
			source: `import "quill/prelude"
flags : { a: bool }
flags = { a: true }
pub value : Array<bool>
value = [not (flags.a and false), not ((-9) != 0)]
`,
			print: "m.value",
			want:  `[true,false]`,
		},
		{
			name: "unary minus over a sum with a negative literal operand",
			source: `import "quill/prelude"
pub value : int
value = -((-10) + (-10))
`,
			print: "m.value",
			want:  `20`,
		},
		{
			// An int is never -0 (design.md#equality-and-identity): -x and x * -1
			// at 0 would be -0 in JavaScript, and DataEqual tells -0 from 0.
			name: "int negation and product at zero are +0",
			source: `import "quill/prelude"
pub neg : (x: int) -> int
neg = (x) -> -x
pub scale : (x: int, y: int) -> int
scale = (x, y) -> x * y
`,
			print: "[Object.is(m.neg(0), 0), Object.is(m.scale(0, -1), 0), Object.is(m.scale(-1, 0), 0), m.neg(5), m.scale(3, -2)]",
			want:  `[true,true,true,-5,-6]`,
		},
		{
			// `/` truncates toward zero and `%` takes the dividend's sign, as JavaScript
			// does; neither leaves a -0 in an int (design.md#int-division).
			name: "int division and remainder follow JavaScript and are never -0",
			source: `import "quill/prelude"
pub quot : (x: int, y: int) -> int requires y != 0
quot = (x, y) -> x / y
pub rest : (x: int, y: int) -> int requires y != 0
rest = (x, y) -> x % y
pub half : (x: float, y: float) -> float
half = (x, y) -> x / y
pub restFloat : (x: float, y: float) -> float
restFloat = (x, y) -> x % y
`,
			print: "[m.quot(-7, 2), m.rest(-7, 2), m.rest(7, -2), Object.is(m.quot(-1, 2), 0), Object.is(m.rest(-2, 2), 0), m.half(7, 2), m.restFloat(5.5, 2)]",
			want:  `[-3,-1,1,true,true,3.5,1.5]`,
		},
		{
			name: "int numeral of minus zero is +0",
			source: `import "quill/prelude"
pub read : (s: string) -> int
read = (s) -> match Int.parse(s) { Some { value: n } -> n, None -> 1 }
`,
			print: `[Object.is(m.read("-0"), 0), m.read("-7"), m.read("x")]`,
			want:  `[true,-7,1]`,
		},
		{
			name: "comparison as the right operand of equality",
			source: `import "quill/prelude"
pub value : bool
value = false == ("" != "x")
`,
			print: "m.value",
			want:  `false`,
		},
		{
			name: "conditional as the callee of a call",
			source: `import "quill/prelude"
pub add1 : int -> int
add1 = n -> n + 1
pub dbl : int -> int
dbl = n -> n * 2
pub value : int
value = (if true then add1 else dbl)(3)
`,
			print: "m.value",
			want:  `4`,
		},
		{
			name: "concise function body that starts with an object literal",
			source: `import "quill/prelude"
pub pick : int -> int
pick = n -> if ({ c: false }).c then n else 0 - n
`,
			checked: true,
			print:   "m.pick(5)",
			want:    `-5`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var js string
			if tc.checked {
				js = EmitModule(checkSource(t, "app.quill", tc.source), absRuntime(t), Origin{Name: "app.quill", Source: tc.source}, Options{Checked: true}).JS
			} else {
				js = emitSource(t, tc.source)
			}
			runner := `import * as m from "./program.mjs";
console.log(JSON.stringify(` + tc.print + `));
`
			out, err := runNodeOn(t, js, runner)
			if err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
			if want := tc.want + "\n"; string(out) != want {
				t.Errorf("printed:\n%s\nwant:\n%s", out, want)
			}
		})
	}
}

// An Effect-typed function whose concise body starts with an object literal must
// emit a parenthesised arrow body. Unparenthesised, Node reads the braces as a
// block and the module fails to load. The record is built from n, so pick takes
// each branch: pick(5) reads the then branch and pick(1) the else branch.
func TestEffectfulConciseBodyStartingWithRecordRunsInNode(t *testing.T) {
	program := checkSource(t, "pick.quill", `import "quill/prelude"
pick = n -> if ({ c: n > 2 }).c then ok(n) else ok(0 - n)
type Out = Result { a: int, b: int }
main = do {
  a <- pick(5),
  b <- pick(1),
  ok(Result { a: a, b: b })
}
`)
	got := runEmittedResult(t, program)
	want := map[string]any{"a": float64(5), "b": float64(-1)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
