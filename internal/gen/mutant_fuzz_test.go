package gen

import "testing"

// FuzzMutantsRejected is oracle O3. It generates a well-typed program from the first
// input, applies each operator once at a site the second input chooses, and expects
// the checker to reject every mutant that Validate proves ill-typed. A mutant the
// checker accepts is reported with the program shrunk so that the same operator,
// with the same choices at the same path in the tree, still gives an accepted mutant.
//
// Corpus: testdata/fuzz/FuzzMutantsRejected is the fixed set run by `go test`. A
// longer search runs outside the gate:
//
//	go test ./internal/gen -run '^$' -fuzz FuzzMutantsRejected -fuzztime 60s -fuzzminimizetime 0
func FuzzMutantsRejected(f *testing.F) {
	f.Fuzz(func(t *testing.T, program, picks []byte) {
		result, _, err := Generate(program)
		if err != nil {
			return
		}
		for _, op := range Operators {
			m, status := Mutate(result.Program, op, NewSource(picks))
			if status != Made {
				continue
			}
			v := judge(m)
			if v.Unparsed {
				t.Fatalf("generator defect: %s mutant does not parse: %s\n%s", op.Name, v.Detail, m.Program.Source())
			}
			if v.Rejected {
				continue
			}
			accepted := func(q *Program) bool {
				mq, status := MutateAt(q, op, m.At, NewSource(picks))
				return status == Made && !judge(mq).Rejected
			}
			small := Shrink(result.Program, accepted, shrinkBudget)
			final, _ := MutateAt(small, op, m.At, NewSource(picks))
			source, start, end := final.Program.SourceMarking(final.Site)
			t.Errorf("%s: the checker accepts a mutant that breaks %q\nminimised from %d to %d nodes; the edit is %q, bytes [%d,%d) of:\n%s",
				op.Name, op.Rule, result.Program.Size(), small.Size(), source[start:end], start, end, source)
		}
	})
}
