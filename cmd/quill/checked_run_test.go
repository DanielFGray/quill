package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"quill/internal/checker"
	"quill/internal/inspect"
	"quill/internal/modulepath"
	"quill/internal/syntax"
	"quill/internal/testutil"
	"quill/internal/types"
)

// checkedRunWalls lists each entry the test cannot run, with the text its outcome
// must contain: the refusal of a checked build, or the package the build imports and
// this repository does not provide. requireWall fails the test on an outcome the
// list does not name and on a listed entry that now runs, so the list stays exact
// (design.md#checked-run).
var checkedRunWalls = map[string]string{
	"../../regress/assume-layer-accepted.quill":             "whose body the checker does not hand over",
	"../../regress/emit-foreign-members.quill":              "host-kit",
	"../../regress/stacksafe-callback-array-accepted.quill": "host-kit",
	"../../regress/stacksafe-sdk-callback.quill":            "host-kit",
}

// requireWall checks one entry's outcome against checkedRunWalls. outcome is the
// reason the entry did not run, or "" when it ran.
func requireWall(t *testing.T, entry, outcome string) {
	t.Helper()
	want, listed := checkedRunWalls[entry]
	switch {
	case outcome == "" && listed:
		t.Errorf("%s: listed as a wall (%s), but it now runs; remove it from checkedRunWalls", entry, want)
	case outcome != "" && !listed:
		t.Errorf("%s: not runnable, and checkedRunWalls does not name it: %s", entry, outcome)
	case outcome != "" && !strings.Contains(outcome, want):
		t.Errorf("%s: wall says %q, and checkedRunWalls expects %q", entry, outcome, want)
	}
}

// driveCall is one export and the candidate values for each of its parameters.
// The driver runs the product of the candidates. A refined parameter keeps only
// the candidates its type's check accepts, so the driver calls each export with
// inputs its own refinements allow.
type driveCall struct {
	Module string       `json:"module"`
	Name   string       `json:"name"`
	Effect bool         `json:"effect"`
	Params []driveParam `json:"params"`
}

type driveParam struct {
	Values     []any  `json:"values"`
	Refinement string `json:"refinement,omitempty"`
}

// driveResult is one call the driver made. Thrown or Defect holds the error the
// call raised, when it raised one.
type driveResult struct {
	Module  string     `json:"module"`
	Name    string     `json:"name"`
	Args    []any      `json:"args"`
	Outcome string     `json:"outcome"`
	Thrown  *jsFailure `json:"thrown,omitempty"`
}

type jsFailure struct {
	Name    string `json:"name"`
	Message string `json:"message"`
}

// driverScript runs each call and streams two lines per call to stdout: START
// before the call and RESULT after it. The driver cannot stop a call that does not
// return, so the Go side reads a START with no RESULT as the call that hung. The
// writes are synchronous, so a killed run keeps every line it wrote. An Effect
// export runs under the runtime, so a defect in a step it reaches is reported as
// the defect, the way a host would see it.
const driverScript = `import { writeSync } from "node:fs";
import { Run } from %q;
const specs = %s;
const modules = {};
for (const spec of specs) modules[spec.module] ??= await import("./" + spec.module);
const send = (tag, value) => writeSync(1, tag + " " + JSON.stringify(value) + "\n");
const describe = (error) => ({ name: error?.name ?? "", message: error?.message ?? String(error) });
function product(lists) {
  return lists.reduce((rows, values) => rows.flatMap((row) => values.map((value) => [...row, value])), [[]]);
}
for (const spec of specs) {
  const module = modules[spec.module];
  const exported = module[spec.name];
  const lists = spec.params.map((param) => param.refinement
    ? param.values.filter((value) => module[param.refinement].check(value)._tag === "Some")
    : param.values);
  for (const args of product(lists).slice(0, 512)) {
    const result = { module: spec.module, name: spec.name, args, outcome: "ok" };
    send("START", result);
    try {
      const value = exported(...args);
      if (spec.effect) {
        const exit = await Run(value, new Map());
        if (!exit.isSuccess()) {
          const [cause] = exit.cause();
          result.outcome = "failed";
          if (cause.isDefect()) result.thrown = describe(cause.defect()[0]);
        }
      }
    } catch (thrown) {
      result.outcome = "threw";
      result.thrown = describe(thrown);
    }
    send("RESULT", result);
  }
}
`

func TestCheckedRun(t *testing.T) {
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	var findings, walls []string
	var calls, own, ok, hungCalls int
	for _, entry := range checkedRunEntries(t) {
		if reason, refused := checkedRunRefusal(t, entry, runtime); refused {
			walls = append(walls, entry)
			requireWall(t, entry, reason)
			continue
		}
		results, hung, missing := driveEntry(t, entry, runtime)
		if missing != "" {
			walls = append(walls, entry)
			requireWall(t, entry, missing)
			continue
		}
		requireWall(t, entry, "")
		for _, call := range hung {
			hungCalls++
			t.Logf("%s: did not return within %s, so its driver run stopped: %s", entry, driveTimeout, call)
		}
		for _, result := range results {
			calls++
			switch classifyResult(result) {
			case "finding":
				findings = append(findings, fmt.Sprintf("%s %s(%v): %s", result.Module, result.Name, result.Args, result.Thrown.Message))
			case "own":
				own++
			default:
				ok++
			}
		}
	}
	t.Logf("driven calls=%d ok=%d own-contract=%d hung-exports=%d walls=%d %v", calls, ok, own, hungCalls, len(walls), walls)
	if len(findings) > 0 {
		t.Errorf("an accepted call broke a proof, so the checker or decider is unsound (%d):\n%s", len(findings), strings.Join(findings, "\n"))
	}
}

// TestClassifyResult pins the rule that separates a soundness finding from an
// export's own contract, since the corpus run may not reach every branch.
func TestClassifyResult(t *testing.T) {
	violation := func(message string) *jsFailure {
		return &jsFailure{Name: "RefinementViolation", Message: message}
	}
	cases := []struct {
		name   string
		result driveResult
		want   string
	}{
		{"a clean return", driveResult{Name: "f", Outcome: "ok"}, "ok"},
		{"an error that is not a violation", driveResult{Name: "f", Outcome: "threw", Thrown: &jsFailure{Name: "TypeError", Message: "x"}}, "ok"},
		{"the export's own requires", driveResult{Name: "at2", Outcome: "threw", Thrown: violation("at2 requires 0 <= i; arguments {}")}, "own"},
		{"a callee's requires", driveResult{Name: "outer", Outcome: "threw", Thrown: violation("at2 requires 0 <= i; arguments {}")}, "finding"},
		{"a refined parameter of a callee", driveResult{Name: "outer", Outcome: "failed", Thrown: violation("accept expects Port; arguments {}")}, "finding"},
	}
	for _, c := range cases {
		if got := classifyResult(c.result); got != c.want {
			t.Errorf("%s: classifyResult = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestCheckedRunAssertionsTrip is the non-vacuity check: a call that the checker
// would reject must trip the assertion. The program is one the checker accepts, and
// the call is made from JavaScript with an input outside each contract.
func TestCheckedRunAssertionsTrip(t *testing.T) {
	dir := t.TempDir()
	source := `type Port = int where p -> p >= 0 and p < 65536

at2 : (xs: Array<int>, i: int) -> int requires 0 <= i and i < Array.length(xs)
at2 = (xs, i) -> Array.at(xs, i)

accept : (p: Port) -> int
accept = p -> p

main = ok(accept(7))
`
	if err := os.WriteFile(filepath.Join(dir, "trip.quill"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := build(filepath.Join(dir, "trip.quill"), runtime, out, true, false); err != nil {
		t.Fatal(err)
	}
	probe := `import { at2, accept } from "./trip.js";
const attempt = (run) => { try { run(); return "ok"; } catch (thrown) { return thrown.name + ": " + thrown.message; } };
console.log(JSON.stringify([
  attempt(() => at2([1], 0)),
  attempt(() => at2([1], 1)),
  attempt(() => accept(70000)),
]));
`
	writeDriveModule(t, out)
	if err := os.WriteFile(filepath.Join(out, "probe.mjs"), []byte(probe), 0o644); err != nil {
		t.Fatal(err)
	}
	var got []string
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "probe.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	if err := json.Unmarshal(stdout, &got); err != nil {
		t.Fatalf("probe output %q: %v", stdout, err)
	}
	want := []string{
		"ok",
		"RefinementViolation: at2 requires 0 <= i and i < Array.length(xs); arguments {\"xs\":[1],\"i\":1}",
		"RefinementViolation: accept expects Port (p >= 0 and p < 65536); arguments {\"p\":70000}",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("assertions:\ngot  %q\nwant %q", got, want)
	}
}

func TestCheckedRunRecordAndArrayPredicateLiterals(t *testing.T) {
	dir := t.TempDir()
	source := `pub gate : (record: { xs: Array<int> }, xs: Array<int>) -> int
  requires record == { xs: [] } and xs == []
gate = (record, xs) -> 1

main = ok(gate({ xs: [] }, []))
`
	entry := filepath.Join(dir, "literal.quill")
	if err := os.WriteFile(entry, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := build(entry, runtime, out, true, false); err != nil {
		t.Fatalf("checked build refused: %v", err)
	}
	probe := `import { gate } from "./literal.js";
const attempt = (run) => { try { return String(run()); } catch (thrown) { return thrown.name + ": " + thrown.message; } };
console.log(JSON.stringify([attempt(() => gate({ xs: [] }, [])), attempt(() => gate({ xs: [2] }, []))]));
`
	if err := os.WriteFile(filepath.Join(out, "probe.mjs"), []byte(probe), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "probe.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	var got []string
	if err := json.Unmarshal(stdout, &got); err != nil {
		t.Fatalf("probe output %q: %v", stdout, err)
	}
	want := []string{
		"1",
		`RefinementViolation: gate requires record == { xs: [] } and xs == []; arguments {"record":{"xs":[2]},"xs":[]}`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("checked predicate literals:\ngot  %q\nwant %q", got, want)
	}
}

// classifyResult sorts one driven call. A violation that names the export the
// driver called is that export's own contract: the driver cannot know that its
// inputs meet the contract, so it is not a finding. A violation that names any
// other function is a call the program made, and the checker accepted it.
func classifyResult(result driveResult) string {
	if result.Thrown == nil || result.Thrown.Name != "RefinementViolation" {
		return "ok"
	}
	violated, _, _ := strings.Cut(result.Thrown.Message, " ")
	if violated == result.Name {
		return "own"
	}
	return "finding"
}

// driveTimeout bounds one export's run. An export whose call does not return is
// reported as hung. Each export runs in its own node process, so a hang costs
// only that export.
const driveTimeout = 20 * time.Second

// driveEntry builds entry in checked mode and drives each export of each module it
// builds. It returns every result, and the calls that hung, by name. unrunnable is
// the reason node could not load the build, when it is a module the repository
// does not provide; the entry then runs nothing.
func driveEntry(t *testing.T, entry, runtime string) (results []driveResult, hung []string, unrunnable string) {
	t.Helper()
	files, programs, isEntry := loadEntry(entry)
	if !isEntry {
		t.Fatalf("%s: not an accepted entry with a main", entry)
	}
	out := t.TempDir()
	if err := build(entry, runtime, out, true, false); err != nil {
		t.Fatalf("%s: %v", entry, err)
	}
	writeDriveModule(t, out)
	copyForeignFixtures(t, filepath.Dir(entry), out)
	outputNames, err := moduleOutputNames(files)
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		program := programs[file.Name]
		if program == nil {
			continue
		}
		for _, spec := range driveCallsFor(t, outputNames[file.Name], program) {
			driven, stopped, missing := driveOne(t, entry, out, runtime, spec)
			if missing != "" {
				return nil, nil, missing
			}
			results = append(results, driven...)
			if stopped != "" {
				hung = append(hung, stopped)
			}
		}
	}
	return results, hung, ""
}

// driveOne runs the driver for one export in its own node process. It returns
// the export's results, the call it stopped in when the call did not return, and
// the missing package when node could not load the build.
func driveOne(t *testing.T, entry, out, runtime string, spec driveCall) (results []driveResult, stopped, missing string) {
	t.Helper()
	script := fmt.Sprintf(driverScript, runtime, mustJSON(t, []driveCall{spec}))
	path := filepath.Join(out, "drive-"+strings.ReplaceAll(spec.Module, "/", "_")+"-"+spec.Name+".mjs")
	if err := os.WriteFile(path, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), driveTimeout)
	defer cancel()
	var stderr bytes.Buffer
	command := testutil.NodeCommand(ctx, "node", path)
	command.Stderr = &stderr
	output, err := command.Output()
	if err != nil && ctx.Err() == nil {
		if reason := loadFailure(stderr.String()); reason != "" {
			return nil, "", reason
		}
		t.Fatalf("%s: node: %v\n%s%s", entry, err, output, stderr.String())
	}
	results, pending := parseDriveOutput(t, entry, output)
	if ctx.Err() != nil {
		return results, fmt.Sprintf("%s %s: %s", spec.Module, spec.Name, pending), ""
	}
	return results, "", ""
}

// loadFailure names why node could not load a build: a package this repository
// does not provide, or a module whose text node rejects. It returns "" for any
// other failure, which the caller treats as a defect in the test.
func loadFailure(stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "Cannot find package") || strings.HasPrefix(line, "SyntaxError:") {
			return line
		}
	}
	return ""
}

// parseDriveOutput reads the driver's stream. A START line with no RESULT after it
// names the call that hung; a run that was killed leaves one.
func parseDriveOutput(t *testing.T, entry string, output []byte) ([]driveResult, string) {
	t.Helper()
	var results []driveResult
	pending := ""
	for _, line := range strings.Split(string(output), "\n") {
		if payload, found := strings.CutPrefix(line, "START "); found {
			pending = payload
			continue
		}
		if payload, found := strings.CutPrefix(line, "RESULT "); found {
			var result driveResult
			if err := json.Unmarshal([]byte(payload), &result); err != nil {
				t.Fatalf("%s: driver result %q: %v", entry, payload, err)
			}
			results = append(results, result)
			pending = ""
		}
	}
	return results, pending
}

// driveCallsFor lists the exported functions of one module that the driver can
// give inputs. An export with a parameter the driver cannot generate is logged
// and skipped by name, so the gap is visible in the test output.
func driveCallsFor(t *testing.T, module string, program *checker.Program) []driveCall {
	t.Helper()
	jsModule := modulepath.Stem(module) + ".js"
	var calls []driveCall
	for _, binding := range program.Bindings {
		if binding.Imported {
			continue
		}
		function, isFunc := binding.Type.(types.Func)
		if !isFunc {
			continue
		}
		call := driveCall{Module: jsModule, Name: binding.Name}
		_, _, _, call.Effect = types.EffectParts(function.Result())
		ok := true
		for _, domain := range function.Parameters() {
			values, refinement, generated := parameterCandidates(domain, program.RefinedTypes, true)
			if !generated {
				ok = false
				t.Logf("%s %s: a parameter has no generated inputs; not driven", module, binding.Name)
				break
			}
			call.Params = append(call.Params, driveParam{Values: values, Refinement: refinement})
		}
		if ok {
			calls = append(calls, call)
		}
	}
	return calls
}

// parameterCandidates returns the values to try for a parameter of type t. A
// refined int gets the literals of its predicate and one either side of each, so
// the interval ends and the values just outside them are tried. top is false inside
// an array: only a top-level refined parameter has a check the driver can run.
func parameterCandidates(t types.Type, refined []checker.RefinedType, top bool) ([]any, string, bool) {
	switch t {
	case types.Int:
		return []any{-1, 0, 1}, "", true
	case types.Bool:
		return []any{true, false}, "", true
	case types.String:
		return []any{"", "a"}, "", true
	}
	if r, isRefined := t.(types.Refined); isRefined && top {
		decl, found := refinedNamed(refined, r.Name)
		if !found || r.Base != types.Int {
			return nil, "", false
		}
		values := []any{-1, 0, 1}
		for _, literal := range predicateInts(decl.Predicate) {
			values = append(values, literal-1, literal, literal+1)
		}
		return dedupe(values), r.Name, true
	}
	if element, isArray := types.ArrayElement(t); isArray {
		inner, _, generated := parameterCandidates(element, refined, false)
		if !generated {
			return nil, "", false
		}
		return []any{[]any{}, []any{inner[0]}, []any{inner[len(inner)-1]}}, "", true
	}
	return nil, "", false
}

// predicateInts collects the integer literals a checked refinement predicate
// names. They are the interval ends the driver's boundary values come from.
func predicateInts(x checker.Expr) []int {
	switch n := x.(type) {
	case *checker.Literal:
		if value, err := strconv.Atoi(n.Value); err == nil {
			return []int{value}
		}
	case *checker.Binary:
		return append(predicateInts(n.Left), predicateInts(n.Right)...)
	case *checker.Unary:
		return predicateInts(n.Operand)
	}
	return nil
}

func refinedNamed(refined []checker.RefinedType, name string) (checker.RefinedType, bool) {
	for _, r := range refined {
		if r.Name == name {
			return r, true
		}
	}
	return checker.RefinedType{}, false
}

func dedupe(values []any) []any {
	seen := map[string]bool{}
	var unique []any
	for _, value := range values {
		key := fmt.Sprint(value)
		if !seen[key] {
			seen[key] = true
			unique = append(unique, value)
		}
	}
	return unique
}

// checkedRunRefusal builds entry in checked mode and reports whether the build
// refused, with the refusal's reason.
func checkedRunRefusal(t *testing.T, entry, runtime string) (string, bool) {
	t.Helper()
	err := build(entry, runtime, t.TempDir(), true, false)
	if err == nil {
		return "", false
	}
	return err.Error(), true
}

// checkedRunEntries lists the accepted programs that have a main. A regress file
// is a candidate when its header says ACCEPTED; a program file is a candidate
// on its own. A candidate that the checker rejects is not an entry: the
// corpus holds rejected showcases on purpose.
func checkedRunEntries(t *testing.T) []string {
	t.Helper()
	outcome := regexp.MustCompile(`(?m)^-- outcome: ACCEPTED$`)
	regress, err := filepath.Glob("../../regress/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	var candidates []string
	for _, file := range regress {
		source, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if outcome.Match(source) {
			candidates = append(candidates, file)
		}
	}
	programs, err := filepath.Glob("../../program/*/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	candidates = append(candidates, programs...)
	var entries []string
	for _, file := range candidates {
		if _, _, isEntry := loadEntry(file); isEntry {
			entries = append(entries, file)
		}
	}
	return entries
}

// loadEntry reads entry and its imports and checks them. It reports whether the
// set parses and checks clean and entry declares a main. A program with a
// diagnostic is not accepted, so it is not an entry; the caller decides what
// that means. The checked programs are keyed by file name, which is how the
// driver finds each export's type.
func loadEntry(entry string) ([]inspect.SourceFile, map[string]*checker.Program, bool) {
	files, err := withImports(entry)
	if err != nil {
		return nil, nil, false
	}
	var parsed []*syntax.File
	for _, file := range files {
		tree, diagnostics := syntax.Parse(file.Name, file.Source)
		if len(diagnostics) > 0 {
			return nil, nil, false
		}
		parsed = append(parsed, tree)
	}
	programs, diagnostics := checker.CheckAll(parsed)
	if len(diagnostics) > 0 {
		return nil, nil, false
	}
	program := programs[files[0].Name]
	return files, programs, program != nil && program.Main != nil
}

// copyForeignFixtures copies the .mjs files beside an entry into the build
// directory. A foreign import names its module relative to the build output, so
// a fixture the program imports must sit there, as a host would place it.
func copyForeignFixtures(t *testing.T, dir, out string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".mjs" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(out, entry.Name()), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// writeDriveModule makes the build directory a module directory, so node reads
// the emitted .js files as ES modules without a warning.
func writeDriveModule(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"type":"module"}`), 0o644); err != nil {
		t.Fatal(err)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// TestCheckedRunIntNeverNegativeZero builds a program whose proof rests on an int
// being identical to 0 when it equals 0, and runs it. JavaScript makes -0 from
// -x at 0, so an emitter that leaves unary minus bare breaks the proof at run
// time (design.md#equality-and-identity).
func TestCheckedRunIntNeverNegativeZero(t *testing.T) {
	dir := t.TempDir()
	source := `type Cell = Mk { f: int }

needsSame : (a: Cell, b: Cell) -> bool
  requires a == b
needsSame = (a, b) -> a == b

pub flip : (x: int) -> bool
flip = (x) -> let z = -x in if z == 0 then needsSame(Mk { f: z }, Mk { f: 0 }) else true

pub scale : (x: int) -> bool
scale = (x) -> let z = x * -1 in if z == 0 then needsSame(Mk { f: z }, Mk { f: 0 }) else true

main = ok(flip(0))
`
	entry := filepath.Join(dir, "negzero.quill")
	if err := os.WriteFile(entry, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := build(entry, runtime, out, true, false); err != nil {
		t.Fatalf("checked build refused: %v", err)
	}
	probe := `import { flip, scale } from "./negzero.js";
const attempt = (run) => { try { return String(run()); } catch (thrown) { return thrown.name + ": " + thrown.message; } };
console.log(JSON.stringify([attempt(() => flip(0)), attempt(() => scale(0)), attempt(() => flip(3))]));
`
	if err := os.WriteFile(filepath.Join(out, "probe.mjs"), []byte(probe), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "probe.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	var got []string
	if err := json.Unmarshal(stdout, &got); err != nil {
		t.Fatalf("probe output %q: %v", stdout, err)
	}
	want := []string{"true", "true", "true"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("int zero:\ngot  %q\nwant %q", got, want)
	}
}

// TestCheckedRunPredicateArithmeticNeverNegativeZero runs a requires clause whose
// record fields come from int arithmetic that is -0 in bare JavaScript: -x and
// x * y at x = 0, y < 0. The clause holds in Quill, where an int is never -0, so
// the checked run must not report a violation (design.md#numbers-and-conditions).
func TestCheckedRunPredicateArithmeticNeverNegativeZero(t *testing.T) {
	dir := t.TempDir()
	source := `pub negated : (x: int) -> int
  requires x != 0 or { f: -x } == { f: 0 }
negated = (x) -> x

pub scaled : (x: int, y: int) -> int
  requires x != 0 or y >= 0 or { f: x * y } == { f: 0 }
scaled = (x, y) -> x

same : (n: int) -> int
same = (n) -> n

pub viaCall : (x: int) -> int
  requires same(-1) < x
viaCall = (x) -> x

main = ok(0)
`
	entry := filepath.Join(dir, "predzero.quill")
	if err := os.WriteFile(entry, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := build(entry, runtime, out, true, false); err != nil {
		t.Fatalf("checked build refused: %v", err)
	}
	probe := `import { negated, scaled, viaCall } from "./predzero.js";
const attempt = (run) => { try { return String(run()); } catch (thrown) { return thrown.name + ": " + thrown.message; } };
console.log(JSON.stringify([attempt(() => negated(0)), attempt(() => scaled(0, -1)), attempt(() => viaCall(0))]));
`
	if err := os.WriteFile(filepath.Join(out, "probe.mjs"), []byte(probe), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "probe.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	var got []string
	if err := json.Unmarshal(stdout, &got); err != nil {
		t.Fatalf("probe output %q: %v", stdout, err)
	}
	want := []string{"0", "0", "0"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("predicate int zero:\ngot  %q\nwant %q", got, want)
	}
}

// A generic function that requires a protocol fact tests the fact through the dictionary it
// receives: the implementation defines the fact, and the check calls it. A zero denominator
// trips the check through the wrapper, and a nonzero one passes (design.md#checked-run).
func TestCheckedRunTestsProtocolFactThroughDictionary(t *testing.T) {
	dir := t.TempDir()
	source := `type Rational = Frac { num: int, den: int }

protocol Quotient<a> {
  fact nonzero(y: a),
  quot: (x: a, y: a) -> a requires nonzero(y)
}

implement Quotient<Rational> {
  fact nonzero(y) = y.den != 0,
  quot = (x, y) -> x
}

pub wrap : Quotient<a> => (x: a, y: a) -> a requires Quotient.nonzero(y)
wrap = (x, y) -> Quotient.quot(x, y)

main = ok(())
`
	if err := os.WriteFile(filepath.Join(dir, "fact.quill"), []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if err := build(filepath.Join(dir, "fact.quill"), runtime, out, true, false); err != nil {
		t.Fatal(err)
	}
	// The module exports each dictionary under a name that encodes its implementation.
	probe := `import * as m from "./fact.js";
const key = Object.keys(m).find((name) => name.startsWith("__quill_dictionary_") && Buffer.from(name.slice(19), "hex").toString().includes("Rational"));
const dictionary = m[key];
const attempt = (run) => { try { run(); return "ok"; } catch (thrown) { return thrown.name + ": " + thrown.message; } };
const frac = (num, den) => ({ _tag: "Frac", num, den });
console.log(JSON.stringify([
  attempt(() => m.wrap(dictionary, frac(1, 2), frac(1, 3))),
  attempt(() => m.wrap(dictionary, frac(1, 2), frac(1, 0))),
]));
`
	if err := os.WriteFile(filepath.Join(out, "probe.mjs"), []byte(probe), 0o644); err != nil {
		t.Fatal(err)
	}
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "probe.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v", err)
	}
	var got []string
	if err := json.Unmarshal(stdout, &got); err != nil {
		t.Fatalf("probe output %q: %v", stdout, err)
	}
	if len(got) != 2 || got[0] != "ok" || !strings.HasPrefix(got[1], "RefinementViolation: wrap requires Quotient.nonzero(y); arguments") {
		t.Fatalf("outcomes %q: want ok for the nonzero denominator and a RefinementViolation for zero", got)
	}
}
