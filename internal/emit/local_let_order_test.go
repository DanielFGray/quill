package emit

import (
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// runSource checks a one-file program, emits it, and runs a runner against
// the JavaScript, failing the test with both streams on any error.
func runSource(t *testing.T, source, runner string) (string, []byte) {
	t.Helper()
	file, parseErrors := syntax.Parse("local-let.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse errors: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	js := Emit(program, absRuntime(t))
	out, err := runNodeOn(t, js, runner)
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
	return js, out
}

// TestConditionalLetShadowKeepsOuterParameter covers a let in a conditional
// expression branch. The branch belongs to the condition's outcome, so the
// let stays an IIFE there — but the declarations inside share the sequential
// hoisting every other let uses. The initializer reads the outer parameter,
// never the const being declared.
func TestConditionalLetShadowKeepsOuterParameter(t *testing.T) {
	source := "pub answer : int -> int\n" +
		"answer = n -> (if n == 0 then 0 else let n = n - 1 in n) + 1\n"
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"0", "1"},
		{"2", "2"},
	} {
		js, out := runSource(t, source,
			"import { answer } from './program.mjs';\n"+
				"process.stdout.write(String(answer("+tc.input+")));\n")
		if string(out) != tc.want {
			t.Fatalf("answer(%s) = %q, want %s: a branch let's initializer lost the outer parameter\n%s",
				tc.input, out, tc.want, js)
		}
	}
}

// TestExpressionLetShadowKeepsOuterParameter is the same shadowing outside a
// branch: the operand let's initializer reads the outer parameter.
func TestExpressionLetShadowKeepsOuterParameter(t *testing.T) {
	source := "pub answer : int -> int\n" +
		"answer = n -> 1 + (let n = n - 1 in n)\n"
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"0", "0"},
		{"1", "1"},
	} {
		js, out := runSource(t, source,
			"import { answer } from './program.mjs';\n"+
				"process.stdout.write(String(answer("+tc.input+")));\n")
		if string(out) != tc.want {
			t.Fatalf("answer(%s) = %q, want %s: an operand let's initializer lost the outer parameter\n%s",
				tc.input, out, tc.want, js)
		}
	}
}

// TestConditionalBranchShadowsGlobalAfterSiblingRead covers a later same-name
// binding capturing an earlier global read, inside a conditional branch. The
// first binding reads the module global; the second reuses the global's name
// for the decremented local. The base case still reads the global.
func TestConditionalBranchShadowsGlobalAfterSiblingRead(t *testing.T) {
	source := "base = 10\n" +
		"pub answer : int -> int\n" +
		"answer = n -> if n == 0 then base else let m = base, base = m - 1 in base\n"
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"0", "10"},
		{"5", "9"},
	} {
		js, out := runSource(t, source,
			"import { answer } from './program.mjs';\n"+
				"process.stdout.write(String(answer("+tc.input+")));\n")
		if string(out) != tc.want {
			t.Fatalf("answer(%s) = %q, want %s: a branch-local shadow lost the earlier global read\n%s",
				tc.input, out, tc.want, js)
		}
	}
}

// TestBoundedGlobalShadowRunsAtDepth keeps the bounded half of the same rule
// covered: a member body reading a module global beside a same-named local,
// with the recursive call in tail position, runs in constant stack.
func TestBoundedGlobalShadowRunsAtDepth(t *testing.T) {
	source := "base = 1\n" +
		"pub count : int -> int\n" +
		"let bounded count = n -> if n == 0 then 0 else let m = base, base = m - 1 in count(n - 1)\n"
	for _, tc := range []struct {
		input string
		want  string
	}{
		{"3", "0"},
		{"100000", "0"},
	} {
		js, out := runSource(t, source,
			"import { count } from './program.mjs';\n"+
				"process.stdout.write(String(count("+tc.input+")));\n")
		if string(out) != tc.want {
			t.Fatalf("count(%s) = %q, want %s: a same-named local broke the member's global read\n%s",
				tc.input, out, tc.want, js)
		}
	}
}

// TestLocalLetOverATopLevelDeclarationRuns is the consequence of the order graph's
// missing LetExpr case. A module whose top-level value reads another through a
// local let was emitted in source order, so node raised "Cannot access 'base'
// before initialization" at module load (design.md#top-level-order).
//
// The checker test asserts the order; this one runs the JavaScript, because a
// module that loads in the wrong order fails at load and not in a test that only
// reads the order.
func TestLocalLetOverATopLevelDeclarationRuns(t *testing.T) {
	source := "pub derive = let a = base in a + 1\npub base = 41\n"
	file, parseErrors := syntax.Parse("lib.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse errors: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	js := Emit(program, absRuntime(t))
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(
		"import { derive } from './program.mjs';\n"+
			"if (derive !== 42) throw new Error('want 42, got ' + derive);\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := testutil.NodeCommand(nil, "node", runner).CombinedOutput(); err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
}
