package emit

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"strings"
	"testing"
)

// TestPureCodeDoesNotReorderHostEffects pins that emitting pure code as plain
// JavaScript does not move a host effect across a pure computation. The do
// block's order is the program's order.
func TestPureCodeDoesNotReorderHostEffects(t *testing.T) {
	program := checkSource(t, "order.quill", `
let rec bump = n -> match n == 0 {
  true -> 0,
  false -> bump(n - 1)
}
main = do {
  out.printLine("a"),
  ok(bump(50)),
  out.printLine("b"),
  ok(bump(50)),
  out.printLine("c")
}
service out : { printLine: string -> unit }
`)
	src := Emit(program, absRuntime(t))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const lines = [];
const host = new Map([['out', { printLine(s) { lines.push(s); return null; } }]]);
const exit = await $run(host);
const [value, ok] = exit.value();
if (!ok) throw new Error('effect order program failed');
process.stdout.write(JSON.stringify(lines));
`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, src)
	}
	var lines []string
	if err := json.Unmarshal(out, &lines); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	want := []string{"a", "b", "c"}
	if len(lines) != len(want) {
		t.Fatalf("lines = %#v, want %#v", lines, want)
	}
	for i := range want {
		if lines[i] != want[i] {
			t.Fatalf("lines = %#v, want %#v", lines, want)
		}
	}
}

// A self tail call becomes a loop, so pure tail recursion is not limited by the
// JavaScript stack (design.md#stack-safe-recursion). Depth 200000 is far past Node's ~10k frames: a
// direct call would RangeError, so completing is the assertion.
func TestSelfTailRecursionIsStackSafeAtDepth200000(t *testing.T) {
	program := checkSource(t, "tail-depth.quill", `
let rec go = n -> match n == 0 {
  true -> 0,
  false -> go(n - 1)
}
main = ok(go(200000))
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, "while (true) {") {
		t.Fatalf("a self tail call must emit a loop:\n%s", src)
	}
	got := runEmittedResult(t, program)
	if got == nil {
		t.Fatal("the program returned no value")
	}
}

// A self tail call becomes a loop wherever it sits in tail position, including
// inside a match arm and inside a nested match. `seenHas`'s shape is the case
// that was missed: its body is a value match, whose arms the switch form used
// to emit as expressions, so the tail call never became a loop.
func TestSelfTailCallBecomesALoopInsideAMatchArm(t *testing.T) {
	program := checkSource(t, "seen-has.quill", `
type Tree =
  | Leaf
  | Fork { left: Tree, right: Tree }

let rec seenHas = (seen, key) -> match seen {
  Leaf -> 0,
  Fork { left: l, right: r } -> match l == r {
    true -> 1,
    false -> seenHas(l, key)
  }
}
main = ok(seenHas)
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, "while (true) {") {
		t.Fatalf("a self tail call in a match arm must emit a loop:\n%s", src)
	}
	if strings.Contains(src, "seenHas(l, key)") {
		t.Fatalf("the self tail call survived as a call:\n%s", src)
	}
}

// Two matches deep, with the self call in the innermost arm: the rewrite has to
// reach a tail position below a match that is itself in a tail position.
func TestSelfTailCallTwoMatchesDeepBecomesALoop(t *testing.T) {
	program := checkSource(t, "two-matches.quill", `
type Tree =
  | Leaf
  | Fork { left: Tree, right: Tree }

let rec drop = t -> match t {
  Leaf -> 0,
  Fork { left: l, right: r } -> match l {
    Leaf -> match r {
      Leaf -> 0,
      Fork { left: l2, right: r2 } -> drop(l2)
    },
    Fork { left: l2, right: r2 } -> drop(l2)
  }
}
main = ok(drop)
`)
	src := Emit(program, absRuntime(t))
	if !strings.Contains(src, "while (true) {") {
		t.Fatalf("a self tail call two matches deep must emit a loop:\n%s", src)
	}
	if strings.Contains(src, "(() => {") {
		t.Fatalf("a match in statement position must not become an IIFE:\n%s", src)
	}
}

// The rewrite finds calls in tail position only. A function whose only self call
// consumes its result must keep the call, or the loop would drop the value.
func TestSelfCallThatIsNotInTailPositionStaysACall(t *testing.T) {
	program := checkSource(t, "not-tail.quill", `
type Tree =
  | Leaf
  | Fork { left: Tree, right: Tree }

let rec size = t -> match t {
  Leaf -> 1,
  Fork { left: l, right: r } -> 1 + size(l) + size(r)
}
main = ok(size)
`)
	src := Emit(program, absRuntime(t))
	if strings.Contains(src, "while (true) {") {
		t.Fatalf("a self call whose result is consumed must stay a call:\n%s", src)
	}
	if !strings.Contains(src, "1 + size(") {
		t.Fatalf("the non-tail self call is gone:\n%s", src)
	}
}

// The shape the type printer's walk has: a self tail call under a value match,
// and again under a bool match inside an arm. The chain is built by the runner
// because building it in Quill is not a tail call: `Fork { left: spine(n - 1) }`
// consumes the recursive result, so it must stay a call. Depth 200000 is far
// past Node's ~10k frames, so completing is the assertion.
func TestSelfTailRecursionInAMatchArmIsStackSafeAtDepth200000(t *testing.T) {
	program := checkSource(t, "arm-depth.quill", `
type Tree =
  | Leaf
  | Fork { left: Tree, right: Tree, tag: int }

let rec seenHas = (seen, key) -> match seen {
  Leaf -> 0,
  Fork { left: l, right: r, tag: t } -> match t == key {
    true -> 1,
    false -> seenHas(l, key)
  }
}
main = ok(0)
`)
	src := Emit(program, absRuntime(t))
	if strings.Count(src, "while (true) {") != 1 {
		t.Fatalf("the walk must emit a loop:\n%s", src)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import * as q from './program.mjs';
const leaf = { _tag: 'Leaf' };
let chain = leaf;
for (let i = 0; i < 200000; i++) chain = { _tag: 'Fork', left: chain, right: leaf, tag: i };
process.stdout.write(String(q.seenHas(chain, -1)));
`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, src)
	}
	if strings.TrimSpace(string(out)) != "0" {
		t.Fatalf("seenHas over 200000 cells = %q, want 0", strings.TrimSpace(string(out)))
	}
	t.Log("seenHas walked 200000 cells with one JavaScript frame")
}

// Non-tail pure recursion uses the JavaScript stack, as Elm, ReScript and
// PureScript do (design.md#stack-safe-recursion). This test records where that boundary is, so a change
// in it is a measured fact rather than a surprise.
func TestNonTailPureRecursionUsesTheJavaScriptStack(t *testing.T) {
	program := checkSource(t, "non-tail-depth.quill", `
let rec go = n -> match n == 0 {
  true -> 0,
  false -> go(n - 1) + 1
}
main = ok(go(5000))
`)
	if src := Emit(program, absRuntime(t)); strings.Contains(src, "while (true) {") {
		t.Fatalf("a non-tail recursive call must not become a loop:\n%s", src)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { $run } from './program.mjs';
const exit = await $run();
const [value, ok] = exit.value();
if (!ok) throw new Error('depth program failed');
process.stdout.write(String(value));
`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if strings.TrimSpace(string(out)) != "5000" {
		t.Fatalf("go(5000) = %q, want 5000", strings.TrimSpace(string(out)))
	}
	t.Logf("non-tail pure go(5000)=5000 on the JavaScript stack")
}
