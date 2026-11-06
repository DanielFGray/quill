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
	classOK           = "ok"
	classGeneratorBug = "generator-bug"
	classRejected     = "rejected-by-checker"
	classEmitFailed   = "emit-failed"
	classNodeError    = "node-error"
	classTimeout      = "timeout"
	classMismatch     = "mismatch"
	// classSoundness: the checker accepted a program and the checked run then refused a
	// call for breaking a refinement or a requires clause. The decider proved a demand
	// that does not hold.
	classSoundness = "soundness-violation"
	// classCompleteness: the checker rejected a call because it could not prove a demand
	// that follows from the facts in scope, by the generator's own closure (refine.go).
	// The decider failed inside the fragment it claims to decide.
	classCompleteness = "completeness-gap"
	runTimeout        = 20 * time.Second
	// classLemmaUnsound: the checker accepted a lemma, and its claim is false for the
	// arguments of a call the program makes. The reference evaluator and the checked run
	// both say so: the prover proved a false claim.
	classLemmaUnsound = "lemma-unsound"
	// classLemmaDisagree: the reference evaluator and the checked run disagree about
	// whether an accepted lemma holds on a call, so one of them is wrong.
	classLemmaDisagree = "lemma-oracle-disagree"
	// classLemmaMutant: the checker accepted a lemma that the false-claim or drop-requires
	// operator made false, by the reference evaluator's counterexample (FuzzMutantsRejected).
	classLemmaMutant     = "lemma-mutant-accepted"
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

// check builds the program in checked mode, runs it under node, and compares the lines
// it printed with the evaluator's. It is oracle O2; a rejection by the checker is O1.
// It returns the outcome and the number of entries that call a lemma the checker
// accepted, which the checked run covered.
//
// A lemma the checker rejects is not a finding (build): the run is of the program
// without it, and the lines the run is compared with are the evaluator's for that
// program.
func check(p *Program) (outcome, int) {
	dir, built, failed := build(p)
	if failed != nil {
		return *failed, 0
	}
	defer os.RemoveAll(dir)
	want, _, violation, err := built.run()
	if err != nil {
		return outcome{classGeneratorBug, err.Error()}, 0
	}
	got := settleLemmas(built, runBuilt(dir, want), violation)
	if got.Class == classOK && built.Wire != nil {
		got = runWire(dir, built.Wire)
	}
	return got, built.LemmaCalls()
}

// runBuilt writes the runner into dir, which holds a build, and runs it under node
// against want, the lines the program should print.
func runBuilt(dir string, want []string) outcome {
	script := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(script, []byte(runner), 0o644); err != nil {
		return outcome{classGeneratorBug, err.Error()}
	}
	return runNode(dir, script, want)
}

// classifyDiagnostics names the class of a rejection. A rejection that says a guarded
// function's demand is not known here is a completeness gap: the generator wrote the
// call where the demand follows.
func classifyDiagnostics(p *Program, diagnostics []inspect.Diagnostic) outcome {
	d := diagnostics[0]
	switch d.Phase {
	case inspect.PhaseParse:
		return outcome{classGeneratorBug, "parse: " + d.Text}
	case inspect.PhaseInternal:
		return outcome{classEmitFailed, firstLine(d.Message)}
	}
	if refinementDemand(p, d.Message) {
		return outcome{classCompleteness, firstLine(d.Message)}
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
		} else if strings.Contains(stderr.String(), "RefinementViolation") {
			// An entry runs when the module loads, before $run can report a defect.
			class = classSoundness
		}
		if class == classSoundness {
			return outcome{class, violationLine(stderr.String())}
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
		if strings.HasPrefix(got.Failure, "RefinementViolation") {
			return outcome{classSoundness, got.Failure}
		}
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
	if got, _ := check(p); got.Class != classOK {
		t.Fatalf("oracle says %s: %s\n%s", got.Class, got.Detail, p.Source())
	}
	dir, _, failed := build(p)
	if failed != nil {
		t.Fatalf("%s: %s", failed.Class, failed.Detail)
	}
	defer os.RemoveAll(dir)
	if got := runBuilt(dir, append(slices.Clone(want), "i 99")); got.Class != classMismatch {
		t.Fatalf("a wrong expectation must be a mismatch, got %s: %s", got.Class, got.Detail)
	}
}

// build compiles the program in checked mode and writes the emitted modules into a new
// directory, which the caller removes. A non-nil outcome means it did not get that far.
// It returns the program it built (keepAccepted).
func build(p *Program) (string, *Program, *outcome) {
	kept, result, failed := keepAccepted(p)
	if failed != nil {
		return "", kept, failed
	}
	return writeBuild(kept, result)
}

// keepAccepted compiles the program in checked mode, drops each lemma the checker rejects
// (with the calls of it) and compiles again, so a rejected lemma is not a finding. It
// returns the program the checker accepts, p or p without the rejected lemmas, and the
// compile result of it. A rejection that no lemma explains is classified by its
// diagnostic.
func keepAccepted(p *Program) (*Program, inspect.Result, *outcome) {
	runtimePath, err := filepath.Abs(runtimeIndexRelative)
	if err != nil {
		return p, inspect.Result{}, &outcome{classGeneratorBug, err.Error()}
	}
	kept := p
	for {
		files := []inspect.SourceFile{{Name: "program.quill", Source: kept.Source()}}
		result := inspect.Compile(inspect.Input{Files: files, Runtime: runtimePath, Checked: true})
		if len(result.Diagnostics) == 0 {
			return kept, result, nil
		}
		rejected := rejectedLemmas(kept, result.Diagnostics)
		if len(rejected) == 0 {
			failed := classifyDiagnostics(kept, result.Diagnostics)
			return kept, result, &failed
		}
		kept = kept.WithoutLemmas(rejected)
	}
}

func writeBuild(p *Program, result inspect.Result) (string, *Program, *outcome) {
	dir, err := os.MkdirTemp("", "gen-run-")
	if err != nil {
		return "", p, &outcome{classGeneratorBug, err.Error()}
	}
	for _, f := range result.Files {
		path := filepath.Join(dir, f.Module)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			os.RemoveAll(dir)
			return "", p, &outcome{classGeneratorBug, err.Error()}
		}
		if err := os.WriteFile(path, []byte(f.Emitted), 0o644); err != nil {
			os.RemoveAll(dir)
			return "", p, &outcome{classGeneratorBug, err.Error()}
		}
	}
	return dir, p, nil
}

// rejectedLemmas names the lemmas whose declaration holds a diagnostic. A diagnostic is
// placed by its line, in the ranges the printer reports (SourceDeclarations). A
// diagnostic in a parse, an internal phase, or any other declaration (an entry that calls
// a lemma included) names no lemma.
func rejectedLemmas(p *Program, diagnostics []inspect.Diagnostic) map[string]bool {
	_, declarations := p.SourceDeclarations()
	names := p.lemmaNames()
	out := map[string]bool{}
	for _, d := range diagnostics {
		if d.Phase == inspect.PhaseParse || d.Phase == inspect.PhaseInternal {
			continue
		}
		line := d.Span.Start.Line
		for _, declaration := range declarations {
			if names[declaration.Name] && declaration.First <= line && line <= declaration.Last {
				out[declaration.Name] = true
			}
		}
	}
	return out
}

// settleLemmas reconciles the checked run with the evaluator's verdict on the lemmas
// the checker accepted. expected is the first clause the evaluator finds false, or nil.
// The run and the evaluator must agree on whether a clause fails and on which lemma. When
// the run fails in another class, that class is kept and the evaluator's verdict is added
// to its detail.
func settleLemmas(p *Program, got outcome, expected *LemmaViolation) outcome {
	ran, refused := "", false
	if got.Class == classSoundness {
		ran, refused = p.lemmaNamed(got.Detail)
	}
	switch {
	case expected != nil && refused && ran == expected.Lemma:
		return outcome{classLemmaUnsound, fmt.Sprintf("the checker accepted %s, and %s is false on a call: %s", expected.Lemma, expected.What, got.Detail)}
	case expected != nil && refused:
		return outcome{classLemmaDisagree, fmt.Sprintf("the evaluator finds %s false, the checked run refuses %s: %s", expected, ran, got.Detail)}
	case expected != nil && (got.Class == classOK || got.Class == classMismatch):
		return outcome{classLemmaDisagree, fmt.Sprintf("the evaluator finds %s false, and the checked run does not refuse it", expected)}
	case expected == nil && refused:
		return outcome{classLemmaDisagree, fmt.Sprintf("the checked run refuses %s, and the evaluator finds every lemma clause true: %s", ran, got.Detail)}
	}
	if expected != nil {
		// The run failed in another way. That class stays, and the verdict on the lemma is
		// not lost with it.
		got.Detail += fmt.Sprintf(" (the evaluator also finds %s false)", expected)
	}
	return got
}

// refinementDemand reports whether a checker message is about a demand the program
// states: "f requires <predicate>, which is not known here" for a requires clause, and
// "x is int, and R0 needs <predicate>. Check it: ..." for a refined parameter.
func refinementDemand(p *Program, message string) bool {
	for _, f := range append(slices.Clone(p.Funcs), p.Lemmas...) {
		if f.guarded() && strings.HasPrefix(message, f.Name+" requires ") {
			return true
		}
	}
	for _, r := range p.Refined {
		if strings.Contains(message, ", and "+r.Name+" needs ") {
			return true
		}
	}
	return false
}

// violationLine picks the line of node's stderr that holds the refusal's message. Node
// first prints the source line of the throw, which holds the words " claims " too, so the
// line that starts with the error's name comes first: "RefinementViolation: <message>".
func violationLine(stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(line, "RefinementViolation:") {
			return strings.TrimSpace(line)
		}
	}
	for _, line := range strings.Split(stderr, "\n") {
		if strings.Contains(line, " claims ") || strings.Contains(line, " requires ") {
			return strings.TrimSpace(line)
		}
	}
	return errorLine(stderr)
}
