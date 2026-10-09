package emit

import (
	"context"
	"os"
	"path/filepath"
	"quill/internal/testutil"
	"strings"
	"testing"
	"time"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// TestBoundedSelfTailRecursionRunsAtDepth proves what `let bounded` costs on one
// member: nothing. A self tail call is already a loop, so the promise the checker
// keeps needs no new emitter path. Depth 100,000 overflows on any host stack, so
// the run passing is the promise holding (design.md#stack-safe-recursion).
func TestBoundedSelfTailRecursionRunsAtDepth(t *testing.T) {
	source := "pub count : int -> int\n" +
		"let bounded count = n -> if n == 0 then 0 else count(n - 1)\n"
	file, parseErrors := syntax.Parse("bounded.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse errors: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	js := Emit(program, absRuntime(t))
	out, err := runNodeOn(t, js, "import { count } from './program.mjs';\n"+
		"process.stdout.write(String(count(100000)));\n")
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
	if string(out) != "0" {
		t.Fatalf("count(100000) = %q, want 0\n%s", out, js)
	}
}

// TestBoundedMutualTailRecursionRunsAtDepth is the same promise for two members.
// The group is not a driver loop yet (that is the next slice), so each self tail
// call inside it is a loop of its own member and the group still runs in constant
// stack. This test is what a driver regression would break.
func TestBoundedMutualTailRecursionRunsAtDepth(t *testing.T) {
	source := "pub isEven : int -> int\n" +
		"pub isOdd : int -> int\n" +
		"let bounded isEven = n -> if n == 0 then 1 else isOdd(n - 1)\n" +
		"let bounded isOdd = n -> if n == 0 then 0 else isEven(n - 1)\n"
	file, parseErrors := syntax.Parse("bounded.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse errors: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	js := Emit(program, absRuntime(t))
	out, err := runNodeOn(t, js, "import { isEven } from './program.mjs';\n"+
		"process.stdout.write(String(isEven(100000)));\n")
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
	if string(out) != "1" {
		t.Fatalf("isEven(100000) = %q, want 1\n%s", out, js)
	}
}

// TestUnboundedRecursionOverflows is the other side. Without the keyword the
// promise is absent, so the same program is a call chain and the host's stack is
// the limit. This is what `let bounded` trades against.
//
// The shallow call runs first, so a module that does not load or a function that
// is not exported fails the test as itself rather than passing as an overflow. The
// deep failure must then be the stack, by name: any other error would be this
// test reporting success for a defect.
func TestUnboundedRecursionOverflows(t *testing.T) {
	source := "pub depth : int -> int\n" +
		"let rec depth = n -> if n == 0 then 0 else 1 + depth(n - 1)\n"
	file, parseErrors := syntax.Parse("unbounded.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse errors: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	js := Emit(program, absRuntime(t))

	shallow, err := runNodeOn(t, js, "import { depth } from './program.mjs';\n"+
		"process.stdout.write(String(depth(100)));\n")
	if err != nil {
		t.Fatalf("the module does not run at depth 100, so a deep failure proves nothing: %v\n%s",
			err, shallow)
	}
	if string(shallow) != "100" {
		t.Fatalf("depth(100) = %q, want 100\n%s", shallow, js)
	}

	deep, err := runNodeOn(t, js, "import { depth } from './program.mjs';\n"+
		"process.stdout.write(String(depth(100000)));\n")
	if err == nil {
		t.Fatalf("an unbounded call chain ran at depth 100000 and returned %q; "+
			"the host stack is the limit without the keyword, so this should overflow", deep)
	}
	if !strings.Contains(string(deep), "Maximum call stack size exceeded") {
		t.Fatalf("the failure at depth 100000 is not a stack overflow, so the test proves nothing:\n%s", deep)
	}
}

// runNodeOn writes a module and a runner to a temp directory and runs the runner
// with node, so a test can run the emitted JavaScript and report both streams.
// The runner is bounded in time: a program that fails to make progress would
// otherwise hang the suite rather than fail it.
func runNodeOn(t *testing.T, js, runnerSource string) ([]byte, error) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(runnerSource), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return testutil.NodeCommand(ctx, "node", runner).CombinedOutput()
}
