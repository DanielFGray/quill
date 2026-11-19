package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/testutil"
)

// Each test below drives one source of an int that the host can supply through the boundary
// walk (design.md#guarantee condition 1): it fails under -check-int with an int out of range,
// passes with an int in range, and a default build emits nothing for it.

const boundaryTypes = `import "quill/prelude"

type Box = Wrap { n : int }
type List<a> = Nil | Cons { head : a, tail : List<a> }
`

// A Quill function that a foreign member calls gets its int arguments from the host.
func TestCheckIntTestsCallbackArguments(t *testing.T) {
	source := `import foreign js global { each : (int -> int) -> int as "host.each" }
test "t" = expect(each(x -> x) == 5)
`
	bad := `globalThis.host = { each: (f) => f(2 ** 53) };`
	good := `globalThis.host = { each: (f) => f(5) };`
	assertBoundary(t, source, bad, good, "int argument of a callback given to each out of range: 9007199254740992")
}

// A foreign result holds an int inside an Option, a tuple, a user data type, and a generic
// recursive data type: each is read through the same walk as an int result.
func TestCheckIntTestsIntsInsideShapes(t *testing.T) {
	cases := []struct {
		name, declaration, use, bad, good, want string
	}{
		{"option", "maybe : unit -> Option<int> as \"host.value\"", "maybe(())", "2 ** 53", "7", "int result of maybe out of range: 9007199254740992"},
		{"tuple", "pair : unit -> (int, int) as \"host.value\"", "pair(())", "[1, -0]", "[1, 2]", "int result of pair out of range: -0"},
		{"data", "box : unit -> Box as \"host.value\"", "box(())", "{ n: 2 ** 53 }", "{ n: 3 }", "int result of box out of range: 9007199254740992"},
		{"recursive generic data", "list : unit -> List<int> as \"host.value\"", "list(())", `{ _tag: "Cons", head: 1, tail: { _tag: "Cons", head: 1.5, tail: { _tag: "Nil" } } }`, `{ _tag: "Cons", head: 1, tail: { _tag: "Nil" } }`, "int result of list out of range: 1.5"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			source := boundaryTypes + "import foreign js global { " + c.declaration + " }\n" +
				"test \"t\" = expect(" + c.use + " == " + c.use + ")\n"
			assertBoundary(t, source, "globalThis.host = { value: () => ("+c.bad+") };", "globalThis.host = { value: () => ("+c.good+") };", c.want)
		})
	}
}

// A public function is called by JavaScript, which fills its parameters. The module's own calls
// stay unwrapped.
func TestCheckIntTestsExportedParameters(t *testing.T) {
	source := boundaryTypes + `
pub double : int -> int
pub double = x -> x + x
pub optional : Option<int> -> int
pub optional = o -> 1
pub inBox : Box -> int
pub inBox = b -> match b { Wrap { n: k } -> k }
pub inList : List<int> -> int
pub inList = l -> 1
pub twice : (int -> int, int) -> int
pub twice = (f, x) -> f(f(x))
helper : int -> int
helper = x -> x
pub depth : int -> int
pub let stacksafe depth = n -> if n <= 0 then 0 else 1 + depth(n - 1)
pub fromHost : unit -> int
pub fromHost = u -> double(3)
pub bump : (Add<a, a, a>) => (a, int) -> a
pub bump = (x, n) -> x + x
`
	program := checkSource(t, "export-int.quill", source)
	origin := Origin{Name: "export-int.quill", Source: source}
	plain := EmitModule(program, absRuntime(t), origin, Options{}).JS
	checked := EmitModule(program, absRuntime(t), origin, Options{CheckInt: true}).JS
	if strings.Contains(plain, "isSafeInteger") || !strings.Contains(plain, "export const double = ") {
		t.Fatalf("a default build wraps an export:\n%s", plain)
	}
	if !strings.Contains(checked, "double(3)") {
		t.Fatalf("a call inside the module is not a plain call:\n%s", checked)
	}
	probe := func(call string) string {
		return runModule(t, checked, "try { "+call+"; process.stdout.write('ok'); } catch (e) { process.stdout.write(e.message); }")
	}
	for _, c := range []struct{ call, want string }{
		{"m.double(2 ** 53)", "int argument of double out of range: 9007199254740992"},
		{"m.optional({ _tag: 'Some', value: -0 })", "int argument of optional out of range: -0"},
		{"m.inBox({ n: 2 ** 53 })", "int argument of inBox out of range: 9007199254740992"},
		{"m.inList({ _tag: 'Cons', head: 1, tail: { _tag: 'Cons', head: 2 ** 53, tail: { _tag: 'Nil' } } })", "int argument of inList out of range: 9007199254740992"},
		{"m.twice((n) => n, 2 ** 53)", "int argument of twice out of range: 9007199254740992"},
		{"m.twice((n) => n, 3)", "ok"},
		{"if (m.double(4) !== 8) throw new Error('wrong')", "ok"},
		{"m.optional({ _tag: 'None' })", "ok"},
		{"m.inBox({ n: 4 })", "ok"},
		// A constrained export takes its dictionaries first; the wrapper forwards them.
		{"m.bump({ add: (a, b) => a + b }, 1, 2 ** 53)", "int argument of bump out of range: 9007199254740992"},
		{"if (m.bump({ add: (a, b) => a + b }, 1, 2) !== 2) throw new Error('wrong')", "ok"},
		{"m.helper(2 ** 53)", "int argument of helper out of range: 9007199254740992"},
		// A stacksafe export is a plain function for JavaScript, and its wrapper tests the same way.
		{"m.depth(2 ** 53)", "int argument of depth out of range: 9007199254740992"},
		{"if (m.depth(3) !== 3) throw new Error('wrong')", "ok"},
		{"m.fromHost()", "ok"},
	} {
		if got := probe(c.call); got != c.want {
			t.Errorf("%s: got %q, want %q", c.call, got, c.want)
		}
	}
	// The walk reverses for a function a caller gives an export: the export, not the host,
	// supplies the callback's arguments, so the callback sees tested ints only.
	if got := probe("m.twice((n) => { if (n !== 3 && n !== 5) throw new Error('saw ' + n); return n + 2; }, 3)"); got != "ok" {
		t.Errorf("callback arguments through an export: got %q", got)
	}
	if arity := runModule(t, checked, "process.stdout.write(String(m.twice.length) + String(m.double.length));"); arity != "21" {
		t.Errorf("an export's arity = %q, want 21", arity)
	}
}

// A value of a data type the module reaches only through a namespace carries the declared
// constructor's name as its tag, `Wrap` and not `Lib.Wrap`, so the guard of an export tests
// the fields under that tag (design.md#namespace-imports).
func TestCheckIntTestsDataOfANamespace(t *testing.T) {
	lib, errors := syntax.Parse("lib.quill", "pub type Box = Empty | Wrap { n: int }\n")
	if len(errors) != 0 {
		t.Fatal(errors)
	}
	app, errors := syntax.Parse("main.quill", `import "lib.quill" as Lib
pub inBox : Lib.Box -> int
pub inBox = b -> match b { Lib.Empty -> 0, Lib.Wrap { n: k } -> k }
`)
	if len(errors) != 0 {
		t.Fatal(errors)
	}
	programs, diagnostics := checker.CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	dir := t.TempDir()
	for _, name := range []string{"lib.quill", "main.quill"} {
		js := EmitModule(programs[name], absRuntime(t), Origin{Name: name}, Options{CheckInt: true}).JS
		if err := os.WriteFile(filepath.Join(dir, strings.TrimSuffix(name, ".quill")+".js"), []byte(js), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`const m = await import('./main.js');
try { m.inBox({ _tag: 'Wrap', n: 2 ** 53 }); process.stdout.write('no throw'); } catch (e) { process.stdout.write(e.message); }`), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	if want := "int argument of inBox out of range: 9007199254740992"; string(output) != want {
		t.Fatalf("guard outcome = %q, want %q", output, want)
	}
}

// A host service answers with ints Quill cannot vouch for, and calls the callbacks Quill gives it.
func TestCheckIntTestsServiceMembers(t *testing.T) {
	source := `service hostSvc : { tick : int -> int, each : (int -> int) -> int }

pub readTick : unit -> Effect<{ hostSvc }, never, int>
pub readTick = u -> do { hostSvc.tick(1) }
pub readEach : unit -> Effect<{ hostSvc }, never, int>
pub readEach = u -> do { hostSvc.each(x -> x) }
`
	program := checkSource(t, "service-int.quill", source)
	origin := Origin{Name: "service-int.quill", Source: source}
	plain := EmitModule(program, absRuntime(t), origin, Options{}).JS
	checked := EmitModule(program, absRuntime(t), origin, Options{CheckInt: true}).JS
	if strings.Contains(plain, "isSafeInteger") {
		t.Fatalf("a default build tests a service answer:\n%s", plain)
	}
	run := func(call, host string) string {
		return runModule(t, checked, `import { Run } from `+strconv.Quote(absRuntime(t))+`;
const exit = await Run(m.`+call+`(), new Map([['hostSvc', `+host+`]]));
const [cause] = exit.cause();
process.stdout.write(exit.isSuccess() ? 'ok' : String(cause?.toString()));`)
	}
	for _, c := range []struct{ call, host, want string }{
		{"readTick", "{ tick: () => 2 ** 53, each: (f) => f(1) }", "int result of service hostSvc.tick out of range: 9007199254740992"},
		{"readTick", "{ tick: () => 4, each: (f) => f(1) }", "ok"},
		{"readEach", "{ tick: () => 1, each: (f) => f(2 ** 53) }", "int argument of a callback given to service hostSvc.each out of range: 9007199254740992"},
		{"readEach", "{ tick: () => 1, each: (f) => f(5) }", "ok"},
	} {
		if got := run(c.call, c.host); !strings.Contains(got, c.want) {
			t.Errorf("%s with %s: got %q, want it to contain %q", c.call, c.host, got, c.want)
		}
	}
}

// assertBoundary runs the source's one test with a host that supplies bad, then with one that
// supplies good, under -check-int. The first must end in a defect that contains want; the
// second must pass; and a default build must pass with the bad host, since it tests nothing.
func assertBoundary(t *testing.T, source, bad, good, want string) {
	t.Helper()
	program := checkSource(t, "boundary.quill", source)
	origin := Origin{Name: "boundary.quill", Source: source}
	checked := EmitModule(program, absRuntime(t), origin, Options{Tests: true, CheckInt: true}).JS
	plain := EmitModule(program, absRuntime(t), origin, Options{Tests: true}).JS
	if strings.Contains(plain, "isSafeInteger") {
		t.Fatalf("a default build tests an int:\n%s", plain)
	}
	outcome := func(js, host string) (bool, string) { return testOutcome(t, js, host) }
	if success, cause := outcome(checked, bad); success || !strings.Contains(cause, want) {
		t.Errorf("checked build with an int out of range: success=%v cause=%q, want a defect containing %q", success, cause, want)
	}
	if success, cause := outcome(checked, good); !success {
		t.Errorf("checked build with an int in range failed: %q", cause)
	}
	if success, cause := outcome(plain, bad); !success && strings.Contains(cause, "out of range") {
		t.Errorf("default build tested an int: %q", cause)
	}
}

// runModule writes js as a module, imports it as m, runs script after the import, and returns
// what the script printed. A script may carry its own imports, which come first.
func runModule(t *testing.T, js, script string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	imports, body := splitImports(script)
	runner := imports + "\nconst m = await import('./program.mjs');\n" + body
	runnerPath := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runnerPath, []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runnerPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	return string(output)
}

// splitImports separates the leading import lines of a script from the rest, because a static
// import must come before the dynamic import of the module under test.
func splitImports(script string) (imports, body string) {
	lines := strings.Split(script, "\n")
	for len(lines) > 0 && (strings.HasPrefix(lines[0], "import ") || strings.TrimSpace(lines[0]) == "") {
		imports += lines[0] + "\n"
		lines = lines[1:]
	}
	return imports, strings.Join(lines, "\n")
}

// A foreign member that declares a type variable in its result answers at the type its use
// gives the variable, and the walk tests the ints there.
func TestCheckIntTestsGenericForeignResult(t *testing.T) {
	source := `import foreign js global { items : unit -> Array<a> as "host.value" }
ints : unit -> Array<int>
ints = u -> items(())
test "t" = expect(ints(()) == ints(()))
`
	assertBoundary(t, source, "globalThis.host = { value: () => [1, 2 ** 53] };", "globalThis.host = { value: () => [1, 2] };", "int result of items out of range: 9007199254740992")
}

// testOutcome runs the module's first test after host, a script that sets up the host, and
// reports whether it passed and the cause when it did not.
func testOutcome(t *testing.T, js, host string) (bool, string) {
	t.Helper()
	out := runModule(t, js, `import { Run } from `+strconv.Quote(absRuntime(t))+`;
`+host+`
const exit = await Run(m.$tests[0].effect);
const [cause] = exit.cause();
process.stdout.write(JSON.stringify({ success: exit.isSuccess(), cause: String(cause?.toString()) }));`)
	var result struct {
		Success bool   `json:"success"`
		Cause   string `json:"cause"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("outcome %q: %v", out, err)
	}
	return result.Success, result.Cause
}

// A host object keeps its identity, its prototype getters and its methods' receiver: the guard
// tests its ints in place and returns the object itself.
func TestCheckIntKeepsHostObjectIntact(t *testing.T) {
	source := `import foreign js global { each : (({ n : int, check : int -> int }) -> bool) -> bool as "host.each" }
test "t" = expect(each(ev -> ev.n + ev.check(1) == 6))
`
	host := `class Ev {
  get n() { return %s; }
  check(x) { return this === ev && this.n === 4 ? x + 1 : -100; }
}
const ev = new Ev();
globalThis.host = { each: (cb) => cb(ev) };`
	assertBoundary(t, source, strings.Replace(host, "%s", "2 ** 53", 1), strings.Replace(host, "%s", "4", 1),
		"int argument of a callback given to each out of range: 9007199254740992")
}

// The limit of -check-int: a function field of a host object is not wrapped, because a wrapper
// would need a new object, and a copy or a proxy of a host object loses its brand and receiver.
// So the int that such a function returns is not tested. A bare function value is wrapped.
func TestCheckIntDoesNotWrapFunctionFieldOfHostObject(t *testing.T) {
	source := `import foreign js global {
  each : (({ check : int -> int }) -> bool) -> bool as "host.each",
  call : (int -> int) -> bool as "host.call"
}
test "field" = expect(each(ev -> ev.check(1) > 0))
test "bare" = expect(call(x -> x))
`
	program := checkSource(t, "limit.quill", source)
	js := EmitModule(program, absRuntime(t), Origin{Name: "limit.quill", Source: source}, Options{Tests: true, CheckInt: true}).JS
	out := runModule(t, js, `import { Run } from `+strconv.Quote(absRuntime(t))+`;
globalThis.host = { each: (cb) => cb({ check: () => 2 ** 53 }), call: (f) => f(2 ** 53) > 0 };
const outcomes = [];
for (const test of m.$tests) {
  const exit = await Run(test.effect);
  outcomes.push(exit.isSuccess() ? "pass" : "fail");
}
process.stdout.write(outcomes.join());`)
	if out != "pass,fail" {
		t.Errorf("outcomes = %s, want pass,fail: the field's result is untested and the bare function's argument is tested", out)
	}
}

// A guard that only tests ints returns the value it was given, so an array, a record, a tuple
// and a data value keep their identity and every property.
func TestCheckIntGuardKeepsIdentityOfTestedValues(t *testing.T) {
	source := boundaryTypes + `import foreign js global {
  items : unit -> Array<int> as "host.items",
  record : unit -> { n : int } as "host.record",
  pair : unit -> (int, int) as "host.pair",
  box : unit -> Box as "host.box",
  list : unit -> List<int> as "host.list"
}
pub getItems : unit -> Array<int>
pub getItems = u -> items(())
pub getRecord : unit -> { n : int }
pub getRecord = u -> record(())
pub getPair : unit -> (int, int)
pub getPair = u -> pair(())
pub getBox : unit -> Box
pub getBox = u -> box(())
pub getList : unit -> List<int>
pub getList = u -> list(())
`
	program := checkSource(t, "identity.quill", source)
	js := EmitModule(program, absRuntime(t), Origin{Name: "identity.quill", Source: source}, Options{CheckInt: true}).JS
	got := runModule(t, js, `const values = {
  items: [1, 2], record: { n: 1 }, pair: [1, 2], box: { n: 3 },
  list: { _tag: "Cons", head: 1, tail: { _tag: "Nil" } },
};
globalThis.host = Object.fromEntries(Object.entries(values).map(([k, v]) => [k, () => v]));
const same = [
  m.getItems() === values.items, m.getRecord() === values.record, m.getPair() === values.pair,
  m.getBox() === values.box, m.getList() === values.list,
];
process.stdout.write(same.join());`)
	if got != "true,true,true,true,true" {
		t.Errorf("identity kept = %s", got)
	}
}

// A host that matches callbacks by identity (on(f), then off(f)) finds the callback it was
// given, because a function value gets one wrapper per direction.
func TestCheckIntWrapperKeepsFunctionIdentity(t *testing.T) {
	source := `import foreign js global {
  on : (int -> int) -> unit as "host.on",
  off : (int -> int) -> unit as "host.off",
  size : unit -> int as "host.size"
}
f = x -> x
test "t" = do {
  a <- sync(() -> on(f)),
  b <- sync(() -> off(f)),
  n <- sync(() -> size(())),
  expect(n == 0)
}
`
	host := `const listeners = new Set();
globalThis.host = { on: (f) => { listeners.add(f); }, off: (f) => { listeners.delete(f); }, size: () => listeners.size };`
	program := checkSource(t, "listeners.quill", source)
	js := EmitModule(program, absRuntime(t), Origin{Name: "listeners.quill", Source: source}, Options{Tests: true, CheckInt: true}).JS
	if success, cause := testOutcome(t, js, host); !success {
		t.Errorf("off(f) did not remove the listener on(f) added: %q", cause)
	}
}

// A Promise a host member returns resolves to a tested value.
func TestCheckIntTestsPromiseResult(t *testing.T) {
	source := `import foreign js global { later : unit -> Promise<int> as "host.later" }
test "t" = do {
  v <- promise(() -> later(())),
  expect(v == v)
}
`
	assertBoundary(t, source, "globalThis.host = { later: () => Promise.resolve(2 ** 53) };", "globalThis.host = { later: () => Promise.resolve(1) };",
		"int result of later out of range: 9007199254740992")
}

// A record Quill made and hands to the host is plain data, so the guard that wraps its function
// field returns a copy, and the host's call of that field is tested.
func TestCheckIntWrapsFunctionFieldOfQuillRecord(t *testing.T) {
	source := `import foreign js global { take : ({ f : int -> int }) -> int as "host.take" }
test "t" = expect(take({ f: x -> x }) == 1)
`
	assertBoundary(t, source, "globalThis.host = { take: (r) => r.f(2 ** 53) };", "globalThis.host = { take: (r) => r.f(1) };",
		"int argument of a callback given to take out of range: 9007199254740992")
}
