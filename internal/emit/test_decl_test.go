package emit

import (
	"strconv"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// testedProgram is a module with no tests. The test declarations below are added
// in front of it, so a comparison of the two builds isolates what the tests add.
const testedProgram = `double = (n) -> n + n
main = ok(double(2))
`

const testDeclarations = `test "double holds" = expect(double(2) == 4)
test "double breaks" = expect(double(2) == 5)
`

// runnerSource runs every test in $tests and prints one line per test, in the
// form the quill test runner prints.
func runnerSource(t *testing.T) string {
	return `import { Run } from ` + strconv.Quote(absRuntime(t)) + `;
import { $tests } from "./program.mjs";
for (const t of $tests) {
  const exit = await Run(t.effect, new Map());
  if (exit.isSuccess()) {
    console.log("ok " + t.name);
  } else {
    const [cause] = exit.cause();
    const [error, typed] = cause.typed();
    console.log("FAIL " + t.name + ": " + (typed ? error.message : cause.toString()));
  }
}
`
}

// TestProductionBuildIgnoresTests holds the production JavaScript byte-identical
// with and without the test declarations. The source map is not compared: it
// records source positions and embeds the source text, so it changes with the
// tests even when the code does not.
func TestProductionBuildIgnoresTests(t *testing.T) {
	plain := checkSource(t, "app.quill", testedProgram)
	withTests := checkSource(t, "app.quill", testDeclarations+testedProgram)

	bare := EmitModule(plain, absRuntime(t), Origin{Name: "app.quill", Source: testedProgram}, Options{})
	built := EmitModule(withTests, absRuntime(t), Origin{Name: "app.quill", Source: testDeclarations + testedProgram}, Options{})
	if built.JS != bare.JS {
		t.Fatalf("production JavaScript differs with tests present:\n--- without\n%s\n--- with\n%s", bare.JS, built.JS)
	}
	if strings.Contains(built.JS, "$test") {
		t.Fatalf("production build emits test code:\n%s", built.JS)
	}
}

// TestTestBuildRunsEachTest runs the test build under node. The holding test
// succeeds, and the breaking test fails with the source text of its claim.
func TestTestBuildRunsEachTest(t *testing.T) {
	source := testDeclarations + testedProgram
	module := EmitModule(checkSource(t, "app.quill", source), absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{Tests: true})
	out, err := runNodeOn(t, module.JS, runnerSource(t))
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, module.JS)
	}
	want := "ok double holds\nFAIL double breaks: expect(double(2) == 5) failed\n"
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

// TestTestBuildRunsWithProvidedFake runs a test that needs a service. The layer
// is a fake the test provides, so the test's requirements are empty and it runs
// with no host.
func TestTestBuildRunsWithProvidedFake(t *testing.T) {
	source := "service clock : { now: unit -> int }\n" +
		"fixedClock : Effect<never, never, { clock: { now: unit -> int } }>\n" +
		"fixedClock = ok({ clock: { now: ignored -> 1 } })\n" +
		"test \"reads the fake clock\" = provide { fixedClock } in do {\n" +
		"  now <- clock.now(),\n" +
		"  expect(now == 1)\n" +
		"}\n" +
		"main = ok(0)\n"
	module := EmitModule(checkSource(t, "app.quill", source), absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{Tests: true})
	out, err := runNodeOn(t, module.JS, runnerSource(t))
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, module.JS)
	}
	if want := "ok reads the fake clock\n"; string(out) != want {
		t.Fatalf("got %q, want %q", out, want)
	}
}

// TestTestNeedingServiceWithoutProvideIsRefused checks S24: a test whose body
// needs a service that nothing provides fails at the test, because the runner
// gives it no host.
func TestTestNeedingServiceWithoutProvideIsRefused(t *testing.T) {
	source := "service clock : { now: unit -> int }\n" +
		"test \"reads the clock\" = do {\n" +
		"  now <- clock.now(),\n" +
		"  expect(now == 1)\n" +
		"}\n" +
		"main = ok(0)\n"
	parsed, parseErrors := syntax.Parse("app.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse: %v", parseErrors)
	}
	_, diagnostics := checker.Check(parsed)
	if len(diagnostics) == 0 {
		t.Fatal("a test needing a service no provide supplies was accepted")
	}
	if !strings.Contains(diagnostics[0].Message, "needs clock,") {
		t.Fatalf("diagnostic does not name the service: %s", diagnostics[0].Message)
	}
}
