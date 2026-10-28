package gen

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"quill/internal/inspect"
	"quill/internal/testutil"
)

// Classes of outcome the oracle reports. classOK is the only one that is not a
// finding. classGeneratorBug means the printed source does not parse, which is a
// defect in this package and is never reported as a compiler finding.
const (
	classOK              = "ok"
	classGeneratorBug    = "generator-bug"
	classRejected        = "rejected-by-checker"
	classEmitFailed      = "emit-failed"
	classNodeError       = "node-error"
	classTimeout         = "timeout"
	classMismatch        = "mismatch"
	runTimeout           = 20 * time.Second
	runtimeIndexRelative = "../../runtime/js/index.js"
)

// outcome is the oracle's verdict on one program.
type outcome struct {
	Class  string
	Detail string
}

// runner loads the checked build and runs main against a host whose out service
// records one line per call. It prints one JSON object: the lines, and the defect
// the run ended with, if any.
const runner = `import { $run } from "./program.js";
const lines = [];
const out = {
  putInt: (n) => { lines.push("i " + n); },
  putBool: (b) => { lines.push("b " + b); },
  putStr: (s) => { lines.push("s " + s); },
};
const exit = await $run(new Map([["out", out]]));
const result = { lines, failure: "" };
if (!exit.isSuccess()) {
  const [cause] = exit.cause();
  const error = cause.isDefect() ? cause.defect()[0] : cause;
  result.failure = (error?.name ?? "") + ": " + (error?.message ?? String(error));
}
console.log(JSON.stringify(result));
`

// check compiles the program in checked mode, runs it under node, and compares the
// lines it printed with want. It is oracle O2; a rejection by the checker is O1.
func check(p *Program, want []string) outcome {
	dir, failed := build(p)
	if failed != nil {
		return *failed
	}
	defer os.RemoveAll(dir)
	script := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(script, []byte(runner), 0o644); err != nil {
		return outcome{classGeneratorBug, err.Error()}
	}
	if got := runNode(dir, script, want); got.Class != classOK || p.Wire == nil {
		return got
	}
	return runWire(dir, p.Wire)
}

func classifyDiagnostics(diagnostics []inspect.Diagnostic) outcome {
	d := diagnostics[0]
	switch d.Phase {
	case inspect.PhaseParse:
		return outcome{classGeneratorBug, "parse: " + d.Text}
	case inspect.PhaseInternal:
		return outcome{classEmitFailed, firstLine(d.Message)}
	}
	return outcome{classRejected, firstLine(d.Message)}
}

func runNode(dir, script string, want []string) outcome {
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	command := testutil.NodeCommand(ctx, "node", script)
	command.Dir = dir
	var stderr strings.Builder
	command.Stderr = &stderr
	stdout, err := command.Output()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return outcome{classTimeout, fmt.Sprintf("no result within %s", runTimeout)}
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		class := classNodeError
		if strings.Contains(stderr.String(), "SyntaxError") {
			class = classEmitFailed
		}
		return outcome{class, errorLine(stderr.String())}
	}
	if err != nil {
		return outcome{classGeneratorBug, err.Error()}
	}
	var got struct {
		Lines   []string `json:"lines"`
		Failure string   `json:"failure"`
	}
	if err := json.Unmarshal(stdout, &got); err != nil {
		return outcome{classGeneratorBug, fmt.Sprintf("runner output %q: %v", stdout, err)}
	}
	if got.Failure != "" {
		return outcome{classNodeError, got.Failure}
	}
	if !slices.Equal(got.Lines, want) {
		return outcome{classMismatch, fmt.Sprintf("printed %q, the evaluator expects %q", got.Lines, want)}
	}
	return outcome{classOK, ""}
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// errorLine picks the line of node's stderr that names the error.
func errorLine(stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, "Error") {
			return strings.TrimSpace(line)
		}
	}
	return firstLine(stderr)
}

// TestOracleAgreesOnAHandWrittenProgram proves the oracle can pass: a small program
// whose output is known by hand, run through the same path as a generated one.
func TestOracleAgreesOnAHandWrittenProgram(t *testing.T) {
	p := handWritten()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	want, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	if got := check(p, want); got.Class != classOK {
		t.Fatalf("oracle says %s: %s\n%s", got.Class, got.Detail, p.Source())
	}
	if got := check(p, append(slices.Clone(want), "i 99")); got.Class != classMismatch {
		t.Fatalf("a wrong expectation must be a mismatch, got %s: %s", got.Class, got.Detail)
	}
}

// build compiles the program in checked mode and writes the emitted modules into a
// new directory, which the caller removes. A non-nil outcome means it did not get
// that far.
func build(p *Program) (string, *outcome) {
	runtimePath, err := filepath.Abs(runtimeIndexRelative)
	if err != nil {
		return "", &outcome{classGeneratorBug, err.Error()}
	}
	files := []inspect.SourceFile{{Name: "program.quill", Source: p.Source()}}
	result := inspect.Compile(inspect.Input{Files: files, Runtime: runtimePath, Checked: true})
	if len(result.Diagnostics) > 0 {
		failed := classifyDiagnostics(result.Diagnostics)
		return "", &failed
	}
	dir, err := os.MkdirTemp("", "gen-run-")
	if err != nil {
		return "", &outcome{classGeneratorBug, err.Error()}
	}
	for _, f := range result.Files {
		path := filepath.Join(dir, f.Module)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			os.RemoveAll(dir)
			return "", &outcome{classGeneratorBug, err.Error()}
		}
		if err := os.WriteFile(path, []byte(f.Emitted), 0o644); err != nil {
			os.RemoveAll(dir)
			return "", &outcome{classGeneratorBug, err.Error()}
		}
	}
	return dir, nil
}
