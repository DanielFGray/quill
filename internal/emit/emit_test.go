package emit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

func TestCleanExamplesEmit(t *testing.T) {
	files, err := filepath.Glob("../../examples/*.quill")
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
add = x -> y -> x + y
total = add(1)(2)
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, "} from \""+absRuntime(t)+"\";") {
		t.Fatal("want one named import of the runtime")
	}
	for _, banned := range []string{"require", "createRequire", "node:"} {
		if strings.Contains(src, banned) {
			t.Fatalf("emitted module mentions %q: it must run in a browser", banned)
		}
	}
	if !strings.Contains(src, "export const add =") {
		t.Fatal("want export")
	}
	if !strings.Contains(src, "/* @__PURE__ */") {
		t.Fatal("want purity annotations")
	}
	if strings.Count(src, "/* @__PURE__ */") < 2 {
		t.Fatalf("want purity on each top-level binding, got:\n%s", src)
	}
}

func TestLetAndIfEmissionShapes(t *testing.T) {
	program := checkSource(t, "let-if-emission.quill", `
identity = x -> x
functionBody = x -> let y = x + 1 in y * 2
nestedArg = identity (let first = 4, second = first + 1 in second)
ifChain = x -> if x > 0 then if x > 1 then x else 1 else 0
effectfulIf = if 1 == 1 then succeed(2) else succeed(3)
`)
	src := Emit(program, absRuntime(t))
	for _, want := range []string{
		`functionBody = /* @__PURE__ */ (() => { let functionBody; functionBody = $force(Succeed((x) => { const y = (x + 1); return Succeed((y * 2)); })); return functionBody; })();`,
		`nestedArg = /* @__PURE__ */ (() => { let nestedArg; nestedArg = $force(FlatMap(Succeed(identity), ($fn) => $app($fn, (() => { const first = 4; const second = (first + 1); return second })()))); return nestedArg; })();`,
		`ifChain = /* @__PURE__ */ (() => { let ifChain; ifChain = $force(Succeed((x) => Succeed(((x > 0) ? ((x > 1) ? x : 1) : 0)))); return ifChain; })();`,
		`effectfulIf = /* @__PURE__ */ (() => { let effectfulIf; effectfulIf = ($dataEqual(1, 1) ? FlatMap(Succeed(2), ($v) => Succeed($v)) : FlatMap(Succeed(3), ($v) => Succeed($v))); return effectfulIf; })();`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("emitted module does not contain expected let/if shape:\n%s\nmodule:\n%s", want, src)
		}
	}
}

func TestClosedRecordUpdateEmitsCanonicalLiteral(t *testing.T) {
	program := checkSource(t, "record-update.quill", `
base = { y: 2, x: 1 }
updated = { ...base, x: "changed" }
`)
	src := Emit(program, absRuntime(t))
	for _, want := range []string{`({ x: 1, y: 2})`, `({ x: "changed", y: base.y})`} {
		if !strings.Contains(src, want) {
			t.Errorf("emitted module does not contain %q:\n%s", want, src)
		}
	}
	if strings.Contains(src, "...base") {
		t.Fatalf("closed update emitted a spread:\n%s", src)
	}
}

func TestRecordFieldsKeepSourceEvaluationOrder(t *testing.T) {
	program := checkSource(t, "record-order.quill", `
first = ignored -> succeed(1)
second = ignored -> succeed(2)
value = { b: first(()), a: second(()) }
`)
	src := Emit(program, absRuntime(t))
	first := strings.Index(src, "FlatMap(Succeed(first)")
	second := strings.Index(src, "FlatMap(Succeed(second)")
	if first < 0 || second < 0 || first >= second {
		t.Fatalf("record effects must run in source order b then a:\n%s", src)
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
	if strings.Count(src, "Succeed(mk)") != 1 {
		t.Fatalf("call base must be evaluated once:\n%s", src)
	}
	for _, base := range []string{`({ a: 11, b: 12, x: 13})`, `({ a: 21, b: 22, x: 23})`} {
		if strings.Count(src, base) != 1 {
			t.Fatalf("expression base %q must be evaluated once:\n%s", base, src)
		}
	}
	if !strings.Contains(src, "const $qRecordBase") {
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
	assertContains(t, src, `(s) =>`)
	assertContains(t, src, `$app`)
	assertContains(t, src, `shout`)
	assertContains(t, src, `greeting`)
}

func TestLambdasCurried(t *testing.T) {
	program := checkSource(t, "curry.quill", `
add = x -> y -> x + y
total = add(1)(2)
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, `(x) => (y) =>`)
	assertContains(t, src, `$app`)
	assertContains(t, src, `FlatMap`)
}

func TestConstructorsTagged(t *testing.T) {
	program := checkSource(t, "adt.quill", `
type Shape =
  | Circle { radius: float }
  | Rect { width: float, height: float }

box = Rect { width: 2.0, height: 3.0 }
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, `$tagged("Rect"`)
	assertContains(t, src, `width:`)
	assertContains(t, src, `height:`)
}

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
	assertContains(t, src, `v.tag === "Circle"`)
	assertContains(t, src, `v.tag === "Square"`)
	if strings.Contains(src, "default") {
		t.Fatal("match must not emit a default arm")
	}
}

func TestDoBlockUsesFlatMap(t *testing.T) {
	program := checkSource(t, "doblock.quill", `
service io : { getName: unit -> string } host
service count : { countChars: string -> int } host

title = do {
  name <- io.getName(()),
  count.countChars(name)
}
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, "FlatMap")
	assertContains(t, src, "Service(\"io\")")
	assertContains(t, src, "Service(\"count\")")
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
import { run } from "./program.mjs";
const exit = run(new Map([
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
	output, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	if strings.TrimSpace(string(output)) != "42" {
		t.Fatalf("qualified service result = %q, want 42", output)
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
import { run } from "./program.mjs";
const host = new Map([["array", {
  map(callback, _values) {
    return { _tag: "Cons", head: callback(4, 6), tail: { _tag: "Nil" } };
  },
}]]);
const exit = run(host);
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause().toString()); process.exit(1); }
process.stdout.write(JSON.stringify([value.head, value.tail._tag]));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, output, src)
	}
	if strings.TrimSpace(string(output)) != `[10,"Nil"]` {
		t.Fatalf("host callback result = %q, want [10,\"Nil\"]", output)
	}
}

func TestOperators(t *testing.T) {
	program := checkSource(t, "ops.quill", `
sum = 1 + 2
name = "a" ++ "b"
neg = -5
eq = sum == 3
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, `(1 + 2)`)
	assertContains(t, src, `("a" + "b")`)
	assertContains(t, src, `(-5)`)
	assertContains(t, src, `$dataEqual(sum, 3)`)
	assertContains(t, src, `$force`)
}

func TestMainRunsUnderNode(t *testing.T) {
	program := checkFile(t, "../../examples/j-do-failure.quill")
	runtime := absRuntime(t)
	src := Emit(program, runtime)

	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { run } from "./program.mjs";
const lines = [];
const host = new Map([
  ["out", {
    printLine(s) { lines.push(s); return null; },
  }],
]);
const exit = run(host);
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
	cmd := exec.Command("node", runner)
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
	assertContains(t, src, "Scoped(FlatMap(")
	assertContains(t, src, `"db", $provided0.db)`)
	assertContains(t, src, `"users", $provided1.users)`)
	assertContains(t, src, `"orders", $provided2.orders)`)
	assertContains(t, src, "AcquireRelease(")
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { run } from "./program.mjs";
const events = [];
const logger = {
  writeLog(message) { events.push(message); return null; },
  writeDb(id) { events.push("db:" + id); return null; },
};
const exit = run(new Map([["logger", logger]]));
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
	output, err := exec.Command("node", runner).CombinedOutput()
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
	assertContains(t, src, `const $defaults = new Map([`)
	assertContains(t, src, `pick: "logger"`)
	assertContains(t, src, `Run(main, $services, $defaults)`)
	if strings.Contains(src, "Provide(main,") {
		t.Fatal("service default lowering still wires layers at main")
	}
	if strings.Contains(src, "$default0 !== undefined") || strings.Contains(src, "defaultProxy") {
		t.Fatal("service default lowering still uses a lazy proxy")
	}
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { run } from "./program.mjs";
const events = [];
const exit = run(new Map([["observer", { record(message) { events.push(message); return null; } }]]));
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause()); process.exit(1); }
process.stdout.write(JSON.stringify(events));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("node", runner).CombinedOutput()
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
	runner := `import { run } from './program.mjs';
const events = [];
const host = new Map([
  ['config', { now() { return 9; } }],
  ['observer', { record(message) { events.push(message); return null; } }],
]);
const exit = run(host);
const [value, ok] = exit.value();
if (!ok) { console.error('program failed', exit.cause()); process.exit(1); }
process.stdout.write(JSON.stringify({ value, events }));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", filepath.Join(dir, "run.mjs")).CombinedOutput()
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
	runner := `import { run } from './program.mjs';
const events = [];
const host = new Map([['observer', { record(message) { events.push(message); return null; } }]]);
const exit = run(host);
const [value, ok] = exit.value();
if (!ok) { console.error('program failed', exit.cause()); process.exit(1); }
process.stdout.write(JSON.stringify(events));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got, want := strings.TrimSpace(string(out)), `["build attempt","fallback"]`; got != want {
		t.Fatalf("events = %s, want %s", got, want)
	}
}

func TestQuillServiceDefaultDoesNotBuildOnUntakenBranch(t *testing.T) {
	program := checkFile(t, "../../regress/service-quill-default-eager.quill")
	src := Emit(program, absRuntime(t))
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	runnerSrc := `
import { run } from "./program.mjs";
const events = [];
const exit = run(new Map([["observer", { record(message) { events.push(message); return null; } }]]));
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause().toString()); process.exit(1); }
process.stdout.write(JSON.stringify(events));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	if strings.TrimSpace(string(output)) != `[]` {
		t.Fatalf("untaken-branch default events = %q, want no builds", output)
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
import { run } from "./program.mjs";
const events = [];
const exit = run(new Map([["observer", { record(message) { events.push(message); return null; } }]]));
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause().toString()); process.exit(1); }
process.stdout.write(JSON.stringify(events));
`
	if err := os.WriteFile(runner, []byte(runnerSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, output, src)
	}
	if strings.TrimSpace(string(output)) != `["body","release logger"]` {
		t.Fatalf("release-order events = %q, want body then release", output)
	}
}

func TestMainSucceedValueUnderNode(t *testing.T) {
	program := checkSource(t, "hello.quill", `
main = succeed("hello")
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
import { run } from "./program.mjs";
const exit = run();
const [value, ok] = exit.value();
if (!ok) process.exit(1);
process.stdout.write(String(value));
`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, src)
	}
	if got := string(out); got != "hello" {
		t.Fatalf("got %q, want %q", got, "hello")
	}
}

func TestRefOperationsEmitAndRunUnderNode(t *testing.T) {
	program := checkSource(t, "ref.quill", `
type Checks = | Checked { after: int, same: bool, distinct: bool }
cell = Ref.new(1)
setResult = Ref.set(cell, 2)
other = Ref.new(2)
main = succeed(Checked { after: Ref.get(cell), same: Ref.eq(cell, cell), distinct: Ref.eq(cell, other) })
`)
	src := Emit(program, absRuntime(t))
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`
import { run } from "./program.mjs";
const exit = run();
const [value, ok] = exit.value();
if (!ok) process.exit(1);
process.stdout.write(JSON.stringify(value));
`), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, src)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	want := map[string]any{"tag": "Checked", "fields": map[string]any{"after": float64(2), "same": true, "distinct": false}}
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
	app, appErr := syntax.Parse("app.quill", "import \"lib.quill\" { id }\nmain = succeed(id(1))\n")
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

func TestEvaluationOrderIncludesSignedReferences(t *testing.T) {
	program := checkSource(t, "ordered.quill", `
type Out = | Result { got: int }
total = later(())
later : unit -> int
later = u -> 42
main = succeed(Result { got: total })
`)
	got := runEmittedResult(t, program)
	if got["got"] != float64(42) {
		t.Fatalf("forward signed binding produced %v, want 42", got["got"])
	}
}

func TestRecursiveGroupPreservesMutualCalls(t *testing.T) {
	program := checkSource(t, "mutual.quill", `
type Out = | Result { got: int }
let rec even = n -> match n == 0 { true -> 1, false -> odd(n - 1) }
let rec odd = n -> match n == 0 { true -> 0, false -> even(n - 1) }
main = succeed(Result { got: even(20) })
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
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
const [value, ok] = run().value();
if (!ok) {
  const [cause] = [run().cause()[0]];
  const { inspect } = await import('node:util');
  console.error('program failed', String(cause), inspect(cause.typed(), { depth: 8 }), inspect(cause.defect(), { depth: 8 }));
  process.exit(1);
}
process.stdout.write(JSON.stringify(value.fields));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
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
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
const [value, ok] = run().value();
if (!ok) {
  console.error('program failed', String(run().cause()[0]));
  process.exit(1);
}
process.stdout.write(JSON.stringify(value));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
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
	runner := `import { run } from "./program.mjs";
const events = [];
const exit = run(new Map([["observer", { released(resource, exit) {
 const [value, ok] = exit.value();
 events.push([resource, value, ok]); return null;
} }]]));
const [value, ok] = exit.value();
if (!ok) { console.error(exit.cause()); process.exit(1); }
console.log(JSON.stringify([value,events]));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	output, err := exec.Command("node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	if got, want := strings.TrimSpace(string(output)), `[7,[[7,7,true]]]`; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}
