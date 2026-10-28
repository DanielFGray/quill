package gen

import "testing"

// hasOperator reports whether any node of p is the binary operator op.
func hasOperator(p *Program, op string) bool {
	found := false
	for _, root := range p.Roots() {
		root.Walk(func(e *Expr) { found = found || (e.Tag == NBin && e.Name == op) })
	}
	return found
}

// A planted failure: the program "fails" while it contains a multiplication. The
// shrinker must keep that and nothing else it can remove, and must only ever offer
// programs that validate.
func TestShrinkKeepsOnlyWhatThePlantedFailureNeeds(t *testing.T) {
	var original *Program
	for seed := uint64(0); seed < 400 && original == nil; seed++ {
		if r, _, err := Generate(seedBytes(seed, 200)); err == nil && hasOperator(r.Program, "*") && r.Program.Size() > 150 {
			original = r.Program
		}
	}
	if original == nil {
		t.Fatal("no generated program holds a multiplication and 150 nodes")
	}
	calls := 0
	shrunk := Shrink(original, func(q *Program) bool {
		calls++
		if err := q.Validate(); err != nil {
			t.Fatalf("the shrinker offered an invalid program: %v\n%s", err, q.Source())
		}
		return hasOperator(q, "*")
	}, 2000)
	if !hasOperator(shrunk, "*") {
		t.Fatal("the shrunk program lost the planted multiplication")
	}
	if shrunk.Size() > 20 {
		t.Errorf("shrunk to %d nodes from %d, want at most 20:\n%s", shrunk.Size(), original.Size(), shrunk.Source())
	}
	if len(shrunk.Entries) != 1 {
		t.Errorf("shrunk program keeps %d entries, want 1", len(shrunk.Entries))
	}
	t.Logf("shrunk %d nodes to %d in %d checks:\n%s", original.Size(), shrunk.Size(), calls, shrunk.Source())
}

// A failure that needs a function call keeps the function it calls.
func TestShrinkKeepsADeclarationTheFailureNeeds(t *testing.T) {
	p := handWritten()
	calls := func(q *Program) bool {
		found := false
		for _, root := range q.Roots() {
			root.Walk(func(e *Expr) { found = found || (e.Tag == NCall && e.Name == "f0") })
		}
		return found
	}
	shrunk := Shrink(p, calls, 500)
	if !calls(shrunk) {
		t.Fatal("the shrunk program lost the call")
	}
	if len(shrunk.Entries) != 1 || len(shrunk.Datas) != 0 {
		t.Errorf("shrunk program keeps %d entries and %d data types, want 1 and 0:\n%s", len(shrunk.Entries), len(shrunk.Datas), shrunk.Source())
	}
}
