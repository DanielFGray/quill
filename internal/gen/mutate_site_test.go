package gen

import "testing"

// A mutant is named by its path, so the shrinker keeps the edited node while it
// removes the rest. The planted finding is "the operator still makes this mutant at
// this path", which needs no checker.
func TestShrinkKeepsAMutantsSiteByPath(t *testing.T) {
	picks := seedBytes(7, 8)
	for seed := uint64(0); seed < 400; seed++ {
		result, _, err := generateWithoutLemmas(seedBytes(seed, 200))
		if err != nil || result.Program.Size() < 150 {
			continue
		}
		m, status := Mutate(result.Program, operatorNamed(t, "wrong-type"), NewSource(picks))
		if status != Made {
			continue
		}
		still := func(q *Program) bool {
			_, status := MutateAt(q, m.Operator, m.At, NewSource(picks))
			return status == Made
		}
		if !still(result.Program) {
			t.Fatalf("seed %d: the path %+v does not make the mutant again in its own program", seed, m.At)
		}
		small := Shrink(result.Program, still, shrinkBudget)
		again, status := MutateAt(small, m.Operator, m.At, NewSource(picks))
		if status != Made {
			t.Fatalf("seed %d: the shrunk program lost the mutant", seed)
		}
		if small.Size() >= result.Program.Size()/2 {
			t.Errorf("seed %d: shrunk from %d to %d nodes, want under half", seed, result.Program.Size(), small.Size())
		}
		if again.Site.Tag != m.Site.Tag || !Equal(again.Site.Type, m.Site.Type) {
			t.Errorf("seed %d: the edit moved: was %v %v, now %v %v", seed, m.Site.Tag, m.Site.Type, again.Site.Tag, again.Site.Type)
		}
		t.Logf("seed %d: %d nodes before, %d after; path %+v", seed, result.Program.Size(), small.Size(), m.At.Path)
		return
	}
	t.Fatal("no generated program of 150 nodes has a wrong-type mutant")
}

// A path that the program no longer holds gives no mutant, so the shrink step that
// removed it is refused.
func TestMutateAtRefusesAPathThatIsGone(t *testing.T) {
	p := withFieldRead()
	m, status := Mutate(p, operatorNamed(t, "missing-field"), NewSource(nil))
	if status != Made {
		t.Fatalf("status %v", status)
	}
	gone := m.At
	gone.Path.Root = "entry removed"
	if _, status := MutateAt(p, m.Operator, gone, NewSource(nil)); status != NoSite {
		t.Errorf("a removed declaration: status %v, want NoSite", status)
	}
	gone = m.At
	gone.Path.Steps = append(append([]int(nil), gone.Path.Steps...), 5)
	if _, status := MutateAt(p, m.Operator, gone, NewSource(nil)); status != NoSite {
		t.Errorf("a missing child: status %v, want NoSite", status)
	}
	if _, status := MutateAt(p, m.Operator, m.At, NewSource(nil)); status != Made {
		t.Errorf("the path itself: status %v, want Made", status)
	}
}
