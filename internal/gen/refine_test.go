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
	if got := check(p, want); got.Class != classOK {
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
		{"a lambda forgets the facts", func(p *Program) {
			body := drive(p).Body
			fn := FunT([]Type{IntT()}, IntT())
			lam := mk(NLam, fn, body.Kids[1])
			lam.Names = []string{"v1"}
			body.Kids[1] = mk(NApply, IntT(), lam, lit(0))
		}, "does not follow"},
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
