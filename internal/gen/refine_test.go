package gen

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/inspect"
)

// refinedProgram is a program whose output is known by reading it, with one refined
// type, one requires and a call under a narrowing if:
//
//	type R0 = int where n -> n >= 0 and n <= 9
//	guard : (p0: R0, p1: int) -> int requires p1 < p0 + 3
//	guard = (p0, p1) -> p0 * 10 + p1
//	drive = p0 -> if p0 >= 2 and p0 <= 6 then guard(p0 + 1, p0) else 0
//
// The condition gives 3 <= p0 + 1 <= 7, inside R0, and p0 < (p0 + 1) + 3. So drive(4)
// is guard(5, 4) = 54, and drive(9) takes the else branch and is 0.
func refinedProgram() *Program {
	r0 := RefinedType{Name: "R0", Bound: "n", Pred: compare("and",
		compare(">=", intVar("n"), intLit(0)),
		compare("<=", intVar("n"), intLit(9)))}
	guard := &Func{
		Name:     "f0",
		Params:   []Param{{Name: "p0", Type: IntT(), Refined: "R0"}, {Name: "p1", Type: IntT()}},
		Result:   IntT(),
		Requires: compare("<", intVar("p1"), offset(intVar("p0"), 3)),
		Body:     bin("+", IntT(), bin("*", IntT(), ref("p0", IntT()), lit(10)), ref("p1", IntT())),
	}
	call := mk(NCall, IntT(), offset(intVar("p0"), 1), intVar("p0")).named("f0")
	cond := compare("and", compare(">=", intVar("p0"), intLit(2)), compare("<=", intVar("p0"), intLit(6)))
	drive := &Func{
		Name:   "f1",
		Params: []Param{{Name: "p0", Type: IntT()}},
		Result: IntT(),
		Body:   mk(NIf, IntT(), cond, call, lit(0)),
	}
	p := &Program{
		Refined: []RefinedType{r0},
		Funcs:   []*Func{guard, drive},
		Entries: []*Entry{
			{Name: "e0", Type: IntT(), Body: mk(NCall, IntT(), lit(4)).named("f1")},
			{Name: "e1", Type: IntT(), Body: mk(NCall, IntT(), lit(9)).named("f1")},
		},
	}
	for _, e := range p.Entries {
		p.Main = append(p.Main, observe(e, func() string { return "o" }))
	}
	return p
}

func TestOracleRunsAGuardedCallUnderNarrowing(t *testing.T) {
	p := refinedProgram()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	want, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(want, ","); got != "i 54,i 0" {
		t.Fatalf("the evaluator printed %q, want guard(5, 4) = 54 and the else branch 0", got)
	}
	source := p.Source()
	for _, text := range []string{
		"type R0 = int where n -> (n >= 0) and (n <= 9)",
		"f0 : (p0: R0, p1: int) -> int requires p1 < (p0 + 3)",
	} {
		if !strings.Contains(source, text) {
			t.Errorf("the source lacks %q:\n%s", text, source)
		}
	}
	if got, _ := check(p); got.Class != classOK {
		t.Fatalf("oracle says %s: %s\n%s", got.Class, got.Detail, source)
	}
}

// TestValidateHoldsADemandToTheFactsInScope builds the calls by hand: a demand that
// follows is accepted, and each way a demand can fail to follow is refused.
func TestValidateHoldsADemandToTheFactsInScope(t *testing.T) {
	drive := func(p *Program) *Func { return p.Funcs[1] }
	elseCall := func(p *Program) { drive(p).Body = drive(p).Body.Kids[1] } // the call, with no condition
	cases := []struct {
		name   string
		edit   func(*Program)
		reject string
	}{
		{"as written", func(*Program) {}, ""},
		{"no condition", elseCall, "does not follow"},
		{"upper bound too wide", func(p *Program) {
			// p0 <= 8 gives p0 + 1 <= 9: R0 holds. p0 <= 9 gives 10: it does not.
			drive(p).Body.Kids[0] = compare("and", compare(">=", intVar("p0"), intLit(2)), compare("<=", intVar("p0"), intLit(9)))
		}, "does not follow"},
		{"upper bound just enough", func(p *Program) {
			drive(p).Body.Kids[0] = compare("and", compare(">=", intVar("p0"), intLit(2)), compare("<=", intVar("p0"), intLit(8)))
		}, ""},
		{"a disjunction gives no fact", func(p *Program) {
			drive(p).Body.Kids[0] = compare("or", compare(">=", intVar("p0"), intLit(2)), compare("<=", intVar("p0"), intLit(6)))
		}, "does not follow"},
		{"a condition that never holds proves every demand", func(p *Program) {
			drive(p).Body.Kids[0] = compare("and", compare(">=", intVar("p0"), intLit(5)), compare("<=", intVar("p0"), intLit(1)))
		}, ""},
		{"a product is outside the fragment", func(p *Program) {
			product := mk(NBin, IntT(), intVar("p0"), intVar("p0")).named("*")
			drive(p).Body.Kids[0] = compare("and", compare(">=", product, intLit(2)), compare("<=", intVar("p0"), intLit(6)))
		}, "does not follow"},
		{"a lambda body knows the facts of its scope", func(p *Program) {
			body := drive(p).Body
			fn := FunT([]Type{IntT()}, IntT())
			lam := mk(NLam, fn, body.Kids[1])
			lam.Names = []string{"v1"}
			body.Kids[1] = mk(NApply, IntT(), lam, lit(0))
		}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := refinedProgram()
			c.edit(p)
			err := p.Validate()
			switch {
			case c.reject == "" && err != nil:
				t.Fatalf("Validate refused a demand that follows: %v\n%s", err, p.Source())
			case c.reject != "" && (err == nil || !strings.Contains(err.Error(), c.reject)):
				t.Fatalf("Validate = %v, want an error containing %q\n%s", err, c.reject, p.Source())
			}
		})
	}
}

// TestEvaluatorRefusesACallThatBreaksADemand: a false requires or refined parameter is
// the generator's defect, reported as ErrDemand and never as a compiler finding.
func TestEvaluatorRefusesACallThatBreaksADemand(t *testing.T) {
	for name, edit := range map[string]func(*Program){
		"refined parameter": func(p *Program) { p.Funcs[1].Body.Kids[1].Kids[0] = intLit(10) },
		"requires":          func(p *Program) { p.Funcs[1].Body.Kids[1].Kids[1] = intLit(20) },
	} {
		t.Run(name, func(t *testing.T) {
			p := refinedProgram()
			edit(p)
			if _, err := p.Evaluate(); !errors.Is(err, ErrDemand) {
				t.Fatalf("Evaluate = %v, want ErrDemand", err)
			}
		})
	}
}

// TestFollowsIsAShortestPathClosure checks the closure against consequences worked
// out by hand. A constraint {pos, neg, k} reads pos - neg + k <= 0, and an empty name
// is the constant 0.
func TestFollowsIsAShortestPathClosure(t *testing.T) {
	// x < y, y <= 3, z - x <= 2. Over ints they give x <= 2, z <= 4 and z - y <= 1.
	facts := []ineq{{pos: "x", neg: "y", k: 1}, {pos: "y", k: -3}, {pos: "z", neg: "x", k: -2}}
	for _, c := range []struct {
		name   string
		demand ineq
		want   bool
	}{
		{"x <= 2, through y", ineq{pos: "x", k: -2}, true},
		{"x <= 3, weaker", ineq{pos: "x", k: -3}, true},
		{"x <= 1, stronger than the facts give", ineq{pos: "x", k: -1}, false},
		{"z <= 4, two edges", ineq{pos: "z", k: -4}, true},
		{"z <= 3, stronger", ineq{pos: "z", k: -3}, false},
		{"z - y <= 1", ineq{pos: "z", neg: "y", k: -1}, true},
		{"z - y <= 0", ineq{pos: "z", neg: "y"}, false},
		{"x <= z is no consequence", ineq{pos: "x", neg: "z"}, false},
		{"a fact entails itself", ineq{pos: "x", neg: "y", k: 1}, true},
		{"x <= y, weaker", ineq{pos: "x", neg: "y"}, true},
		{"x - y <= -2, stronger", ineq{pos: "x", neg: "y", k: 2}, false},
		{"y - x <= -1 contradicts x < y", ineq{pos: "y", neg: "x", k: 1}, false},
		{"y >= 3 is not given", ineq{neg: "y", k: 3}, false},
		{"a variable against itself", ineq{pos: "w", neg: "w"}, true},
		{"an unconstrained variable", ineq{pos: "w"}, false},
		{"the constant 1 <= 0", ineq{k: 1}, false},
		{"the constant -1 <= 0", ineq{k: -1}, true},
	} {
		if got := follows(facts, c.demand); got != c.want {
			t.Errorf("%s: follows = %v, want %v", c.name, got, c.want)
		}
	}
	// y <= x beside x < y is a negative cycle: the branch never runs, and every
	// demand holds there, a false one included.
	dead := append(append([]ineq(nil), facts...), ineq{pos: "y", neg: "x"})
	if !follows(dead, ineq{pos: "x", k: -2}) || !follows(dead, ineq{k: 1}) {
		t.Error("facts with a negative cycle must entail every demand")
	}
	if consistent(dead) || !consistent(facts) {
		t.Error("consistent must refuse the negative cycle and accept the satisfiable facts")
	}
}

func TestClassifyNamesTheTwoRefinementClasses(t *testing.T) {
	p := refinedProgram()
	diagnostic := func(message string) []inspect.Diagnostic {
		return []inspect.Diagnostic{{Phase: inspect.PhaseCheck, Message: message}}
	}
	if got := classifyDiagnostics(p, diagnostic("f0 requires p1 < p0 + 3, which is not known here")); got.Class != classCompleteness {
		t.Errorf("a demand of a guarded function the checker could not prove is %s, want %s", got.Class, classCompleteness)
	}
	if got := classifyDiagnostics(p, diagnostic("p0 is int, and R0 needs (n >= 0) and (n <= 9). Check it: R0.check(p0) returns Option<R0>.")); got.Class != classCompleteness {
		t.Errorf("a refined parameter the checker could not prove is %s, want %s", got.Class, classCompleteness)
	}
	if got := classifyDiagnostics(p, diagnostic("f1 requires nothing, which is not known here")); got.Class != classRejected {
		t.Errorf("a message about a function with no demand is %s, want %s", got.Class, classRejected)
	}
	// A violation the checked run raises is a soundness finding, whether $run reports
	// it as a defect or the module raises it while it loads.
	dir := t.TempDir()
	script := filepath.Join(dir, "run.mjs")
	report := `console.log(JSON.stringify({ lines: [], failure: "RefinementViolation: f0(10, 0) fails n <= 9" }));`
	if err := os.WriteFile(script, []byte(report), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := runNode(dir, script, nil); got.Class != classSoundness {
		t.Errorf("a RefinementViolation from the run is %s, want %s", got.Class, classSoundness)
	}
	raise := `const e = new Error("f0(10, 0) fails n <= 9"); e.name = "RefinementViolation"; throw e;`
	if err := os.WriteFile(script, []byte(raise), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := runNode(dir, script, nil); got.Class != classSoundness {
		t.Errorf("a RefinementViolation thrown at load is %s, want %s", got.Class, classSoundness)
	}
}

// TestValidateAgreesWithTheCheckerOnAClosedBranch puts the guarded call, whose demand no
// fact in scope meets, in a branch that its condition decides. A fact with no free name
// has one value, so a branch whose facts evaluate to false cannot run and every demand
// follows there (design.md#implication). Each case holds Validate and the compiler to
// the same verdict, and to the one the case states: a call in a dead branch is accepted
// by both, and a call in a live branch is refused by both. A rule that only one of them
// follows makes the generator write calls the compiler refuses, or hides a compiler gap.
func TestValidateAgreesWithTheCheckerOnAClosedBranch(t *testing.T) {
	not := func(e *Expr) *Expr { return mk(NNot, BoolT(), e) }
	yes, no := mk(NBoolLit, BoolT()), mk(NBoolLit, BoolT())
	yes.Bool = true
	closedFalse := compare("<", intLit(1), intLit(0))
	closedTrue := compare("!=", intLit(0), intLit(1))
	open := compare(">=", intVar("p0"), intLit(0))
	cases := []struct {
		name string
		tag  Tag
		cond *Expr
		// inThen puts the call in the then-branch (the true arm of a match).
		inThen bool
		dead   bool
	}{
		{"then of if false", NIf, no, true, true},
		{"else of if true", NIf, yes, false, true},
		{"then of if true", NIf, yes, true, false},
		{"else of if false", NIf, no, false, false},
		{"else of if not false", NIf, not(no), false, true},
		{"then of if not true", NIf, not(yes), true, true},
		{"then of if a false comparison", NIf, closedFalse, true, true},
		{"else of if a true comparison", NIf, closedTrue, false, true},
		{"then of if a true comparison", NIf, closedTrue, true, false},
		{"then of if a false conjunct", NIf, compare("and", open, no), true, true},
		{"else of if a true disjunct", NIf, compare("or", open, yes), false, true},
		{"else of if a true equality", NIf, compare("==", intLit(0), intLit(0)), false, true},
		{"then of if a false disequality", NIf, compare("!=", intLit(0), intLit(0)), true, true},
		{"else of if a true ordering", NIf, compare("<", intLit(1), intLit(2)), false, true},
		{"else of if a true disjunct comparison", NIf, compare("or", open, compare("<", intLit(1), intLit(2))), false, true},
		{"then of if a false sum comparison", NIf, compare("==", offset(intLit(1), 1), intLit(3)), true, true},
		{"then of if an open condition", NIf, open, true, false},
		{"then of if a false string equality", NIf, compare("==", str("a"), str("b")), true, true},
		{"else of if a true string equality", NIf, compare("==", str("a"), str("a")), false, true},
		{"then of if a true string equality", NIf, compare("==", str("a"), str("a")), true, false},
		{"then of if different strings with a newline", NIf, compare("==", str("a\n"), str("b")), true, true},
		{"then of if different strings with a backslash", NIf, compare("==", str("a\\"), str("b")), true, false},
		{"else of if equal strings with a backslash", NIf, compare("==", str("a\\"), str("a\\")), false, true},
		{"then of if an equation that meets the demand", NIf, compare("==", intVar("p0"), intLit(3)), true, true},
		{"else of if an equation", NIf, compare("==", intVar("p0"), intLit(3)), false, false},
		{"else of if not an open condition", NIf, not(open), false, false},
		{"then of if not a true disjunct", NIf, not(compare("or", yes, open)), true, true},
		{"then of if not a true equality", NIf, not(compare("==", intLit(0), intLit(0))), true, true},
		{"else of if a true disequality of bools", NIf, compare("!=", no, yes), false, true},
		{"then of if a false equality of bools", NIf, compare("==", no, yes), true, true},
		{"then of if false or false", NIf, compare("or", no, no), true, true},
		{"then of if false or an open condition", NIf, compare("or", no, open), true, false},
		{"then of if false or a strict self comparison", NIf, compare("or", no, compare("<", intVar("p0"), intVar("p0"))), true, true},
		{"false arm of match not false", NMatchBool, not(no), false, true},
		{"true arm of match not false", NMatchBool, not(no), true, false},
		{"false arm of match a true comparison", NMatchBool, closedTrue, false, true},
		{"true arm of match false", NMatchBool, no, true, true},
		{"false arm of match true", NMatchBool, yes, false, true},
		{"false arm of match false", NMatchBool, no, false, false},
		{"true arm of match a false comparison", NMatchBool, closedFalse, true, true},
		{"true arm of match an open condition", NMatchBool, open, true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := refinedProgram()
			body := p.Funcs[1].Body
			call := body.Kids[1]
			body.Tag, body.Kids = c.tag, []*Expr{c.cond, lit(0), lit(0)}
			if c.inThen {
				body.Kids[1] = call
			} else {
				body.Kids[2] = call
			}
			err := p.Validate()
			if dead := err == nil; dead != c.dead {
				t.Fatalf("Validate = %v, the branch is dead: %v\n%s", err, c.dead, p.Source())
			}
			dir, _, failed := build(p)
			if dir != "" {
				os.RemoveAll(dir)
			}
			if accepted := failed == nil; accepted != c.dead {
				t.Fatalf("the compiler accepts the program: %v, the branch is dead: %v\n%s", accepted, c.dead, p.Source())
			}
		})
	}
}

// TestValidateKnowsALetEquation: `let v = 4 in guard(v + 1, v)` meets the demand because
// the checker states `v == 4` in the body (design.md#let-equations); a value outside
// the fragment gives no equation.
func TestValidateKnowsALetEquation(t *testing.T) {
	for _, c := range []struct {
		name   string
		value  *Expr
		reject bool
	}{
		{"a literal", lit(4), false},
		{"a negated literal", mk(NNeg, IntT(), mk(NNeg, IntT(), lit(4))), false},
		{"an unconstrained parameter", offset(intVar("p0"), 0), true},
		{"a product with a closed factor is one linear form", mk(NBin, IntT(), lit(2), lit(2)).named("*"), false},
		{"a product of two names is outside the fragment", mk(NBin, IntT(), intVar("p0"), intVar("p0")).named("*"), true},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := refinedProgram()
			call := mk(NCall, IntT(), offset(intVar("v1"), 1), intVar("v1")).named("f0")
			p.Funcs[1].Body = mkLet(IntT(), "v1", c.value, call)
			err := p.Validate()
			if c.reject != (err != nil) {
				t.Fatalf("Validate = %v, reject = %v\n%s", err, c.reject, p.Source())
			}
		})
	}
}

// TestValidateAgreesWithTheCheckerOnAnOperand: the right operand of `and` is checked with
// the left known, and of `or` with the left refuted (design.md#narrowing). The guarded
// call stands in the right operand of a comparison; Validate and the compiler give the
// same verdict.
func TestValidateAgreesWithTheCheckerOnAnOperand(t *testing.T) {
	yes, no := mk(NBoolLit, BoolT()), mk(NBoolLit, BoolT())
	yes.Bool = true
	open := compare(">=", intVar("p0"), intLit(0))
	cases := []struct {
		name     string
		op       string
		left     *Expr
		accepted bool
	}{
		{"and after false", "and", no, true},
		{"and after true", "and", yes, false},
		{"and after an open condition", "and", open, false},
		{"and after a bound that meets the demand", "and", compare("and", compare(">=", intVar("p0"), intLit(2)), compare("<=", intVar("p0"), intLit(6))), true},
		{"or after true", "or", yes, true},
		{"or after false", "or", no, false},
		{"or after a disequation that meets the demand when refuted", "or", compare("!=", intVar("p0"), intLit(3)), true},
		{"and after an equation that meets the demand", "and", compare("==", intVar("p0"), intLit(3)), true},
		{"and after a disequation", "and", compare("!=", intVar("p0"), intLit(3)), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := refinedProgram()
			body := p.Funcs[1].Body
			call := body.Kids[1]
			body.Kids[0] = compare(c.op, c.left, compare("==", call, lit(0)))
			body.Kids[1] = lit(0)
			err := p.Validate()
			if accepted := err == nil; accepted != c.accepted {
				t.Fatalf("Validate = %v, want accepted = %v\n%s", err, c.accepted, p.Source())
			}
			dir, _, failed := build(p)
			if dir != "" {
				os.RemoveAll(dir)
			}
			if accepted := failed == nil; accepted != c.accepted {
				t.Fatalf("the compiler accepts the program: %v, want %v\n%s", accepted, c.accepted, p.Source())
			}
		})
	}
}

// The model keeps the decider's range: a constant or coefficient outside ±(2^53 - 1)
// leaves the expression whole (design.md#refinement-decider). 4294967296 * (4294967296 *
// p0) wraps int64 to coefficient 0, which would read as the constant 0.
func TestLinOfLeavesTheFragmentOutsideTheExactIntRange(t *testing.T) {
	product := func(k int64, e *Expr) *Expr { return mk(NBin, IntT(), lit(k), e).named("*") }
	p0 := intVar("p0")
	cases := []struct {
		name string
		term *Expr
		ok   bool
		coef int64
	}{
		{"a wrapping product", product(1<<32, product(1<<32, p0)), false, 0},
		{"a coefficient at the bound", product(maxInt, p0), true, maxInt},
		{"a coefficient past the bound", product(maxInt+1, p0), false, 0},
		{"a constant past the bound", mk(NBin, IntT(), lit(maxInt), lit(1)).named("+"), false, 0},
		{"a literal past the bound", lit(maxInt + 1), false, 0},
		{"a factor of one product past the bound", product(1<<30, product(1<<24, p0)), false, 0},
		{"a product inside the bound", product(1<<30, product(1<<22, p0)), true, 1 << 52},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			l, ok := linOf(c.term, nil, false)
			if ok != c.ok || (ok && l.coef["p0"] != c.coef) {
				t.Fatalf("linOf = %v, %v; want ok %v with coefficient %d", l, ok, c.ok, c.coef)
			}
		})
	}
}
