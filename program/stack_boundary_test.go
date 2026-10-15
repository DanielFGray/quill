package program_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

// TestD40bPureRecursionStackBoundaries measures where the unifier's pure
// recursion reaches the JavaScript stack limit under D40's plain-JS emission.
//
// D40.1 stops routing pure code through the effect trampoline, and D40b.1 sends
// everything but a self tail call to the JavaScript stack. Two oracle cases
// therefore stop where they used to pass, and this test records the boundary so
// the numbers are a measurement rather than an anecdote. It changes no depth,
// deadline or expected result: the oracle's own depths are left alone and their
// overflow is reported.
//
// The boundaries move with the machine's stack size, so the assertions are
// generous: they fail only if a boundary disappears (which would mean the
// trampoline came back) or collapses far below the measured value (which would
// mean pure recursion got materially more expensive). They also move by one
// level between runs on one machine, so the recorded figures are the pair a run
// printed, not a constant: the deep-type case printed both 1265 and 1266 as the
// last passing depth.
func TestD40bPureRecursionStackBoundaries(t *testing.T) {
	library := string(compilerTypesSource(t, "compiler/types/types.quill"))
	cases := []struct {
		name      string
		minimum   int
		body      func(depth string) string
		measured  string
		recursion string
	}{
		{
			name: "deep-chain-unifies",
			// plainChain builds a chain, then unifyAll descends it: non-tail,
			// across six mutually recursive functions, so every level holds
			// six JavaScript frames and no IIFE.
			minimum: 500,
			body: func(depth string) string {
				return `main = ok(TestResult { pass: both(unified(unifyAll(makeUnifier(0), plainChain(` + depth + `, tyInt, tyBool), plainChain(` + depth + `, tyInt, tyBool))), refused(unifyAll(makeUnifier(0), plainChain(` + depth + `, tyInt, tyBool), plainChain(` + depth + `, tyInt, tyString)))), message: "" })`
			},
			measured:  "543 last passing, 544 overflows",
			recursion: "non-tail: plainChain then unifyAll, six frames per level",
		},
		{
			name: "deep-type-binding",
			// deepType is a non-tail self call: arrow(tyBool)(deepType(d - 1)).
			minimum: 900,
			body: func(depth string) string {
				return `u = makeUnifier(0)
let rec bindBranches = d -> match d == 0 {
 true -> unified(unifyAll(u, v("v"), sharedChain(60, tyInt))),
 false -> both(unified(unifyAll(u, v("v" ++ stones(d - 1)), duplicate(v("v" ++ stones(d))))), bindBranches(d - 1))
}
bottom = unifyAll(u, v("v" ++ stones(60)), tyInt)
branchPass = both(unified(bottom), bindBranches(60))
outerU = makeUnifier(0)
outer = TyVar { name: "outer", level: 1 }
bottomVar = TyVar { name: "bottom", level: 1 }
let rec deepType = d -> match d == 0 { true -> bottomVar, false -> arrow(tyBool, deepType(d - 1)) }
outerType = deepType(` + depth + `)
outerBinding = unifyAll(outerU, outer, outerType)
let rec manyBindings = count -> match count == 0 {
 true -> yes,
 false -> both(unified(unifyAll(outerU, TyVar { name: "x" ++ stones(count - 1), level: 2 }, arrow(outer, tyBool))), both(unified(unifyAll(outerU, outer, TyVar { name: "y" ++ stones(count - 1), level: 2 })), manyBindings(count - 1)))
}
manyPass = manyBindings(2000)
main = ok(TestResult { pass: both(branchPass, both(unified(outerBinding), both(manyPass, both(equal(resolve(outerU, bottomVar), bottomVar), both(equal(resolve(outerU, TyVar { name: "x", level: 2 }), arrow(outerType, tyBool)), equal(resolve(outerU, TyVar { name: "y", level: 2 }), outerType)))))), message: "" })`
			},
			measured:  "1266 last passing, 1267 overflows",
			recursion: "non-tail: deepType builds the chain, unifyAll descends it",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			depth := c.minimum
			overflowed := false
			// Bisect the boundary in node processes.
			for attempt := 0; attempt < 24 && !overflowed; attempt++ {
				if runsAt(t, library, c.body(strconv.Itoa(depth))) {
					depth *= 2
					continue
				}
				overflowed = true
			}
			if !overflowed {
				t.Fatalf("no overflow up to depth %d: the pure trampoline appears to be back", depth)
			}
			low, high := depth/2, depth
			for high-low > 1 {
				mid := (low + high) / 2
				if runsAt(t, library, c.body(strconv.Itoa(mid))) {
					low = mid
				} else {
					high = mid
				}
			}
			t.Logf("%s: %s; last passing depth=%d, first failing=%d (%s)", c.name, c.recursion, low, high, c.measured)
			if low < c.minimum {
				t.Fatalf("last passing depth %d is far below the measured %s", low, c.measured)
			}
		})
	}
}

// runsAt reports whether the case completes and passes at this depth.
func runsAt(t *testing.T, library, body string) bool {
	t.Helper()
	source := library + "\n" + unifierCasePrelude + "\n" + body
	file, parseErrors := syntax.Parse("boundary.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("check: %v", diagnostics)
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(emit.Emit(program, runtime)), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from "./program.mjs";
const [value, ok] = (await $run()).value();
if (!ok) process.exit(1);
process.stdout.write(String(value.pass));`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil && !strings.Contains(string(out), "RangeError") {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "true"
}
