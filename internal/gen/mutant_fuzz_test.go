package gen

import (
	"fmt"
	"testing"
)

// FuzzMutantsRejected is oracle O3. It generates a well-typed program from the first
// input, keeps the lemmas the checker accepts (generateAccepted), and applies one
// operator, which the third input selects, once at a site the second input chooses. The
// checker must reject the mutant when the generator's judgement shows it breaks the
// operator's rule: Validate for a typing rule, a counterexample found by the reference
// evaluator for a lemma operator. One operator for each input keeps an exec to one check
// of one mutant: a run over all operators costs about seven checks per exec.
//
// A mutant the checker accepts is reported with the program shrunk so that the same
// operator, with the same choices at the same path in the tree, still gives an
// accepted mutant. An accepted lemma mutant is a soundness finding, class
// classLemmaMutant: the prover proved a claim the evaluator refutes.
//
// Corpus: testdata/fuzz/FuzzMutantsRejected is the fixed set run by `go test`, one
// input for each operator. A longer search runs outside the gate (internal/gen/README.md);
// with QUILL_FUZZ_FINDINGS set it records findings and goes on (reportFinding).
func FuzzMutantsRejected(f *testing.F) {
	f.Fuzz(fuzzMutantsRejected)
}

func fuzzMutantsRejected(t *testing.T, program, picks []byte, operator uint8) {
	const target = "FuzzMutantsRejected"
	input := corpusBody(program, picks, operator)
	result, _, err := generateAccepted(program)
	if err != nil {
		return
	}
	op := Operators[int(operator)%len(Operators)]
	m, status := Mutate(result.Program, op, NewSource(picks))
	if status != Made {
		return
	}
	v := judge(m)
	if v.Unparsed {
		reportFinding(t, target, "generator-defect", input, func(bool) string {
			return fmt.Sprintf("generator defect: %s mutant does not parse: %s\n%s", op.Name, v.Detail, m.Program.Source())
		})
		return
	}
	if v.Rejected {
		return
	}
	class := op.Name
	if m.Lemma != "" {
		class = classLemmaMutant + " (" + op.Name + ")"
	}
	reportFinding(t, target, class, input, func(shrink bool) string {
		small, final := result.Program, m
		if shrink {
			accepted := func(q *Program) bool {
				mq, status := MutateAt(q, op, m.At, NewSource(picks))
				return status == Made && !judge(mq).Rejected
			}
			small = Shrink(result.Program, accepted, shrinkBudget)
			final, _ = MutateAt(small, op, m.At, NewSource(picks))
		}
		source, start, end := final.Program.SourceMarking(final.Site)
		return fmt.Sprintf("%s: the checker accepts a mutant that breaks %q\nminimised from %d to %d nodes; the edit is %q, bytes [%d,%d) of:\n%s",
			class, op.Rule, result.Program.Size(), small.Size(), source[start:end], start, end, source)
	})
}
