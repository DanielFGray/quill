package gen

import "testing"

// refinedDrive is refinedProgram with the condition of drive's narrowing if replaced.
func refinedDrive(cond *Expr) *Program {
	p := refinedProgram()
	p.Funcs[1].Body.Kids[0] = cond
	return p
}

// statuses makes the mutant of the named operator at each pick the program offers, and
// returns the status of each, in the order the operator lists its edits.
func statuses(t *testing.T, p *Program, name string, edits int) []Status {
	t.Helper()
	if err := p.Validate(); err != nil {
		t.Fatalf("the unedited program is ill-typed: %v", err)
	}
	var got []Status
	for pick := 0; pick < edits; pick++ {
		_, status := mutantOf(t, p, name, byte(pick))
		got = append(got, status)
	}
	return got
}

func sameStatuses(t *testing.T, got, want []Status) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("statuses %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("edit %d: status %v, want %v (all: %v)", i, got[i], want[i], got)
		}
	}
}

// drive calls guard(p0, ...) with R0 asking 0 <= p0 + 1 <= 9. Under `p0 > 1 and p0 < 9`
// the lower bound is `p0 >= 2` and the upper `p0 <= 8`. Making `>` non-strict gives
// p0 >= 1, which still meets the demand: that edit is discarded. Making `<` non-strict
// gives p0 <= 9, so p0 + 1 may be 10: that edit is kept.
func TestWeakenGuardKeepsAMutantOnlyWhenADemandFails(t *testing.T) {
	cond := compare("and", compare(">", intVar("p0"), intLit(1)), compare("<", intVar("p0"), intLit(9)))
	sameStatuses(t, statuses(t, refinedDrive(cond), "weaken-guard", 2), []Status{Discarded, Made})
}

// `p0 >= -1 and p0 <= 8` meets R0 exactly. Moving either literal one step outward breaks
// it; moving the bounds of `p0 >= 2 and p0 <= 6` outward by one does not.
func TestWidenOffsetKeepsAMutantOnlyWhenADemandFails(t *testing.T) {
	tight := compare("and", compare(">=", intVar("p0"), intLit(-1)), compare("<=", intVar("p0"), intLit(8)))
	sameStatuses(t, statuses(t, refinedDrive(tight), "widen-offset", 2), []Status{Made, Made})
	loose := compare("and", compare(">=", intVar("p0"), intLit(2)), compare("<=", intVar("p0"), intLit(6)))
	sameStatuses(t, statuses(t, refinedDrive(loose), "widen-offset", 2), []Status{Discarded, Discarded})
}

// Moving a literal by literalSign weakens the fact whichever side the literal stands on
// and whichever operator it meets: `x + 2 >= y` becomes `x + 3 >= y`, `x - 2 >= y`
// becomes `x - 1 >= y`, and `5 < x` becomes `4 < x`. The old fact entails the new one and
// not the other way round.
func TestLiteralSignMovesTowardTheWeakerFact(t *testing.T) {
	x, y := intVar("x"), intVar("y")
	build := map[string]func() *Expr{
		"x + 2 >= y": func() *Expr { return compare(">=", offset(x, 2), y) },
		"x - 2 >= y": func() *Expr { return compare(">=", offset(x, -2), y) },
		"y <= x + 2": func() *Expr { return compare("<=", y, offset(x, 2)) },
		"x <= 5":     func() *Expr { return compare("<=", x, intLit(5)) },
		"x >= 5":     func() *Expr { return compare(">=", x, intLit(5)) },
		"5 < x":      func() *Expr { return compare("<", intLit(5), x) },
		"x < y - 1":  func() *Expr { return compare("<", x, offset(y, -1)) },
	}
	for name, fresh := range build {
		strong, weak := fresh(), fresh()
		lit := intLiterals(weak)[0]
		lit.Int -= literalSign(weak, lit)
		before, _ := atomsOf(strong, nil, false)
		after, _ := atomsOf(weak, nil, false)
		if !follows(before, after[0]) || follows(after, before[0]) {
			t.Errorf("%s: the edited fact is not strictly weaker (%v after %v)", name, after, before)
		}
	}
}

// Dropping a conjunct that another one makes redundant is discarded.
func TestDropConjunctKeepsAMutantOnlyWhenADemandFails(t *testing.T) {
	cond := compare("and", compare("and",
		compare(">=", intVar("p0"), intLit(2)), compare("<=", intVar("p0"), intLit(6))),
		compare("<=", intVar("p0"), intLit(7)))
	sameStatuses(t, statuses(t, refinedDrive(cond), "drop-conjunct", 3), []Status{Made, Discarded, Discarded})
}

func TestDropConjunctNeedsSeveralConjuncts(t *testing.T) {
	cond := compare(">=", intVar("p0"), intLit(-1))
	p := refinedDrive(cond)
	p.Funcs[1].Body.Kids[0] = cond
	if _, status := mutantOf(t, p, "drop-conjunct", 0); status != NoSite {
		t.Errorf("status %v, want NoSite", status)
	}
}

// The if of drive is the only source of the bounds, so taking it away leaves the call
// with none. Nested under an outer if that gives bounds of its own, either if can go.
func TestDropNarrowingKeepsAMutantOnlyWhenADemandFails(t *testing.T) {
	sameStatuses(t, statuses(t, refinedProgram(), "drop-narrowing", 1), []Status{Made})

	p := refinedProgram()
	inner := p.Funcs[1].Body
	outerCond := compare("and", compare(">=", intVar("p0"), intLit(-1)), compare("<=", intVar("p0"), intLit(8)))
	p.Funcs[1].Body = mk(NIf, IntT(), outerCond, inner, lit(0))
	sameStatuses(t, statuses(t, p, "drop-narrowing", 2), []Status{Discarded, Discarded})
}

// guard requires p1 <= p0 and the call passes (p0, p0). `<=` to `<` fails the demand
// p0 < p0; moving the literal of `p1 < p0 + 3` one step stricter still holds for the
// call guard(p0 + 1, p0).
func TestStrengthenRequiresKeepsAMutantOnlyWhenADemandFails(t *testing.T) {
	p := refinedProgram()
	p.Funcs[0].Requires = compare("<=", intVar("p1"), intVar("p0"))
	p.Funcs[1].Body.Kids[1] = mk(NCall, IntT(), intVar("p0"), intVar("p0")).named("f0")
	sameStatuses(t, statuses(t, p, "strengthen-requires", 1), []Status{Made})

	sameStatuses(t, statuses(t, refinedProgram(), "strengthen-requires", 1), []Status{Discarded})
}

func TestRefinementOperatorsNeedAGuardedCall(t *testing.T) {
	for _, name := range []string{"weaken-guard", "widen-offset", "drop-conjunct", "drop-narrowing", "strengthen-requires"} {
		if _, status := mutantOf(t, handWritten(), name, 0); status != NoSite {
			t.Errorf("%s: status %v, want NoSite on a program with no guarded function", name, status)
		}
	}
}

// A refinement mutant is named by a path, and MutateAt makes it again.
func TestRefinementMutantsReplayByTarget(t *testing.T) {
	cond := compare("and", compare("<", intVar("p0"), intLit(9)), compare(">=", intVar("p0"), intLit(2)))
	p := refinedDrive(cond)
	for _, name := range []string{"weaken-guard", "widen-offset", "drop-conjunct", "drop-narrowing"} {
		m, status := mutantOf(t, p, name, 0)
		if status != Made {
			t.Fatalf("%s: status %v", name, status)
		}
		again, status := MutateAt(p, m.Operator, m.At, NewSource([]byte{0}))
		if status != Made || again.Program.Source() != m.Program.Source() {
			t.Errorf("%s: the target %+v does not make the mutant again (status %v)", name, m.At, status)
		}
	}
}

// Validate is the judgement of the refinement operators, so it must know every fact the
// checker uses to prove a demand: an edit that Validate refuses while the checker
// rightly accepts it would pass for a soundness finding. Each case here was such an
// accepted mutant.
func TestValidateKnowsTheFactsTheCheckerUses(t *testing.T) {
	callGuard := func(arg *Expr) *Expr { return mk(NCall, IntT(), arg, arg).named("f0") }
	cases := []struct {
		name string
		body func() *Expr
		// params are the parameters of the function under test.
		params []Param
		reject bool
	}{
		{"a refined parameter's predicate is a fact of the body", func() *Expr { return callGuard(intVar("p0")) },
			[]Param{{Name: "p0", Type: IntT(), Refined: "R0"}}, false},
		{"a plain parameter has no fact", func() *Expr { return callGuard(intVar("p0")) },
			[]Param{{Name: "p0", Type: IntT()}}, true},
		{"a false comparison is a fact of the else branch", func() *Expr {
			cond := compare("or", compare(">", intVar("p0"), intLit(9)), compare("<", intVar("p0"), intLit(0)))
			return mk(NIf, IntT(), cond, lit(0), callGuard(intVar("p0")))
		}, []Param{{Name: "p0", Type: IntT()}}, false},
		{"a false and gives no fact", func() *Expr {
			cond := compare("and", compare(">", intVar("p0"), intLit(9)), compare("<", intVar("p0"), intLit(0)))
			return mk(NIf, IntT(), cond, lit(0), callGuard(intVar("p0")))
		}, []Param{{Name: "p0", Type: IntT()}}, true},
		{"a conjunct outside the fragment loses only its own facts", func() *Expr {
			open := compare(">=", intVar("p0"), intLit(0))
			cond := compare("and", compare("or", open, open),
				compare("and", open, compare("<=", intVar("p0"), intLit(9))))
			return mk(NIf, IntT(), cond, callGuard(intVar("p0")), lit(0))
		}, []Param{{Name: "p0", Type: IntT()}}, false},
		{"a conjunct outside the fragment gives no fact of the others", func() *Expr {
			open := compare(">=", intVar("p0"), intLit(0))
			cond := compare("and", compare("or", open, open), open)
			return mk(NIf, IntT(), cond, callGuard(intVar("p0")), lit(0))
		}, []Param{{Name: "p0", Type: IntT()}}, true},
		{"an arm for another constructor than the scrutinee's never runs", func() *Expr {
			k0 := mk(NCtor, DataT("D0")).named("K0")
			arms := []Arm{
				{Ctor: "K0", Body: lit(0)},
				{Ctor: "K1", Fields: []string{"a", "b"}, Vars: []string{"v1", "v2"}, Body: callGuard(intVar("p0"))},
			}
			m := mk(NMatch, IntT(), k0)
			m.Arms = arms
			return m
		}, []Param{{Name: "p0", Type: IntT()}}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := refinedProgram()
			p.Datas = []Data{{Name: "D0", Ctors: []Ctor{
				{Name: "K0"},
				{Name: "K1", Fields: []Field{{Name: "a", Type: IntT()}, {Name: "b", Type: DataT("D0")}}},
			}}}
			p.Funcs[0].Requires = nil
			p.Funcs[1].Params = c.params
			p.Funcs[1].Body = c.body()
			err := p.Validate()
			if c.reject != (err != nil) {
				t.Fatalf("Validate = %v, reject want %v\n%s", err, c.reject, p.Source())
			}
		})
	}
}

// A true `and` gives each conjunct as a fact of its own (design.md#narrowing), so a
// conjunct outside the decided fragment, here an `or`, costs the condition only its
// own facts. The outer facts p0 >= 20 make the inner arm dead, so widening the inner
// bound keeps every demand: the edit is discarded, as the checker accepts it.
func TestWidenOffsetDiscardsAMutantInAnArmThatTheOtherConjunctsKill(t *testing.T) {
	p := refinedProgram()
	open := compare(">=", intVar("p0"), intLit(0))
	inner := mk(NIf, IntT(), compare("<", intVar("p0"), intLit(5)), p.Funcs[1].Body.Kids[1], lit(0))
	outer := compare("and", compare("or", open, open), compare(">=", intVar("p0"), intLit(20)))
	p.Funcs[1].Body = mk(NIf, IntT(), outer, inner, lit(0))
	sameStatuses(t, statuses(t, p, "widen-offset", 1), []Status{Discarded})
}

// `let v1 = 0 * 0` states v1 == 0, because a product with a closed factor is one
// linear form (design.md#refinement-decider). guard(v1 + 1, v1) then meets a requires
// of p0 <= 3 with room to spare, so making the clause stricter by one step keeps the
// demand: both edits are discarded, as the checker accepts them.
func TestStrengthenRequiresDiscardsAMutantThatAClosedProductStillMeets(t *testing.T) {
	p := refinedProgram()
	p.Funcs[0].Requires = compare("<=", intVar("p0"), intLit(3))
	call := mk(NCall, IntT(), offset(intVar("v1"), 1), intVar("v1")).named("f0")
	product := mk(NBin, IntT(), lit(0), lit(0)).named("*")
	p.Funcs[1].Body = mkLet(IntT(), "v1", product, call)
	sameStatuses(t, statuses(t, p, "strengthen-requires", 2), []Status{Discarded, Discarded})
}
