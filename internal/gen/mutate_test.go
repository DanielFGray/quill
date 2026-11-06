package gen

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"quill/internal/inspect"
	"quill/internal/syntax"
)

// verdict is the checker's answer to one mutant.
type verdict struct {
	// Unparsed: the printed mutant does not parse, which is a defect in this package.
	Unparsed bool
	Rejected bool
	// Blamed: the first check diagnostic lies on or inside the mutated node's text.
	Blamed bool
	Detail string
}

// judge compiles the mutant and reports whether the checker rejected it and where
// the diagnostic sits. An emit failure on a program the checker accepted counts as
// accepted: the checker, not the emitter, is the oracle here.
//
// A diagnostic inside a lemma's declaration is not a rejection of an edit made
// elsewhere: the ill-typed edit sits in a node the checker must reject at its own
// declaration, and a lemma that unfolds an edited function is rejected as a
// consequence. A lemma mutant is rejected when the lemma it falsified holds a
// diagnostic.
func judge(m *Mutant) verdict {
	source, start, end := m.Program.SourceMarking(m.Site)
	_, declarations := m.Program.SourceDeclarations()
	lemmas := m.Program.lemmaNames()
	result := inspect.Compile(inspect.Input{
		Files:   []inspect.SourceFile{{Name: "program.quill", Source: source}},
		Runtime: "../../runtime/js/index.js",
		Checked: true,
	})
	for _, d := range result.Diagnostics {
		switch d.Phase {
		case inspect.PhaseParse:
			return verdict{Unparsed: true, Detail: d.Text}
		case inspect.PhaseCheck:
			in := declarationAt(declarations, d.Span.Start.Line)
			switch {
			case m.Lemma != "" && in == m.Lemma:
				return verdict{Rejected: true, Blamed: true, Detail: firstLine(d.Message)}
			case m.Lemma == "" && !lemmas[in]:
				inside := d.Span.Start.Offset >= start && d.Span.End.Offset <= end || namesBranchIn(source, d.Message, start, end)
				return verdict{Rejected: true, Blamed: inside, Detail: firstLine(d.Message)}
			}
		}
	}
	return verdict{}
}

// declarationAt names the declaration that holds a source line, or "".
func declarationAt(declarations []Declaration, line int) string {
	for _, d := range declarations {
		if d.First <= line && line <= d.Last {
			return d.Name
		}
	}
	return ""
}

// namesBranchIn reports whether a join diagnostic names, as the origin of one of
// its cases, a position inside [start, end). A branch mismatch is reported at the
// first use that refuses the union (design.md#union-joins), which can lie outside
// the mutated branch, so the diagnostic blames the branch by its origin.
func namesBranchIn(source, message string, start, end int) bool {
	for _, m := range branchOrigin.FindAllStringSubmatch(message, -1) {
		line, _ := strconv.Atoi(m[1])
		column, _ := strconv.Atoi(m[2])
		offset := 0
		for i := 1; i < line; i++ {
			next := strings.IndexByte(source[offset:], '\n')
			if next < 0 {
				return false
			}
			offset += next + 1
		}
		offset += column - 1
		if offset >= start && offset < end {
			return true
		}
	}
	return false
}

var branchOrigin = regexp.MustCompile(`\w+ from (\d+):(\d+)`)

// operatorNamed finds an operator by name.
func operatorNamed(t *testing.T, name string) Operator {
	t.Helper()
	for _, op := range Operators {
		if op.Name == name {
			return op
		}
	}
	t.Fatalf("no operator %q", name)
	return Operator{}
}

// withFieldRead is a program the field operator applies to: ({ a: 1, b: "x" }).a.
func withFieldRead() *Program {
	record := mk(NRec, RecT(Field{Name: "a", Type: IntT()}, Field{Name: "b", Type: StrT()}), lit(1), str("x"))
	record.Names = []string{"a", "b"}
	p := &Program{Entries: []*Entry{{Name: "e0", Type: IntT(), Body: mk(NField, IntT(), record).named("a")}}}
	p.Main = []*Expr{observe(p.Entries[0], func() string { return "v" })}
	return p
}

// withLambda is a program the lambda operators apply to:
// let g = x -> x + 1 in let r = g(3) in r.
func withLambda() *Program {
	ft := chosen(FunT([]Type{IntT()}, IntT()))
	x := mk(NVar, IntT()).named("x")
	body := mk(NBin, IntT(), x, lit(1)).named("+")
	lam := mk(NLam, ft, body)
	lam.Names = []string{"x"}
	apply := mk(NApply, IntT(), mk(NVar, ft).named("g"), lit(3))
	let := mkLet(IntT(), "g", lam, mkLet(IntT(), "r", apply, mk(NVar, IntT()).named("r")))
	p := &Program{Entries: []*Entry{{Name: "e0", Type: IntT(), Body: let}}}
	p.Main = []*Expr{observe(p.Entries[0], func() string { return "v" })}
	return p
}

// withDependentLemma adds to the hand-written program a lemma the checker accepts and
// whose claim needs its requires clause: f0(a0) >= 1 under a0 >= 0, with f0(a) = 2a + 1.
// An entry calls it on 3.
func withDependentLemma() *Program {
	p := withLemma(0, 3)
	call := mk(NCall, IntT(), intVar("a0")).named("f0")
	p.Lemmas[0].Claim = compare(">=", call, intLit(1))
	return p
}

// programFor is the hand-written program an operator is tried on: one that holds the
// construct the operator edits.
func programFor(operator string) *Program {
	switch operator {
	case "missing-field":
		return withFieldRead()
	case "wrong-lambda-body", "wrong-param-use":
		return withLambda()
	case "false-claim", "drop-requires":
		return withDependentLemma()
	case "weaken-guard":
		return refinedDrive(compare("and", compare("<", intVar("p0"), intLit(9)), compare(">=", intVar("p0"), intLit(2))))
	case "widen-offset":
		return refinedDrive(compare("and", compare("<=", intVar("p0"), intLit(8)), compare(">=", intVar("p0"), intLit(2))))
	case "drop-conjunct", "drop-narrowing":
		return refinedProgram()
	case "strengthen-requires":
		p := refinedProgram()
		p.Funcs[0].Requires = compare("<=", intVar("p1"), intVar("p0"))
		p.Funcs[1].Body.Kids[1] = mk(NCall, IntT(), intVar("p0"), intVar("p0")).named("f0")
		return p
	}
	return handWritten()
}

// Every operator turns a valid program into one Validate rejects, leaves the original
// untouched, and names a site that prints inside the source.
func TestEachOperatorBreaksItsRule(t *testing.T) {
	for _, op := range Operators {
		t.Run(op.Name, func(t *testing.T) {
			p := programFor(op.Name)
			before := p.Source()
			m, status := Mutate(p, op, NewSource(nil))
			if status != Made {
				t.Fatalf("status %d, want Made", status)
			}
			if p.Source() != before {
				t.Fatal("Mutate edited the program it was given")
			}
			err := m.Program.Validate()
			if lemmaOperators[op.Name] {
				// A lemma mutant is well typed: the evaluator, not Validate, shows the edit breaks the rule.
				if err != nil {
					t.Fatalf("a lemma mutant must validate and name its lemma: %v, lemma %q", err, m.Lemma)
				}
			} else if err == nil {
				t.Fatal("Validate accepts the mutant")
			}
			source, start, end := m.Program.SourceMarking(m.Site)
			if source == before || start < 0 || end > len(source) || end < start {
				t.Fatalf("site span [%d,%d) in %d bytes, changed source: %v", start, end, len(source), source != before)
			}
			if _, errs := syntax.Parse("program.quill", source); len(errs) != 0 {
				t.Fatalf("mutant does not parse: %v\n%s", errs, source)
			}
		})
	}
}

// The text SourceMarking returns for a node is the node's own printed form.
func TestSourceMarkingFindsTheNode(t *testing.T) {
	p := handWritten()
	node := p.Entries[1].Body
	source, start, end := p.SourceMarking(node)
	if source != p.Source() {
		t.Fatal("marking changed the printed source")
	}
	if got, want := source[start:end], (printer{}).expr(node); got != want {
		t.Fatalf("marked text %q, want %q", got, want)
	}
}

// A position whose type only the generator chose is not fixed: a let value, the
// record a field is read from, and a do step that is not the last.
func TestPositionsTheLanguageDoesNotFixAreNotFixed(t *testing.T) {
	value := lit(1)
	value.Want = chosen(IntT())
	let := mk(NLet, StrT(), value, str("s"))
	let.Bind = "v1"
	p := &Program{Entries: []*Entry{{Name: "e0", Type: StrT(), Body: let}}}
	flags := map[*Expr]bool{}
	for _, s := range collectSites(p) {
		flags[s.node()] = s.fixed()
	}
	if flags[value] {
		t.Error("a let value is fixed")
	}
	if !flags[let.Kids[1]] || !flags[let] {
		t.Error("the let body, and the let itself as an entry body, must be fixed")
	}
	field := withFieldRead().Entries[0].Body
	field.Kids[0].Want.Chosen = true
	q := &Program{Entries: []*Entry{{Name: "e0", Type: IntT(), Body: field}}}
	for _, s := range collectSites(q) {
		if s.node() == field.Kids[0] && s.fixed() {
			t.Error("the record a field is read from is fixed")
		}
	}
}

// An error raised under a handler does not reach the declared row, and the handler's
// own result does; the guarded effect of a catch is never an escape site.
func TestErrorsEscapeOnlyPastTheirHandler(t *testing.T) {
	p := handWritten()
	catch := p.Entries[1].Body
	got := map[*Expr]bool{}
	for _, s := range collectSites(p) {
		got[s.node()] = len(s.leaks(p.Tags)) > 0
	}
	if got[catch.Kids[0]] || !got[catch.Arms[0].Body] {
		t.Errorf("guarded effect escapes: %v; handler escapes: %v", got[catch.Kids[0]], got[catch.Arms[0].Body])
	}
}

// An edit Validate accepts proves nothing, so Mutate discards it and says so.
func TestMutateDiscardsAnEditValidateAccepts(t *testing.T) {
	harmless := Operator{Name: "harmless", edit: func(sites []site, p *Program, src *Source) *Expr {
		return sites[0].node()
	}, breaks: illTyped}
	if m, status := Mutate(handWritten(), harmless, NewSource(nil)); status != Discarded || m != nil {
		t.Fatalf("status %d, want Discarded", status)
	}
}

// Operators that need a construct the program lacks say so instead of editing.
func TestMutateReportsAMissingSite(t *testing.T) {
	p := &Program{Entries: []*Entry{{Name: "e0", Type: IntT(), Body: lit(1)}}}
	p.Main = []*Expr{observe(p.Entries[0], func() string { return "v" })}
	for _, name := range []string{"drop-arm", "missing-field", "dead-handler"} {
		if _, status := Mutate(p, operatorNamed(t, name), NewSource(nil)); status != NoSite {
			t.Errorf("%s: status %d, want NoSite", name, status)
		}
	}
}

// The checker rejects the mutants of a program written by hand, for each operator.
func TestCheckerRejectsMutantsOfAHandWrittenProgram(t *testing.T) {
	for _, op := range Operators {
		t.Run(op.Name, func(t *testing.T) {
			p := programFor(op.Name)
			m, status := Mutate(p, op, NewSource(nil))
			if status != Made {
				t.Fatalf("status %d", status)
			}
			if v := judge(m); v.Unparsed || !v.Rejected {
				t.Fatalf("checker verdict %+v for rule %q:\n%s", v, op.Rule, m.Program.Source())
			}
		})
	}
}

// operatorStats counts what happened to the mutants of one operator.
type operatorStats struct {
	Made, NoSite, Discarded, Rejected, Accepted, Blamed int
	// Effect counts the mutants edited at an effect in a program that declares more
	// than one error type: the cases that reach the multi-tag rules.
	Effect int
}

// mutationTable renders the counts, one row per operator.
func mutationTable(stats map[string]*operatorStats) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-16s %6s %6s %9s %9s %9s %7s %7s\n", "operator", "made", "nosite", "discarded", "rejected", "accepted", "blamed", "effect")
	for _, op := range Operators {
		s := stats[op.Name]
		fmt.Fprintf(&b, "%-16s %6d %6d %9d %9d %9d %7d %7d\n", op.Name, s.Made, s.NoSite, s.Discarded, s.Rejected, s.Accepted, s.Blamed, s.Effect)
	}
	return b.String()
}

// lemmaOperators names the operators that need a program with an accepted lemma.
var lemmaOperators = map[string]bool{"false-claim": true, "drop-requires": true}

// refinementOperators names the operators that need a program with a guarded function
// called under a narrowing condition.
var refinementOperators = map[string]bool{"weaken-guard": true, "widen-offset": true, "drop-conjunct": true, "drop-narrowing": true, "strengthen-requires": true}

// mutationSeeds is how many generated programs the table test mutates with the
// operators judged by Validate alone. A lemma operator needs a program with an accepted
// lemma, which about one program in eight holds at 512 bytes. A refinement operator needs
// a guarded call under a narrowing if, which the generator writes after the rest of the
// program. Both have their own count and input size.
const (
	mutationSeeds      = 60
	lemmaMutationSeeds = 150
)

// TestMutationTable mutates generated programs with every operator and prints the
// per-operator counts under -v. An accepted mutant is a finding about the checker,
// reported by FuzzMutantsRejected; here it is only counted, as is wrong blame.
func TestMutationTable(t *testing.T) {
	stats := map[string]*operatorStats{}
	var typing, deep []Operator
	for _, op := range Operators {
		stats[op.Name] = &operatorStats{}
		if lemmaOperators[op.Name] || refinementOperators[op.Name] {
			deep = append(deep, op)
		} else {
			typing = append(typing, op)
		}
	}
	tabulate(t, stats, typing, mutationSeeds, func(seed uint64) int { return 80 + int(seed%20)*12 })
	tabulate(t, stats, deep, lemmaMutationSeeds, func(uint64) int { return 512 })
	for _, op := range Operators {
		if s := stats[op.Name]; s.Made == 0 {
			t.Errorf("operator %s made no mutant", op.Name)
		}
	}
	t.Logf("\n%s", mutationTable(stats))
}

// tabulate applies each operator in ops to the programs of seeds 0..seeds-1, whose size
// in bytes is size(seed), and adds what happened to stats.
func tabulate(t *testing.T, stats map[string]*operatorStats, ops []Operator, seeds uint64, size func(uint64) int) {
	t.Helper()
	for seed := uint64(0); seed < seeds; seed++ {
		result, _, err := generateAccepted(seedBytes(seed, size(seed)))
		if err != nil {
			continue
		}
		for _, op := range ops {
			s := stats[op.Name]
			m, status := Mutate(result.Program, op, NewSource(seedBytes(seed+1000, 8)))
			switch status {
			case NoSite:
				s.NoSite++
				continue
			case Discarded:
				s.Discarded++
				continue
			}
			s.Made++
			if len(m.Program.Tags) > 1 && (m.Site.Want.Kind == KEff || m.Site.Tag == NCatch) {
				s.Effect++
			}
			v := judge(m)
			switch {
			case v.Unparsed:
				t.Fatalf("seed %d, %s: the mutant does not parse: %s\n%s", seed, op.Name, v.Detail, m.Program.Source())
			case v.Rejected:
				s.Rejected++
				if v.Blamed {
					s.Blamed++
				}
			default:
				s.Accepted++
			}
		}
	}
}

// judge reports acceptance: a program that is well typed, wrapped as a mutant, is
// not rejected. Without this the table's zero in "accepted" could mean a dead oracle.
func TestJudgeSeesAnAcceptedProgram(t *testing.T) {
	p := handWritten()
	if v := judge(&Mutant{Program: p, Site: p.Entries[0].Body}); v.Rejected || v.Unparsed {
		t.Fatalf("verdict %+v for a well-typed program", v)
	}
}

// A name bound to err(...) has a success type only its uses give. Positions the
// language ties to a use of it are not fixed, and every other position stays fixed;
// a name bound to ok(...) ties nothing.
func TestOpenNamesLoosenOnlyTheirOwnPositions(t *testing.T) {
	build := func(bound *Expr) (*Program, *Expr, *Expr) {
		tied, other := mk(NBoolLit, BoolT()), lit(7)
		cond := mk(NIf, BoolT(), mk(NBoolLit, BoolT()), mk(NVar, BoolT()).named("v1"), tied)
		result := EffT([]string{tag0}, BoolT())
		do := mk(NDo, result)
		do.Steps = []Step{
			{Bind: "v1", Expr: bound},
			{Expr: mk(NOk, result, cond)},
		}
		p := &Program{Tags: []string{tag0}, Entries: []*Entry{
			{Name: "e0", Type: result, Body: do},
			{Name: "e1", Type: IntT(), Body: other},
		}}
		return p, tied, other
	}
	fixedAfterTying := func(p *Program) map[*Expr]bool {
		tieOpenNames(p)
		fixed := map[*Expr]bool{}
		for _, s := range collectSites(p) {
			fixed[s.node()] = s.fixed()
		}
		return fixed
	}
	p, tied, other := build(mk(NFail, EffT([]string{tag0}, BoolT()), str("x")).named(tag0))
	got := fixedAfterTying(p)
	if got[tied] || !got[other] {
		t.Errorf("open name: tied branch fixed %v, unrelated entry fixed %v; want false, true", got[tied], got[other])
	}
	p, tied, _ = build(mk(NOk, EffT([]string{tag0}, BoolT()), mk(NBoolLit, BoolT())))
	if !fixedAfterTying(p)[tied] {
		t.Error("a name bound to ok(...) loosened a position")
	}
}

// The marks that SourceMarking wraps around a node never collide with text the
// program prints: a string literal holding the control bytes and the first
// private-use runes still gives the node's own span.
func TestSourceMarkingSurvivesMarkLookalikesInStrings(t *testing.T) {
	text := "\x01\x02"
	node := str(text)
	p := &Program{Entries: []*Entry{{Name: "e0", Type: StrT(), Body: node}}}
	source, start, end := p.SourceMarking(node)
	if source != p.Source() {
		t.Fatal("marking changed the printed source")
	}
	if got, want := source[start:end], (printer{}).expr(node); got != want {
		t.Fatalf("marked text %q, want %q", got, want)
	}
}
