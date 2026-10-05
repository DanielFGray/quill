package emit

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// The fixture is the other side of the boundary: a real ES module beside the
// regressions, so every fact below is proved against a host that throws, answers
// with a promise and calls a callback, rather than against a mock that always
// behaves well.
const foreignFixture = "../../regress/foreign-fixture.mjs"

// TestForeignRegressionsRunUnderNode runs each regress/foreign-*.quill program
// under node against the fixture and checks the value it settles on. One case per
// member kind and per conversion: a run that agrees with these is a run whose
// declaration was honoured.
func TestForeignRegressionsRunUnderNode(t *testing.T) {
	cases := []struct {
		source string
		want   string
	}{
		{"foreign-call-value", "5"},
		{"foreign-call-as-name", `"padded"`},
		{"foreign-call-default", `"hello quill"`},
		{"foreign-call-global-path", "9"},
		{"foreign-call-method", "1"},
		{"foreign-read-property", "1"},
		{"foreign-option-from-null", `"none"`},
		{"foreign-effect-typed-error", `"ENOENT: no such file: missing"`},
		{"foreign-effect-adopted-promise", `"ENOENT: no such file: missing"`},
		{"foreign-effect-member-value", `"text:quill.txt"`},
		{"foreign-js-string-name", `"tagged:quill"`},
		{"foreign-partial-application", `"text:quill.txt"`},
		// A module value, a global value and a nullary performing member, all read
		// rather than called.
		{"foreign-value-no-parameters", `{"limit":9007199254740991,"reading":7,"version":"1.0"}`},
		// A local let in a foreign argument of a top-level binding: the run is what
		// proves the binding was not lost.
		{"foreign-binding-let-argument", "4"},
	}
	for _, test := range cases {
		t.Run(test.source, func(t *testing.T) {
			src := foreignModule(t, "../../regress/"+test.source+".quill")
			got := foreignValue(t, src)
			if got != test.want {
				t.Errorf("main settled on %s, want %s\nmodule:\n%s", got, test.want, src)
			}
		})
	}
}

// A declared E of never is the member saying it cannot fail, so a host failure is
// a defect. The run ends on it and the payload is the JsError the host raised,
// which is the whole of what a defect can carry.
func TestForeignDefectReachesTheRunAsADefect(t *testing.T) {
	src := foreignModule(t, "../../regress/foreign-effect-defect.quill")
	if !strings.Contains(src, "checked((-1)), false)") {
		t.Errorf("a member declaring E never was not emitted on the defect channel:\n%s", src)
	}
	dir := foreignDir(t, src)
	runner := `import { run } from "./program.mjs";
const exit = await run();
const cause = exit.cause()[0];
if (cause.isFailure()) { console.error("the run failed instead of dying", cause.typed()); process.exit(1); }
if (!cause.isDefect()) { console.error("the run ended on neither channel"); process.exit(1); }
const [payload] = cause.defect();
process.stdout.write(JSON.stringify([payload._tag, payload.name, payload.message]));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runNode(t, dir)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got, want := strings.TrimSpace(out), `["JsError","RangeError","a negative count: -1"]`; got != want {
		t.Errorf("defect = %s, want %s", got, want)
	}
}

// A callback-taking member applied PARTIALLY reads the dispatcher when the
// application is saturated, which is inside the host's call rather than where the
// closure was built. What the callback's Effect did is read from the fixture,
// because a dispatched call runs after the program that passed it has moved on.
func TestForeignPartialCallbackReadsTheDispatcherWhenSaturated(t *testing.T) {
	src := foreignModule(t, "../../regress/foreign-callback-partial-application.quill")
	// The dispatcher is read when the partial application is SATURATED, and the
	// callback is wrapped where it is bound rather than where it was supplied, so a
	// deferred use still hands the host a function that RUNS the callback.
	assertContains(t, src, "($p1) => FlatMap(CurrentDispatcher()")
	assertContains(t, src, "Perform(() => retry(($x2) => $d0($p1($x2))), true)")
	// A callback that is itself a partial application is an arrow, applied whole.
	assertContains(t, src, "$d4((($p5) => tagged(\"re-\", $p5))($x6))")
	dir := foreignDir(t, src)
	runner := `import { run } from "./program.mjs";
import { ran } from "./foreign-fixture.mjs";
// The program never settles, by construction, so the call the host made from it
// is read after the turn it arrived on rather than after its exit.
run();
await new Promise((resolve) => { setTimeout(resolve, 20); });
process.stdout.write(JSON.stringify(ran));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runNode(t, dir)
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, src)
	}
	if got, want := strings.TrimSpace(out), `["late","re-late"]`; got != want {
		t.Errorf("the partially applied callback did %s, want %s\nmodule:\n%s", got, want, src)
	}
}

// A top-level binding's foreign arguments get no hoist buffer, so a local let in
// one becomes an IIFE rather than a const lifted past the end of the line. The run
// is what proves the binding was not lost: an IIFE that computed nothing would
// settle on a different value.
func TestForeignBindingWithALetInArgumentEmitsAnIIFE(t *testing.T) {
	src := foreignModule(t, "../../regress/foreign-binding-let-argument.quill")
	assertContains(t, src, "add((() => { const a = 1; const b = a + 1; return b; })(), $p0)")
	// Nothing was hoisted out of the binding: there is no const between the imports
	// and the first export.
	between := src[strings.Index(src, "\n\n"):strings.Index(src, "export const plusOne")]
	if strings.Contains(between, "const ") {
		t.Errorf("a statement was hoisted out of a one-line binding:\n%s", src)
	}
}

// A member with no declared parameter is a READ. `Math.PI` is a number and
// `Math.PI()` throws, so a nullary declaration names something to read whatever its
// kind - except when its result is an Effect, because an Effect is a deferred
// computation and the read has to happen when it runs.
func TestForeignValueWithNoParametersIsRead(t *testing.T) {
	src := foreignModule(t, "../../regress/foreign-value-no-parameters.quill")
	assertContains(t, src, `version: version`)
	assertContains(t, src, `limit: Number.MAX_SAFE_INTEGER`)
	// Neither is called, which is the whole of the rule.
	for _, forbidden := range []string{"version()", "MAX_SAFE_INTEGER()"} {
		if strings.Contains(src, forbidden) {
			t.Errorf("a nullary member was emitted as a call, %s:\n%s", forbidden, src)
		}
	}
	// A nullary PERFORMING member is a call inside the thunk, so the read is deferred
	// with the rest of it.
	assertContains(t, src, "Perform(() => tick(), false)")
}

// The defect channel of a nullary performing member is reachable, which is what
// makes the rule above a distinction rather than a guess: the read happens inside
// Perform, so a throw in it is captured.
func TestForeignNullaryPerformingMemberDiesOnTheDefectChannel(t *testing.T) {
	program := checkSource(t, "foreign-nullary-defect.quill", `
import foreign js "./foreign-fixture.mjs" {
  stale : Effect<{}, never, int>
}
main = stale
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, "Perform(() => stale(), false)")
	dir := foreignDir(t, src)
	runner := `import { run } from "./program.mjs";
const cause = (await run()).cause()[0];
if (!cause.isDefect()) { console.error("the run did not die"); process.exit(1); }
process.stdout.write(JSON.stringify(cause.defect()[0].name));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runNode(t, dir)
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got, want := strings.TrimSpace(out), `"RangeError"`; got != want {
		t.Errorf("the run ended on %s, want %s", got, want)
	}
}

// A JavaScript name that is not an identifier is a STRING name, so the import
// spells it as one and a global path quotes per segment.
func TestForeignStringNamesAreQuoted(t *testing.T) {
	src := foreignModule(t, "../../regress/foreign-js-string-name.quill")
	assertContains(t, src, `import { "data-tag" as tag } from "./foreign-fixture.mjs";`)
	// A bare identifier is still written bare, so the common case is unchanged.
	assertContains(t, src, `tag("quill")`)

	// The per-segment case is in a program of its own, because a global's path is
	// only read when the program uses it.
	program := checkSource(t, "foreign-string-global.quill", `
import foreign js global {
  limit : float as "Number.MAX_SAFE_INTEGER-value",
  plain : float as "Number.MAX_SAFE_INTEGER"
}
bound : float = limit
main = succeed(plain)
`)
	emitted := Emit(program, absRuntime(t))
	assertContains(t, emitted, `Number["MAX_SAFE_INTEGER-value"]`)
	assertContains(t, emitted, `Number.MAX_SAFE_INTEGER`)
}

// A dispatched callback runs as a fiber of the run that passed it, on that run's
// scheduler, so what the callback's Effect did is read from the host afterwards
// rather than from the value the program settled on. The program parks on a host
// operation nobody answers, so its Scope outlives the calls the host made from it.
func TestForeignCallbackRunsThroughTheDispatcher(t *testing.T) {
	src := foreignModule(t, "../../regress/foreign-callback-dispatched.quill")
	assertContains(t, src, "CurrentDispatcher()")
	assertContains(t, src, "note($x")
	dir := foreignDir(t, src)
	runner := `import { run } from "./program.mjs";
import { ran } from "./foreign-fixture.mjs";
// The program never settles, by construction, so the calls the host made from it
// are read after the turns they arrived on rather than after its exit.
run();
await new Promise((resolve) => { setTimeout(resolve, 20); });
process.stdout.write(JSON.stringify(ran));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runNode(t, dir)
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, src)
	}
	// The first two are the host calling back at once, the third on a later turn.
	// An empty array is what a boundary that handed JavaScript the raw arrow would
	// leave behind: the arrow returns an Effect description and nothing runs it.
	if got, want := strings.TrimSpace(out), `["first","second","later"]`; got != want {
		t.Errorf("the dispatched callbacks did %s, want %s\nmodule:\n%s", got, want, src)
	}
}

// The three declared error rows that do not name JsError all emit a DEFECT, and the
// run ends on one, which is the whole of the round-2 correction: the row is read,
// not guessed at.
func TestForeignErrorRowsThatDoNotNameJsErrorAreDefects(t *testing.T) {
	src := foreignModule(t, "../../regress/foreign-effect-error-row-not-js.quill")
	for _, member := range []string{"other", "openE", "closed"} {
		if !regexp.MustCompile(`Perform\(\(\) => ` + member + `\(.*\), false\)`).MatchString(src) {
			t.Errorf("%s is not emitted on the defect channel:\n%s", member, src)
		}
	}
	// And a row that DOES name JsError is a typed failure, which is the difference the
	// assertions above would lose if both channels were the same flag.
	typed := foreignModule(t, "../../regress/foreign-effect-typed-error.quill")
	assertContains(t, typed, `Perform(() => readText(path), true)`)

	// The run agrees with the emission: a host throw in a member whose declared row
	// does not hold JsError kills the run, and the payload is that host's error.
	for _, member := range []string{"other", "openE", "closed"} {
		t.Run(member, func(t *testing.T) {
			// A closed row of another error has to be handled to reach main, so the
			// program matches it. An open row and never need no handler: S5 refuses a
			// pattern against a row that is not closed, so the call IS main.
			run := member + `("x")`
			if member == "other" {
				run = "match " + run + " {\n  Oops { why: why } -> succeed(why)\n}"
			}
			program := checkSource(t, "foreign-row-defect.quill", `
error Oops { why: string }
import foreign js "./foreign-fixture.mjs" {
  `+member+` : string -> `+declaredRowFor(member)+`
}
main = `+run+`
`)
			dir := foreignDir(t, Emit(program, absRuntime(t)))
			runner := `import { run } from "./program.mjs";
const cause = (await run()).cause()[0];
if (!cause.isDefect()) { console.error("the run did not die", String(cause)); process.exit(1); }
const [payload] = cause.defect();
process.stdout.write(JSON.stringify([payload._tag, payload.name]));`
			if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := runNode(t, dir)
			if err != nil {
				t.Fatalf("node: %v\n%s", err, out)
			}
			want := map[string]string{
				"other":  `["JsError","Oops"]`,
				"openE":  `["JsError","OpenRow"]`,
				"closed": `["JsError","Closed"]`,
			}
			if got := strings.TrimSpace(out); got != want[member] {
				t.Errorf("%s ended on %s, want %s", member, got, want[member])
			}
		})
	}
}

// declaredRowFor is the declared error row each of the three members in the
// regression above promises. They are the three rows that do not name JsError.
func declaredRowFor(member string) string {
	switch member {
	case "other":
		return "Effect<{}, (Oops), string>"
	case "openE":
		return "Effect<{}, e, string>"
	}
	return "Effect<{}, never, string>"
}
func TestForeignEmissionIsTheShapeTheDesignSettlesOn(t *testing.T) {
	cases := []struct {
		source string
		want   []string
		absent []string
	}{
		{
			source: "foreign-call-value",
			want:   []string{`import { add } from "./foreign-fixture.mjs";`, `export const sum = /* @__PURE__ */ add(2, 3);`},
			// A value crosses with no boundary at all, so no runtime name is spent.
			absent: []string{"Perform", "fromNullable"},
		},
		{
			source: "foreign-call-as-name",
			want:   []string{`import { rename as trim } from "./foreign-fixture.mjs";`, `trim("  padded  ")`},
		},
		{
			source: "foreign-call-default",
			want:   []string{`import greet from "./foreign-fixture.mjs";`},
		},
		{
			source: "foreign-call-global-path",
			want:   []string{`export const widest = /* @__PURE__ */ Math.max(1.0, 9.0);`},
			// A global import names no package, so the module block says nothing of it.
			absent: []string{"foreign-fixture", `from "global"`},
		},
		{
			source: "foreign-call-method",
			// `as` names the JavaScript member, so both members read bag.bump() and
			// the second costs nothing: a method has no import of its own.
			want:   []string{"bag.bump()", "bag.bump()"},
			absent: []string{"bump,", "bumpAgain"},
		},
		{
			source: "foreign-read-property",
			want:   []string{"empty.size"},
			absent: []string{"empty.size("},
		},
		{
			source: "foreign-option-from-null",
			want:   []string{`fromNullable(find("beta"))`},
		},
		{
			source: "foreign-effect-typed-error",
			// Both halves in one operation, on the channel the declared E picked.
			want: []string{`Perform(() => readText(path), true)`},
		},
		{
			source: "foreign-effect-adopted-promise",
			want:   []string{`Perform(() => readLater(path), true)`, `Perform(() => fromNullable(maybeLater(count)), true)`},
		},
		{
			source: "foreign-effect-member-value",
			// An effect member returns a runtime Effect value, so the call is not
			// wrapped: the boundary belongs to the member it is handed.
			want:   []string{"lift(Perform(() => readText(path), true))"},
			absent: []string{"Perform(() => lift("},
		},
		{
			source: "foreign-callback-dispatched",
			// A callback returning Effect crosses the dispatcher, so the call reads
			// the dispatcher off the running fiber and runs each call through it.
			want: []string{"CurrentDispatcher()", "note($x"},
		},
	}
	for _, test := range cases {
		t.Run(test.source, func(t *testing.T) {
			src := foreignModule(t, "../../regress/"+test.source+".quill")
			for _, fragment := range test.want {
				assertContains(t, src, fragment)
			}
			for _, fragment := range test.absent {
				if strings.Contains(src, fragment) {
					t.Errorf("emission mentions %q, which this declaration must not reach:\n%s", fragment, src)
				}
			}
		})
	}
}

// Only what the program uses is imported, and one JavaScript target is imported
// once however many members name it.
func TestForeignImportsOnlyWhatIsUsed(t *testing.T) {
	src := foreignModule(t, "../../regress/foreign-call-value.quill")
	for _, unused := range []string{"greet", "checked", "find", "lift"} {
		if strings.Contains(src, unused) {
			t.Errorf("an unused member reached the module: %s\n%s", unused, src)
		}
	}
	if got, want := strings.Count(src, "add"), 2; got != want {
		t.Errorf("add appears %d times in the module, want %d (the clause and the one call):\n%s", got, want, src)
	}
}

// A member used as a value rather than called is its own target, except a method
// or a property, which is a member of a receiver the value does not have yet: the
// value is the closure that applies it.
func TestForeignMemberAsAValue(t *testing.T) {
	program := checkSource(t, "foreign-value.quill", `
import foreign js "./foreign-fixture.mjs" {
  add : int -> int -> int,
  type Bag,
  newBag : unit -> Bag,
  method bumpBag : Bag -> int as "bump",
  property size : Bag -> int
}
twice : (int -> int -> int) -> int = f -> f(3, 4)
through : (Bag -> int) -> int = f -> f(newBag(()))
read : (Bag -> int) -> int = f -> f(newBag(()))
main = succeed(twice(add) + through(bumpBag) + read(size))
`)
	src := Emit(program, absRuntime(t))
	// A bare name is a use supplying no arguments, so it is the closure over every
	// declared parameter. That is one rule, not three: the operation is the same one
	// a saturated call makes, with the missing arguments as the closure's own.
	assertContains(t, src, "twice(($p0, $p1) => add($p0, $p1))")
	// A method or a property is a member of its receiver, and the receiver is its
	// first parameter, so the closure takes the receiver first.
	assertContains(t, src, "through(($p2) => $p2.bump())")
	assertContains(t, src, "read(($p3) => $p3.size)")
}

// A performing member used as a value is `(p) => Perform(...)`: its declared type
// is `A -> Effect<...>`, and that is what its value is.
func TestForeignPerformingMemberAsAValue(t *testing.T) {
	program := checkSource(t, "foreign-effect-value.quill", `
import foreign js "./foreign-fixture.mjs" {
  readText : string -> Effect<{}, (JsError), string>,
  effect lift : Effect<r, e, a> -> Effect<r, e, a>
}
carried : (Effect<{}, (JsError), string> -> Effect<{}, (JsError), string>) -> Effect<{}, (JsError), string> = f -> f(readText("quill.txt"))
main = match carried(lift) {
  JsError { message: why } -> succeed(why)
}
`)
	src := Emit(program, absRuntime(t))
	// An effect member returns a runtime Effect value, so its own closure carries no
	// boundary (D64.1).
	assertContains(t, src, "carried(($p0) => lift($p0))")
	assertContains(t, src, "Perform(() => readText(\"quill.txt\"), true)")
}

// A partial application of a plain member is the operation over the arguments it is
// missing, so the host call happens ONCE where the application happens rather than
// on every application of the result.
func TestForeignPartialApplicationIsTheOperationOverTheRest(t *testing.T) {
	program := checkSource(t, "foreign-partial.quill", `
import foreign js "./foreign-fixture.mjs" {
  add : int -> int -> int,
  readText : string -> Effect<{}, never, string>
}
plusOne : int -> int = add(1)
start : string -> Effect<{}, never, string> = readText
main = do {
  total <- succeed(plusOne(2)),
  succeed(total)
}
`)
	src := Emit(program, absRuntime(t))
	assertContains(t, src, "export const plusOne = ($p0) => add(1, $p0);")
	assertContains(t, src, "export const start = ($p1) => Perform(() => readText($p1), false);")
	if strings.Contains(src, "apply2(add(1)") || strings.Contains(src, "apply1(Perform") {
		t.Errorf("a partial foreign application re-enters the host through an arity helper:\n%s", src)
	}
}

// A pure member cannot take a callback returning Effect, because registering that
// callback is an effect. The checker refuses the declaration (S22), so the emitter
// is never handed one to lower.
func TestPureMemberWithAnEffectCallbackNeverReachesEmission(t *testing.T) {
	_, diagnostics := checker.Check(mustParse(t, `
import foreign js "./foreign-fixture.mjs" {
  onData : (int -> Effect<{}, never, unit>) -> int
}
main = succeed(onData(n -> succeed(())))
`))
	for _, diagnostic := range diagnostics {
		if strings.Contains(diagnostic.Message, "S22") {
			return
		}
	}
	t.Fatalf("a pure member taking an Effect callback was not refused: %v", diagnostics)
}

// An Option anywhere but the result is refused by S23, so emission never has to
// decide what to do with a conversion the boundary does not have.
func TestOptionOutsideTheResultIsRefusedBeforeEmission(t *testing.T) {
	_, diagnostics := checker.Check(mustParse(t, `
import foreign js "./foreign-fixture.mjs" {
  unwrap : Option<int> -> int
}
main = succeed(unwrap(Some { value: 1 }))
`))
	for _, diagnostic := range diagnostics {
		if strings.Contains(diagnostic.Message, "S23") {
			return
		}
	}
	t.Fatalf("a foreign member taking an Option was not refused: %v", diagnostics)
}

func mustParse(t *testing.T, source string) *syntax.File {
	t.Helper()
	file, diagnostics := syntax.Parse("foreign-value.quill", source)
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	return file
}

// foreignModule emits one regress/foreign-*.quill file.
func foreignModule(t *testing.T, path string) string {
	t.Helper()
	return Emit(checkFile(t, path), absRuntime(t))
}

// foreignDir writes an emitted module and the fixture beside it, so the module's
// relative import of the fixture resolves the way it does in the corpus.
func foreignDir(t *testing.T, src string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile(foreignFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "foreign-fixture.mjs"), fixture, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// foreignValue runs an emitted module under node and reports the value main
// settled on as JSON, so a string and a number read differently.
func foreignValue(t *testing.T, src string) string {
	t.Helper()
	dir := foreignDir(t, src)
	runner := `import { run } from "./program.mjs";
const exit = await run();
const [value, ok] = exit.value();
if (!ok) { console.error(String(exit.cause()[0])); process.exit(1); }
process.stdout.write(JSON.stringify(value));`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(runner), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runNode(t, dir)
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, src)
	}
	var value any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &value); err != nil {
		t.Fatalf("the run did not report a JSON value: %q", out)
	}
	return strings.TrimSpace(out)
}

// runNode runs the run.mjs in dir, which imports the emitted program beside it.
func runNode(t *testing.T, dir string) (string, error) {
	t.Helper()
	output, err := exec.Command("node", filepath.Join(dir, "run.mjs")).CombinedOutput()
	return string(output), err
}
