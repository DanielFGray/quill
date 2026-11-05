package gen

import (
	"os"
	"slices"
	"testing"
)

// effectsProgram is a program whose output is known by reading it. It has three
// error types and a service with a default layer and a layer main provides. The
// requirement rows differ: f0 needs s0, e0 needs s0 and out, e1 needs nothing.
//
//	s0.m0: default p0 * 2, provided p0 + 100       the provided layer wins
//	f0 = p0 -> do { x <- s0.m0(p0), if x > 100 then err(E1 "big") else err(E0 "small") }
//	     declared to fail with E0, E1 and E2, though nothing raises E2
//	e0 = the value of match f0(1) { E0 w -> print "arm E0" ++ w, ok(1); E1 _ -> ok(2) },
//	     declared to fail with E2: the tag no arm handles stays in the row.
//	     The match is a boundary: its value is printed before e0 yields it.
//	e1 = match (if false then err(E0 "a") else err(E1 "z")) { E0 w -> ok(0) }
//	     fails with E1, which no arm handles
//
// With the provided layer f0(1) fails with E1 and e0 is 2, so the lines are "i 2"
// (boundary) and "i 2" (entry), then "failed", "E1", "z". The default layer would
// give x = 2, fail with E0 and print "arm E0small".
func effectsProgram() *Program {
	row := []string{tag0, tag1, tag2}
	f0Type := EffT(row, IntT()).Needing("s0")
	e0Type := EffT([]string{tag2}, IntT()).Needing("out", "s0")
	e1Type := EffT([]string{tag1}, IntT())

	s0 := &Service{
		Name:     "s0",
		Members:  []Member{{Name: "m0", Params: []Param{{Name: "p0", Type: IntT()}}, Result: IntT()}},
		Default:  []*Expr{bin("*", IntT(), ref("p0", IntT()), lit(2))},
		Provided: []*Expr{bin("+", IntT(), ref("p0", IntT()), lit(100))},
	}
	call := mk(NSvc, EffT(nil, IntT()).Needing("s0"), ref("p0", IntT())).named("s0")
	call.Bind = "m0"
	big := bin(">", BoolT(), ref("x", IntT()), lit(100))
	f0Body := mk(NDo, f0Type)
	f0Body.Steps = []Step{
		{Bind: "x", Expr: call},
		{Expr: mk(NIf, f0Type, big, mk(NFail, f0Type, str("big")).named(tag1), mk(NFail, f0Type, str("small")).named(tag0))},
	}
	f0 := &Func{Name: "f0", Params: []Param{{Name: "p0", Type: IntT()}}, Result: f0Type, Body: f0Body}

	armE0 := mk(NDo, e0Type)
	armE0.Steps = []Step{
		{Expr: mk(NOut, printed, bin("++", StrT(), str("arm E0"), ref("w", StrT()))).named("putStr")},
		{Expr: mk(NOk, e0Type, lit(1))},
	}
	guard := chosen(EffT(row, IntT()).Needing("s0"))
	match := mk(NCatch, e0Type, mk(NCall, guard, lit(1)).named("f0"))
	match.Arms = []Arm{
		tagArm([]string{tag0}, "w", armE0),
		tagArm([]string{tag1}, "m", mk(NOk, e0Type, lit(2))),
	}
	boundary := mk(NDo, e0Type)
	boundary.Steps = []Step{
		{Bind: "b", Expr: match},
		{Expr: show(ref("b", IntT()), func() string { return "o" })},
		{Expr: mk(NOk, e0Type, ref("b", IntT()))},
	}

	pair := chosen(EffT([]string{tag0, tag1}, IntT()))
	passes := mk(NCatch, e1Type, mk(NIf, pair, mk(NBoolLit, BoolT()),
		mk(NFail, pair, str("a")).named(tag0),
		mk(NFail, pair, str("z")).named(tag1)))
	passes.Arms = []Arm{tagArm([]string{tag0}, "w", mk(NOk, e1Type, lit(0)))}

	p := &Program{
		Tags:     row,
		Services: []*Service{s0},
		Funcs:    []*Func{f0},
		Entries: []*Entry{
			{Name: "e0", Type: e0Type, Body: boundary},
			{Name: "e1", Type: e1Type, Body: passes},
		},
	}
	for _, e := range p.Entries {
		p.Main = append(p.Main, observe(e, func() string { return "o" }))
	}
	return p
}

var effectsLines = []string{"i 2", "i 2", "s failed", "s E1", "s z"}

func TestEvaluatorSelectsTheArmTheProvidedLayerImplies(t *testing.T) {
	p := effectsProgram()
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	got, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, effectsLines) {
		t.Fatalf("evaluated lines %q, want %q", got, effectsLines)
	}
	p.Services[0].Provided = nil
	withDefault, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"s arm E0small", "i 1", "i 1", "s failed", "s E1", "s z"}; !slices.Equal(withDefault, want) {
		t.Fatalf("with only the default layer, lines %q, want %q", withDefault, want)
	}
}

func TestOracleAgreesOnAProgramWithTagsServicesAndBoundaries(t *testing.T) {
	p := effectsProgram()
	if got, _ := check(p); got.Class != classOK {
		t.Fatalf("oracle says %s: %s\n%s", got.Class, got.Detail, p.Source())
	}
}

// The oracle sees a wrong value at an intermediate boundary: the boundary's own
// print is edited, the entry's print is not, and the output differs from the
// evaluator's lines at the boundary alone.
func TestOracleSeesAWrongValueAtABoundary(t *testing.T) {
	p := effectsProgram()
	boundary := p.Entries[0].Body
	if !isBoundary(boundary) {
		t.Fatal("the hand-written entry has no boundary")
	}
	boundary.Steps[1].Expr = show(lit(1), func() string { return "o" })
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	// The run is held to the lines of the program before the edit, as a wrong emitter
	// would print them.
	dir, _, failed := build(p)
	if failed != nil {
		t.Fatalf("%s: %s", failed.Class, failed.Detail)
	}
	defer os.RemoveAll(dir)
	got := runBuilt(dir, effectsLines)
	if got.Class != classMismatch {
		t.Fatalf("a wrong boundary value must be a mismatch, got %s: %s", got.Class, got.Detail)
	}
}

// A match that yields unit has no value to print; its boundary prints a marker, so
// the boundary shows in the output.
func TestBoundaryOfAUnitMatchPrintsAMarker(t *testing.T) {
	g := &generator{src: NewSource(nil), stats: &Stats{Fired: map[string]int{}}, p: &Program{Tags: []string{tag0}}}
	guard := mk(NFail, EffT([]string{tag0}, UnitT()).Needing("out"), str("x")).named(tag0)
	match := mk(NCatch, printed, guard)
	match.Arms = []Arm{tagArm([]string{tag0}, "w", mk(NOut, printed, ref("w", StrT())).named("putStr"))}
	g.p.Main = []*Expr{g.boundary(match)}
	if err := g.p.Validate(); err != nil {
		t.Fatal(err)
	}
	got, err := g.p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"s x", "s unit"}; !slices.Equal(got, want) {
		t.Fatalf("evaluated lines %q, want %q", got, want)
	}
}

// The validator holds an effect's rows to what the checker infers: a row may list a
// tag or service nothing uses (f0 lists E2), and may not omit one that is used. Each
// edit also moves the body's obligations with the declaration, so the tree is
// rejected by the row rule alone and not by a type that no longer matches.
func TestValidateKeepsEveryUsedTagAndServiceInTheRow(t *testing.T) {
	narrow := func(from Type, to func(*Type)) func(*Program) {
		return func(p *Program) {
			for _, f := range p.Funcs {
				if Equal(f.Result, from) {
					was := f.Result
					to(&f.Result)
					f.Body.retype(was, f.Result)
				}
			}
			for _, e := range p.Entries {
				if Equal(e.Type, from) {
					was := e.Type
					to(&e.Type)
					e.Body.retype(was, e.Type)
				}
			}
		}
	}
	f0Type := effectsProgram().Funcs[0].Result
	e0Type := effectsProgram().Entries[0].Type
	cases := map[string]func(*Program){
		"a function row that omits a tag its body raises":               narrow(f0Type, func(t *Type) { t.Errs = []string{tag0} }),
		"a function row that omits a service its body uses":             narrow(f0Type, func(t *Type) { t.Reqs = nil }),
		"an entry row that omits out, which its handler prints through": narrow(e0Type, func(t *Type) { t.Reqs = []string{"s0"} }),
		"a tag left unhandled that the row lacks":                       narrow(e0Type, func(t *Type) { t.Errs = nil }),
		"an arm for a tag the guarded effect cannot raise": func(p *Program) {
			p.Entries[1].Body.Arms[0].Tags = []string{tag2}
		},
		"a second arm for one tag": func(p *Program) {
			arms := p.Entries[0].Body.Steps[0].Expr.Arms
			arms[1] = tagArm([]string{tag0}, "m", mk(NOk, p.Entries[0].Type, lit(2)))
		},
		"a rest arm with nothing left for it": func(p *Program) {
			c := p.Entries[0].Body.Steps[0].Expr
			c.Arms = append(c.Arms, tagArm([]string{tag2}, "e", mk(NOk, c.Type, lit(3))), Arm{Body: mk(NOk, c.Type, lit(4))})
		},
		"a call of a service member that does not exist": func(p *Program) {
			p.Funcs[0].Body.Steps[0].Expr.Bind = "m9"
		},
	}
	for name, edit := range cases {
		p := effectsProgram()
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		edit(p)
		if err := p.Validate(); err == nil {
			t.Errorf("%s: Validate accepted the tree", name)
		}
	}
}

// Each operator that reaches the effect rules breaks a rule of this program, which
// the checker rejects.
func TestCheckerRejectsMutantsOfTheEffectsProgram(t *testing.T) {
	for _, name := range []string{"drop-arm", "dead-handler", "escaping-error", "narrow-row", "missing-requirement"} {
		t.Run(name, func(t *testing.T) {
			m, status := Mutate(effectsProgram(), operatorNamed(t, name), NewSource(nil))
			if status != Made {
				t.Fatalf("status %d, want Made", status)
			}
			if v := judge(m); v.Unparsed || !v.Rejected {
				t.Fatalf("checker verdict %+v:\n%s", v, m.Program.Source())
			}
		})
	}
}

// features says what a generated program uses, one property per generator addition.
type features struct {
	severalStepDoWithLet   bool // do-blocks of several steps, a bind, a let step
	severalTagArms         bool // a handler with an arm for each of several tags
	unraisedDeclaredTag    bool // a declared row lists a tag nothing raises
	unhandledTagStaysInRow bool // a handler leaves a raised tag in the row of its result
	restArm                bool // a rest arm in an Effect match
	orPattern              bool // an or-pattern of tags
	serviceCall            bool // a call of a service member
	providedOverDefault    bool // a service with both layers: the provided one wins
	nestedHandlers         bool // a handler inside the guarded effect or an arm of another
	boundaryPrint          bool // a handled value printed and yielded again
	differingRequirements  bool // declared effects with different requirement rows
	serviceThroughCall     bool // a call of a function that needs a service
	serviceThroughDo       bool // a do block that needs a service
	serviceThroughHandler  bool // a handler that needs a service
	providedAndUsed        bool // a service main provides, which its entries use
	defaultStaysInMainRow  bool // a service main does not provide, which its entries use
}

func featuresOf(p *Program) features {
	var f features
	for _, s := range p.Services {
		f.providedOverDefault = f.providedOverDefault || (s.Default != nil && s.Provided != nil)
		used := hasTag(p.mainReqs(), s.Name)
		f.providedAndUsed = f.providedAndUsed || used && s.Provided != nil
		f.defaultStaysInMainRow = f.defaultStaysInMainRow || used && s.Provided == nil
	}
	var rows [][]string
	declared := func(t Type, body *Expr) {
		f.unraisedDeclaredTag = f.unraisedDeclaredTag || !subsetOf(t.Errs, p.rowOf(body).Errs)
		if !slices.ContainsFunc(rows, func(r []string) bool { return slices.Equal(r, t.Reqs) }) {
			rows = append(rows, t.Reqs)
		}
	}
	for _, fn := range p.Funcs {
		if fn.Result.Kind == KEff {
			declared(fn.Result, fn.Body)
		}
	}
	for _, e := range p.Entries {
		if e.Type.Kind == KEff {
			declared(e.Type, e.Body)
		}
	}
	f.differingRequirements = len(rows) > 1
	needsService := func(e *Expr) bool { return len(minusTags(p.rowOf(e).Reqs, []string{"out"})) > 0 }
	for _, root := range p.Roots() {
		root.Walk(func(e *Expr) {
			switch e.Tag {
			case NSvc:
				f.serviceCall = true
			case NCall:
				for _, fn := range p.Funcs {
					if fn.Name == e.Name && len(minusTags(fn.Result.Reqs, []string{"out"})) > 0 {
						f.serviceThroughCall = true
					}
				}
			case NDo:
				binds, lets := false, false
				for _, s := range e.Steps {
					binds = binds || s.Bind != ""
					lets = lets || s.Expr.Tag == NLet
				}
				f.severalStepDoWithLet = f.severalStepDoWithLet || len(e.Steps) >= 3 && binds && lets
				f.boundaryPrint = f.boundaryPrint || isBoundary(e)
				f.serviceThroughDo = f.serviceThroughDo || needsService(e)
			case NCatch:
				tagArms := 0
				for _, a := range e.Arms {
					f.restArm = f.restArm || a.isRest()
					f.orPattern = f.orPattern || len(a.Tags) > 1
					if len(a.Tags) == 1 {
						tagArms++
					}
				}
				f.severalTagArms = f.severalTagArms || tagArms >= 2
				f.unhandledTagStaysInRow = f.unhandledTagStaysInRow || len(minusTags(p.rowOf(e.Kids[0]).Errs, handledTags(e))) > 0 && !hasRest(e)
				// Walk includes the root, so a nested handler is a second catch under e.
				f.nestedHandlers = f.nestedHandlers || countCatches(e) >= 2
				f.serviceThroughHandler = f.serviceThroughHandler || needsService(e)
			}
		})
	}
	return f
}

func handledTags(c *Expr) []string {
	var tags []string
	for _, a := range c.Arms {
		tags = append(tags, a.Tags...)
	}
	return tags
}

func hasRest(c *Expr) bool {
	for _, a := range c.Arms {
		if a.isRest() {
			return true
		}
	}
	return false
}

func countCatches(e *Expr) int {
	n := 0
	e.Walk(func(x *Expr) {
		if x.Tag == NCatch {
			n++
		}
	})
	return n
}

// isBoundary recognises the block boundary builds: a handler as the first step, and
// then a print of the value it produced, or the marker "unit" when it produced none.
// The middle print is the one that shows a wrong value at the boundary, so it is
// checked here: it must read the name the handler is bound to.
func isBoundary(e *Expr) bool {
	if len(e.Steps) < 2 || e.Steps[0].Expr.Tag != NCatch {
		return false
	}
	print := e.Steps[1].Expr
	if len(e.Steps) == 2 {
		return e.Steps[0].Bind == "" && print.Tag == NOut && print.Kids[0].Tag == NStrLit && print.Kids[0].Str == "unit"
	}
	last := e.Steps[2].Expr
	reads := false
	print.Walk(func(x *Expr) { reads = reads || x.Tag == NVar && x.Name == e.Steps[0].Bind })
	return len(e.Steps) == 3 && e.Steps[0].Bind != "" && reads && last.Tag == NOk && last.Kids[0].Tag == NVar && last.Kids[0].Name == e.Steps[0].Bind
}

// firstProgram returns the first generated program, in seed order, that satisfies
// want, and fails the test when none of the first 800 seeds does.
func firstProgram(t *testing.T, what string, want func(features) bool) *Result {
	t.Helper()
	for seed := uint64(0); seed < 800; seed++ {
		result, _, err := Generate(seedBytes(seed, 120+int(seed%100)*3))
		if err == nil && want(featuresOf(result.Program)) {
			return result
		}
	}
	t.Fatalf("none of 800 generated programs uses %s", what)
	return nil
}

// Each of the generator's additions appears in a generated program, and the program
// agrees with the reference evaluator (O2). The witness for one addition is a program
// without a rest arm or an or-pattern, so that a failure to run those forms is
// reported once, by TestGeneratedProgramsUseRestArmsAndOrPatterns.
func TestGeneratedProgramsUseEachAddition(t *testing.T) {
	uses := []struct {
		name string
		want func(features) bool
	}{
		{"a do block of several steps with a bind and a let step", func(f features) bool { return f.severalStepDoWithLet }},
		{"a handler with an arm for each of several tags", func(f features) bool { return f.severalTagArms }},
		{"a declared error row with a tag nothing raises", func(f features) bool { return f.unraisedDeclaredTag }},
		{"a handler that leaves a raised tag in its row", func(f features) bool { return f.unhandledTagStaysInRow }},
		{"a call of a service member", func(f features) bool { return f.serviceCall }},
		{"a service with a default and a provided layer", func(f features) bool { return f.providedOverDefault && f.serviceCall }},
		{"a handler inside another handler", func(f features) bool { return f.nestedHandlers }},
		{"a handled value printed at its boundary", func(f features) bool { return f.boundaryPrint }},
		{"declared effects with different requirement rows", func(f features) bool { return f.differingRequirements }},
		{"a service needed through a call", func(f features) bool { return f.serviceThroughCall }},
		{"a service needed through a do block", func(f features) bool { return f.serviceThroughDo }},
		{"a service needed through a handler", func(f features) bool { return f.serviceThroughHandler }},
		{"a service main provides and its entries use", func(f features) bool { return f.providedAndUsed }},
		{"a defaulted service that stays in main's row", func(f features) bool { return f.defaultStaysInMainRow }},
	}
	for _, use := range uses {
		t.Run(use.name, func(t *testing.T) {
			result := firstProgram(t, use.name, func(f features) bool { return use.want(f) && !f.restArm && !f.orPattern })
			if got, _ := check(result.Program); got.Class != classOK {
				t.Fatalf("oracle says %s: %s\n%s", got.Class, got.Detail, result.Program.Source())
			}
		})
	}
}

// A rest arm and an or-pattern each appear in a generated program, and the program
// runs and agrees with the evaluator. It fails while the emitter refuses both forms
// (the bug "Emitter refuses rest arms and or-patterns in an Effect match that the
// checker accepts").
func TestGeneratedProgramsUseRestArmsAndOrPatterns(t *testing.T) {
	for _, form := range []struct {
		name string
		want func(features) bool
	}{
		{"a rest arm", func(f features) bool { return f.restArm }},
		{"an or-pattern", func(f features) bool { return f.orPattern }},
	} {
		t.Run(form.name, func(t *testing.T) {
			result := firstProgram(t, form.name, form.want)
			if got, _ := check(result.Program); got.Class != classOK {
				t.Fatalf("oracle says %s: %s\n%s", got.Class, got.Detail, result.Program.Source())
			}
		})
	}
}
