package gen

import (
	"slices"
	"testing"
)

// The error tags of hand-written programs.
const (
	tag0 = "E0"
	tag1 = "E1"
	tag2 = "E2"
)

// Tree builders for hand-written programs. They set Type and Want the way the
// generator does, so Validate holds them to the same rules.

func lit(n int64) *Expr                       { e := mk(NIntLit, IntT()); e.Int = n; return e }
func str(s string) *Expr                      { e := mk(NStrLit, StrT()); e.Str = s; return e }
func ref(name string, t Type) *Expr           { return mk(NVar, t).named(name) }
func bin(op string, t Type, l, r *Expr) *Expr { return mk(NBin, t, l, r).named(op) }

// handWritten is a program whose output is known by reading it: a function, a
// pure value, an effect that fails and is caught, an effect that fails and is
// reported, and a recursive data value.
//
//	f0 = p0 -> p0 * 2 + 1                       e0 = f0(3)                  prints 7
//	e1 = match err(E0 { why: "x" }) { E0 { why: w } -> ok(w ++ "!") }       prints x!
//	e2 = err(E0 { why: "y" })                                               prints failed, E0, y
//	e3 = K1 { a: 1, b: K0 }                                                 prints K1, 1, K0
func handWritten() *Program {
	p := &Program{Tags: []string{tag0}, Datas: []Data{{Name: "D0", Ctors: []Ctor{
		{Name: "K0"},
		{Name: "K1", Fields: []Field{{Name: "a", Type: IntT()}, {Name: "b", Type: DataT("D0")}}},
	}}}}
	g := &generator{src: NewSource(nil), stats: &Stats{Fired: map[string]int{}}, p: p}
	p.Funcs = append(p.Funcs, g.showFunc(p.Datas[0]))
	p.Funcs = append(p.Funcs, &Func{
		Name: "f0", Params: []Param{{Name: "p0", Type: IntT()}}, Result: IntT(),
		Body: bin("+", IntT(), bin("*", IntT(), ref("p0", IntT()), lit(2)), lit(1)),
	})
	never, failing := EffT(nil, StrT()), EffT([]string{tag0}, StrT())
	catch := mk(NCatch, never, mk(NFail, failing, str("x")).named(tag0))
	catch.Arms = []Arm{tagArm([]string{tag0}, "w", mk(NOk, never, bin("++", StrT(), ref("w", StrT()), str("!"))))}
	k0 := mk(NCtor, DataT("D0")).named("K0")
	k1 := mk(NCtor, DataT("D0"), lit(1), k0).named("K1")
	k1.Names = []string{"a", "b"}
	p.Entries = []*Entry{
		{Name: "e0", Type: IntT(), Body: mk(NCall, IntT(), lit(3)).named("f0")},
		{Name: "e1", Type: never, Body: catch},
		{Name: "e2", Type: EffT([]string{tag0}, IntT()), Body: mk(NFail, EffT([]string{tag0}, IntT()), str("y")).named(tag0)},
		{Name: "e3", Type: DataT("D0"), Body: k1},
	}
	for _, e := range p.Entries {
		p.Main = append(p.Main, observe(e, g.fresh))
	}
	return p
}

func TestEvaluatorOnAHandWrittenTree(t *testing.T) {
	p := handWritten()
	if err := p.Validate(); err != nil {
		t.Fatalf("hand-written tree does not validate: %v", err)
	}
	got, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"i 7", "s x!", "s failed", "s E0", "s y", "s K1", "i 1", "s K0"}
	if !slices.Equal(got, want) {
		t.Fatalf("evaluated lines %q, want %q", got, want)
	}
}

// The evaluator refuses a program whose ints leave the range JavaScript numbers hold
// exactly, instead of printing a number the compiled program would round.
func TestEvaluatorRefusesIntsOutOfRange(t *testing.T) {
	big := bin("*", IntT(), lit(1<<30), lit(1<<30))
	p := &Program{Entries: []*Entry{{Name: "e0", Type: IntT(), Body: big}}}
	p.Main = []*Expr{observe(p.Entries[0], func() string { return "v" })}
	if _, err := p.Evaluate(); err != ErrRange {
		t.Fatalf("evaluating 2^60: err = %v, want ErrRange", err)
	}
}

// Validate must reject the edits a careless shrinker could make.
func TestValidateRejectsBrokenTrees(t *testing.T) {
	cases := map[string]func(*Program){
		"a handler for an effect that cannot fail": func(p *Program) {
			catch := p.Entries[1].Body
			catch.Kids[0] = mk(NOk, EffT([]string{tag0}, StrT()), str("x"))
		},
		"a constructor field naming a data type that is not declared": func(p *Program) {
			p.Datas[0].Ctors[0].Fields = append(p.Datas[0].Ctors[0].Fields, Field{Name: "z", Type: DataT("Gone")})
		},
		"a data type declared twice": func(p *Program) { p.Datas = append(p.Datas, p.Datas[0]) },
		"an entry of the wrong type": func(p *Program) { p.Entries[0].Body = str("no") },
		"an unbound name":            func(p *Program) { p.Funcs[1].Body = ref("missing", IntT()) },
		"a call before its declaration": func(p *Program) {
			caller := &Func{Name: "f1", Result: IntT(), Body: mk(NCall, IntT(), lit(1)).named("f0"), Params: []Param{{Name: "p0", Type: IntT()}}}
			p.Funcs = append([]*Func{p.Funcs[0], caller}, p.Funcs[1:]...)
		},
		"a self call on a value that is not a field": func(p *Program) {
			p.Funcs[1].Body = mk(NCall, IntT(), lit(1)).named("f0")
		},
	}
	for name, edit := range cases {
		p := handWritten()
		edit(p)
		if err := p.Validate(); err == nil {
			t.Errorf("%s: Validate accepted the tree", name)
		}
	}
}
