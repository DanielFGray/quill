// Package gen generates well-typed Quill programs from fuzz input bytes. Each
// program comes with the output it must print, computed by a reference evaluator
// that reads the generator's own tree, so a test can compile the program, run it,
// and compare the two without trusting the compiler's type rules.
//
// The package has its own small type grammar and never imports the compiler's types,
// unifier, decider or checker: the generator and the checker must not share a
// mistake.
package gen

import (
	"fmt"
	"slices"
	"sort"
)

// Stats counts what one or more generations did, for the table a test prints.
type Stats struct {
	// Fired counts each rule the generator applied.
	Fired map[string]int
	// Discarded counts rules left out of a choice because nothing in scope fit them.
	Discarded int
	// Failures counts programs thrown away after generation: the evaluator
	// refused the program, or the tree did not validate.
	Failures int
}

// Merge adds o into s.
func (s *Stats) Merge(o *Stats) {
	if s.Fired == nil {
		s.Fired = map[string]int{}
	}
	for rule, n := range o.Fired {
		s.Fired[rule] += n
	}
	s.Discarded += o.Discarded
	s.Failures += o.Failures
}

// Table renders the counts, rules in name order.
func (s *Stats) Table() string {
	names := make([]string, 0, len(s.Fired))
	for name := range s.Fired {
		names = append(names, name)
	}
	sort.Strings(names)
	out := "rule fired\n"
	for _, name := range names {
		out += fmt.Sprintf("%-18s %d\n", name, s.Fired[name])
	}
	return out + fmt.Sprintf("discarded rule attempts %d\ngeneration failures %d\n", s.Discarded, s.Failures)
}

// Result is one generated program with the lines it must print.
type Result struct {
	Program  *Program
	Expected []string
}

// Generate builds a program from data. The error means the bytes gave a program that
// is not a usable test, which the fuzz target discards; stats are filled either way.
func Generate(data []byte) (*Result, *Stats, error) {
	g := &generator{src: NewSource(data), stats: &Stats{Fired: map[string]int{}}, p: &Program{}, unfoldableFuncs: map[string]bool{}}
	g.program()
	if err := g.p.Validate(); err != nil {
		g.stats.Failures++
		return nil, g.stats, fmt.Errorf("generated tree does not validate: %w", err)
	}
	expected, err := g.p.Evaluate()
	if err != nil {
		g.stats.Failures++
		return nil, g.stats, err
	}
	return &Result{Program: g.p, Expected: expected}, g.stats, nil
}

type generator struct {
	src   *Source
	stats *Stats
	p     *Program
	// budget counts the nodes left for the declaration being generated; when it
	// reaches zero every choice takes a known inhabitant.
	budget int
	names  int
	ctors  int
	// openArms lets an Effect match use a rest arm and an or-pattern of tags.
	openArms bool
	// unfoldable keeps a body to the fragment the lemma prover unfolds (design.md#lemmas
	// item 1): a function value stays an atom, so a body has no lambda, application or
	// partial application, and an undecided condition needs a case split the proof must
	// write, so an if tests an int name against a literal and a data match is left out.
	// unfoldableFuncs are the functions written in it, the only ones such a body may call.
	unfoldable      bool
	unfoldableFuncs map[string]bool
}

const (
	bodyBudget = 40
	bodyDepth  = 4
)

// program lays out the declarations: data types, then for each a show function and
// maybe a fold, then ordinary functions, then the entries, then main.
func (g *generator) program() {
	g.openArms = g.src.Pick(4) == 0
	for i := g.src.Pick(4); i >= 0; i-- {
		g.p.Tags = append(g.p.Tags, fmt.Sprintf("E%d", i))
	}
	g.p.Tags = tagSet(g.p.Tags...)
	g.dataTypes()
	g.declareServices()
	for _, d := range g.p.Datas {
		g.p.Funcs = append(g.p.Funcs, g.showFunc(d))
	}
	for _, d := range g.p.Datas {
		if recursiveCtor(d) >= 0 && g.src.Pick(3) != 0 {
			g.p.Funcs = append(g.p.Funcs, g.foldFunc(d, nil))
		}
	}
	for n := g.src.Pick(4); n > 0; n-- {
		g.p.Funcs = append(g.p.Funcs, g.plainFunc())
	}
	g.layers()
	for n := g.src.Pick(3) + 1; n > 0; n-- {
		g.p.Entries = append(g.p.Entries, g.entry())
	}
	for _, e := range g.p.Entries {
		g.p.Main = append(g.p.Main, observe(e, g.fresh))
	}
	g.wire()
	g.refined()
	g.lemmas()
}

func (g *generator) fresh() string {
	g.names++
	return fmt.Sprintf("v%d", g.names)
}

func (g *generator) fire(rule string) { g.stats.Fired[rule]++ }

// dataTypes declares zero, one or two types. The first is recursive and has a base
// constructor that needs no value of its own type, so every type has a known
// inhabitant. The second may hold the first.
func (g *generator) dataTypes() {
	count := g.src.Pick(3)
	for i := 0; i < count; i++ {
		d := Data{Name: fmt.Sprintf("D%d", i)}
		if i == 0 {
			g.fire("data.recursive")
			d.Ctors = g.recursiveCtors(d.Name)
		} else {
			g.fire("data.plain")
			for n := g.src.Pick(3) + 1; n > 0; n-- {
				d.Ctors = append(d.Ctors, g.ctor(d.Name, false))
			}
		}
		g.p.Datas = append(g.p.Datas, d)
	}
}

// recursiveCtors returns a base constructor at a random position and one or two
// constructors that carry a value of the type itself.
func (g *generator) recursiveCtors(self string) []Ctor {
	ctors := []Ctor{g.ctor(self, false)}
	for n := g.src.Pick(2) + 1; n > 0; n-- {
		c := g.ctor(self, true)
		at := g.src.Pick(len(ctors) + 1)
		ctors = append(ctors[:at], append([]Ctor{c}, ctors[at:]...)...)
	}
	return ctors
}

// ctor makes a constructor with up to two fields; recursive adds one field of the
// declaring type.
func (g *generator) ctor(self string, recursive bool) Ctor {
	c := Ctor{Name: fmt.Sprintf("K%d", g.ctors)}
	g.ctors++
	var types []Type
	for n := g.src.Pick(3); n > 0; n-- {
		types = append(types, g.simpleType(1))
	}
	if recursive {
		types = append(types, DataT(self))
	}
	for i, t := range types {
		c.Fields = append(c.Fields, Field{Name: string(rune('a' + i)), Type: t})
	}
	return c
}

// recursiveCtor returns the index of the first constructor with a field of the
// declaring type, or -1.
func recursiveCtor(d Data) int {
	for i, c := range d.Ctors {
		for _, f := range c.Fields {
			if f.Type.Kind == KData && f.Type.Name == d.Name {
				return i
			}
		}
	}
	return -1
}

// simpleType picks a type for a parameter, field or binding. Option 0 is int.
func (g *generator) simpleType(depth int) Type {
	options := []func() Type{
		func() Type { return IntT() },
		func() Type { return BoolT() },
		func() Type { return StrT() },
	}
	if depth > 0 {
		options = append(options, func() Type { return g.recordType(depth - 1) })
	}
	for _, d := range g.p.Datas {
		options = append(options, func() Type { return DataT(d.Name) })
	}
	return options[g.src.Pick(len(options))]()
}

func (g *generator) recordType(depth int) Type {
	var fields []Field
	for n := g.src.Pick(2) + 1; n > 0; n-- {
		fields = append(fields, Field{Name: string(rune('a' + len(fields))), Type: g.simpleType(depth)})
	}
	return RecT(fields...)
}

// effectType picks a type for an entry or a function result: an effect whose error
// row is any subset of the declared tags and whose requirement row is any subset of
// out and the declared services, the empty rows included. Out is kept three times in
// four, because a handler needs it.
func (g *generator) effectType() Type {
	reqs := g.someOf(g.p.requirable())
	if g.src.Pick(2) == 1 {
		reqs = append(reqs, "out")
	}
	return EffT(g.someOf(g.p.Tags), g.effectElem(reqs)).Needing(reqs...)
}

// effectElem picks the success type of an effect that needs reqs. Half the time, when
// reqs holds a service, it is the result of one of the service's members, so that
// calling the member can be the effect itself.
func (g *generator) effectElem(reqs []string) Type {
	var results []Type
	for _, s := range g.p.Services {
		if hasTag(reqs, s.Name) {
			for _, m := range s.Members {
				results = append(results, m.Result)
			}
		}
	}
	if len(results) > 0 && g.src.Pick(2) == 1 {
		return results[g.src.Pick(len(results))]
	}
	return g.simpleType(1)
}

// declareServices declares up to two services of one or two members. A member takes
// one or two simple values and returns one. Each service gets a default layer, a
// layer main provides, or both; when both exist the provided one wins, which is what
// makes a wrong choice of layer show in the output.
func (g *generator) declareServices() {
	for i := g.src.Pick(3); i > 0; i-- {
		s := &Service{Name: fmt.Sprintf("s%d", len(g.p.Services))}
		for j := g.src.Pick(2) + 1; j > 0; j-- {
			m := Member{Name: fmt.Sprintf("m%d", len(s.Members)), Result: g.simpleType(0)}
			for k := g.src.Pick(2) + 1; k > 0; k-- {
				m.Params = append(m.Params, Param{Name: fmt.Sprintf("p%d", len(m.Params)), Type: g.simpleType(0)})
			}
			s.Members = append(s.Members, m)
		}
		g.fire("service")
		g.p.Services = append(g.p.Services, s)
	}
}

// layers writes the bodies of every service's layers once the functions exist, so a
// body can call them. A body is a pure expression over the member's parameters.
func (g *generator) layers() {
	for _, s := range g.p.Services {
		mode := g.src.Pick(3)
		if mode != 1 {
			s.Default = g.layerBodies(s)
		}
		if mode != 0 {
			s.Provided = g.layerBodies(s)
		}
	}
}

func (g *generator) layerBodies(s *Service) []*Expr {
	bodies := make([]*Expr, len(s.Members))
	for i, m := range s.Members {
		env := scope{}
		for _, p := range m.Params {
			env = env.with(p.Name, p.Type)
		}
		g.budget = bodyBudget / 2
		bodies[i] = g.expr(m.Result, bodyDepth-1, env)
	}
	return bodies
}

func (g *generator) valueType() Type {
	if g.src.Pick(3) == 2 {
		return g.effectType()
	}
	return g.simpleType(1)
}

func (g *generator) plainFunc() *Func {
	f := &Func{Name: fmt.Sprintf("f%d", len(g.p.Funcs)), Result: g.valueType()}
	// A function may return a function, and may take one: a declared parameter or
	// result type is what lets a lambda written elsewhere pass the checker.
	if g.src.Pick(5) == 0 {
		f.Result = g.funType()
	}
	env := scope{}
	for n := g.src.Pick(2) + 1; n > 0; n-- {
		p := Param{Name: fmt.Sprintf("p%d", len(f.Params)), Type: g.simpleType(1)}
		if g.src.Pick(4) == 0 {
			p.Type = g.funType()
		}
		f.Params = append(f.Params, p)
		env = env.with(p.Name, p.Type)
	}
	g.budget = bodyBudget
	f.Body = g.expr(f.Result, bodyDepth, env)
	// A function that takes a function usually runs it, so the lambda a caller passes
	// is applied. An effect it returns must fit the function's own rows.
	for _, p := range f.Params {
		if p.Type.Kind == KFun && g.src.Pick(4) != 0 && (p.Type.Elem.Kind != KEff || f.Result.Kind == KEff && rowsFit(*p.Type.Elem, f.Result)) {
			g.fire("apply.param")
			f.Body = g.usingApplied(f.Result, bodyDepth, env, p.Name, p.Type)
			break
		}
	}
	return f
}

func (g *generator) entry() *Entry {
	e := &Entry{Name: fmt.Sprintf("e%d", len(g.p.Entries)), Type: g.valueType()}
	g.budget = bodyBudget
	// An entry is often a call of a function that takes a function, so the lambda it
	// passes runs in the observed output.
	var higher []*Func
	for _, f := range g.p.Funcs {
		if f.Result.Kind != KFun && slices.ContainsFunc(f.Params, func(p Param) bool { return p.Type.Kind == KFun }) {
			higher = append(higher, f)
		}
	}
	if len(higher) > 0 && g.src.Pick(2) == 0 {
		f := higher[g.src.Pick(len(higher))]
		g.fire("entry.higher")
		e.Type = f.Result
		call := mk(NCall, e.Type).named(f.Name)
		for _, p := range f.Params {
			call.Kids = append(call.Kids, g.expr(p.Type, bodyDepth, scope{}))
		}
		e.Body = call
		return e
	}
	e.Body = g.expr(e.Type, bodyDepth, scope{})
	return e
}

// foldFunc is a structurally recursive function over d, with the result type want or,
// when nil, one it draws. It matches its parameter
// and, in each arm, binds the result of calling itself on every field of type d
// before it builds its answer. The recursion is on a field of the argument, so it
// stops on any finite value.
func (g *generator) foldFunc(d Data, want *Type) *Func {
	g.fire("fold")
	var result Type
	if want != nil {
		result = *want
	} else {
		result = g.simpleType(0)
	}
	f := &Func{Name: fmt.Sprintf("f%d", len(g.p.Funcs)), Params: []Param{{Name: "p0", Type: DataT(d.Name)}}, Result: result}
	g.budget = bodyBudget
	match := mk(NMatch, result, mk(NVar, DataT(d.Name)).named("p0"))
	for _, c := range d.Ctors {
		arm, env := g.armFor(c, scope{}.with("p0", DataT(d.Name)))
		var lets []string
		var calls []*Expr
		for i, field := range c.Fields {
			if field.Type.Kind == KData && field.Type.Name == d.Name {
				name := g.fresh()
				lets = append(lets, name)
				calls = append(calls, mk(NCall, result, mk(NVar, field.Type).named(arm.Vars[i])).named(f.Name))
				env = env.with(name, result)
			}
		}
		body := g.expr(result, bodyDepth-1, env)
		for i := len(lets) - 1; i >= 0; i-- {
			body = mkLet(result, lets[i], calls[i], body)
		}
		arm.Body = body
		match.Arms = append(match.Arms, arm)
	}
	f.Body = match
	return f
}

// armFor makes the arm skeleton for c, with a fresh variable per field, and the
// scope that sees them.
func (g *generator) armFor(c Ctor, env scope) (Arm, scope) {
	arm := Arm{Ctor: c.Name}
	for _, field := range c.Fields {
		name := g.fresh()
		arm.Fields = append(arm.Fields, field.Name)
		arm.Vars = append(arm.Vars, name)
		env = env.with(name, field.Type)
	}
	return arm, env
}

// mk makes a node whose type and obligation are both t.
func mk(tag Tag, t Type, kids ...*Expr) *Expr {
	return &Expr{Tag: tag, Type: t, Want: t, Kids: kids}
}

// mkLet makes `let name = value in body`. The language ties a let value to nothing but
// the uses of name, so the value's obligation is the generator's pick, never fixed.
func mkLet(want Type, name string, value, body *Expr) *Expr {
	value.Want = chosen(value.Want)
	let := mk(NLet, want, value, body)
	let.Bind = name
	return let
}

func (e *Expr) named(name string) *Expr {
	e.Name = name
	return e
}
