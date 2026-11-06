package gen

import (
	"errors"
	"fmt"
	"testing"
)

// shrinkBudget bounds the compile-and-run attempts spent minimising one finding.
const shrinkBudget = 150

// FuzzGeneratedProgramsRun generates a well-typed program from the input bytes,
// compiles it in checked mode, runs it under node, and compares what it prints with
// what the reference evaluator says it must print. Any other result is a finding of
// one class (see the class constants), reported with the program minimised so that
// it fails the same way. Inputs that give no usable program are discarded.
//
// Corpus: testdata/fuzz/FuzzGeneratedProgramsRun is the fixed set run by `go test`.
// A longer search runs outside the gate:
//
//	go test ./internal/gen -run '^$' -fuzz FuzzGeneratedProgramsRun -fuzztime 120s
//
// With QUILL_FUZZ_FINDINGS set to a directory, a finding is recorded there
// (reportFinding) and the run goes on, instead of ending at the first failed exec.
func FuzzGeneratedProgramsRun(f *testing.F) {
	f.Fuzz(fuzzGeneratedProgramsRun)
}

func fuzzGeneratedProgramsRun(t *testing.T, data []byte) {
	const target = "FuzzGeneratedProgramsRun"
	input := corpusBody(data)
	result, _, err := Generate(data)
	if errors.Is(err, ErrDemand) {
		reportFinding(t, target, "generator-defect", input, func(bool) string {
			return fmt.Sprintf("generator defect: %v", err)
		})
		return
	}
	if err != nil {
		return
	}
	got, _ := check(result.Program)
	switch got.Class {
	case classOK:
		return
	case classGeneratorBug:
		reportFinding(t, target, "generator-defect", input, func(bool) string {
			return fmt.Sprintf("generator defect: %s\n%s", got.Detail, result.Program.Source())
		})
		return
	}
	reportFinding(t, target, got.Class, input, func(shrink bool) string {
		if !shrink {
			return fmt.Sprintf("%s: %s\nnot minimised, %d nodes:\n%s", got.Class, got.Detail, result.Program.Size(), result.Program.Source())
		}
		// A candidate the evaluator cannot run is a generator-bug outcome, never the class.
		sameClass := func(q *Program) bool {
			candidate, _ := check(q)
			return candidate.Class == got.Class
		}
		small := Shrink(result.Program, sameClass, shrinkBudget)
		// The report names the class and detail of the program it prints, which the
		// shrinker kept only for its class.
		final, _ := check(small)
		return fmt.Sprintf("%s: %s\nminimised from %d to %d nodes:\n%s", final.Class, final.Detail, result.Program.Size(), small.Size(), small.Source())
	})
}
