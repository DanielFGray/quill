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

func TestIntChecksUseDefectAndLeaveOtherNumbersAlone(t *testing.T) {
	source := `import foreign js global { outside : unit -> int as "unsafeInt.outside" }
test "overflow" = expect(9007199254740991 + 1 == 0)
test "foreign result out of contract is caught at the boundary" = expect(-outside(()) == 0)
test "subtraction overflow" = expect(-9007199254740991 - 1 == 0)
test "multiplication overflow" = expect(9007199254740991 * 2 == 0)
test "in range" = do { expect(9007199254740990 + 1 == 9007199254740991) }
test "negation" = do { expect(-(-9007199254740991) == 9007199254740991) }
test "subtract and multiply" = do { expect(10 - 4 == 6), expect(3 * 4 == 12) }
test "float" = expect(9007199254740992.0 + 1.0 == 9007199254740992.0)
test "intermediate positive overflow" = expect((9007199254740991 + 2) - 9007199254740991 == 1)
test "intermediate negative overflow" = expect((-9007199254740991 - 2) + 9007199254740991 == -1)
`
	program := checkSource(t, "int-checks.quill", source)
	checked := EmitModule(program, absRuntime(t), Origin{Name: "int-checks.quill", Source: source}, Options{Tests: true, CheckInt: true})
	unchecked := EmitModule(program, absRuntime(t), Origin{Name: "int-checks.quill", Source: source}, Options{Tests: true})
	if strings.Contains(unchecked.JS, "$checkInt") {
		t.Fatalf("default test emission has int checks:\n%s", unchecked.JS)
	}
	if defaultJS := Emit(program, absRuntime(t)); strings.Contains(defaultJS, "$checkInt") {
		t.Fatalf("default build has int checks:\n%s", defaultJS)
	}

	dir := t.TempDir()
	programPath := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(programPath, []byte(checked.JS), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := `import { Run } from ` + strconv.Quote(absRuntime(t)) + `;
globalThis.unsafeInt = { outside: () => 9007199254740992 };
const { $tests } = await import('./program.mjs');
const outcomes = [];
for (const test of $tests) {
  const exit = await Run(test.effect);
  const [cause] = exit.cause();
  outcomes.push({ success: exit.isSuccess(), defect: cause?.defect()[1] ?? false, cause: cause?.toString() });
}
process.stdout.write(JSON.stringify(outcomes));`
	runnerPath := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runnerPath, []byte(runner), 0o600); err != nil {
		t.Fatal(err)
	}
	output, err := testutil.NodeCommand(nil, "node", runnerPath).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, output)
	}
	var outcomes []struct {
		Success bool   `json:"success"`
		Defect  bool   `json:"defect"`
		Cause   string `json:"cause"`
	}
	if err := json.Unmarshal(output, &outcomes); err != nil {
		t.Fatalf("decode outcomes %q: %v", output, err)
	}
	if len(outcomes) != 10 {
		t.Fatalf("got %d outcomes, want 10: %s", len(outcomes), output)
	}
	if outcomes[0].Success || !outcomes[0].Defect || !strings.Contains(outcomes[0].Cause, "int + out of range: 9007199254740991 + 1") {
		t.Fatalf("overflow outcome = %+v, want defect naming the operation and operands", outcomes[0])
	}
	if outcomes[1].Success || !outcomes[1].Defect || !strings.Contains(outcomes[1].Cause, "int result of outside out of range: 9007199254740992") {
		t.Fatalf("foreign boundary outcome = %+v, want defect naming the foreign member and value", outcomes[1])
	}
	for i, operation := range []string{"int - out of range: -9007199254740991 - 1", "int * out of range: 9007199254740991 * 2"} {
		outcome := outcomes[i+2]
		if outcome.Success || !outcome.Defect || !strings.Contains(outcome.Cause, operation) {
			t.Fatalf("overflow outcome = %+v, want defect naming %s", outcome, operation)
		}
	}
	if !outcomes[4].Success || !outcomes[5].Success || !outcomes[6].Success || !outcomes[7].Success {
		t.Fatalf("in-range, negation, subtraction, multiplication, or float outcome failed: %+v", outcomes)
	}
	// The final result is in range, but the intermediate operation has already
	// lost integer precision and must fail before the outer operation runs.
	for i, operation := range []string{"int + out of range: 9007199254740991 + 2", "int - out of range: -9007199254740991 - 2"} {
		outcome := outcomes[i+8]
		if outcome.Success || !outcome.Defect || !strings.Contains(outcome.Cause, operation) {
			t.Fatalf("intermediate overflow outcome = %+v, want defect naming %s", outcome, operation)
		}
	}
}

// A generic function reaches the primitive dictionary its caller builds, so
// under -check-int that dictionary body must carry the integer check the
// direct path applies to the same operator (design.md#numbers-and-conditions).
func TestPrimitiveDictionaryIntCheck(t *testing.T) {
	js, run := emitCheckIntModules(t,
		quillModule{"lib.quill", "pub sum = (a, b) -> a + b\n"},
		quillModule{"main.quill", `import "lib.quill" { sum }
main = ok(sum(9007199254740991, 2))`})
	assertContains(t, js["main.quill"], `({ add: (a, b) => $checkInt("+", a, b) })`)
	output := run(`try {
  await import('./main.js');
  process.stdout.write('no throw');
} catch (error) {
  process.stdout.write('threw: ' + error.message);
}`)
	if want := "threw: int + out of range: 9007199254740991 + 2"; output != want {
		t.Fatalf("generic sum outcome = %q, want %q", output, want)
	}
}

// quillModule is one source file of a program that emitCheckIntModules checks.
type quillModule struct{ name, source string }

// emitCheckIntModules checks the modules as one program, emits each, and each standard
// library module they import, under -check-int and with its tests exported beside the
// others as name.js, and returns the JavaScript by module name and a run
// function. run executes a script in that directory with node, so the script imports
// a module as './name.js', and returns what it printed.
func emitCheckIntModules(t *testing.T, modules ...quillModule) (map[string]string, func(script string) string) {
	t.Helper()
	files := make([]*syntax.File, 0, len(modules))
	for _, module := range modules {
		file, errors := syntax.Parse(module.name, module.source)
		if len(errors) != 0 {
			t.Fatal(errors)
		}
		files = append(files, file)
	}
	programs, diagnostics := checker.CheckAll(files)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	dir := t.TempDir()
	js := map[string]string{}
	// programs also holds each standard library module the sources import, which the
	// emitted imports read beside the sources.
	for name, program := range programs {
		js[name] = EmitModule(program, absRuntime(t), Origin{Name: name}, Options{CheckInt: true, Tests: true}).JS
		path := filepath.Join(dir, strings.TrimSuffix(name, ".quill")+".js")
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(js[name]), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(script string) string {
		t.Helper()
		runner := filepath.Join(dir, "run.mjs")
		if err := os.WriteFile(runner, []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		output, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
		if err != nil {
			t.Fatalf("node: %v\n%s", err, output)
		}
		return string(output)
	}
	return js, run
}

// -check-int tests each int a foreign member returns, at any depth the declared result reaches,
// against the int contract: a safe integer, and never -0 (design.md#guarantee condition 1). A
// default build wraps nothing.
func TestCheckIntTestsForeignIntResults(t *testing.T) {
	source := `import foreign js global {
  negativeZero : unit -> int as "foreignInts.negativeZero",
  tooBig : unit -> int as "foreignInts.tooBig",
  fractional : unit -> int as "foreignInts.fractional",
  fine : unit -> int as "foreignInts.fine",
  zeros : unit -> Array<int> as "foreignInts.zeros",
  box : unit -> { n : int } as "foreignInts.box"
}
test "negative zero" = expect(negativeZero(()) == negativeZero(()))
test "too big" = expect(tooBig(()) == tooBig(()))
test "fractional" = expect(fractional(()) == fractional(()))
test "array element" = expect(zeros(()) == zeros(()))
test "record field" = expect(box(()) == box(()))
test "fine" = expect(fine(()) == 7)
`
	program := checkSource(t, "foreign-int-checks.quill", source)
	origin := Origin{Name: "foreign-int-checks.quill", Source: source}
	checked := EmitModule(program, absRuntime(t), origin, Options{Tests: true, CheckInt: true}).JS
	plain := EmitModule(program, absRuntime(t), origin, Options{Tests: true}).JS
	for _, member := range []string{"negativeZero", "tooBig", "fractional", "zeros", "box"} {
		assertContains(t, checked, "int result of "+member+" out of range")
	}
	if strings.Contains(plain, "int result of") {
		t.Fatalf("default build wraps a foreign int result:\n%s", plain)
	}
	if strings.Contains(checked, "int result of fine") == false {
		t.Fatalf("a safe foreign int result is not tested either:\n%s", checked)
	}

	run := func(js string) []struct {
		Success bool   `json:"success"`
		Cause   string `json:"cause"`
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(js), 0o600); err != nil {
			t.Fatal(err)
		}
		runner := `import { Run } from ` + strconv.Quote(absRuntime(t)) + `;
globalThis.foreignInts = {
  negativeZero: () => -0, tooBig: () => 2 ** 53, fractional: () => 1.5, fine: () => 7,
  zeros: () => [1, -0], box: () => ({ n: -0 }),
};
const { $tests } = await import('./program.mjs');
const outcomes = [];
for (const test of $tests) {
  const exit = await Run(test.effect);
  const [cause] = exit.cause();
  outcomes.push({ success: exit.isSuccess(), cause: cause?.toString() });
}
process.stdout.write(JSON.stringify(outcomes));`
		runnerPath := filepath.Join(dir, "run.mjs")
		if err := os.WriteFile(runnerPath, []byte(runner), 0o600); err != nil {
			t.Fatal(err)
		}
		output, err := testutil.NodeCommand(nil, "node", runnerPath).CombinedOutput()
		if err != nil {
			t.Fatalf("node: %v\n%s", err, output)
		}
		var outcomes []struct {
			Success bool   `json:"success"`
			Cause   string `json:"cause"`
		}
		if err := json.Unmarshal(output, &outcomes); err != nil || len(outcomes) != 6 {
			t.Fatalf("outcomes %q: %v", output, err)
		}
		return outcomes
	}

	for i, want := range []string{
		"int result of negativeZero out of range: -0",
		"int result of tooBig out of range: 9007199254740992",
		"int result of fractional out of range: 1.5",
		"int result of zeros out of range: -0",
		"int result of box out of range: -0",
	} {
		got := run(checked)[i]
		if got.Success || !strings.Contains(got.Cause, want) {
			t.Errorf("checked outcome %d = %+v, want a defect containing %q", i, got, want)
		}
	}
	if fine := run(checked)[5]; !fine.Success {
		t.Errorf("safe foreign int failed under -check-int: %+v", fine)
	}
	for i, got := range run(plain) {
		if strings.Contains(got.Cause, "int result of") {
			t.Errorf("default outcome %d was tested: %+v", i, got)
		}
	}
}
