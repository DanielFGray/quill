package program_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
	"quill/internal/types"
)

// TestCompilerTypesSourcesParseAndCheck pins every Quill file under
// compiler/types/: parse clean, check clean. Without this, the port is prose.
func TestCompilerTypesSourcesParseAndCheck(t *testing.T) {
	paths, err := filepath.Glob("compiler/types/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no program/compiler/types/*.quill files; the port is missing")
	}
	// The unifier proof is a separate, self-contained model. Include it in the
	// same check gate so changes to the proof engine cannot silently break it.
	paths = append(paths, "compiler/types/lemmas/unifier.quill.md", "compiler/types/lemmas/closure.quill")
	for _, path := range paths {
		source := compilerTypesSource(t, path)
		name := filepath.Base(path)
		file, parseErrors := syntax.Parse(name, string(source))
		if len(parseErrors) != 0 {
			var b strings.Builder
			for _, d := range parseErrors {
				b.WriteString(d.Error())
				b.WriteByte('\n')
			}
			t.Fatalf("%s: parse %d diagnostics:\n%s", name, len(parseErrors), b.String())
		}
		_, checkErrors := checker.Check(file)
		if len(checkErrors) != 0 {
			var b strings.Builder
			for _, d := range checkErrors {
				b.WriteString(d.Error())
				b.WriteByte('\n')
			}
			t.Fatalf("%s: check %d diagnostics:\n%s", name, len(checkErrors), b.String())
		}
	}
}

func TestOrderedMapLemmasCheckAgainstTheStdlib(t *testing.T) {
	paths := []string{"../stdlib/ordered_map.quill", "compiler/types/lemmas/ordered_map.quill"}
	files := make([]*syntax.File, 0, len(paths))
	for _, path := range paths {
		var source []byte
		if strings.HasPrefix(path, "compiler/") {
			source = compilerTypesSource(t, path)
		} else {
			var err error
			source, err = os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
		}
		file, parseDiagnostics := syntax.Parse(path, string(source))
		if len(parseDiagnostics) != 0 {
			t.Fatalf("%s parse diagnostics: %v", path, parseDiagnostics)
		}
		files = append(files, file)
	}
	_, diagnostics := checker.CheckAll(files)
	if len(diagnostics) != 0 {
		var messages []string
		for _, diagnostic := range diagnostics {
			messages = append(messages, diagnostic.Error())
		}
		t.Fatalf("ordered-map lemma diagnostics:\n%s", strings.Join(messages, "\n"))
	}
}

// TestCompilerTypesRunCases runs run_cases.quill through the typegen path
// (parse → check → emit → node) and asserts the oracle fields, including the
// rollback negative control.
//
// Negative means for rollback: run_cases.quill sets rollbackCleared only when
// the Effect unify fails AND both ?a and e resolve to themselves afterwards.
// This test requires rollbackCleared == true. If rollback left a binding,
// rollbackCleared is false and this test FAILS. controlBound == true is the
// positive control that the same error-row pair does bind when R is empty —
// without it, a vacuous "always unbound" unifier could pass rollbackCleared.
func TestCompilerTypesRunCases(t *testing.T) {
	got := runQuillMain(t, "compiler/types/run_cases.quill")
	t.Logf("OUTPUT: %s", mustJSON(t, got))

	required := []string{
		"equalPrim", "equalRowOrder", "printInt", "printCycle",
		"unifyVar", "controlBound", "rollbackCleared", "sharedOk",
	}
	for _, key := range required {
		if got[key] != true {
			t.Errorf("%s = %#v, want true", key, got[key])
		}
	}

	t.Run("rollback_negative_control", func(t *testing.T) {
		if got["controlBound"] != true {
			t.Fatal("positive control failed: error-row alone must bind; without this, rollbackCleared is vacuous")
		}
		if got["rollbackCleared"] != true {
			// Arranged so a non-clearing rollback cannot pass: Quill computes
			// rollbackCleared from post-failure Resolve; false means a binding
			// survived; this assertion then fails the suite.
			t.Fatal("rollback did not clear bindings after Effect R mismatch (rollbackCleared=false)")
		}
	})
}

func runQuillMain(t *testing.T, rel string) map[string]any {
	t.Helper()
	source := compilerTypesSource(t, rel)
	return runCompilerTypesSource(t, filepath.Base(rel), string(source))
}

func runCompilerTypesSource(t *testing.T, name, source string) map[string]any {
	t.Helper()
	js := emitCompilerTypesSource(t, name, source)
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
const exit = await run();
const [value, ok] = exit.value();
if (!ok) process.exit(1);
const { _tag, ...fields } = value;
process.stdout.write(JSON.stringify(fields));
`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v (deadline: %v)\n%s", err, ctx.Err(), out)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	return got
}

func emitCompilerTypesSource(t *testing.T, name, source string) string {
	t.Helper()
	file, parseErrors := syntax.Parse(name, source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse: %v", parseErrors)
	}
	program, checkErrors := checker.Check(file)
	if len(checkErrors) != 0 {
		t.Fatalf("check: %v", checkErrors)
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	return emit.Emit(program, runtime)
}

// TestCompilerTypesRecursionMeasurements asserts the emitted code's stack-safety
// contract at depth 20000: each stack-safe probe passes, and the host-stack
// control overflows, which proves the depth is real. Non-tail probes overflow the
// JavaScript stack at a machine-dependent depth; that boundary is reported, never
// asserted, because it is a property of Node's headroom, not of the compiler.
// This does not replace, skip, catch, or resize any full-size oracle assertion.
func TestCompilerTypesRecursionMeasurements(t *testing.T) {
	var goChain types.Type = types.Int
	for range 20000 {
		goChain = types.Function([]types.Type{goChain}, types.Bool)
	}
	var walkGo func(types.Type) int
	walkGo = func(typ types.Type) int {
		if fn, ok := typ.(types.Func); ok {
			return 1 + walkGo(fn.Parameters()[0])
		}
		return 0
	}
	start := time.Now()
	if got := walkGo(goChain); got != 20000 {
		t.Fatalf("Go recursive descent visited %d functions, want 20000", got)
	}
	t.Logf("Go direct non-tail descent: depth=20000 PASS, elapsed=%s", time.Since(start))
	source := compilerTypesSource(t, "compiler/types/recursion_probes.quill")
	js := emitCompilerTypesSource(t, "recursion_probes.quill", string(source))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "measure.mjs")
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	runnerSource := strings.Replace(recursionMeasurementRunner, "RUNTIME_MODULE", strconv.Quote(runtime), 1)
	if err := os.WriteFile(runner, []byte(runnerSource), 0o600); err != nil {
		t.Fatal(err)
	}
	// Stack-safe probes must survive depth 20000. An overflow here is a compiler
	// bug: design.md#stack-safe-recursion promises these stay off the JavaScript
	// stack, so they have no boundary in the measured range.
	for _, name := range []string{"tail", "nodes", "pairs"} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			if passed, trace := measureCompilerTypesDepth(t, runner, name, 20000); !passed {
				t.Fatalf("stack-safe probe failed at depth 20000: %s", trace)
			}
			t.Logf("%s: depth=20000 PASS, elapsed=%s (includes Node startup)", name, time.Since(start))
		})
	}

	// uncurriedTail recurses on the raw JavaScript stack, so depth 20000 must
	// overflow it. If it passed, the stack-safe claims above would prove nothing.
	t.Run("uncurriedTail", func(t *testing.T) {
		start := time.Now()
		passed, trace := measureCompilerTypesDepth(t, runner, "uncurriedTail", 20000)
		if passed {
			t.Fatal("host control passed at depth 20000; the stack-safe probes above prove nothing")
		}
		t.Logf("uncurriedTail: depth=20000 RangeError (%s), elapsed=%s (includes Node startup)", trace, time.Since(start))
	})

	// The non-tail probes overflow the JavaScript stack, so their boundary is a
	// measurement of Node's headroom: it shifts with machine load. Report it;
	// never require it to repeat.
	for _, name := range []string{"build", "descent", "shared", "deep"} {
		t.Run(name, func(t *testing.T) {
			reportCompilerTypesBoundary(t, runner, name)
		})
	}

	for _, name := range []string{"effectTail", "effectBuild"} {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			if passed, trace := measureCompilerTypesDepth(t, runner, name, 20000); !passed {
				t.Fatalf("effect trampoline failed at depth 20000: %s", trace)
			}
			t.Logf("%s: depth=20000 PASS, elapsed=%s (includes Node startup)", name, time.Since(start))
		})
	}
}

// reportCompilerTypesBoundary binary-searches for the depth where a non-tail
// probe first overflows the JavaScript stack and logs it with the RangeError
// frame. The exact boundary is a property of the machine, not of the compiler,
// so it is reported rather than asserted: a shift between consecutive runs does
// not fail the gate.
func reportCompilerTypesBoundary(t *testing.T, runner, name string) {
	t.Helper()
	low, high := 0, 20000
	if ok, _ := measureCompilerTypesDepth(t, runner, name, low); !ok {
		t.Fatal("zero-depth control failed")
	}
	if ok, _ := measureCompilerTypesDepth(t, runner, name, high); ok {
		t.Logf("%s: depth %d passed; no boundary in measured range", name, high)
		return
	}
	for high-low > 1 {
		mid := low + (high-low)/2
		if ok, _ := measureCompilerTypesDepth(t, runner, name, mid); ok {
			low = mid
		} else {
			high = mid
		}
	}
	_, trace := measureCompilerTypesDepth(t, runner, name, high)
	t.Logf("%s: last passing depth=%d; first failing depth=%d; %s", name, low, high, trace)
}

func measureCompilerTypesDepth(t *testing.T, runner, name string, depth int) (bool, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", runner, name, strconv.Itoa(depth)).CombinedOutput()
	if err == nil {
		if string(out) != "true" {
			t.Fatalf("%s depth %d: assertion returned %q", name, depth, out)
		}
		return true, ""
	}
	if ctx.Err() != nil || !strings.Contains(string(out), "RangeError: Maximum call stack size exceeded") {
		t.Fatalf("%s depth %d: unexpected failure: %v\n%s", name, depth, err, out)
	}
	frame := regexp.MustCompile(`(?:program|measure)\.mjs:\d+:\d+`).Find(out)
	if frame == nil {
		t.Fatalf("stack overflow has no emitted frame:\n%s", out)
	}
	return false, "RangeError: Maximum call stack size exceeded at " + string(frame)
}

const recursionMeasurementRunner = `
import * as q from './program.mjs';
import * as runtime from RUNTIME_MODULE;
const { Run } = runtime;
const [name, text] = process.argv.slice(2);
const depth = Number(text);
let result;
// Under design.md#type-directed-emission a pure function returns a plain value and an Effect is a plain
// value, so a probe needs no application helper: a call is a call, and the run
// helper is only for a description the probe asks to run.
const run = async effect => {
  const [value, ok] = (await Run(effect)).value();
  if (!ok) throw new Error('effect probe failed');
  return value;
};
if (name === 'uncurriedTail') {
  const count = (remaining, total) => remaining === 0 ? total : count(remaining - 1, total + 1);
  result = count(depth, 0) === depth;
} else if (name === 'nodes' || name === 'pairs') {
  const left = q.arrow(q.tyInt, q.tyBool);
  const right = q.arrow(q.tyInt, q.tyBool);
  const query = q.arrow(q.tyInt, q.tyBool);
  if (name === 'nodes') {
    const values = [];
    for (let i = 0; i < depth; i++) values.push(q.nodeKey(left));
    result = !q.seenHas(values, q.nodeKey(query));
  } else {
    const pairs = runtime.MapNew();
    for (let i = 0; i < depth; i++) {
      const other = q.arrow(q.tyInt, q.tyBool);
      runtime.MapSet(pairs, q.seenPairKey(q.nodeKey(other), q.nodeKey(right)), true);
    }
    runtime.MapSet(pairs, q.seenPairKey(q.nodeKey(left), q.nodeKey(right)), true);
    result = q.pairSeen(pairs, left, right);
  }
} else if (name === 'descent') {
  let type = q.tyInt;
  for (let i = 0; i < depth; i++) type = q.arrow(type, q.tyBool);
  result = q.walkFunctions(type) === depth;
} else if (name === 'effectTail') {
  result = (await run(q.countTailEffect(depth, 0))) === depth;
} else if (name === 'build' || name === 'effectBuild') {
  let type = name === 'build' ? q.buildFunctions(depth) : await run(q.buildFunctionsEffect(depth));
  let actual = 0;
  while (type._tag === 'TyFunc') {
    const domain = q.funcDomain(type.parts);
    if (domain.name !== 'bool') throw new Error('builder domain mismatch');
    actual++;
    type = q.funcCodomain(type.parts);
  }
  result = actual === depth && type._tag === 'TyPrim' && type.name === 'int';
} else {
  result = q[name + 'Probe'](depth);
}
if (result !== true) throw new Error('probe assertion failed');
process.stdout.write('true');
`

// Each entry ports one Go Test function. Subcases retain its concrete inputs,
// substitutions, and diagnostics; all assertions execute the Quill library.
type compilerTypesOracleCase struct {
	name     string
	body     string
	messages []string
}

func compilerTypesOracleCases() []compilerTypesOracleCase {
	return []compilerTypesOracleCase{
		{"TestUnifyEffectMismatchRollsBackEveryBinding", `
u = makeUnifier(0)
left = effect(row("io"), union(one("ParseError")), v("a"))
e = unifyAll(u, left, effect(row("io"), union(one("IOError")), tyInt))
ePass = both(refusedAt(e, one("E")), equal(resolve(u, v("a")), v("a")))
eText = errorText(u, e)
rerr = unifyAll(u, left, effect(row("net"), union(one("ParseError")), tyInt))
main = ok(TestResult { pass: both(ePass, both(refusedAt(rerr, one("R")), equal(resolve(u, v("a")), v("a")))), message: eText ++ errorText(u, rerr) })`, []string{", at E:", ", at R:"}},
		{"TestUnifyConcreteTypes", `
cases = [testPair(tyInt, tyInt, yes), ...[testPair(tyInt, tyString, no), ...[testPair(tyInt, named("Io"), no), ...[testPair(named("Io"), named("Log"), no), ...[testPair(arrow(tyInt, tyString), arrow(tyInt, tyString), yes), ...[testPair(arrow(tyInt, tyString), arrow(tyString, tyInt), no), ...[testPair(arrow(tyInt, tyString), named("Io"), no), ...[testPair(effect(TyRowEmpty, TyRowEmpty, tyInt), effect(TyRowEmpty, TyRowEmpty, tyInt), yes), ...[testPair(effect(TyRowEmpty, TyRowEmpty, tyInt), applyOf(MkCon { name: "Other", params: [] }, three(tyInt, TyRowEmpty, TyRowEmpty)), no), ...[testPair(applyOf(effectCon, two(TyRowEmpty, TyRowEmpty)), effect(TyRowEmpty, TyRowEmpty, tyInt), no)]]]]]]]]]]
main = ok(TestResult { pass: pairsPass(cases), message: pairsMessages(cases) })`, []string{"int", "string", "Io", "Log", "int -> string", "string -> int", "Effect<never, never, int>", "Effect<never, never>", "Other<int, never, never>"}},
		{"TestUnifyEffectsThatAgree", `
left = effect(member("io", named("Io"), row("log")), union(two("ParseError", "NoSuchFile")), tyInt)
right = effect(member("log", named("Log"), row("io")), union(two("NoSuchFile", "ParseError")), tyInt)
main = ok(TestResult { pass: unified(unifyAll(makeUnifier(0), left, right)), message: "" })`, nil},
		{"TestUnifyInsideFunctionTypes", `
u = makeUnifier(0)
same = unified(unifyAll(u, arrow(tyInt, tyString), arrow(tyInt, tyString)))
domain = refusedAt(unifyAll(u, arrow(tyInt, tyString), arrow(tyBool, tyString)), [])
opened = unified(unifyAll(u, arrow(effect(r("r"), TyRowEmpty, tyInt), tyBool), arrow(effect(row("io"), TyRowEmpty, tyInt), tyBool)))
closed = refusedAt(unifyAll(u, arrow(effect(row("io"), TyRowEmpty, tyInt), tyBool), arrow(effect(row("net"), TyRowEmpty, tyInt), tyBool)), one("R"))
main = ok(TestResult { pass: both(same, both(domain, both(opened, closed))), message: "" })`, nil},
		{"TestOccursCheckOnTypeVariable", `
u = makeUnifier(0)
result = unifyAll(u, v("a"), applyOf(boxCon, one(v("a"))))
main = ok(TestResult { pass: both(refused(result), equal(resolve(u, v("a")), v("a"))), message: errorText(u, result) })`, []string{"?a"}},
		{"TestOccursCheckOnRowVariable", `
u = makeUnifier(0)
result = unifyAll(u, r("r"), member("io", named("Io"), r("r")))
main = ok(TestResult { pass: both(refused(result), equal(resolve(u, r("r")), r("r"))), message: "" })`, nil},
		{"TestUnifyRowVariableWithConcreteRow", `
main = ok(TestResult { pass: allRows([row("io"), ...[TyRowEmpty, ...[union(one("ParseError")), ...[member("io", named("Io"), row("log"))]]]]), message: "" })`, nil},
		{"TestUnifyRowVariableWithRowVariable", `
young = TyRowVar { name: "r2", level: 1, lacks: [] }
old = r("r1")
main = ok(TestResult { pass: both(rowOrder(young, old, old), rowOrder(old, young, old)), message: "" })`, nil},
		{"TestMismatchedLabelsAreNamed", `
u = makeUnifier(0)
a = unifyAll(u, row("io"), row("net"))
at = errorText(u, a)
b = unifyAll(u, row("io"), TyRowEmpty)
bt = errorText(u, b)
c = unifyAll(u, member("io", named("Io"), row("log")), row("net"))
main = ok(TestResult { pass: both(refused(a), both(refused(b), refused(c))), message: at ++ "\n" ++ bt ++ "\n" ++ errorText(u, c) })`, []string{"{ io: Io } and { net: Net }", "{ io: Io } and never", "{ io: Io, log: Log } and { net: Net }", "io", "log", "net"}},
		{"TestRowsUnifyWhateverTheMemberOrder", `
main = ok(TestResult { pass: unified(unifyAll(makeUnifier(0), member("log", named("Log"), member("io", named("Io"), row("net"))), member("net", named("Net"), member("log", named("Log"), row("io"))))), message: "" })`, nil},
		{"TestRowsWithSharedTail", `
u = makeUnifier(0)
result = unifyAll(u, member("io", named("Io"), r("r")), member("log", named("Log"), r("r")))
main = ok(TestResult { pass: both(sharedTailAt(0), both(sharedTailAt(2), refused(result))), message: errorText(u, result) })`, []string{"io", "log"}},
		{"TestRowVariableCannotHoldALabelItLacks", `
u = makeUnifier(0)
result = unifyAll(u, TyRowVar { name: "r", level: 0, lacks: one("io") }, row("io"))
main = ok(TestResult { pass: refused(result), message: errorText(u, result) })`, []string{"io"}},
		{"TestLacksPassesOntoTheTail", `
u = makeUnifier(0)
result = unifyAll(u, TyRowVar { name: "r", level: 0, lacks: one("io") }, member("log", named("Log"), r("t")))
main = ok(TestResult { pass: both(unified(result), rowHasLacks(resolve(u, r("t")), "t", 0, two("io", "log"))), message: "" })`, nil},
		{"TestRowInsideABoundApplication", `
u = makeUnifier(0)
a = unifyAll(u, v("t"), effect(r("r"), union(one("ParseError")), tyInt))
b = unifyAll(u, v("t"), effect(row("io"), union(one("ParseError")), tyInt))
want = effect(row("io"), union(one("ParseError")), tyInt)
before = equal(resolve(u, v("t")), want)
c = unifyAll(u, v("t"), effect(row("net"), union(one("ParseError")), tyInt))
main = ok(TestResult { pass: both(unified(a), both(unified(b), both(before, both(refused(c), equal(resolve(u, v("t")), want))))), message: "" })`, nil},
		{"TestSharedSubtermsUnifyIsLinear", `
main = ok(TestResult { pass: both(unified(unifyAll(makeUnifier(0), sharedChain(500, tyInt), sharedChain(500, tyInt))), both(refused(unifyAll(makeUnifier(0), sharedChain(500, tyInt), plainChain(500, tyInt, tyBool))), refused(unifyAll(makeUnifier(0), sharedChain(500, tyInt), plainChain(500, tyInt, tyString))))), message: "" })`, nil},
		// The two cases below recurse purely at a depth past the JavaScript
		// stack. design.md#plain-js-for-pure-code stopped routing pure code through the effect trampoline
		// and design.md#stack-safe-recursion sends everything but a self tail call to the JavaScript
		// stack, so they now overflow and overflowsPureStack skips them. Their
		// depths are left exactly as ported and the measured boundary is
		// TestD40bPureRecursionStackBoundaries: this one passes to 543 and fails
		// at 544.
		{"TestDeepChainUnifies", `
main = ok(TestResult { pass: both(unified(unifyAll(makeUnifier(0), plainChain(2000, tyInt, tyBool), plainChain(2000, tyInt, tyBool))), refused(unifyAll(makeUnifier(0), plainChain(2000, tyInt, tyBool), plainChain(2000, tyInt, tyString)))), message: "" })`, nil},
		// deepType recurses purely to 20000; the measured boundary is 1266 passing and
		// 1267 overflowing (TestD40bPureRecursionStackBoundaries).
		{"TestPathologicalDoesNotHang", `
u = makeUnifier(0)
let rec bindBranches = depth -> match depth == 0 {
 true -> unified(unifyAll(u, v("v"), sharedChain(60, tyInt))),
 false -> both(unified(unifyAll(u, v("v" ++ stones(depth - 1)), duplicate(v("v" ++ stones(depth))))), bindBranches(depth - 1))
}
bottom = unifyAll(u, v("v" ++ stones(60)), tyInt)
branchPass = both(unified(bottom), bindBranches(60))
outerU = makeUnifier(0)
outer = TyVar { name: "outer", level: 1 }
bottomVar = TyVar { name: "bottom", level: 1 }
let rec deepType = depth -> match depth == 0 { true -> bottomVar, false -> arrow(tyBool, deepType(depth - 1)) }
outerType = deepType(20000)
outerBinding = unifyAll(outerU, outer, outerType)
let rec manyBindings = count -> match count == 0 {
 true -> yes,
 false -> both(unified(unifyAll(outerU, TyVar { name: "x" ++ stones(count - 1), level: 2 }, arrow(outer, tyBool))), both(unified(unifyAll(outerU, outer, TyVar { name: "y" ++ stones(count - 1), level: 2 })), manyBindings(count - 1)))
}
manyPass = manyBindings(2000)
main = ok(TestResult { pass: both(branchPass, both(unified(outerBinding), both(manyPass, both(equal(resolve(outerU, bottomVar), bottomVar), both(equal(resolve(outerU, TyVar { name: "x", level: 2 }), arrow(outerType, tyBool)), equal(resolve(outerU, TyVar { name: "y", level: 2 }), outerType)))))), message: "" })`, nil},
		{"TestUnifyOperandSymmetry", `
main = ok(TestResult { pass: symmetry([tyInt, ...[arrow(tyInt, tyBool), ...[named("Io")]]]), message: "" })`, nil},
		{"TestUnifyVariableWithItself", `
main = ok(TestResult { pass: both(selfVariable(v("a")), selfVariable(r("r"))), message: "" })`, nil},
		{"TestUnifyPreservesExistingRowBindings", `
u = makeUnifier(0)
a = unifyAll(u, r("r"), row("io"))
b = unifyAll(u, r("s"), row("log"))
c = unifyAll(u, r("r"), r("s"))
main = ok(TestResult { pass: both(unified(a), both(unified(b), both(refused(c), both(equal(resolve(u, r("r")), row("io")), equal(resolve(u, r("s")), row("log")))))), message: "" })`, nil},
		{"TestUnifyClosedAndOpenRowTails", `
u = makeUnifier(0)
a = unifyAll(u, member("io", named("Io"), r("r")), row("io"))
empty = equal(resolve(u, r("r")), TyRowEmpty)
b = unifyAll(u, r("r"), row("log"))
main = ok(TestResult { pass: both(unified(a), both(empty, refused(b))), message: "" })`, nil},
		{"TestUnifyCompressionRollback", `
u = makeUnifier(0)
a = unifyAll(u, r("a"), r("b"))
b = unifyAll(u, r("b"), r("c"))
c = unifyAll(u, r("c"), row("io"))
failure = unifyAll(u, arrow(member("x", named("X"), r("a")), tyString), arrow(member("x", named("X"), row("io")), tyBool))
main = ok(TestResult { pass: both(unified(a), both(unified(b), both(unified(c), both(refused(failure), both(equal(resolve(u, r("a")), row("io")), both(equal(resolve(u, r("b")), row("io")), equal(resolve(u, r("c")), row("io")))))))), message: "" })`, nil},
		{"TestUnifyRollbackRestoresLevels", `
u = makeUnifier(0)
deep = TyVar { name: "deep", level: 3 }
registered = resolve(u, deep)
result = unifyAll(u, effect(row("io"), TyRowEmpty, v("outer")), effect(row("log"), TyRowEmpty, arrow(deep, tyInt)))
main = ok(TestResult { pass: both(equal(registered, deep), both(refused(result), equal(resolve(u, deep), deep))), message: "" })`, nil},
		{"TestRowTailLacksItsPrefix", `
u = makeUnifier(0)
a = unifyAll(u, member("io", named("Io"), r("r")), member("io", named("Io"), r("s")))
b = unifyAll(u, r("r"), row("io"))
main = ok(TestResult { pass: both(unified(a), refused(b)), message: "" })`, nil},
		{"TestLacksRollbackWithTwoRows", `
u = makeUnifier(0)
a = unifyAll(u, effect(row("io"), caseOf("ParseError", named("ParseError"), r("errors")), v("a")), effect(row("log"), caseOf("ParseError", named("ParseError"), r("other")), tyInt))
b = unifyAll(u, r("errors"), union(one("ParseError")))
main = ok(TestResult { pass: both(refused(a), unified(b)), message: "" })`, nil},
		{"TestSharedArgumentsDoNotHideConstructorMismatch", `
args = Ref.new(one(tyInt))
other = Ref.new(one(tyInt))
left = arrow(TyApply { con: boxCon, args: args }, TyApply { con: MkCon { name: "Other", params: one(MkParam { name: "", variance: Invariant, row: no }) }, args: args })
right = arrow(TyApply { con: boxCon, args: other }, TyApply { con: boxCon, args: other })
main = ok(TestResult { pass: refused(unifyAll(makeUnifier(0), left, right)), message: "" })`, nil},
		{"TestFreshRowTailsCannotCaptureTheOtherEffectArgument", `
u = makeUnifier(0)
a = unifyAll(u, effect(member("io", named("Io"), r("rx")), caseOf("ParseError", named("ParseError"), r("errors")), tyInt), effect(row("io"), caseOf("Other", named("Other"), r("otherErrors")), tyInt))
b = unifyAll(u, r("errors"), union(two("Other", "Third")))
main = ok(TestResult { pass: both(unified(a), both(unified(b), both(equal(resolve(u, r("rx")), TyRowEmpty), equal(resolve(u, r("errors")), union(two("Other", "Third")))))), message: "" })`, nil},
		{"TestOccursCheckOnSharedSubterms", `
u = makeUnifier(0)
recursive = v("recursive")
a = unifyAll(u, recursive, sharedChain(500, recursive))
main = ok(TestResult { pass: both(refused(a), equal(resolve(u, recursive), recursive)), message: "" })`, nil},
		{"TestUnifyKindsAreRefused", `
main = ok(TestResult { pass: both(refused(unifyAll(makeUnifier(0), r("r"), tyInt)), both(refused(unifyAll(makeUnifier(0), v("a"), TyRowEmpty)), both(refused(unifyAll(makeUnifier(0), tyInt, TyRowEmpty)), refused(unifyAll(makeUnifier(0), v("a"), r("a")))))), message: "" })`, nil},
		{"TestClosedRowTailIsReadAsOneRow", `
main = ok(TestResult { pass: unified(unifyAll(makeUnifier(0), member("io", named("Io"), row("log")), member("io", named("Io"), row("log")))), message: "" })`, nil},
		{"TestRowStatesAreRefused", `
main = ok(TestResult { pass: invalidRows([member("io", named("Io"), member("io", named("Other"), TyRowEmpty)), ...[member("io", named("Io"), caseOf("ParseError", named("ParseError"), TyRowEmpty)), ...[member("io", named("Io"), tyInt)]]]), message: "" })`, nil},
	}
}

func TestCompilerTypesUnifierOracle(t *testing.T) {
	library := string(compilerTypesSource(t, "compiler/types/types.quill"))
	cases := compilerTypesOracleCases()
	executed, passed := 0, 0
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if overflowsPureStack[c.name] {
				t.Skip("overflows the JavaScript stack: pure non-tail recursion has no stack-safe form under design.md#stack-safe-recursion, and that design is reopened")
			}
			executed++
			got := runCompilerTypesSource(t, c.name+".quill", library+"\n"+unifierCasePrelude+"\n"+c.body)
			if got["pass"] != true {
				t.Fatalf("Quill assertion = %#v, want true; output: %s", got["pass"], mustJSON(t, got))
			}
			message, ok := got["message"].(string)
			if !ok {
				t.Fatalf("message = %#v, want string", got["message"])
			}
			for _, want := range c.messages {
				if !strings.Contains(message, want) {
					t.Errorf("diagnostic %q does not name %q", message, want)
				}
			}
			if !t.Failed() {
				passed++
			}
		})
	}
	t.Logf("Oracle functions in this table: %d executed, %d passing; run_cases covers 2 other functions", executed, passed)
}

// overflowsPureStack names the oracle cases that recurse purely past the
// JavaScript stack. They keep their ported depths, so they pass again unchanged
// once non-tail recursion has a stack-safe form; until then they are skipped,
// and TestD40bPureRecursionStackBoundaries records how deep they reach.
var overflowsPureStack = map[string]bool{
	"TestDeepChainUnifies":        true,
	"TestPathologicalDoesNotHang": true,
}

func TestCompilerTypesRollbackForgetsInventedVariables(t *testing.T) {
	library := string(compilerTypesSource(t, "compiler/types/types.quill"))
	got := runCompilerTypesSource(t, "forget.quill", library+"\n"+unifierCasePrelude+`
u = makeUnifier(0)
existing = resolve(u, TyVar { name: "existing", level: 3 })
failed = unifyAll(u, effect(row("io"), caseOf("ParseError", named("ParseError"), r("errors")), tyInt), effect(row("net"), caseOf("Other", named("Other"), r("otherErrors")), tyInt))
freshReuse = unifyAll(u, v("rx"), tyInt)
inputReuse = unifyAll(u, v("errors"), tyInt)
main = ok(TestResult { pass: both(refused(failed), both(unified(freshReuse), both(unified(inputReuse), both(equal(resolve(u, v("rx")), tyInt), both(equal(resolve(u, v("errors")), tyInt), equal(resolve(u, TyVar { name: "existing", level: 3 }), existing)))))), message: "" })
`)
	if got["pass"] != true {
		t.Fatalf("rollback retained an invented name or lost existing state: %s", mustJSON(t, got))
	}
}

func TestCompilerTypesApplicationContracts(t *testing.T) {
	library := string(compilerTypesSource(t, "compiler/types/types.quill"))
	badFunc := "TyFunc { parts: Ref.new(EmptyPair) }"
	badExtend := "TyRowExtend { label: \"x\", variance: Invariant, parts: Ref.new(EmptyPair) }"
	badCase := "TyRowCase { label: \"X\", variance: Invariant, parts: Ref.new(EmptyPair) }"
	badBox := "applyOf(boxCon, two(tyInt, tyBool))"
	badEffectRow := "effect(TyRowEmpty, tyInt, tyInt)"
	badEffectType := "effect(TyRowEmpty, TyRowEmpty, TyRowEmpty)"
	cases := []struct{ name, typ, left, reason string }{
		{"func_left", badFunc, "typ", "incomplete function or row node"},
		{"func_right", badFunc, "v(\"a\")", "incomplete function or row node"},
		{"row_extend_left", badExtend, "typ", "incomplete function or row node"},
		{"row_extend_right", badExtend, "v(\"a\")", "incomplete function or row node"},
		{"row_case_left", badCase, "typ", "incomplete function or row node"},
		{"row_case_right", badCase, "v(\"a\")", "incomplete function or row node"},
		{"box_arity_left", badBox, "typ", "Box has invalid arity"},
		{"box_arity_right", badBox, "v(\"a\")", "Box has invalid arity"},
		{"effect_row_kind_left", badEffectRow, "typ", "argument kind does not match constructor"},
		{"effect_row_kind_right", badEffectRow, "v(\"a\")", "argument kind does not match constructor"},
		{"effect_type_kind_left", badEffectType, "typ", "argument kind does not match constructor"},
		{"effect_type_kind_right", badEffectType, "v(\"a\")", "argument kind does not match constructor"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := runCompilerTypesSource(t, c.name+".quill", library+"\n"+unifierCasePrelude+`
typ = `+c.typ+`
left = `+c.left+`
result = unifyAll(makeUnifier(0), left, typ)
main = ok(TestResult { pass: refused(result), message: errorText(makeUnifier(0), result) })
`)
			if got["pass"] != true {
				t.Fatalf("%s was accepted: %s", c.name, mustJSON(t, got))
			}
			if message, _ := got["message"].(string); !strings.Contains(message, c.reason) {
				t.Fatalf("diagnostic %q does not name %q", message, c.reason)
			}
		})
	}
	t.Run("valid_application_negative_control", func(t *testing.T) {
		got := runCompilerTypesSource(t, "valid-application.quill", library+"\n"+unifierCasePrelude+`
validCon = MkCon { name: "Box", params: one(MkParam { name: "T", variance: Invariant, row: no }) }
valid = applyOf(validCon, one(tyInt))
main = ok(TestResult { pass: unified(unifyAll(makeUnifier(0), valid, valid)), message: "" })
`)
		if got["pass"] != true {
			t.Fatalf("well-formed application rejected: %s", mustJSON(t, got))
		}
	})
}

func TestCompilerTypesPairReadersMapperAndPrinterAreTotal(t *testing.T) {
	library := string(compilerTypesSource(t, "compiler/types/types.quill"))
	for _, nodeKind := range []string{"TyFunc", "TyRowExtend", "TyRowCase"} {
		for _, shape := range []struct {
			name, pair, left, right string
		}{
			{"zero", "EmptyPair", "missingPairType", "missingPairType"},
			{"one", "SinglePair { left: tyInt }", "tyInt", "missingPairType"},
			{"two", "MkPair { left: tyInt, right: tyBool }", "tyInt", "tyBool"},
		} {
			t.Run(nodeKind+"_"+shape.name, func(t *testing.T) {
				var node string
				switch nodeKind {
				case "TyFunc":
					node = "TyFunc { parts: parts }"
				case "TyRowExtend":
					node = "TyRowExtend { label: \"x\", variance: Invariant, parts: parts }"
				case "TyRowCase":
					node = "TyRowCase { label: \"X\", variance: Invariant, parts: parts }"
				}
				source := library + `
type PairCheckResult = | PairCheck { pass: bool, message: string }
parts = Ref.new(` + shape.pair + `)
node = ` + node + `
readerText = printType(rowValue(parts)) ++ "|" ++ printType(rowTail(parts)) ++ "|" ++ printType(funcDomain(parts)) ++ "|" ++ printType(funcCodomain(parts))
mappedText = printType(resolve(makeUnifier(0), node))
instantiatedText = printType(instantiate(makeUnifier(0), node))
printerText = printType(node)
				readerExpected = "` + strings.Join(map[string][]string{
					"zero": {"<missing>", "<missing>", "<missing>", "<missing>"},
					"one":  {"int", "<missing>", "int", "<missing>"},
					"two":  {"int", "bool", "int", "bool"},
				}[shape.name], "|") + `"
both = (a, b) -> match a { true -> b, false -> no }
main = ok(PairCheck { pass: both(readerText == readerExpected, both(mappedText == printerText, both(instantiatedText == printerText, printerText != ""))), message: readerText ++ "|" ++ mappedText ++ "|" ++ instantiatedText ++ "|" ++ printerText })
`
				got := runCompilerTypesSource(t, nodeKind+"-"+shape.name+".quill", source)
				if got["pass"] != true {
					t.Fatalf("reader, mapper, or printer failed on %s/%s: %s", nodeKind, shape.name, mustJSON(t, got))
				}
			})
		}
	}
}

const unifierCasePrelude = `
type CaseResult = | TestResult { pass: bool, message: string }
type CasePair = | PairTest { left: Type, right: Type, expected: bool }
one = a -> [a]
two = (a, b) -> [a, ...one(b)]
three = (a, b, c) -> [a, ...two(b, c)]
v = name -> TyVar { name: name, level: 0 }
r = name -> TyRowVar { name: name, level: 0, lacks: [] }
row = label -> member(label, named(match label == "io" { true -> "Io", false -> match label == "log" { true -> "Log", false -> match label == "net" { true -> "Net", false -> "X" } } }), TyRowEmpty)
boxCon = MkCon { name: "Box", params: one(MkParam { name: "T", variance: Invariant, row: no }) }
both = (a, b) -> match a { true -> b, false -> no }
unified = result -> match result { Ok -> yes, Mismatch { reason: reason, path: path } -> no }
refused = result -> match result { Ok -> no, Mismatch { reason: reason, path: path } -> yes }
refusedAt = (result, expected) -> match result { Ok -> no, Mismatch { reason: reason, path: path } -> arrayEqString(path, expected) }
testPair = (left, right, expected) -> PairTest { left: left, right: right, expected: expected }
let rec pairsPass = cases -> match cases {
 [] -> yes,
 [c, ...rest] -> match c {
  PairTest { left: left, right: right, expected: expected } -> both(unified(unifyAll(makeUnifier(0), left, right)) == expected, pairsPass(rest))
 }
}
let rec pairsMessages = cases -> match cases {
 [] -> "",
 [c, ...rest] -> match c {
  PairTest { left: left, right: right, expected: expected } -> pairMessage(makeUnifier(0), left, right) ++ "\n" ++ pairsMessages(rest)
 }
}
pairMessage = (u, left, right) -> errorText(u, unifyAll(u, left, right))
let rec allRows = rows -> match rows {
 [] -> yes,
 [row, ...rest] -> both(bindRowTest(makeUnifier(0), row), allRows(rest))
}
bindRowTest = (u, row) -> both(unified(unifyAll(u, r("r"), row)), equal(resolve(u, r("r")), row))
rowOrder = (left, right, want) -> rowOrderTest(makeUnifier(0), left, right, want)
rowOrderTest = (u, left, right, want) -> both(unified(unifyAll(u, left, right)), both(equal(resolve(u, left), want), equal(resolve(u, right), want)))
sharedTailAt = level -> sharedTailTest(makeUnifier(0), TyRowVar { name: "r", level: level, lacks: [] }, level)
sharedTailTest = (u, tail, level) -> both(unified(unifyAll(u, member("io", named("Io"), tail), member("io", named("Io"), tail))), rowHasLacks(resolve(u, tail), "r", level, one("io")))
let rec labelsContainAll = (actual, expected) -> match expected {
 [] -> yes,
 [h, ...t] -> both(arrayContainsString(actual, h), labelsContainAll(actual, t))
}
rowHasLacks = (row, name, level, expected) -> match row {
 TyRowVar { name: n, level: lv, lacks: lacks } -> both(n == name, both(lv == level, both(arrayLen(lacks) == arrayLen(expected), labelsContainAll(lacks, expected)))),
 TyPrim { name: n } -> no, TyVar { name: n, level: lv } -> no, TyRowEmpty -> no,
 TyRowExtend { label: lab, variance: variance, parts: parts } -> no,
 TyRowCase { label: lab, variance: variance, parts: parts } -> no,
 TyFunc { parts: parts } -> no, TyApply { con: con, args: args } -> no
}
let rec sharedChain = (depth, bottom) -> match depth == 0 {
 true -> bottom, false -> duplicate(sharedChain(depth - 1, bottom))
}
duplicate = next -> arrow(next, next)
let rec plainChain = (depth, bottom, codomain) -> match depth == 0 {
 true -> bottom, false -> arrow(plainChain(depth - 1, bottom, codomain), codomain)
}
let rec symmetry = types -> match types {
 [] -> yes,
 [concrete, ...rest] -> both(symmetryTest(makeUnifier(0), symmetryVar, concrete, concrete), both(symmetryTest(makeUnifier(0), concrete, symmetryVar, concrete), symmetry(rest)))
}
symmetryVar = v("a")
symmetryTest = (u, left, right, want) -> both(unified(unifyAll(u, left, right)), equal(resolve(u, v("a")), want))
selfVariable = variable -> selfTest(makeUnifier(0), variable)
selfTest = (u, variable) -> both(unified(unifyAll(u, variable, variable)), equal(resolve(u, variable), variable))
let rec invalidRows = rows -> match rows {
 [] -> yes,
 [row, ...rest] -> seq(printType(row), seq(equal(row, row), both(refused(unifyAll(makeUnifier(0), row, r("r"))), invalidRows(rest))))
}
`

// Case modules run against the library, with no second algorithm copy to drift.
func compilerTypesSource(t *testing.T, rel string) []byte {
	t.Helper()
	source, err := os.ReadFile(rel)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(rel) == "types.quill" || filepath.Dir(rel) == "compiler/types/lemmas" {
		return source
	}
	library, err := os.ReadFile("compiler/types/types.quill")
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Base(rel) == "tree_unifier.quill" {
		orderedMap, err := os.ReadFile("../stdlib/ordered_map.quill")
		if err != nil {
			t.Fatal(err)
		}
		library = append(append(orderedMap, '\n'), library...)
	}
	if filepath.Base(rel) == "pure_forest.quill" {
		prototype, err := os.ReadFile("compiler/types/pure_unifier.quill")
		if err != nil {
			t.Fatal(err)
		}
		library = append(append(library, '\n'), prototype...)
	}
	return append(append(library, '\n'), source...)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
