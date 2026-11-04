package gen

import (
	"fmt"
	"slices"
)

// refined appends the refinement block: refined int types, guarded functions, and
// the drivers and entries that call them. It runs after everything else, so the
// bytes it reads are the ones the rest of the generator leaves, and a program without
// the block keeps the text it had before the block existed.
func (g *generator) refined() {
	if g.src.Pick(3) == 0 {
		return
	}
	g.fire("refined")
	for n := g.src.Pick(3); n > 0; n-- {
		g.p.Refined = append(g.p.Refined, g.refinedType())
	}
	for n := g.src.Pick(2) + 1; n > 0; n-- {
		g.p.Funcs = append(g.p.Funcs, g.guardedFunc(g.scalarResult()))
	}
	for n := g.src.Pick(2) + 1; n > 0; n-- {
		g.driverEntry(g.scalarResult())
	}
	// A record result puts an int parameter, often a refined one, in a record
	// literal's field, where it meets the field's declared type
	// (design.md#refined-types-are-nominal). It draws last, so the programs the
	// rest of the block writes keep their text.
	if g.src.Pick(2) == 0 {
		record := RecT(Field{Name: "a", Type: IntT()}, Field{Name: "b", Type: IntT()})
		g.p.Funcs = append(g.p.Funcs, g.guardedFunc(record))
		g.driverEntry(record)
	}
}

// scalarResult picks the result type of a function the block declares.
func (g *generator) scalarResult() Type {
	return []Type{IntT(), BoolT(), StrT()}[g.src.Pick(3)]
}

// driverEntry declares a driver with the given result, an entry that calls it on
// int expressions, and the line of main that prints the entry.
func (g *generator) driverEntry(result Type) {
	driver := g.driver(result)
	g.p.Funcs = append(g.p.Funcs, driver)
	call := mk(NCall, driver.Result).named(driver.Name)
	for range driver.Params {
		call.Kids = append(call.Kids, g.expr(IntT(), bodyDepth-2, scope{}))
	}
	e := &Entry{Name: fmt.Sprintf("e%d", len(g.p.Entries)), Type: driver.Result, Body: call}
	g.p.Entries = append(g.p.Entries, e)
	g.p.Main = append(g.p.Main, observe(e, g.fresh))
}

// refinedType declares `type Rn = int where n -> <bounds>`: one bound on n, or a range.
func (g *generator) refinedType() RefinedType {
	r := RefinedType{Name: fmt.Sprintf("R%d", len(g.p.Refined)), Bound: "n"}
	lo := int64(g.src.Pick(9)) - 4
	hi := lo + int64(g.src.Pick(8))
	n := intVar(r.Bound)
	switch g.src.Pick(5) {
	case 0:
		r.Pred = g.bound(r.Bound, "", hi)
	case 1:
		r.Pred = g.bound("", r.Bound, -lo)
	case 2:
		r.Pred = compare("<", n, intLit(hi))
	case 3:
		r.Pred = compare(">", n, intLit(lo))
	default:
		r.Pred = compare("and", g.bound("", r.Bound, -lo), g.bound(r.Bound, "", hi))
	}
	return r
}

// guardedFunc declares a function of two or three int parameters with a demand: a
// refined type on some parameters, a requires clause, or both. Its body is an
// ordinary expression, written with its own demands known.
func (g *generator) guardedFunc(result Type) *Func {
	f := &Func{Name: fmt.Sprintf("f%d", len(g.p.Funcs)), Result: result}
	for n := g.src.Pick(2) + 2; n > 0; n-- {
		p := Param{Name: fmt.Sprintf("p%d", len(f.Params)), Type: IntT()}
		if len(g.p.Refined) > 0 && g.src.Pick(3) == 0 {
			p.Refined = g.p.Refined[g.src.Pick(len(g.p.Refined))].Name
		}
		f.Params = append(f.Params, p)
	}
	clauses := g.src.Pick(3)
	if clauses == 0 && !f.guarded() {
		clauses = 1
	}
	for ; clauses > 0; clauses-- {
		x, y, bound := g.pairOf(paramNames(f))
		atom := g.compareBound(x, y, bound)
		next := atom
		if f.Requires != nil {
			next = compare("and", f.Requires, atom)
		}
		trial := *f
		trial.Requires = next
		if follows(g.p.ownFacts(&trial), ineq{}) {
			f.Requires = next
		}
	}
	env := scope{}
	for _, p := range f.Params {
		env = env.with(p.Name, p.inBody())
	}
	env.facts = g.p.ownFacts(f)
	g.budget = bodyBudget
	if f.Result.Kind == KRec {
		// The body is the literal itself, so its fields are where a parameter meets
		// the declared field type.
		f.Body = g.record(f.Result, bodyDepth, env)
		return f
	}
	f.Body = g.expr(f.Result, bodyDepth, env)
	return f
}

func paramNames(f *Func) []string {
	names := make([]string, len(f.Params))
	for i, p := range f.Params {
		names[i] = p.Name
	}
	return names
}

// pairOf picks the shape of one comparison over names: x - y <= bound with two
// variables, or one variable against a constant on either side.
func (g *generator) pairOf(names []string) (x, y string, bound int64) {
	bound = int64(g.src.Pick(9)) - 4
	a := names[g.src.Pick(len(names))]
	switch g.src.Pick(4) {
	case 0:
		return a, "", bound
	case 1:
		return "", a, bound
	}
	b := names[g.src.Pick(len(names))]
	if a == b {
		return a, "", bound
	}
	return a, b, bound
}

// driver declares a plain function of one to three int parameters. Its body is often
// a call of a guarded function made under a condition (narrowed), and otherwise any
// expression, which may make such a call somewhere inside.
func (g *generator) driver(result Type) *Func {
	f := &Func{Name: fmt.Sprintf("f%d", len(g.p.Funcs)), Result: result}
	env := scope{}
	for n := g.src.Pick(3) + 1; n > 0; n-- {
		p := Param{Name: fmt.Sprintf("p%d", len(f.Params)), Type: IntT()}
		f.Params = append(f.Params, p)
		env = env.with(p.Name, p.Type)
	}
	g.budget = bodyBudget
	if guards := g.guardsFor(f.Result); len(guards) > 0 && g.src.Pick(4) != 0 {
		f.Body = g.narrowed(guards[g.src.Pick(len(guards))], f.Result, bodyDepth-1, env)
		return f
	}
	f.Body = g.expr(f.Result, bodyDepth, env)
	return f
}

// guardsFor lists the guarded functions that return want.
func (g *generator) guardsFor(want Type) []*Func {
	var out []*Func
	for _, f := range g.p.Funcs {
		if f.guarded() && fits(f.Result, want) {
			out = append(out, f)
		}
	}
	return out
}

// narrowed builds a call of the guarded function f in the then-branch of an `if`
// whose condition establishes the demands of the call. The condition is built after
// the arguments are chosen, from the demands: each is met by a comparison equal to it,
// by one that is stricter (a smaller offset), or by two that share a variable. The
// else branch is any expression; it makes no call of its own that the condition
// would cover. When the facts in scope already give a demand, no condition is
// written for it.
func (g *generator) narrowed(f *Func, want Type, d int, env scope) *Expr {
	ints := env.intNames()
	mentioned := g.mentioned(f)
	call := mk(NCall, want).named(f.Name)
	for _, p := range f.Params {
		if mentioned[p.Name] {
			call.Kids = append(call.Kids, g.term(ints))
		} else {
			call.Kids = append(call.Kids, g.expr(IntT(), d-1, env))
		}
	}
	demands, err := demandsOf(g.p, f, call.Kids)
	if err != nil {
		return g.leaf(want, env)
	}
	facts := slices.Clone(env.facts)
	var conds []*Expr
	for _, demand := range demands {
		if follows(facts, demand) {
			continue
		}
		established := g.establish(demand, ints)
		for _, c := range established {
			atoms, _ := atomsOf(c, nil, false)
			facts = append(facts, atoms...)
		}
		conds = append(conds, established...)
	}
	if len(ints) > 0 && len(conds) > 0 && g.src.Pick(3) == 0 {
		x, y, bound := g.pairOf(ints)
		noise := g.compareBound(x, y, bound)
		atoms, _ := atomsOf(noise, nil, false)
		if follows(append(slices.Clone(facts), atoms...), ineq{}) {
			facts = append(facts, atoms...)
			conds = append(conds, noise)
		}
	}
	for _, demand := range demands {
		if !follows(facts, demand) {
			g.stats.Discarded++
			return g.leaf(want, env)
		}
	}
	if len(conds) == 0 {
		g.fire("call.known")
		return call
	}
	cond := conds[0]
	for _, c := range conds[1:] {
		cond = compare("and", cond, c)
	}
	g.fire("call.narrowed")
	return mk(NIf, want, cond, call, g.expr(want, d, env))
}

// mentioned lists the parameters of f that a demand reads.
func (g *generator) mentioned(f *Func) map[string]bool {
	out := map[string]bool{}
	for _, p := range f.Params {
		if p.Refined != "" {
			out[p.Name] = true
		}
	}
	if f.Requires != nil {
		f.Requires.Walk(func(e *Expr) {
			if e.Tag == NVar {
				out[e.Name] = true
			}
		})
	}
	return out
}

// term picks an int term of a demand's argument: a variable with an offset, or a
// literal.
func (g *generator) term(ints []string) *Expr {
	if len(ints) == 0 || g.src.Pick(6) == 0 {
		return intLit(int64(g.src.Pick(11)) - 5)
	}
	x := intVar(ints[g.src.Pick(len(ints))])
	switch g.src.Pick(3) {
	case 0:
		return offset(x, int64(g.src.Pick(7))-3)
	}
	return x
}

// establish writes comparisons whose conjunction entails the demand
// `pos - neg + k <= 0`, by the way the pick chooses: equal, stricter, or a chain
// through a third variable (or through the constant 0).
func (g *generator) establish(d ineq, ints []string) []*Expr {
	bound := -d.k
	method := g.src.Pick(3)
	if method == 2 {
		via := append([]string{""}, ints...)
		z := via[g.src.Pick(len(via))]
		// A chain through 0 needs both ends to be variables, or it is a single bound.
		if z != d.pos && z != d.neg && (z != "" || d.pos != "" && d.neg != "") {
			slack := int64(g.src.Pick(2))
			first := int64(g.src.Pick(7)) - 3
			return []*Expr{
				g.compareBound(d.pos, z, first),
				g.compareBound(z, d.neg, bound-slack-first),
			}
		}
		method = 1
	}
	if method == 1 {
		bound -= int64(g.src.Pick(3)) + 1
	}
	return []*Expr{g.compareBound(d.pos, d.neg, bound)}
}

// compareBound writes a comparison that says x - y <= bound, in a form picked from
// those the decided fragment names. An empty x or y stands for the constant 0.
func (g *generator) compareBound(x, y string, bound int64) *Expr {
	form := g.src.Pick(4)
	switch {
	case x != "" && y != "":
		switch form {
		case 0:
			return compare("<=", mk(NBin, IntT(), intVar(x), intVar(y)).named("-"), intLit(bound))
		case 1:
			return compare("<=", intVar(x), offset(intVar(y), bound))
		case 2:
			return compare(">=", offset(intVar(y), bound), intVar(x))
		}
		return compare("<", intVar(x), offset(intVar(y), bound+1))
	case x != "":
		switch form {
		case 0:
			return compare("<=", intVar(x), intLit(bound))
		case 1:
			return compare("<", intVar(x), intLit(bound+1))
		case 2:
			return compare(">=", intLit(bound), intVar(x))
		}
		return compare(">", intLit(bound+1), intVar(x))
	case y != "":
		switch form {
		case 0:
			return compare(">=", intVar(y), intLit(-bound))
		case 1:
			return compare(">", intVar(y), intLit(-bound-1))
		case 2:
			return compare("<=", intLit(-bound), intVar(y))
		}
		return compare("<", intLit(-bound-1), intVar(y))
	}
	// Neither side names a variable: the comparison is a constant, true when
	// 0 <= bound. It never comes from a demand that needed a condition.
	return compare("<=", intLit(0), intLit(bound))
}

// bound is compareBound in its first form, for a refined type's predicate.
func (g *generator) bound(x, y string, bound int64) *Expr {
	switch {
	case x != "" && y != "":
		return compare("<=", mk(NBin, IntT(), intVar(x), intVar(y)).named("-"), intLit(bound))
	case x != "":
		return compare("<=", intVar(x), intLit(bound))
	}
	return compare(">=", intVar(y), intLit(-bound))
}

func intVar(name string) *Expr { return mk(NVar, IntT()).named(name) }

func intLit(n int64) *Expr {
	e := mk(NIntLit, IntT())
	e.Int = n
	return e
}

// offset is e + c.
func offset(e *Expr, c int64) *Expr {
	switch {
	case c == 0:
		return e
	case c > 0:
		return mk(NBin, IntT(), e, intLit(c)).named("+")
	}
	return mk(NBin, IntT(), e, intLit(-c)).named("-")
}

// compare is the bool node `l op r`, for a comparison or `and`.
func compare(op string, l, r *Expr) *Expr { return mk(NBin, BoolT(), l, r).named(op) }
