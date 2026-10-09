package emit

import (
	"fmt"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"reflect"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

func TestLinearArrayWorkersRunAtScaleAndPreserveElementOrder(t *testing.T) {
	source, err := os.ReadFile("../../regress/linear-array-workers.quill")
	if err != nil {
		t.Fatal(err)
	}
	program := checkSource(t, "linear-arrays.quill", string(source))
	dir := t.TempDir()
	module := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(module, []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	script := `import { sum, mapValues, selectValues, sumPairs, nonTailSum, sumPairsAligned, removeFirstZero, consumeNestedRest } from './program.mjs';
const values = Array.from({ length: 100000 }, (_, i) => i);
const tenThousand = values.slice(0, 10000);
const trace = [];
const doubled = mapValues(x => { trace.push(x); return x * 2; }, [1, 2, 3]);
const removed = removeFirstZero(values);
const result = [sum(values, 0), doubled, trace, selectValues(x => x % 2 === 0, values).length, sumPairs([[1, 2], [3, 4]], 0), nonTailSum(tenThousand), sumPairsAligned(tenThousand, tenThousand), removed.length, removed[0], removed[removed.length - 1], consumeNestedRest(tenThousand)];
process.stdout.write(JSON.stringify(result));`
	if err := os.WriteFile(runner, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", "--stack-size=20000", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `[4999950000,[2,4,6],[1,2,3],50000,10,49995000,1,99999,1,99999,49995000]`
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("node result = %s, want %s", got, want)
	}
}

// Item H: a rest whose uses all travel as an offset emits no binding. The
// worker below would hold `const rest = xs.slice($offset + 1)` on every step if
// the emitter bound the rest eagerly, which is the quadratic copy the worker
// exists to remove.
func TestRestWithOnlyOffsetUsesEmitsNoSlice(t *testing.T) {
	source, err := os.ReadFile("../../regress/linear-array-workers.quill")
	if err != nil {
		t.Fatal(err)
	}
	program := checkSource(t, "linear-arrays.quill", string(source))
	js := Emit(program, absRuntime(t))
	start := strings.Index(js, "export const removeMatching")
	if start < 0 {
		t.Fatal("emitted module has no removeMatching worker")
	}
	end := strings.Index(js[start:], "\n};")
	if end < 0 {
		t.Fatal("removeMatching worker is not a block")
	}
	worker := js[start : start+end]
	if strings.Contains(worker, ".slice(") {
		t.Errorf("removeMatching worker holds a slice, so it copies the rest each step:\n%s", worker)
	}
	if strings.Contains(worker, "const rest") || strings.Contains(worker, "const t ") {
		t.Errorf("removeMatching worker binds its rest, so the binding is dead weight:\n%s", worker)
	}
}

// Item I: the same worker at 100,000 elements, against the result the source
// specifies. It drops the prefix of elements the predicate rejects and returns
// the rest from the first element it accepts.
func TestRemoveMatchingReturnsTheRestFromTheFirstMatchAtScale(t *testing.T) {
	source, err := os.ReadFile("../../regress/linear-array-workers.quill")
	if err != nil {
		t.Fatal(err)
	}
	program := checkSource(t, "linear-arrays.quill", string(source))
	dir := t.TempDir()
	module := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(module, []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	// The source is `[h, ...rest] -> if drop(h) then rest else [h, ...go(rest)]`.
	// Each kept element is pushed onto the result the enclosing frames are still
	// assembling, and the base case substitutes the whole rest for that result, so
	// the kept prefix survives and the matched element does not.
	script := `import { removeMatching } from './program.mjs';
const values = Array.from({ length: 100000 }, (_, i) => i);
const drop = (v) => v === 50000;
const got = removeMatching(drop, values);
const at = values.indexOf(50000);
const want = values.slice(0, at).concat(values.slice(at + 1));
const same = got.length === want.length && got.every((v, i) => v === want[i]);
process.stdout.write(JSON.stringify({ length: got.length, first: got[0], last: got[got.length - 1], same }));`
	if err := os.WriteFile(runner, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `{"length":99999,"first":0,"last":99999,"same":true}`
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("removeMatching at 100000 = %s, want %s", got, want)
	}
}

// A match on a rest reads at the rest's own offset. The length test has to
// compare against that offset as one operand, or a rest of length 1 or 2 takes
// the wrong arm.
func TestNestedMatchOnARestTestsTheLengthAtItsOwnOffset(t *testing.T) {
	source, err := os.ReadFile("../../regress/linear-array-workers.quill")
	if err != nil {
		t.Fatal(err)
	}
	program := checkSource(t, "linear-arrays.quill", string(source))
	dir := t.TempDir()
	module := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(module, []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	// consumeNestedRest is `[] -> 0, [x, ...rest] -> match rest { [] -> x,
	// [y, ...tail] -> x + y + consumeNestedRest(tail) }`. The outer match sees a
	// rest of length 0, 1, 2 and 3 across the four inputs, so the nested match
	// takes its `[]` arm once and its `[y, ...tail]` arm three times.
	script := `import { consumeNestedRest } from './program.mjs';
const got = [[], [1], [1, 2], [1, 2, 3]].map(xs => consumeNestedRest(xs));
process.stdout.write(JSON.stringify(got));`
	if err := os.WriteFile(runner, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := `[0,1,3,6]`
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("consumeNestedRest over [[], [1], [1, 2], [1, 2, 3]] = %s, want %s", got, want)
	}
}

func TestLinearOptimizationSiteInventory(t *testing.T) {
	paths := []string{"../../program/compiler/types/types.quill"}
	geometry, err := filepath.Glob("../../program/geometry/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	paths = append(paths, geometry...)
	var lines []string
	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, parseErrors := syntax.Parse(path, string(source))
		if len(parseErrors) != 0 {
			t.Fatalf("parse %s: %v", path, parseErrors)
		}
		// The legacy geometry files have checker diagnostics. The inventory uses
		// the checked function nodes that checker.Check still returns.
		program, diagnostics := checker.Check(file)
		if program == nil {
			t.Fatalf("checker returned no function tree for %s: %v", path, diagnostics)
		}
		for _, site := range OptimizationSites(program) {
			relative, err := filepath.Rel("../..", path)
			if err != nil {
				t.Fatal(err)
			}
			lines = append(lines, fmt.Sprintf("%s:%d:%d %s %s", relative, site.Span.Start.Line, site.Span.Start.Column, site.Function, site.Reason))
		}
	}
	got := strings.Join(lines, "\n") + "\n"
	want, err := os.ReadFile("testdata/linear-optimization-sites.txt")
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Fatalf("unsupported optimization sites changed:\n%s", got)
	}
}

func TestOptimizationSitesExplainUnsupportedRecursion(t *testing.T) {
	program := checkSource(t, "unsupported-linear-arrays.quill", `
wrongSpread : Array<int> -> Array<int>
wrongSpread = xs -> match xs {
  [] -> [],
  [x, ...rest] -> [...wrongSpread(rest), x]
}

escape : Array<int> -> int
escape = xs -> match xs {
  [] -> 0,
  [x, ...rest] -> Array.length(rest) + escape(rest)
}

left : Array<int> -> Array<int>
left = xs -> match xs {
  [] -> [],
  [x, ...rest] -> [...right(rest)]
}
right : Array<int> -> Array<int>
right = xs -> left(xs)

-- The rest is read by the loop as well as passed on, so the loop would copy at
-- every step: an escape in a branch that recurses is the reason.
readAndRecur : Array<int> -> int
readAndRecur = xs -> match xs {
  [] -> 0,
  [x, ...rest] -> Array.length(rest) + readAndRecur(rest)
}

-- The rest escapes but the branch returns, so it copies once and the rewrite
-- stands.
escapeAndReturn : Array<int> -> Array<int>
escapeAndReturn = xs -> match xs {
  [] -> [],
  [x, ...rest] -> match x == 0 {
    true -> rest,
    false -> [x, ...escapeAndReturn(rest)]
  }
}
`)
	want := map[string][]string{
		"wrongSpread":  {"spread is not last in its array literal"},
		"escape":       {"rest escapes a branch that recurses"},
		"readAndRecur": {"rest escapes a branch that recurses"},
		"left":         {"rest is passed through mutual recursion", "spread call uses mutual recursion"},
	}
	got := map[string][]string{}
	for _, site := range OptimizationSites(program) {
		if site.Span.Start.Offset == 0 {
			t.Fatalf("site %s has no source span: %v", site.Function, site)
		}
		got[site.Function] = append(got[site.Function], site.Reason)
	}
	for function := range want {
		if !reflect.DeepEqual(got[function], want[function]) {
			t.Errorf("%s sites = %v, want %v", function, got[function], want[function])
		}
	}
	// An escape in a branch that returns costs one copy, which the rewrite
	// stands for, so that function carries no site.
	if sites := got["escapeAndReturn"]; len(sites) != 0 {
		t.Errorf("escapeAndReturn sites = %v, want none", sites)
	}
}
