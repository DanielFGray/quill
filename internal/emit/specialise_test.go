package emit

import (
	"os"
	"path/filepath"
	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/testutil"
	"reflect"
	"strings"
	"testing"
)

// These cases exercise the emitted module under Node and pin the dictionary
// cost at its public boundary. Retaining a substituted parameter, selecting the
// wrong recursive copy, or reindexing a kept parameter incorrectly breaks them.
func TestOperatorSpecialisation(t *testing.T) {
	cases := []struct {
		name, source string
		want         map[string]any
		emitted      []string
	}{
		{"sum copies", `
type Vec2 = { x: int, y: int }
implement Add<Vec2, Vec2, Vec2> { add = (a, b) -> Vec2 { x: a.x + b.x, y: a.y + b.y } }
sum = (a, b) -> a + b
type Out = Result { atInt: int, atFloat: float, x: int }
main = ok(Result { atInt: sum(2, 3), atFloat: sum(1.5, 2.5), x: sum(Vec2 { x: 2, y: 3 }, Vec2 { x: 5, y: 7 }).x })
`, map[string]any{"atInt": float64(5), "atFloat": float64(4), "x": float64(7)}, []string{
			"export const sum = ($dictarg1, a, b) => $dictarg1.add(a, b);",
			"export const sum$float = (a, b) => a + b;",
			"export const sum$int = (a, b) => a + b;",
			"atInt: sum$int(2, 3)", "atFloat: sum$float(1.5, 2.5)", "x: sum($dict0,",
		}},
		{"partial chain and parameter order", `
protocol Read<a> { read: a -> int }
type Box = { value: int }
implement Read<Box> { read = box -> box.value }
add = (a, b) -> a + b
inner = (a, b, box) -> let total = add(a, b) in { total, read: Read.read(box) }
outer = (a, b, box) -> inner(a, b, box)
type Out = Result { total: int, read: int }
main = let answer = outer(2, 3, Box { value: 7 }) in ok(Result { total: answer.total, read: answer.read })
`, map[string]any{"total": float64(5), "read": float64(7)}, []string{"export const add = (a, b) => a + b;", "outer($dict0, 2, 3,", ".read(box)"}},
		{"recursive and comparisons", `
add = (a, b) -> a + b
repeat = (n, seed) -> if n == 0 then seed else repeat(n - 1, add(seed, seed))
less = (a, b) -> a < b
le = (a, b) -> a <= b
greater = (a, b) -> a > b
ge = (a, b) -> a >= b
type Out = Result { total: int, less: bool, le: bool, greater: bool, ge: bool }
main = ok(Result { total: repeat(4, 1), less: less(1, 2), le: le("a", "a"), greater: greater(2.5, 1.5), ge: ge(2, 2) })
`, map[string]any{"total": float64(16), "less": true, "le": true, "greater": true, "ge": true}, []string{"export const repeat = (n, seed)", "export const less = (a, b) => a < b;", "export const le = (a, b) => a <= b;", "export const greater = (a, b) => a > b;", "export const ge = (a, b) => a >= b;"}},
		{"public and escaping", `
pub sum = (a, b) -> a + b
apply = (f, a, b) -> f(a, b)
forward = (a, b) -> sum(a, b)
type Vec2 = { x: int, y: int }
implement Add<Vec2, Vec2, Vec2> { add = (a, b) -> Vec2 { x: a.x + b.x, y: a.y + b.y } }
type Out = Result { total: int, vector: int }
main = ok(Result { total: apply(sum, 2, 3), vector: forward(Vec2 { x: 1, y: 2 }, Vec2 { x: 3, y: 4 }).x })
`, map[string]any{"total": float64(5), "vector": float64(4)}, []string{"export const sum = ($dictarg1, a, b) => $dictarg1.add(a, b);", "export const sum$int = (a, b) => a + b;", "apply(sum$int, 2, 3)", "sum($dictarg"}},
		{"two substitutions before a kept dictionary", `
protocol Read<a> { read: a -> int }
type Box = { value: int }
implement Read<Box> { read = box -> box.value }
calc = (a, b, box) -> { sum: a + b, product: a * b, read: Read.read(box) }
type Out = Result { sum: int, product: int, read: int }
main = let value = calc(2, 3, Box { value: 7 }) in ok(Result { sum: value.sum, product: value.product, read: value.read })
`, map[string]any{"sum": float64(5), "product": float64(6), "read": float64(7)}, []string{"calc($dict0, 2, 3,", ".read(box)"}},
		{"explicit methods and method values", `
sum = (a, b) -> Add.add(a, b)
less = (a, b) -> Ord.lt(a, b)
append : Append<a> => (a, a) -> a = Append.append
apply = (f, a, b) -> f(a, b)
type Out = Result { sum: int, less: bool, joined: string, length: int }
main = ok(Result { sum: sum(2, 3), less: less(1, 2), joined: apply(append, "a", "b"), length: Array.length(append([1], [2])) })
`, map[string]any{"sum": float64(5), "less": true, "joined": "ab", "length": float64(2)}, []string{"export const sum = (a, b) => a + b;", "export const less = (a, b) => a < b;", "=> [...$left, ...$right]"}},
		{"shadowing and constrained escape", `
sum = (a, b) -> a + b
forward = (a, b) -> let f = sum in f(a, b)
shadow = sum -> sum(2, 3)
type Out = Result { total: int, shadow: int }
main = ok(Result { total: forward(2, 3), shadow: shadow((a, b) -> a * b) })
`, map[string]any{"total": float64(5), "shadow": float64(6)}, []string{"export const sum = (a, b) => a + b;", "export const shadow = (sum) => sum(2, 3);"}},
		{"mutual recursion", `
first = (n, seed) -> if n == 0 then seed + seed else second(n - 1, seed)
second = (n, seed) -> if n == 0 then seed else first(n - 1, seed)
type Out = Result { total: int }
main = ok(Result { total: second(3, 5) })
`, map[string]any{"total": float64(10)}, []string{"export const first = (n, seed)", "export const second = (n, seed)", "first(n - 1, seed)"}},
		{"user dictionaries for every arithmetic operator", `
type Number = { value: float }
implement Add<Number, Number, Number> { add = (a, b) -> Number { value: a.value + b.value } }
implement Sub<Number, Number, Number> { sub = (a, b) -> Number { value: a.value - b.value } }
implement Mul<Number, Number, Number> { mul = (a, b) -> Number { value: a.value * b.value } }
implement Div<Number, Number, Number> { fact divisible(a, b) = true, div = (a, b) -> Number { value: a.value / b.value } }
implement Neg<Number> { neg = a -> Number { value: -a.value } }
implement Append<Number> { append = (a, b) -> Number { value: a.value + b.value } }
calculate : (Add<t, t, t>, Sub<t, t, t>, Mul<t, t, t>, Div<t, t, t>, Neg<t>, Append<t>) => (a: t, b: t) -> { add: t, sub: t, mul: t, div: t, neg: t, append: t } requires Div.divisible(a, b)
calculate = (a, b) -> { add: a + b, sub: a - b, mul: a * b, div: a / b, neg: -a, append: a ++ b }
type Out = Result { add: float, sub: float, mul: float, div: float, neg: float, append: float }
main = let x = calculate(Number { value: 6.0 }, Number { value: 2.0 }) in ok(Result { add: x.add.value, sub: x.sub.value, mul: x.mul.value, div: x.div.value, neg: x.neg.value, append: x.append.value })
`, map[string]any{"add": float64(8), "sub": float64(4), "mul": float64(12), "div": float64(3), "neg": float64(-6), "append": float64(8)}, []string{".add(a, b)", ".sub(a, b)", ".mul(a, b)", ".div(a, b)", ".neg(a)", ".append(a, b)"}},
		{"all operators and arrays", `
sub = (a, b) -> a - b
mul = (a, b) -> a * b
divide : (float, float) -> float
divide = (a, b) -> a / b
negate = a -> -a
append = (a, b) -> a ++ b
type Out = Result { sub: int, mul: float, divided: float, negated: int, joined: string, length: int }
main = ok(Result { sub: sub(7, 2), mul: mul(1.5, 2.0), divided: divide(7.0, 2.0), negated: negate(3), joined: append("a", "b"), length: Array.length(append([1, 2], [3])) })
`, map[string]any{"sub": float64(5), "mul": float64(3), "divided": float64(3.5), "negated": float64(-3), "joined": "ab", "length": float64(3)}, []string{"export const sub = (a, b) => a - b;", "export const mul = (a, b) => a * b;", "export const divide = (a, b) => a / b;", "export const negate = (a) => (0 - a);", "export const append$array = (a, b) => [...a, ...b];", "export const append$string = (a, b) => a + b;"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			program := checkSource(t, "specialise.quill", c.source)
			js := Emit(program, absRuntime(t))
			for _, want := range c.emitted {
				assertContains(t, js, want)
			}
			if got := runEmittedResult(t, program); !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
			// Emission must leave the checked program reusable, including its dictionary
			// positions. The playground emits it again for different build options.
			if again := Emit(program, absRuntime(t)); js != again {
				t.Fatal("repeated emission changed the module")
			}
		})
	}
}

func TestSpecialisedPrimitiveIntChecks(t *testing.T) {
	program := checkSource(t, "specialise-int-check.quill", `sum = (a, b) -> a + b
main = ok(sum(1, 2))`)
	js := EmitModule(program, absRuntime(t), Origin{Name: "specialise-int-check.quill"}, Options{CheckInt: true}).JS
	if !strings.Contains(js, `$checkInt("+", a, b)`) {
		t.Fatalf("specialised int arithmetic lost its checks:\n%s", js)
	}
}

// Module-local copies cannot change the calling convention seen by importers.
// The library uses its primitive copy while the importer supplies a dictionary
// to the public generic version. Running both modules proves that boundary.
func TestImportedOperatorFunctionKeepsGenericDictionary(t *testing.T) {
	lib, errors := syntax.Parse("lib.quill", "pub sum = (a, b) -> a + b\npub local = sum(1, 2)\n")
	if len(errors) != 0 {
		t.Fatal(errors)
	}
	app, errors := syntax.Parse("app.quill", `import "lib.quill" { sum }
type Out = Result { total: int }
main = ok(Result { total: sum(2, 3) })`)
	if len(errors) != 0 {
		t.Fatal(errors)
	}
	programs, diagnostics := checker.CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	dir := t.TempDir()
	for _, name := range []string{"lib", "app"} {
		js := Emit(programs[name+".quill"], absRuntime(t))
		if name == "lib" {
			assertContains(t, js, "export const sum = ($dictarg0, a, b) => $dictarg0.add(a, b);")
			assertContains(t, js, "export const sum$int = (a, b) => a + b;")
		} else {
			assertContains(t, js, "sum(({ add: (a, b) => a + b }), 2, 3)")
		}
		if err := os.WriteFile(filepath.Join(dir, name+".js"), []byte(js), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './app.js';
const [value, ok] = (await $run()).value();
if (!ok || value.total !== 5) throw new Error('cross-module operator call failed');
console.log(value.total);`), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil || string(output) != "5\n" {
		t.Fatalf("node: %v, output %s", err, output)
	}
}

// A constrained export is genuinely polymorphic, so no plain-arity wrapper can
// stand for it: the exported name takes one dictionary per constraint first
// (design.md#js-callers-get-plain-functions). The emitted module states that
// contract where a JavaScript caller reads it, and a host that follows it
// calls the export at its Quill arity after the dictionaries.
func TestConstrainedExportStatesDictionaryContract(t *testing.T) {
	program := checkSource(t, "dict-contract.quill", `
pub double = x -> x + x
pub smaller = (a, b) -> a < b
pub both = (a, b) -> if a < b then a + b else a
pub plain : int -> int
pub plain = x -> x + x
main = ok(double(21))`)
	js := Emit(program, absRuntime(t))
	for _, want := range []string{
		"// Host contract: double takes 1 dictionary argument before its parameters: Add<",
		"// Host contract: smaller takes 1 dictionary argument before its parameters: Ord<",
		"// Host contract: both takes 2 dictionary arguments before its parameters: Add<",
		"export const plain = (x) => x + x;",
	} {
		assertContains(t, js, want)
	}
	if strings.Contains(js, "Host contract: plain") {
		t.Fatalf("unconstrained export gained a dictionary contract:\n%s", js)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "dict-contract.js"), []byte(js), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	host := `import { double, smaller, both, plain } from './dict-contract.js';
const add = { add: (a, b) => a + b };
const ord = { lt: (a, b) => a < b, le: (a, b) => a <= b };
const got = [double(add, 21), smaller(ord, 1, 2), both(add, ord, 1, 2), plain(21)];
if (JSON.stringify(got) !== JSON.stringify([42, true, 3, 42])) throw new Error('host dictionary call failed: ' + got);
console.log(got.join(','));`
	if err := os.WriteFile(runner, []byte(host), 0600); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil || string(output) != "42,true,3,42\n" {
		t.Fatalf("node: %v, output %s", err, output)
	}
}
