package gen

import "strings"

// glyphs are the characters of a generated string: letters, a space, and the
// characters the printer must escape or the lexer may mishandle.
var glyphs = []string{"a", "b", " ", "\"", "\\", "\n", "\t", "é"}

// rule is one way to build an expression of the wanted type. Each rule list starts
// with the leaf, so a choice of 0 always ends the recursion.
type rule struct {
	name  string
	build func() *Expr
}

// expr generates an expression of type want. depth bounds the nesting, and the
// declaration's node budget bounds its size: at the edge of either the expression is
// a known inhabitant or a variable in scope.
func (g *generator) expr(want Type, depth int, env scope) *Expr {
	e := g.build(want, depth, env)
	if want.Chosen {
		// A rule may build its node from a fresh type, which drops the mark.
		e.Want = chosen(e.Want)
	}
	return e
}

func (g *generator) build(want Type, depth int, env scope) *Expr {
	g.budget--
	if depth <= 0 || g.budget <= 0 {
		g.fire("leaf")
		return g.leaf(want, env)
	}
	rules := g.rules(want, depth-1, env)
	picked := rules[g.src.Pick(len(rules))]
	g.fire(picked.name)
	return picked.build()
}

// leaf builds an expression with no sub-expression of its own kind: a variable of
// the wanted type when one is in scope and the choice takes it, else a value built
// from literals. Every type has such a value (design: each declaration has a known
// inhabitant), which is what lets the generator stop at any point.
func (g *generator) leaf(want Type, env scope) *Expr {
	vars := env.ofType(want)
	if k := g.src.Pick(1 + len(vars)); k > 0 {
		return mk(NVar, want).named(vars[k-1])
	}
	switch want.Kind {
	case KInt:
		e := mk(NIntLit, want)
		e.Int = int64(g.src.Pick(21)) - 10
		return e
	case KBool:
		e := mk(NBoolLit, want)
		e.Bool = g.src.Pick(2) == 1
		return e
	case KStr:
		e := mk(NStrLit, want)
		e.Str = g.text()
		return e
	case KRec:
		e := mk(NRec, want)
		for _, f := range want.Fields {
			e.Names = append(e.Names, f.Name)
			e.Kids = append(e.Kids, g.leaf(f.Type, env))
		}
		return e
	case KData:
		data, _ := g.p.DataNamed(want.Name)
		var bases []Ctor
		for _, c := range data.Ctors {
			if !hasSelf(c, data.Name) {
				bases = append(bases, c)
			}
		}
		c := bases[g.src.Pick(len(bases))]
		e := mk(NCtor, want).named(c.Name)
		for _, f := range c.Fields {
			e.Names = append(e.Names, f.Name)
			e.Kids = append(e.Kids, g.leaf(f.Type, env))
		}
		return e
	case KEff:
		return mk(NOk, want, g.leaf(*want.Elem, env))
	}
	panic("gen: no leaf for " + want.String())
}

func hasSelf(c Ctor, data string) bool {
	for _, f := range c.Fields {
		if f.Type.Kind == KData && f.Type.Name == data {
			return true
		}
	}
	return false
}

func (g *generator) text() string {
	var b strings.Builder
	for n := g.src.Pick(4); n > 0; n-- {
		b.WriteString(glyphs[g.src.Pick(len(glyphs))])
	}
	return b.String()
}

// rules lists the rules whose result type is want and whose needs the scope meets.
// A rule that needs something absent is counted as discarded and left out.
func (g *generator) rules(want Type, d int, env scope) []rule {
	rs := []rule{{"leaf", func() *Expr { return g.leaf(want, env) }}}
	add := func(applicable bool, name string, build func() *Expr) {
		if applicable {
			rs = append(rs, rule{name, build})
		} else {
			g.stats.Discarded++
		}
	}
	// special weights a rule for the wanted type twice, so the operators of a type are
	// chosen about as often as the rules every type shares.
	special := func(applicable bool, name string, build func() *Expr) {
		add(applicable, name, build)
		add(applicable, name, build)
	}
	sub := func(t Type) *Expr { return g.expr(t, d, env) }
	switch want.Kind {
	case KInt:
		special(true, "int.arith", func() *Expr {
			op := []string{"+", "-", "*"}[g.src.Pick(3)]
			return mk(NBin, want, sub(IntT()), sub(IntT())).named(op)
		})
		special(true, "int.neg", func() *Expr { return mk(NNeg, want, sub(IntT())) })
	case KBool:
		special(true, "bool.compare", func() *Expr {
			op := []string{"<", "<=", ">", ">=", "==", "!="}[g.src.Pick(6)]
			return mk(NBin, want, sub(IntT()), sub(IntT())).named(op)
		})
		special(true, "bool.equal", func() *Expr {
			operand := []Type{IntT(), StrT(), BoolT()}[g.src.Pick(3)]
			op := []string{"==", "!="}[g.src.Pick(2)]
			return mk(NBin, want, sub(operand), sub(operand)).named(op)
		})
		special(true, "bool.logic", func() *Expr {
			op := []string{"and", "or"}[g.src.Pick(2)]
			return mk(NBin, want, sub(BoolT()), sub(BoolT())).named(op)
		})
		special(true, "bool.not", func() *Expr { return mk(NNot, want, sub(BoolT())) })
	case KStr:
		special(true, "str.concat", func() *Expr { return mk(NBin, want, sub(StrT()), sub(StrT())).named("++") })
	case KRec:
		special(true, "rec.literal", func() *Expr { return g.record(want, d, env) })
	case KData:
		special(true, "data.ctor", func() *Expr { return g.construct(want, d, env) })
	case KEff:
		special(true, "eff.ok", func() *Expr { return mk(NOk, want, sub(*want.Elem)) })
		special(want.Err != "", "eff.fail", func() *Expr { return mk(NFail, want, sub(StrT())).named(ErrTag) })
		special(true, "eff.do", func() *Expr { return g.do(want, d, env, nil) })
		special(true, "eff.catch", func() *Expr {
			inner := g.raising(EffT(ErrTag, *want.Elem), d, env)
			w := g.fresh()
			e := mk(NCatch, want, inner, g.expr(want, d, env.with(w, StrT()))).named(ErrTag)
			e.Bind = w
			return e
		})
	}
	vars := env.ofType(want)
	add(len(vars) > 0, "var", func() *Expr { return mk(NVar, want).named(vars[g.src.Pick(len(vars))]) })
	add(true, "if", func() *Expr { return mk(NIf, want, sub(BoolT()), sub(want), sub(want)) })
	add(true, "match.bool", func() *Expr { return mk(NMatchBool, want, sub(BoolT()), sub(want), sub(want)) })
	add(true, "let", func() *Expr { return g.let(want, d, env) })
	add(want.Kind != KEff, "field", func() *Expr { return g.field(want, d, env) })
	add(len(g.p.Datas) > 0, "match.data", func() *Expr { return g.matchData(want, d, env) })
	var callees []*Func
	for _, f := range g.p.Funcs {
		if Equal(f.Result, want) {
			callees = append(callees, f)
		}
	}
	add(len(callees) > 0, "call", func() *Expr {
		f := callees[g.src.Pick(len(callees))]
		e := mk(NCall, want).named(f.Name)
		for _, p := range f.Params {
			e.Kids = append(e.Kids, sub(p.Type))
		}
		return e
	})
	return rs
}

// record builds a record literal, writing its fields from a rotated starting point
// so a literal's field order is not always the type's.
func (g *generator) record(want Type, d int, env scope) *Expr {
	e := mk(NRec, want)
	start := g.src.Pick(len(want.Fields))
	for i := range want.Fields {
		f := want.Fields[(start+i)%len(want.Fields)]
		e.Names = append(e.Names, f.Name)
		e.Kids = append(e.Kids, g.expr(f.Type, d, env))
	}
	return e
}

func (g *generator) construct(want Type, d int, env scope) *Expr {
	data, _ := g.p.DataNamed(want.Name)
	c := data.Ctors[g.src.Pick(len(data.Ctors))]
	e := mk(NCtor, want).named(c.Name)
	for _, f := range c.Fields {
		e.Names = append(e.Names, f.Name)
		e.Kids = append(e.Kids, g.expr(f.Type, d, env))
	}
	return e
}

// raising builds an effect of type want (which may fail) whose error row has the
// error in it, so a handler for that error is one the checker accepts (see raises).
func (g *generator) raising(want Type, d int, env scope) *Expr {
	fail := func() *Expr { return mk(NFail, want, g.expr(StrT(), d-1, env)).named(ErrTag) }
	if d <= 0 || g.budget <= 0 {
		g.fire("raise.fail")
		return fail()
	}
	var callees []*Func
	for _, f := range g.p.Funcs {
		if Equal(f.Result, want) {
			callees = append(callees, f)
		}
	}
	rules := []rule{
		{"raise.fail", fail},
		{"raise.do", func() *Expr {
			return g.do(want, d-1, env, func(inner scope) *Expr { return g.raising(want, d-1, inner) })
		}},
		{"raise.if", func() *Expr {
			return mk(NIf, want, g.expr(BoolT(), d-1, env), g.raising(want, d-1, env), g.expr(want, d-1, env))
		}},
		{"raise.catch", func() *Expr {
			inner := g.raising(EffT(ErrTag, *want.Elem), d-1, env)
			w := g.fresh()
			e := mk(NCatch, want, inner, g.raising(want, d-1, env.with(w, StrT()))).named(ErrTag)
			e.Bind = w
			return e
		}},
	}
	if len(callees) > 0 {
		rules = append(rules, rule{"raise.call", func() *Expr {
			f := callees[g.src.Pick(len(callees))]
			e := mk(NCall, want).named(f.Name)
			for _, p := range f.Params {
				e.Kids = append(e.Kids, g.expr(p.Type, d-1, env))
			}
			return e
		}})
	}
	picked := rules[g.src.Pick(len(rules))]
	g.fire(picked.name)
	return picked.build()
}

// do builds a do block. Every step but the last may fail only with the block's own
// error and binds its result; the last step has the block's type, so a block that
// may fail has a step that can.
func (g *generator) do(want Type, d int, env scope, last func(scope) *Expr) *Expr {
	e := mk(NDo, want)
	for n := g.src.Pick(3); n > 0; n-- {
		err := ""
		if want.Err != "" && g.src.Pick(2) == 1 {
			err = want.Err
		}
		bound := EffT(err, chosen(g.simpleType(0)))
		step := g.expr(bound, d, env)
		name := g.fresh()
		env = env.with(name, *bound.Elem)
		e.Steps = append(e.Steps, Step{Bind: name, Expr: step})
	}
	var final *Expr
	if last != nil {
		final = last(env)
	} else {
		final = g.expr(want, d, env)
	}
	e.Steps = append(e.Steps, Step{Expr: final})
	return e
}

func (g *generator) let(want Type, d int, env scope) *Expr {
	bound := chosen(g.simpleType(1))
	value := g.expr(bound, d, env)
	name := g.fresh()
	return mkLet(want, name, value, g.expr(want, d, env.with(name, bound)))
}

// field reads a field out of a record that holds a value of the wanted type.
func (g *generator) field(want Type, d int, env scope) *Expr {
	name := string(rune('a' + g.src.Pick(3)))
	fields := []Field{{Name: name, Type: want}}
	if g.src.Pick(2) == 1 {
		other := string(rune('a' + (int(name[0]-'a')+1)%3))
		fields = append(fields, Field{Name: other, Type: chosen(g.simpleType(0))})
	}
	// The read field is fixed by the read; the record around it is the generator's pick.
	record := RecT(fields...)
	record.Chosen = true
	return mk(NField, want, g.expr(record, d, env)).named(name)
}

func (g *generator) matchData(want Type, d int, env scope) *Expr {
	data := g.p.Datas[g.src.Pick(len(g.p.Datas))]
	e := mk(NMatch, want, g.expr(DataT(data.Name), d, env))
	for _, c := range data.Ctors {
		arm, inner := g.armFor(c, env)
		arm.Body = g.expr(want, d, inner)
		e.Arms = append(e.Arms, arm)
	}
	return e
}

// inhabitant is the smallest expression of type t: zero, false, the empty string, a
// record of those, a base constructor over those, or ok of one. The shrinker uses
// it as the replacement for any subtree. It returns nil
// for a type with no inhabitant in the tree grammar.
func inhabitant(p *Program, t Type) *Expr {
	switch t.Kind {
	case KInt:
		return mk(NIntLit, t)
	case KBool:
		return mk(NBoolLit, t)
	case KStr:
		return mk(NStrLit, t)
	case KRec:
		e := mk(NRec, t)
		for _, f := range t.Fields {
			e.Names = append(e.Names, f.Name)
			e.Kids = append(e.Kids, inhabitant(p, f.Type))
		}
		return e
	case KData:
		data, _ := p.DataNamed(t.Name)
		for _, c := range data.Ctors {
			if !hasSelf(c, data.Name) {
				e := mk(NCtor, t).named(c.Name)
				for _, f := range c.Fields {
					e.Names = append(e.Names, f.Name)
					e.Kids = append(e.Kids, inhabitant(p, f.Type))
				}
				return e
			}
		}
	case KEff:
		if t.Elem.Kind == KUnit {
			// Unit has no literal in the tree; the only unit effect that cannot fail
			// is a print.
			if t.Err == "" {
				return printText("")
			}
			return nil
		}
		if elem := inhabitant(p, *t.Elem); elem != nil {
			return mk(NOk, t, elem)
		}
	}
	return nil
}
