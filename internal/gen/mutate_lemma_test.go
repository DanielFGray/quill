package gen

import "testing"

// lemmaWithClaim is the hand-written program with the lemma "claim under requires" over
// one int parameter a0, and an entry that calls it on 3.
func lemmaWithClaim(claim, requires *Expr) *Program {
	p := withLemma(0, 3)
	p.Lemmas[0].Claim = claim
	p.Lemmas[0].Requires = requires
	return p
}

// mutantOf makes the mutant of op that the one-byte choice picks.
func mutantOf(t *testing.T, p *Program, name string, pick byte) (*Mutant, Status) {
	return Mutate(p, operatorNamed(t, name), NewSource([]byte{pick}))
}

// The claim a0 < a0 + 1 has three edits: `<` to `<=` and the literal 1 to 2 leave it true,
// and `+` to `-` makes it false at every argument. Only the last is kept, because only
// it has a counterexample.
func TestFalseClaimKeepsAMutantOnlyWithACounterexample(t *testing.T) {
	claim := compare("<", intVar("a0"), bin("+", IntT(), intVar("a0"), lit(1)))
	p := lemmaWithClaim(claim, compare(">=", intVar("a0"), intLit(0)))
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if p.refuted(p.Lemmas[0]) {
		t.Fatal("the unedited claim is true")
	}
	want := []Status{Discarded, Made, Discarded}
	for pick, status := range want {
		m, got := mutantOf(t, p, "false-claim", byte(pick))
		if got != status {
			t.Errorf("edit %d: status %v, want %v", pick, got, status)
		}
		if got == Made && m.Lemma != "l0" {
			t.Errorf("edit %d: the mutant falsifies %q, want l0", pick, m.Lemma)
		}
	}
	if claim.Kids[1].Name != "+" || claim.Name != "<" {
		t.Error("the operator edited the program it was given, not a copy")
	}
}

// The edit may land in a function the claim calls: f0(a0) == a0 * 2 + 1 is true, and a
// change to the body of f0 falsifies it just as a change to the claim does.
func TestFalseClaimEditsTheBodyOfACalledFunction(t *testing.T) {
	call := mk(NCall, IntT(), intVar("a0")).named("f0")
	claim := compare("==", call, bin("+", IntT(), bin("*", IntT(), intVar("a0"), lit(2)), lit(1)))
	p := lemmaWithClaim(claim, nil)
	inBody, inClaim := 0, 0
	for pick := 0; pick < 12; pick++ {
		m, status := mutantOf(t, p, "false-claim", byte(pick))
		if status != Made {
			t.Fatalf("edit %d: status %v; every edit of this claim falsifies it", pick, status)
		}
		switch m.At.Path.Root {
		case "func f0":
			inBody++
		case "lemma l0":
			inClaim++
		}
		again, status := MutateAt(p, m.Operator, m.At, NewSource([]byte{byte(pick)}))
		if status != Made || again.Site.Tag != m.Site.Tag {
			t.Errorf("edit %d: the target %+v does not make the mutant again (status %v)", pick, m.At, status)
		}
	}
	if inBody == 0 || inClaim == 0 {
		t.Errorf("edits in the body of f0: %d, in the claim: %d; want both", inBody, inClaim)
	}
}

// The clause a0 >= 0 and a0 <= 5 has three edits. Dropping all of it, or the lower bound,
// admits a negative argument that falsifies a0 >= 0. Dropping the upper bound leaves the
// lower one, under which the claim still holds, so that edit is discarded.
func TestDropRequiresKeepsAMutantOnlyWithACounterexample(t *testing.T) {
	requires := compare("and", compare(">=", intVar("a0"), intLit(0)), compare("<=", intVar("a0"), intLit(5)))
	p := lemmaWithClaim(compare(">=", intVar("a0"), intLit(0)), requires)
	want := []Status{Made, Made, Discarded}
	for pick, status := range want {
		m, got := mutantOf(t, p, "drop-requires", byte(pick))
		if got != status {
			t.Errorf("edit %d: status %v, want %v", pick, got, status)
		}
		if got == Made && m.Lemma != "l0" {
			t.Errorf("edit %d: the mutant falsifies %q, want l0", pick, m.Lemma)
		}
	}
	whole, _ := mutantOf(t, p, "drop-requires", 0)
	if whole.Program.Lemmas[0].Requires != nil {
		t.Error("edit 0 should remove the whole clause")
	}
	lower, _ := mutantOf(t, p, "drop-requires", 1)
	if got := lower.Program.Lemmas[0].Requires; got == nil || got.Name != "<=" {
		t.Errorf("edit 1 should leave the upper bound, got %v", got)
	}
}

// A lemma without a requires clause has nothing to drop.
func TestDropRequiresNeedsAClause(t *testing.T) {
	p := lemmaWithClaim(compare(">=", intVar("a0"), intVar("a0")), nil)
	if _, status := mutantOf(t, p, "drop-requires", 0); status != NoSite {
		t.Errorf("status %v, want NoSite", status)
	}
}

// The search ranges over the arguments a requires clause admits and no others: a claim
// that fails only outside the clause has no counterexample.
func TestRefutedHonoursTheRequiresClause(t *testing.T) {
	claim := compare(">=", intVar("a0"), intLit(0))
	p := lemmaWithClaim(claim, compare(">=", intVar("a0"), intLit(0)))
	if p.refuted(p.Lemmas[0]) {
		t.Error("a0 >= 0 holds wherever a0 >= 0 does")
	}
	p.Lemmas[0].Requires = compare(">=", intVar("a0"), intLit(-3))
	if !p.refuted(p.Lemmas[0]) {
		t.Error("a0 = -3 meets the clause and falsifies the claim")
	}
}
