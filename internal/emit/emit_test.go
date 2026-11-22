package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"reflect"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

func TestRewriteNamesCopiesArrayElements(t *testing.T) {
	originalValue := &checker.Name{Text: "field"}
	original := &checker.Array{Elements: []checker.ArrayElement{{Value: originalValue, Spread: true}}}

	rewritten, ok := rewriteNames(original, map[string]string{"field": "record.field"}).(*checker.Array)
	if !ok {
		t.Fatalf("rewriteNames returned %T, want *checker.Array", rewritten)
	}
	if rewritten == original || &rewritten.Elements[0] == &original.Elements[0] {
		t.Fatal("rewriteNames reused the original array or its elements")
	}
	if rewritten.Elements[0].Spread != true {
		t.Fatal("rewriteNames lost the spread flag")
	}
	if original.Elements[0].Value != originalValue || original.Elements[0].Spread != true {
		t.Fatal("rewriteNames changed the original array element")
	}
	if _, ok := rewritten.Elements[0].Value.(*rewrittenName); !ok {
		t.Fatalf("rewritten element has type %T, want *rewrittenName", rewritten.Elements[0].Value)
	}
}

func TestCleanExamplesEmit(t *testing.T) {
	files, err := filepath.Glob("../../testdata/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	var clean []string
	for _, path := range files {
		base := filepath.Base(path)
		if base == "g-rejected.quill" || base == "h-non-exhaustive-match.quill" {
			continue
		}
		clean = append(clean, path)
	}
	if len(clean) != 9 {
		t.Fatalf("want 9 clean examples, found %d", len(clean))
	}
	runtime := absRuntime(t)
	for _, path := range clean {
		t.Run(filepath.Base(path), func(t *testing.T) {
			program := checkFile(t, path)
			src := Emit(program, runtime)
			if src == "" {
				t.Fatal("empty emission")
			}
			if strings.Contains(src, "throw new Error(\"service") {
				t.Fatalf("service surface failed:\n%s", src)
			}
		})
	}
}

func TestEmittedModuleIsESMWithPurity(t *testing.T) {
	program := checkSource(t, "pure.quill", `
add = (x, y) -> x + y
total = add(1, 2)
literal = 42
described = ok(literal)
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, "} from \""+absRuntime(t)+"\";") {
		t.Fatalf("want one named import of the runtime:\n%s", src)
	}
	// A module imports only the names it uses (design.md#type-directed-emission, item 4).
	if !strings.Contains(src, "import { Succeed as $Succeed } from \""+absRuntime(t)+"\";") {
		t.Fatalf("want only the used runtime name imported:\n%s", src)
	}
	for _, banned := range []string{"require", "createRequire", "node:"} {
		if strings.Contains(src, banned) {
			t.Fatalf("emitted module mentions %q: it must run in a browser", banned)
		}
	}
	if !strings.Contains(src, "export const add =") {
		t.Fatal("want export")
	}
	// Purity annotates a call initializer only: a literal or a lambda needs no
	// annotation (golden convention).
	if !strings.Contains(src, "export const total = /* @__PURE__ */ add(1, 2);") {
		t.Fatalf("want the purity annotation on the call initializer:\n%s", src)
	}
	if strings.Contains(src, "export const literal = /* @__PURE__ */") {
		t.Fatalf("a literal initializer must not be annotated:\n%s", src)
	}
}

func TestEffectIntrinsicsFollowCheckedScope(t *testing.T) {
	t.Run("top-level err", func(t *testing.T) {
		program := checkSource(t, "shadow-err.quill", `
type Output = GotOutput { got: int }
err = x -> ok(GotOutput { got: x })
main = err(1)
`)
		src := Emit(program, absRuntime(t))
		assertContains(t, src, "export const err =")
		assertContains(t, src, "$Succeed({")
		if strings.Contains(src, "$Fail(") {
			t.Fatalf("user err emitted the err intrinsic:\n%s", src)
		}
		if got := runEmittedResult(t, program); got["got"] != float64(1) {
			t.Fatalf("user err returned %v, want got: 1", got)
		}
	})

	t.Run("top-level ok", func(t *testing.T) {
		program := checkSource(t, "shadow-ok.quill", `
service db : { getDb: unit -> int }
ok = x -> x
value = ok(1)
main = db.getDb(())
`)
		src := Emit(program, absRuntime(t))
		assertContains(t, src, "export const ok = (x) => x;")
		assertContains(t, src, "ok(1)")
		if strings.Contains(src, "$Succeed(1)") {
			t.Fatalf("user ok call emitted the intrinsic:\n%s", src)
		}
		if strings.Contains(src, "export const ok = ($v) => $Succeed($v)") {
			t.Fatalf("user ok emitted the ok wrapper:\n%s", src)
		}
	})

	t.Run("top-level acquireRelease", func(t *testing.T) {
		program := checkSource(t, "shadow-acquire-release.quill", `
acquireRelease = (acquire, release) -> acquire
main = acquireRelease(ok(4), (resource, exit) -> ok(()))
`)
		src := Emit(program, absRuntime(t))
		assertContains(t, src, "export const acquireRelease =")
		assertContains(t, src, "acquireRelease(")
		if strings.Contains(src, "$AcquireRelease(") {
			t.Fatalf("user acquireRelease emitted the intrinsic:\n%s", src)
		}
	})

	t.Run("direct err", func(t *testing.T) {
		program := checkSource(t, "direct-err.quill", `
error Boom { why: string }
main = match err(Boom { why: "x" }) { Boom { why: w } -> ok(w) }
`)
		src := Emit(program, absRuntime(t))
		assertContains(t, src, "$Fail(")
	})
}

// A pure module imports nothing: the runtime is named only where a module uses
// it (design.md#type-directed-emission, item 4).
func TestPureModuleImportsNoRuntime(t *testing.T) {
	program := checkSource(t, "pure.quill", `
add = (x, y) -> x + y
total = add(1, 2)
`)
	src := Emit(program, absRuntime(t))
	if strings.Contains(src, "import") {
		t.Fatalf("a module with no runtime use must import nothing:\n%s", src)
	}
}

// A let in expression position lifts to consts of the enclosing body where
// evaluation order allows, and never out of a conditional branch.
func TestLetLiftsToConstsInTheEnclosingBody(t *testing.T) {
	program := checkSource(t, "let-lift.quill", `
identity = x -> x
functionBody : int -> int = x -> let y = x + 1 in y * 2
nestedArg = identity (let first = 4, second = first + 1 in second)
inBranch = c -> if c then let a = 1 in a + 1 else 0
`)
	src := Emit(program, absRuntime(t))
	for _, want := range []string{
		"export const functionBody = (x) => {\n  const $y0 = x + 1;\n  return ($y0 * 2 + 0);\n};",
		"const $first1 = 4;\nconst $second2 = $first1 + 1;\nexport const nestedArg = /* @__PURE__ */ identity($second2);",
		// Inside a branch the let keeps its own scope: it may not run, so it
		// cannot hoist above the condition. The IIFE stays in the branch, and
		// its consts are its own, so they keep their source names.
		"export const inBranch = (c) => c ? (() => { const a = 1; return a + 1; })() : 0;",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("emitted module does not contain %q:\n%s", want, src)
		}
	}
}

func TestIfEmissionIsATernary(t *testing.T) {
	program := checkSource(t, "if-emission.quill", `
ifChain = x -> if x > 0 then if x > 1 then x else 1 else 0
effectfulIf = if 1 == 1 then ok(2) else ok(3)
`)
	src := Emit(program, absRuntime(t))
	for _, want := range []string{
		"export const ifChain = (x) => x > 0 ? x > 1 ? x : 1 : 0;",
		"export const effectfulIf = 1 === 1 ? $Succeed(2) : $Succeed(3);",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("emitted module does not contain %q:\n%s", want, src)
		}
	}
}

func TestClosedRecordUpdateEmitsCanonicalLiteral(t *testing.T) {
	program := checkSource(t, "record-update.quill", `
base = { y: 2, x: 1 }
updated = { ...base, x: "changed" }
`)
	src := Emit(program, absRuntime(t))
	for _, want := range []string{`export const base = { x: 1, y: 2};`, `export const updated = { x: "changed", y: base.y};`} {
		if !strings.Contains(src, want) {
			t.Errorf("emitted module does not contain %q:\n%s", want, src)
		}
	}
	if strings.Contains(src, "...base") {
		t.Fatalf("closed update emitted a spread:\n%s", src)
	}
}

func TestClosedRecordUpdateFromRecordEmitsCanonicalLiteral(t *testing.T) {
	program := checkSource(t, "record-update-overlay.quill", `
base = { y: 2, x: 1 }
patch = { x: "changed" }
updated = { ...base, ...patch }
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, `x: "changed"`) && !strings.Contains(src, ".x") {
		t.Fatalf("overlay update lost the replaced field:\n%s", src)
	}
	if strings.Contains(src, "...base") || strings.Contains(src, "...patch") {
		t.Fatalf("closed update from a record emitted a spread:\n%s", src)
	}
}

// A named record update builds the type's value from the base's fields and the new
// ones, and reads the base once.
func TestNamedRecordUpdateBuildsTheConstructorValue(t *testing.T) {
	program := checkSource(t, "named-record-update.quill", `
type Post = { id: int, body: string }
rename : (Post, string) -> Post
rename = (p, b) -> { ...p, body: b }
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, "id: $$base") || !strings.Contains(src, ".id") {
		t.Fatalf("named update must read the kept field from the bound base:\n%s", src)
	}
	if strings.Contains(src, "...p") {
		t.Fatalf("named update emitted a spread:\n%s", src)
	}
}

// Fields of one record type share one canonical order, so the literal reads
// them in that order; the values themselves are still evaluated in source
// order, which the temporaries here prove.
func TestRecordFieldsKeepSourceEvaluationOrder(t *testing.T) {
	program := checkSource(t, "record-order.quill", `
first = ignored -> ok(1)
second = ignored -> ok(2)
value = { b: first(()), a: second(()) }
`)
	src := Emit(program, absRuntime(t))
	first := strings.Index(src, "= second(null);")
	second := strings.Index(src, "= first(null);")
	if first < 0 || second < 0 || first >= second {
		t.Fatalf("record fields must be evaluated in source order b then a:\n%s", src)
	}
	if !strings.Contains(src, "{ a: $field0, b: $field1}") {
		t.Fatalf("the literal itself must use the canonical field order:\n%s", src)
	}
}

func TestClosedRecordUpdateEvaluatesExpressionBaseOnce(t *testing.T) {
	program := checkSource(t, "record-update-base.quill", `
mk = ignored -> { a: 1, b: 2, x: 3 }
called = { ...mk(()), x: 4 }
eager = { ...{ a: 11, b: 12, x: 13 }, x: 14 }
nested = { ...{ ...{ a: 21, b: 22, x: 23 }, x: 24 }, x: 25 }
`)
	src := Emit(program, absRuntime(t))
	if strings.Count(src, "mk(null)") != 1 {
		t.Fatalf("call base must be evaluated once:\n%s", src)
	}
	for _, base := range []string{`{ a: 11, b: 12, x: 13}`, `{ a: 21, b: 22, x: 23}`} {
		if strings.Count(src, base) != 1 {
			t.Fatalf("expression base %q must be evaluated once:\n%s", base, src)
		}
	}
	if !strings.Contains(src, "const $recordBase0 = mk(null);") {
		t.Fatalf("eager expression base must be bound once:\n%s", src)
	}
}

func TestOpenRecordUpdateCopiesTheUnknownTail(t *testing.T) {
	program := checkSource(t, "open-record-update.quill", `
updateX = base -> { ...base, x: "changed" }
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, `({ ...base, x: "changed" })`) {
		t.Fatalf("open-row update must copy the unknown fields before replacing x:\n%s", src)
	}
}

func TestLiteralsNamesBindings(t *testing.T) {
	program := checkSource(t, "lit.quill", `
greeting = "quill"
shout = s -> s ++ "!"
shouted = shout(greeting)
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, `"quill"`)
	assertContains(t, src, `export const shout = (s) => s + "!";`)
	assertContains(t, src, `export const shouted = /* @__PURE__ */ shout(greeting);`)
}

// A parameter list emits one JavaScript function. A constrained function's
// dictionary parameters precede its source parameters, and a call supplies the
// whole list; the emitter uses the declared arity and never reads
// `Function.length` at run time.
func TestFunctionsEmitAtDefinitionArity(t *testing.T) {
	program := checkSource(t, "arity.quill", `
add = (x, y) -> x + y
total = add(1, 2)
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, `export const add = (x, y) => x + y;`)
	assertContains(t, src, `export const total = /* @__PURE__ */ add(1, 2);`)
	for _, banned := range []string{"$app", "$force", "FlatMap"} {
		if strings.Contains(src, banned) {
			t.Errorf("pure code mentions %q: it must be plain JavaScript:\n%s", banned, src)
		}
	}
}

// A call through a function parameter uses its declared parameter list directly.
func TestUnknownCallUsesItsDeclaredParameterList(t *testing.T) {
	program := checkSource(t, "unknown-call.quill", `
apply = (f, x) -> f(x)
applyThree = (f, x, y, z) -> f(x, y, z)
main = ok(apply)
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, "f(x)")
	assertContains(t, src, "f(x, y, z)")
	if strings.Contains(src, "apply1") || strings.Contains(src, "applyN") {
		t.Errorf("runtime arity helper remains:\n%s", src)
	}
}

// A self tail call becomes a loop (design.md#stack-safe-recursion); a non-tail recursive call keeps the
// JavaScript stack.
func TestSelfTailCallBecomesALoop(t *testing.T) {
	program := checkSource(t, "tail-loop.quill", `
let rec down = n -> match n == 0 { true -> 0, false -> down(n - 1) }
let rec sum = n -> match n == 0 { true -> 0, false -> n + sum(n - 1) }
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, "while (true) {") {
		t.Fatalf("a self tail call must become a loop:\n%s", src)
	}
	if !strings.Contains(src, "continue;") {
		t.Fatalf("the loop must continue at the reassigned parameters:\n%s", src)
	}
	sumStart := strings.Index(src, "export const sum")
	sumBody := src[sumStart:]
	if strings.Contains(sumBody, "while (true) {") {
		t.Fatalf("a non-tail recursive call must not become a loop:\n%s", src)
	}
}

func TestConstructorsTagged(t *testing.T) {
	program := checkSource(t, "adt.quill", `
type Shape =
  | Circle { radius: float }
  | Rect { width: float, height: float }

box = Rect { width: 2.0, height: 3.0 }
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, `{ _tag: "Rect", width: 2.0, height: 3.0 }`)
}

func TestMatchExpressionInDoReturnsItsSelectedEffect(t *testing.T) {
	program := checkSource(t, "do-match.quill", `
type Answer =
  | Yes
  | No

main = do {
  answer <- ok(Yes),
  match answer {
    Yes -> ok(1),
    No -> ok(2)
  }
}
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, `return (answer === "Yes" ? $Succeed(1) :`)
	assertContains(t, src, `$Succeed(1)`)
	assertContains(t, src, `$Succeed(2)`)
}

// A pure value match in statement position is a switch on `_tag`, and its arms
// read pattern fields through the scrutinee (the golden convention).
func TestMatchDispatchesOnTag(t *testing.T) {
	program := checkSource(t, "match.quill", `
type Shape =
  | Circle { radius: float }
  | Square { side: float }

area = shape -> match shape {
  Circle { radius: r } -> r,
  Square { side: s } -> s
}
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, "export const area = (shape) => {")
	assertContains(t, src, "switch (shape._tag) {")
	assertContains(t, src, `case "Circle": return shape.radius;`)
	assertContains(t, src, `case "Square": return shape.side;`)
	if strings.Contains(src, "default") {
		t.Fatal("match must not emit a default arm")
	}
}

func TestOrPatternAlternativesShareOneArm(t *testing.T) {
	program := checkSource(t, "or-pattern-match.quill", `
type Choice = Left { value: int } | Right { other: int }
type Out = Result { left: int, right: int }

read = choice -> match choice {
  Left { value: x } | Right { other: x } -> x
}

main = ok(Result { left: read(Left { value: 7 }), right: read(Right { other: 11 }) })
`)
	got := runEmittedResult(t, program)
	if got["left"] != float64(7) || got["right"] != float64(11) {
		t.Fatalf("or-pattern results: got %v, want left=7 right=11", got)
	}
}

func TestNestedOrPatternAlternativesShareOneArm(t *testing.T) {
	program := checkSource(t, "nested-or-pattern-match.quill", `
type Choice = Left { value: int } | Right { other: int }
type Box = Boxed { choice: Choice }
type Out = Result { got: int }

read = box -> match box {
  Boxed { choice: Left { value: x } | Right { other: x } } -> x
}

main = ok(Result { got: read(Boxed { choice: Right { other: 13 } }) })
`)
	got := runEmittedResult(t, program)
	if got["got"] != float64(13) {
		t.Fatalf("nested or-pattern returned %v, want 13", got["got"])
	}
}

func TestGuardedMatchArmFallsThrough(t *testing.T) {
	program := checkSource(t, "guarded-match.quill", `
type Output = GuardedResult { positive: int, zero: int, negative: int, expression: int, expressionFallback: int }

choose = (n, enabled) -> match n {
  value if enabled -> 10,
  0 -> 20,
  _ -> 30
}

main = ok(GuardedResult {
  positive: choose(2, true),
  zero: choose(0, false),
  negative: choose(-2, false),
  expression: match 2 { value if true -> 10, _ -> 30 },
  expressionFallback: match 0 { value if false -> 10, 0 -> 20, _ -> 30 }
})
`)
	got := runEmittedResult(t, program)
	if got["positive"] != float64(10) || got["zero"] != float64(20) || got["negative"] != float64(30) ||
		got["expression"] != float64(10) || got["expressionFallback"] != float64(20) {
		t.Fatalf("guarded match results: got %v, want positive=10 zero=20 negative=30 expression=10 expressionFallback=20", got)
	}
}

func TestDoBlockUsesGeneratorStatements(t *testing.T) {
	program := checkSource(t, "doblock.quill", `
service io : { getName: unit -> string }
service count : { countChars: string -> int }

title = do {
  name <- io.getName(()),
  count.countChars(name)
}
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, "$gen(function* () {")
	assertContains(t, src, "const name = yield* $FlatMap($Service(\"io\")")
	assertContains(t, src, "return $FlatMap($Service(\"count\")")
	assertContains(t, src, "$Service(\"io\")")
	assertContains(t, src, "$Service(\"count\")")
}

func TestQualifiedServicesKeepMethodNamesOutOfTheGlobalScope(t *testing.T) {
	program := checkFile(t, "../../regress/service-qualified-reads.quill")
	src := Emit(program, absRuntime(t))
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { $run } from "./program.mjs";
const exit = await $run(new Map([
  ["left", { find() { return 20; } }],
  ["right", { find() { return 22; } }],
]));
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause().toString()); process.exit(1); }
process.stdout.write(String(value));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	if strings.TrimSpace(string(output)) != "42" {
		t.Fatalf("qualified service result = %q, want 42", output)
	}
}

// A missing host service is the embedder's bug, so the emitted run throws
// before main runs, naming every contract label the host left out.
func TestMissingHostServiceThrowsAtStartNamingEveryLabel(t *testing.T) {
	program := checkSource(t, "host-contract.quill", `
service db : { getDb: unit -> int }
service out : { printLine: string -> unit }
main = do { db.getDb(()), out.printLine("ready") }
`)
	src := Emit(program, absRuntime(t))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	// Two labels are missing and neither is passed, so the message names both and
	// the order the checker handed them over is visible.
	runner := `import { $run } from './program.mjs';
try {
  $run(new Map());
} catch (thrown) {
  console.log(thrown.message);
  process.exit(0);
}
console.log('run did not throw');`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := "run: the host did not supply db, out"
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("missing host service message = %q, want %q", got, want)
	}
}

func TestHostServiceAdaptsQuillCallbackAtNodeBoundary(t *testing.T) {
	program := checkFile(t, "../../regress/emit-service-callback.quill")
	src := Emit(program, absRuntime(t))
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { $run } from "./program.mjs";
const host = new Map([["array", {
  map(callback, _values) { return [callback(4, 6)]; },
}]]);
const exit = await $run(host);
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause().toString()); process.exit(1); }
process.stdout.write(JSON.stringify(value[0]));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, output, src)
	}
	if strings.TrimSpace(string(output)) != `10` {
		t.Fatalf("host callback result = %q, want 10", output)
	}
}

// Operators emit as plain JavaScript with JS precedence, and equality on the
// primitive scalars is === while data equality goes through DataEqual.
// Ord comparisons at int, float and string are the plain operator with no dictionary.
func TestOperators(t *testing.T) {
	program := checkSource(t, "ops.quill", `
type Shape = Round { radius: float }
sum = 1 + 2
floatSum = 1.0 + 2.0
floatDiv = 1.0 / 2.0
floatNeg = -1.5
arrayAppend = [1, 2] ++ [3, 4]
name = "a" ++ "b"
neg = -5
eq = sum == 3
nested = 1 + 2 * 3
parenthesised = (1 + 2) * 3
dataEq = Round { radius: 1.0 } == Round { radius: 1.0 }
round = Round { radius: 1.0 }
twin = Round { radius: 1.0 }
flat = Round { radius: 2.0 }
greeting = "a"
dataNotEq = round != twin
dataDiff = round != flat
scalarNotEq = greeting != "b"
scalarDiff = "a" != "b"
intLess = 1 < 2
floatLess = 1.0 < 2.0
stringLess = "a" < "b"
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, `export const sum = 1 + 2;`)
	assertContains(t, src, `export const floatSum = 1.0 + 2.0;`)
	assertContains(t, src, `export const floatDiv = 1.0 / 2.0;`)
	assertContains(t, src, `export const floatNeg = (-1.5);`)
	assertContains(t, src, `export const arrayAppend = [...[1, 2], ...[3, 4]];`)
	assertContains(t, src, `export const name = "a" + "b";`)
	assertContains(t, src, `export const neg = (-5);`)
	assertContains(t, src, `export const eq = sum === 3;`)
	assertContains(t, src, `export const nested = 1 + (2 * 3 + 0);`)
	assertContains(t, src, `export const parenthesised = ((1 + 2) * 3 + 0);`)
	assertContains(t, src, `$DataEqual({ radius: 1.0 }, { radius: 1.0 })`)
	assertContains(t, src, `export const dataNotEq = !$DataEqual(round, twin);`)
	assertContains(t, src, `export const scalarNotEq = greeting !== "b";`)
	assertContains(t, src, `export const scalarDiff = "a" !== "b";`)
	assertContains(t, src, `export const intLess = 1 < 2;`)
	assertContains(t, src, `export const floatLess = 1.0 < 2.0;`)
	assertContains(t, src, `export const stringLess = "a" < "b";`)
	if strings.Contains(src, ".lt(") || strings.Contains(src, ".le(") {
		t.Fatalf("primitive Ord comparisons must not call a dictionary:\n%s", src)
	}
	// Arithmetic at int and float is the plain operator, never a dictionary call.
	if strings.Contains(src, ".add(") || strings.Contains(src, ".sub(") ||
		strings.Contains(src, ".mul(") || strings.Contains(src, ".div(") ||
		strings.Contains(src, ".neg(") || strings.Contains(src, ".append(") {
		t.Fatalf("primitive arithmetic must not call a dictionary:\n%s", src)
	}
	if strings.Contains(src, "!round ===") {
		t.Fatalf("a negated scalar equality must not parenthesise as !a === b:\n%s", src)
	}
}

// A user implementation is an ordinary dictionary call: the checker selects the
// dictionary and the emitter calls its method. This runs the selected
// dictionaries, including the primitive ones a generic function is given
// (design.md#operator-protocols).
func TestOperatorProtocolsUnderNode(t *testing.T) {
	program := checkSource(t, "operators.quill", `
type Vec2 = { x: int, y: int }

implement Add<Vec2, Vec2, Vec2> {
  add = (left, right) -> Vec2 { x: left.x + right.x, y: left.y + right.y }
}

implement Sub<Vec2, Vec2, Vec2> {
  sub = (left, right) -> Vec2 { x: left.x - right.x, y: left.y - right.y }
}

implement Neg<Vec2> {
  neg = value -> Vec2 { x: -value.x, y: -value.y }
}

sum = (left, right) -> left + right

type Out = Result { summed: Vec2, negated: Vec2, arrayLength: int, joined: string, atInt: int }

main = ok(Result {
  summed: Vec2 { x: 1, y: 2 } + Vec2 { x: 3, y: 4 },
  negated: -Vec2 { x: 5, y: 6 },
  arrayLength: Array.length([1, 2] ++ [3, 4]),
  joined: "a" ++ "b",
  atInt: sum(2, 3)
})
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) throw new Error('operator protocol program failed');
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
		"summed":      map[string]any{"x": float64(4), "y": float64(6)},
		"negated":     map[string]any{"x": float64(-5), "y": float64(-6)},
		"arrayLength": float64(4),
		"joined":      "ab",
		"atInt":       float64(5),
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// The pattern is not a checker, but this emitter's dispatch is type-directed,
// so a call whose head is a prelude namespace emits at that namespace's
// definition arity rather than through the arity helper.
func TestPreludeNamespaceCallsAreKnownDefinitions(t *testing.T) {
	program := checkSource(t, "prelude-arity.quill", `
import "quill/prelude"
doubled = Option.map(Some { value: 3 }, x -> x + x)
emptyInts : Array<int> = []
total = Array.fold(emptyInts, 0, (a, x) -> a + x)
got <- sync(() -> Map.get(Map.new(()), 0, "x"))
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, `$Option.map({ _tag: "Some", value: 3 }, (x) => x + x)`)
	assertContains(t, src, `Array.fold(emptyInts, 0, (a, x) => a + x)`)
	assertContains(t, src, `$MapGet($MapNew(), 0, "x")`)
}

func TestMainRunsUnderNode(t *testing.T) {
	program := checkFile(t, "../../testdata/j-do-failure.quill")
	runtime := absRuntime(t)
	src := Emit(program, runtime)

	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { $run } from "./program.mjs";
const lines = [];
const host = new Map([
  ["out", {
    printLine(s) { lines.push(s); return null; },
  }],
]);
const exit = await $run(host);
const [value, ok] = exit.value();
if (!ok) {
  const [cause] = exit.cause();
  console.error("failed", cause.toString());
  process.exit(1);
}
process.stdout.write(JSON.stringify(lines));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := testutil.NodeCommand(nil, "node", runner)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, src)
	}
	var lines []string
	if err := json.Unmarshal(out, &lines); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	want := []string{"before", "stopped: middle step"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %#v, want %#v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines = %#v, want %#v", lines, want)
		}
	}
}

func TestProvideLayersRunUnderNodeAndReleaseInReverseOrder(t *testing.T) {
	program := checkFile(t, "../../regress/provide-layers.quill")
	src := Emit(program, absRuntime(t))
	assertContains(t, src, "$Scoped($FlatMap(")
	assertContains(t, src, `"db", $provided0.db)`)
	assertContains(t, src, `"users", $provided1.users)`)
	assertContains(t, src, `"orders", $provided2.orders)`)
	assertContains(t, src, "acquireRelease(")
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { $run } from "./program.mjs";
const events = [];
const logger = {
  writeLog(message) { events.push(message); return null; },
  writeDb(id) { events.push("db:" + id); return null; },
};
const exit = await $run(new Map([["logger", logger]]));
const [value, ok] = exit.value();
if (!ok) {
  const [cause] = exit.cause();
  console.error("failed", cause.toString());
  process.exit(1);
}
process.stdout.write(JSON.stringify(events));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, output, src)
	}
	want := `["db:7","release orders","release users","release db"]`
	if strings.TrimSpace(string(output)) != want {
		t.Fatalf("events = %s, want %s", output, want)
	}
}

func TestQuillServiceDefaultRunsUnderNode(t *testing.T) {
	program := checkFile(t, "../../regress/service-quill-default.quill")
	src := Emit(program, absRuntime(t))
	// main builds its defaults before its body, in dependency order, as a test does
	// (design.md#memoized-defaults).
	assertContains(t, src, `case "main": return $Scoped($FlatMap(defaultAudit, ($provided0) => $Provide($FlatMap(defaultLogger, ($provided1) => $Provide(main, "logger", $provided1.logger)), "audit", $provided0.audit)));`)
	assertContains(t, src, `$Run($entry("main"), $services)`)
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { $run } from "./program.mjs";
const events = [];
const exit = await $run(new Map([["observer", { record(message) { events.push(message); return null; } }]]));
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause()); process.exit(1); }
process.stdout.write(JSON.stringify(events));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	if strings.TrimSpace(string(output)) != `["build audit","build logger"]` {
		t.Fatalf("default build events = %q, want dependency order", output)
	}
}

func TestServiceDefaultBuildUsesRunContextUnderNode(t *testing.T) {
	program := checkFile(t, "../../regress/service-default-build-root-context.quill")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := `import { $run } from './program.mjs';
const events = [];
const host = new Map([
  ['config', { now() { return 9; } }],
  ['observer', { record(message) { events.push(message); return null; } }],
]);
const exit = await $run(host);
const [value, ok] = exit.value();
if (!ok) { console.error('program failed', exit.cause()); process.exit(1); }
process.stdout.write(JSON.stringify({ value, events }));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got, want := strings.TrimSpace(string(out)), `{"value":9,"events":["default saw host"]}`; got != want {
		t.Fatalf("default root context result = %s, want %s", got, want)
	}
}

func TestServiceDefaultHandlesItsOwnErrorUnderNode(t *testing.T) {
	program := checkFile(t, "../../regress/service-default-tag-error-caught.quill")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := `import { $run } from './program.mjs';
const events = [];
const host = new Map([['observer', { record(message) { events.push(message); return null; } }]]);
const exit = await $run(host);
const [value, ok] = exit.value();
if (!ok) { console.error('program failed', exit.cause()); process.exit(1); }
process.stdout.write(JSON.stringify(events));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got, want := strings.TrimSpace(string(out)), `["build attempt","fallback"]`; got != want {
		t.Fatalf("events = %s, want %s", got, want)
	}
}

// main builds each default its R reaches before its body runs, so a default that
// only an untaken branch reads is built all the same (design.md#memoized-defaults).
func TestQuillServiceDefaultBuildsBeforeMainBody(t *testing.T) {
	program := checkFile(t, "../../regress/service-quill-default-eager.quill")
	src := Emit(program, absRuntime(t))
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { $run } from "./program.mjs";
const events = [];
const exit = await $run(new Map([["observer", { record(message) { events.push(message); return null; } }]]));
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause().toString()); process.exit(1); }
process.stdout.write(JSON.stringify(events));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	if strings.TrimSpace(string(output)) != `["build audit","build logger"]` {
		t.Fatalf("untaken-branch default events = %q, want both builds in dependency order", output)
	}
}

func TestQuillServiceDefaultReleasesAfterMainBody(t *testing.T) {
	program := checkFile(t, "../../regress/service-quill-default-release.quill")
	src := Emit(program, absRuntime(t))
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { $run } from "./program.mjs";
const events = [];
const exit = await $run(new Map([["observer", { record(message) { events.push(message); return null; } }]]));
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause().toString()); process.exit(1); }
process.stdout.write(JSON.stringify(events));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, output, src)
	}
	if strings.TrimSpace(string(output)) != `["body","release logger"]` {
		t.Fatalf("release-order events = %q, want body then release", output)
	}
}

func TestMainSucceedValueUnderNode(t *testing.T) {
	program := checkSource(t, "hello.quill", `
main = ok("hello")
`)
	runtime := absRuntime(t)
	src := Emit(program, runtime)
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`
import { $run } from "./program.mjs";
const exit = await $run();
const [value, ok] = exit.value();
if (!ok) process.exit(1);
process.stdout.write(String(value));
`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, src)
	}
	if got := string(out); got != "hello" {
		t.Fatalf("got %q, want %q", got, "hello")
	}
}

func TestRefOperationsEmitAndRunUnderNode(t *testing.T) {
	program := checkSource(t, "ref.quill", `
type Checks = Checked { after: int, same: bool, distinct: bool }
cell <- sync(() -> Ref.new(1))
setResult <- sync(() -> Ref.set(cell, 2))
other <- sync(() -> Ref.new(2))
main = ok(Checked { after: Ref.get(cell), same: Ref.eq(cell, cell), distinct: Ref.eq(cell, other) })
`)
	src := Emit(program, absRuntime(t))
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`
import { $run } from "./program.mjs";
const exit = await $run();
const [value, ok] = exit.value();
if (!ok) process.exit(1);
process.stdout.write(JSON.stringify(value));
`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, src)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	want := map[string]any{"after": float64(2), "same": true, "distinct": false}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

func checkFile(t *testing.T, path string) *checker.Program {
	t.Helper()
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return checkSource(t, path, string(source))
}

func checkSource(t *testing.T, name, source string) *checker.Program {
	t.Helper()
	parsed, parseErrors := syntax.Parse(name, source)
	if len(parseErrors) > 0 {
		t.Fatalf("parse: %v", parseErrors)
	}
	program, diagnostics := checker.Check(parsed)
	if len(diagnostics) > 0 {
		t.Fatalf("check: %v", diagnostics)
	}
	return program
}

func absRuntime(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func TestEmitImportsESModules(t *testing.T) {
	lib, libErr := syntax.Parse("lib.quill", "pub id = x -> x\n")
	if len(libErr) != 0 {
		t.Fatal(libErr)
	}
	app, appErr := syntax.Parse("app.quill", "import \"lib.quill\" { id }\nmain = ok(id(1))\n")
	if len(appErr) != 0 {
		t.Fatal(appErr)
	}
	programs, diags := checker.CheckAll([]*syntax.File{lib, app})
	if len(diags) != 0 {
		t.Fatal(diags)
	}
	src := Emit(programs["app.quill"], absRuntime(t))
	assertContains(t, src, `import { id } from "./lib.js";`)
	if strings.Contains(src, "export const id =") {
		t.Fatalf("importer must not redefine imported binding:\n%s", src)
	}
}

func TestImportedNameKeepsItsDeclarationIdentity(t *testing.T) {
	lib, libErr := syntax.Parse("lib.quill", "pub ok = value -> value\n")
	if len(libErr) != 0 {
		t.Fatal(libErr)
	}
	app, appErr := syntax.Parse("app.quill", `
import "lib.quill" { ok }
import foreign js global { fetch : unit -> int }
main = ok(sync(() -> fetch(())))
`)
	if len(appErr) != 0 {
		t.Fatal(appErr)
	}
	programs, diags := checker.CheckAll([]*syntax.File{lib, app})
	if len(diags) != 0 {
		t.Fatal(diags)
	}
	program := programs["app.quill"]
	mainCall, ok := program.Main.Value.(*checker.Call)
	if !ok {
		t.Fatalf("main value has type %T, want *checker.Call", program.Main.Value)
	}
	name, ok := mainCall.Function.(*checker.Name)
	if !ok {
		t.Fatalf("main callee has type %T, want *checker.Name", mainCall.Function)
	}
	wantID := checker.DeclarationID{Module: "lib.quill", Name: "ok"}
	if name.Declaration != wantID {
		t.Fatalf("imported ok has declaration identity %+v, want %+v", name.Declaration, wantID)
	}
	src := Emit(program, absRuntime(t))
	assertContains(t, src, `import { ok } from "./lib.js";`)
	assertContains(t, src, "ok($CaptureSync((_) => globalThis.fetch(null), false))")
}

func TestEvaluationOrderIncludesSignedReferences(t *testing.T) {
	program := checkSource(t, "ordered.quill", `
type Out = Result { got: int }
total = later(())
later : unit -> int
later = u -> 42
main = ok(Result { got: total })
`)
	got := runEmittedResult(t, program)
	if got["got"] != float64(42) {
		t.Fatalf("forward signed binding produced %v, want 42", got["got"])
	}
}

func TestRecursiveGroupPreservesMutualCalls(t *testing.T) {
	program := checkSource(t, "mutual.quill", `
type Out = Result { got: int }
let rec even = n -> match n == 0 { true -> 1, false -> odd(n - 1) }
let rec odd = n -> match n == 0 { true -> 0, false -> even(n - 1) }
main = ok(Result { got: even(20) })
`)
	got := runEmittedResult(t, program)
	if got["got"] != float64(1) {
		t.Fatalf("mutual recursion produced %v, want 1", got["got"])
	}
}

func assertContains(t *testing.T, src, frag string) {
	t.Helper()
	if !strings.Contains(src, frag) {
		t.Fatalf("missing %q in:\n%s", frag, src)
	}
}

// A constructor's fields live under their own key, so a field named tag or Tag
// cannot change how a match or a catch identifies the value. The program is the
// regress case, so the checker suite and this run read the same file.
func TestConstructorFieldsCannotCollideWithIdentity(t *testing.T) {
	program := checkFile(t, "../../regress/emit-constructor-field-collision.quill")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) {
  const [cause] = [(await $run()).cause()[0]];
  const { inspect } = await import('node:util');
  console.error('program failed', String(cause), inspect(cause.typed(), { depth: 8 }), inspect(cause.defect(), { depth: 8 }));
  process.exit(1);
}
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
		t.Fatalf("json: %v\n%s", err, out)
	}
	want := map[string]any{"discriminated": "round,flat", "caught": "Other", "same": true, "different": true, "keyed": float64(5)}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A match on a call to an Effect-returning function must catch the failure
// rather than treat the scrutinee as a value.
func TestCallScrutineeCatchesFailure(t *testing.T) {
	program := checkFile(t, "../../regress/emit-call-scrutinee-catch.quill")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const [value, ok] = (await $run()).value();
if (!ok) {
  console.error('program failed', String((await $run()).cause()[0]));
  process.exit(1);
}
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if string(out) != `"caught clash"` {
		t.Fatalf("got %s, want \"caught clash\"", out)
	}
}

func TestAcquireReleasePassesExitThroughFirstClassBuiltin(t *testing.T) {
	program := checkFile(t, "../../regress/effect-acquire-release-exit.quill")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := `import { $run } from "./program.mjs";
const events = [];
const exit = await $run(new Map([["observer", { released(resource, exit) {
 const [value, ok] = exit.value();
 events.push([resource, value, ok]); return null;
} }]]));
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause()); process.exit(1); }
console.log(JSON.stringify([value,events]));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	if got, want := strings.TrimSpace(string(output)), `[7,[[7,7,true]]]`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestBinaryEmissionPreservesNumericGrouping(t *testing.T) {
	program := checkSource(t, "numeric-grouping.quill", `
type Zero = float where p -> p == 0.0
value : float
value = 9007199254740992.0 + (-9007199254740992.0 + -1.0)
productLeft = (5126995459855082.0 * 4.068404507960275) * 0.150069511251125
productRight = 5126995459855082.0 * (4.068404507960275 * 0.150069511251125)
main = ok({ checked: Zero.check(value), leftGroup: productLeft == 3130253629913848.0, rightGroup: productRight == 3130253629913847.0 })
`)
	got := runEmittedResult(t, program)
	checked, ok := got["checked"].(map[string]any)
	if !ok || checked["_tag"] != "Some" || checked["value"] != float64(0) {
		t.Fatalf("Zero.check(value) = %v, want Some 0", got["checked"])
	}
	if got["leftGroup"] != true || got["rightGroup"] != true {
		t.Fatalf("multiplication groups = %v, want [true true]", got)
	}
}

func TestQuillModuleSpecifierIsRelativeToImporter(t *testing.T) {
	e := &emitter{modulePath: "lib/a.quill"}
	if got, want := e.moduleSpecifier("lib/b.quill"), "./b.js"; got != want {
		t.Fatalf("nested module specifier = %q, want %q", got, want)
	}
	e.modulePath = "lib/a.quill.md"
	if got, want := e.moduleSpecifier("lib/b.quill.md"), "./b.js"; got != want {
		t.Fatalf("literate nested module specifier = %q, want %q", got, want)
	}
}

// A name a do step binds is a local for every later step, so a call through it
// is not emitted at the arity of the top-level binding it shadows.
func TestDoStepNameShadowsATopLevelFunctionInLaterSteps(t *testing.T) {
	program := checkSource(t, "do-shadow.quill", `
type Out =
  | Got { got: int }

pick = (a, b) -> a + b

main = do {
  pick <- ok(x -> x * 10),
  ok(Got { got: pick(1) })
}
`)
	if got := runEmittedResult(t, program); got["got"] != float64(10) {
		t.Fatalf("got %v, want got: 10", got)
	}
}

// A let binding whose source name the enclosing scope already declares lifts
// under a temp name instead of falling back to an IIFE. `$` cannot appear in a
// Quill identifier, so the temp can never meet a source name.
func TestCollidingHoistedLetEmitsATempConstNotAnIIFE(t *testing.T) {
	program := checkSource(t, "hoist-collision.quill", `
type Out = Result { got: int }
double = n -> n + n
first : int = double(let shared = 4 in shared)
shared : int = 99
main = ok(Result { got: first + shared })
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, "const $shared") {
		t.Fatalf("a colliding let binding did not hoist under a temp name:\n%s", src)
	}
	if strings.Contains(src, "(() => { const shared") {
		t.Fatalf("a colliding let binding still emitted an IIFE:\n%s", src)
	}
}

// Two sibling lets that reuse one source name are two bindings, so each must
// hoist under its own numbered temp. Emitting both as `const x` would be a
// duplicate declaration in one buffer, which is a JavaScript syntax error.
func TestSiblingHoistedLetsTakeDistinctNamesAndRun(t *testing.T) {
	program := checkSource(t, "sibling-hoist.quill", `
type Out = Result { got: int }
add = (a, b) -> a + b
first : int = add(let x = 1 in x, let x = 2 in x)
main = ok(Result { got: first })
`)
	src := Emit(program, absRuntime(t))
	if strings.Contains(src, "const x =") {
		t.Fatalf("a sibling let hoisted under its source name:\n%s", src)
	}
	got := runEmittedResult(t, program)
	if got["got"] != float64(3) {
		t.Fatalf("got %v, want got: 3", got)
	}
}
