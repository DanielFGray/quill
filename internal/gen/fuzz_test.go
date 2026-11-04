package gen

import (
	"errors"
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
func FuzzGeneratedProgramsRun(f *testing.F) {
	f.Fuzz(func(t *testing.T, data []byte) {
		result, _, err := Generate(data)
		if errors.Is(err, ErrDemand) {
			t.Fatalf("generator defect: %v", err)
		}
		if err != nil {
			return
		}
		got := check(result.Program, result.Expected)
		switch got.Class {
		case classOK:
			return
		case classGeneratorBug:
			t.Fatalf("generator defect: %s\n%s", got.Detail, result.Program.Source())
		}
		sameClass := func(q *Program) bool {
			want, err := q.Evaluate()
			return err == nil && check(q, want).Class == got.Class
		}
		// The report names the class and detail of the program it prints, which the
		// shrinker kept only for its class.
		small := Shrink(result.Program, sameClass, shrinkBudget)
		final := got
		if want, err := small.Evaluate(); err == nil {
			final = check(small, want)
		}
		t.Errorf("%s: %s\nminimised from %d to %d nodes:\n%s", final.Class, final.Detail, result.Program.Size(), small.Size(), small.Source())
	})
}
