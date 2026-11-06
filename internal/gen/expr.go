package gen

import (
	"slices"
	"strings"
)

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
	case KFun:
		return g.lambda(want, env, func(inner scope, result Type) *Expr { return g.leaf(result, inner) })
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
		special(len(want.Errs) > 0, "eff.fail", func() *Expr {
			return mk(NFail, want, sub(StrT())).named(want.Errs[g.src.Pick(len(want.Errs))])
		})
		special(true, "eff.do", func() *Expr { return g.do(want, d, env, nil) })
		// A handler prints the value at its boundary, which needs out.
		special(hasTag(want.Reqs, "out"), "eff.catch", func() *Expr { return g.catch(want, d, env, nil) })
		members := g.membersReturning(*want.Elem, want.Reqs)
		special(len(members) > 0, "eff.service", func() *Expr {
			m := members[g.src.Pick(len(members))]
			e := mk(NSvc, want).named(m.service.Name)
			e.Bind = m.Name
			for _, p := range m.Params {
				e.Kids = append(e.Kids, sub(p.Type))
			}
			return e
		})
	case KFun:
		special(true, "lambda", func() *Expr {
			return g.lambda(want, env, func(inner scope, result Type) *Expr { return g.expr(result, d, inner) })
		})
		captured := g.captures(want)
		special(len(captured) > 0, "capture", func() *Expr { return g.capture(captured[g.src.Pick(len(captured))], d, env) })
	}
	vars := env.ofType(want)
	add(len(vars) > 0, "var", func() *Expr { return mk(NVar, want).named(vars[g.src.Pick(len(vars))]) })
	add(!g.unfoldable || len(env.intNames()) > 0, "if", func() *Expr {
		// The then-branch is written knowing what the condition says. Unfolding decides a
		// condition only from the facts it holds, so an unfoldable body compares an int name
		// with a literal (design.md#lemmas item 1).
		cond := sub(BoolT())
		if g.unfoldable {
			names := env.intNames()
			cond = compare([]string{"<=", ">=", "=="}[g.src.Pick(3)], intVar(names[g.src.Pick(len(names))]), intLit(int64(g.src.Pick(11))-5))
		}
		return mk(NIf, want, cond, g.expr(want, d, env.assuming(cond)), sub(want))
	})
	add(!g.unfoldable, "match.bool", func() *Expr { return mk(NMatchBool, want, sub(BoolT()), sub(want), sub(want)) })
	add(true, "let", func() *Expr { return g.let(want, d, env) })
	add(!g.unfoldable, "let.fun", func() *Expr { return g.letFun(want, d, env) })
	// The checker infers the row of a record field that holds a function, so the
	// field rule builds only a pure function.
	add(want.Kind != KEff && (want.Kind != KFun || want.pure()), "field", func() *Expr { return g.field(want, d, env) })
	heads := g.applicable(want, env)
	special(len(heads) > 0 && !g.unfoldable, "apply", func() *Expr { return g.apply(heads[g.src.Pick(len(heads))], want, d, env) })
	// A lambda applied where it is written has no declared type, so its result is pure.
	add(want.Kind != KEff && !g.unfoldable, "apply.lambda", func() *Expr {
		head := g.lambda(chosen(FunT(g.argTypes(), want)), env, func(inner scope, result Type) *Expr { return g.expr(result, d, inner) })
		return g.applyTo(head, d, env)
	})
	add(len(g.p.Datas) > 0 && !g.unfoldable, "match.data", func() *Expr { return g.matchData(want, d, env) })
	var callees []*Func
	for _, f := range g.p.Funcs {
		if fits(f.Result, want) && !f.guarded() && (!g.unfoldable || g.unfoldableFuncs[f.Name]) {
			callees = append(callees, f)
		}
	}
	// Calls are the way a declaration's requirement row reaches its callers, so an
	// effect that can call weights the rule up.
	call := add
	if want.Kind == KEff {
		call = special
	}
	call(len(callees) > 0, "call", func() *Expr {
		f := callees[g.src.Pick(len(callees))]
		e := mk(NCall, want).named(f.Name)
		for _, p := range f.Params {
			e.Kids = append(e.Kids, sub(p.Type))
		}
		return e
	})
	// A function that takes a function is where a lambda written as an argument
	// meets a declared type, so those calls are weighted up.
	var higher []*Func
	for _, f := range callees {
		if slices.ContainsFunc(f.Params, func(p Param) bool { return p.Type.Kind == KFun }) {
			higher = append(higher, f)
		}
	}
	special(len(higher) > 0, "call.higher", func() *Expr {
		f := higher[g.src.Pick(len(higher))]
		e := mk(NCall, want).named(f.Name)
		for _, p := range f.Params {
			e.Kids = append(e.Kids, sub(p.Type))
		}
		return e
	})
	guards := g.guardsFor(want)
	special(len(guards) > 0 && !g.unfoldable && len(env.intNames()) > 0, "call.guarded", func() *Expr { return g.narrowed(guards[g.src.Pick(len(guards))], want, d, env) })
	return rs
}

// lambda builds a function value of type want: a fresh name for each parameter, and
// the body body makes in a scope that holds them and every name in env, so the body
// captures outer names. The body starts with no facts: a function value may run where
// the facts of its enclosing scope do not hold (scope.forgetting), as Validate reads it.
func (g *generator) lambda(want Type, env scope, body func(scope, Type) *Expr) *Expr {
	e := mk(NLam, want)
	inner := env.forgetting()
	for _, arg := range want.Args {
		name := g.fresh()
		e.Names = append(e.Names, name)
		inner = inner.with(name, arg)
	}
	e.Kids = []*Expr{body(inner, *want.Elem)}
	return e
}

// capture is a candidate partial application: the top-level function and the
// parameter its `_` stands for.
type capture struct {
	fn   *Func
	hole int
}

// captures lists the partial applications whose type is want. With a nil want it
// lists them all.
func (g *generator) captures(want Type) []capture {
	var out []capture
	for _, f := range g.p.Funcs {
		if len(f.Params) < 2 || f.guarded() {
			continue
		}
		for hole, p := range f.Params {
			if want.Kind == KFun && !Equal(FunT([]Type{p.Type}, f.Result), want) {
				continue
			}
			out = append(out, capture{f, hole})
		}
	}
	return out
}

func (c capture) typ() Type { return FunT([]Type{c.fn.Params[c.hole].Type}, c.fn.Result) }

// capture builds `f(a, _, b)`: the arguments are evaluated where it is written.
func (g *generator) capture(c capture, d int, env scope) *Expr {
	e := mk(NCapture, c.typ()).named(c.fn.Name)
	e.Int = int64(c.hole)
	for i, p := range c.fn.Params {
		if i != c.hole {
			e.Kids = append(e.Kids, g.expr(p.Type, d, env))
		}
	}
	return e
}

// argTypes picks the parameter types of a function value written in place.
func (g *generator) argTypes() []Type {
	types := make([]Type, g.src.Pick(2)+1)
	for i := range types {
		types[i] = g.simpleType(0)
	}
	return types
}

// funType picks a function type for a declaration: a parameter or a result. Its
// result may be an effect with its own rows, because the declaration states them.
func (g *generator) funType() Type {
	result := g.simpleType(1)
	if g.src.Pick(3) == 0 {
		result = g.effectType()
	}
	return FunT(g.argTypes(), result)
}

// applicable lists the function values an application can run to produce want: a
// name in scope, or a declared function that returns a function. An effect result
// needs a type a declaration states, so a let-bound function is not listed for one.
func (g *generator) applicable(want Type, env scope) []*Expr {
	var heads []*Expr
	for _, b := range env.names {
		if b.typ.Kind == KFun && fits(*b.typ.Elem, want) {
			if t, _ := env.lookup(b.name); Equal(t, b.typ) {
				heads = append(heads, mk(NVar, b.typ).named(b.name))
			}
		}
	}
	for _, f := range g.p.Funcs {
		if f.Result.Kind == KFun && fits(*f.Result.Elem, want) {
			heads = append(heads, mk(NCall, f.Result).named(f.Name))
		}
	}
	return heads
}

// apply runs head, a name or a call that returns a function, on arguments it
// generates. A call head gets its own arguments first.
func (g *generator) apply(head *Expr, want Type, d int, env scope) *Expr {
	if head.Tag == NCall {
		for _, f := range g.p.Funcs {
			if f.Name == head.Name {
				for _, p := range f.Params {
					head.Kids = append(head.Kids, g.expr(p.Type, d, env))
				}
			}
		}
	}
	e := g.applyTo(head, d, env)
	e.Type, e.Want = want, want
	return e
}

// applyTo applies head to arguments of the types its function type lists.
func (g *generator) applyTo(head *Expr, d int, env scope) *Expr {
	e := mk(NApply, *head.Type.Elem, head)
	for _, arg := range head.Type.Args {
		e.Kids = append(e.Kids, g.expr(arg, d, env))
	}
	return e
}

// letFun binds a function value and applies it at once. The checker types a
// let-bound lambda from its uses, so the application is what fixes the parameter
// types; the result is bound and in scope, or, for a function that returns an effect,
// run as the first step of a block. The function is either a lambda-like value of a
// pure type or a partial application of a declared function.
func (g *generator) letFun(want Type, d int, env scope) *Expr {
	var ft Type
	var value *Expr
	if cs := g.captures(Type{}); len(cs) > 0 && g.src.Pick(2) == 0 {
		c := cs[g.src.Pick(len(cs))]
		ft = chosen(c.typ())
		if ft.Elem.Kind == KEff && !(want.Kind == KEff && rowsFit(*ft.Elem, want)) {
			return g.expr(want, d-1, env)
		}
		value = g.capture(c, d, env)
	} else {
		ft = chosen(FunT(g.argTypes(), g.simpleType(1)))
		value = g.expr(ft, d, env)
	}
	name := g.fresh()
	return mkLet(want, name, value, g.usingApplied(want, d, env.with(name, ft), name, ft))
}

// usingApplied applies the function value name, of type ft, to generated arguments
// and then builds the rest of the expression. The result is bound and in scope; a
// result that is an effect runs as the first step of a block, so want is an effect
// its rows contain.
func (g *generator) usingApplied(want Type, d int, env scope, name string, ft Type) *Expr {
	run := g.applyTo(mk(NVar, ft).named(name), d, env)
	if ft.Elem.Kind == KEff {
		do := mk(NDo, want)
		do.Steps = []Step{{Expr: run}, {Expr: g.expr(want, d, env)}}
		return do
	}
	result := g.fresh()
	return mkLet(want, result, run, g.expr(want, d, env.with(result, *ft.Elem)))
}

// record builds a record literal, writing its fields from a rotated starting point
// so a literal's field order is not always the type's.
func (g *generator) record(want Type, d int, env scope) *Expr {
	e := mk(NRec, want)
	start := g.src.Pick(len(want.Fields))
	for i := range want.Fields {
		f := want.Fields[(start+i)%len(want.Fields)]
		e.Names = append(e.Names, f.Name)
		e.Kids = append(e.Kids, g.recordFieldValue(f.Type, d, env))
	}
	return e
}

// recordFieldValue builds the value of one record field. An int field may take a refined
// parameter, which flows to int at the field (design.md#refined-types-are-nominal).
func (g *generator) recordFieldValue(want Type, d int, env scope) *Expr {
	if want.Kind == KInt && want.Name == "" {
		if refined := env.refinedNames(); len(refined) > 0 && g.src.Pick(2) == 0 {
			return mk(NVar, want).named(refined[g.src.Pick(len(refined))])
		}
	}
	return g.expr(want, d, env)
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

// raising builds an effect of type want whose error row, as the checker infers it
// (see Program.raises), holds every tag of need and no tag outside want's row. A
// handler for a tag is only accepted when its guarded effect can raise it, so the
// effects a handler guards are built here. need may be several tags: the effect then
// picks among them with conditions, so one run raises one of them and the handlers
// for the others are the ones that run on another input.
func (g *generator) raising(want Type, need []string, d int, env scope) *Expr {
	switch {
	case len(need) == 0:
		return g.expr(want, d, env)
	case len(need) > 1:
		g.fire("raise.several")
		return mk(NIf, want, g.expr(BoolT(), d-1, env),
			g.raising(want, need[:1], d-1, env),
			g.raising(want, need[1:], d-1, env))
	}
	tag := need[0]
	fail := func() *Expr { return mk(NFail, want, g.expr(StrT(), d-1, env)).named(tag) }
	if d <= 0 || g.budget <= 0 {
		g.fire("raise.fail")
		return fail()
	}
	var callees []*Func
	for _, f := range g.p.Funcs {
		if hasTag(f.Result.Errs, tag) && fits(f.Result, want) {
			callees = append(callees, f)
		}
	}
	rules := []rule{
		{"raise.fail", fail},
		{"raise.do", func() *Expr {
			return g.do(want, d-1, env, func(inner scope) *Expr { return g.raising(want, need, d-1, inner) })
		}},
		{"raise.if", func() *Expr {
			return mk(NIf, want, g.expr(BoolT(), d-1, env), g.raising(want, need, d-1, env), g.expr(want, d-1, env))
		}},
	}
	if len(minusTags(g.p.Tags, need)) > 0 && hasTag(want.Reqs, "out") {
		rules = append(rules, rule{"raise.catch", func() *Expr { return g.catch(want, d-1, env, need) }})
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

// catch builds an Effect match of type want, which fails with no tag outside want's
// row: tag arms for the tags in handled, an or-pattern arm for a pair of them, and a
// rest arm for the tags that are left. The tags the arms leave are the residual, and
// they stay in the row of the result (design.md#exhaustiveness); the guarded
// effect raises exactly handled and the residual. must lists tags the match has to
// leave in its row, so that the effect raises them: no arm handles them. It returns
// nil when every declared tag is in must, so nothing is left to handle.
//
// A handled value is observed at its boundary: the match runs as a step of a block
// that prints the value it produced, then yields it. The match needs out for that,
// so want's requirement row holds it.
func (g *generator) catch(want Type, d int, env scope, must []string) *Expr {
	available := minusTags(g.p.Tags, must)
	if len(available) == 0 {
		return nil
	}
	var handled []string
	for _, tag := range available {
		if g.src.Pick(2) == 1 {
			handled = append(handled, tag)
		}
	}
	if len(handled) == 0 {
		handled = []string{available[g.src.Pick(len(available))]}
	}
	residual := tagSet(must...)
	for _, tag := range minusTags(want.Errs, handled) {
		if g.src.Pick(3) == 0 {
			residual = unionTags(residual, []string{tag})
		}
	}
	// A rest arm needs a tag left for it, and with no `must` the match raises
	// nothing the caller counts on.
	restArm := g.openArms && len(must) == 0 && len(residual) > 0 && g.src.Pick(2) == 1
	row := unionTags(handled, residual)
	g.fire("catch")
	guardedType := chosen(EffT(row, *want.Elem).Needing(g.someOf(want.Reqs)...))
	guarded := g.raising(guardedType, row, d-1, env)
	e := mk(NCatch, want, guarded)
	for _, group := range g.groups(handled) {
		e.Arms = append(e.Arms, g.handler(want, group, d-1, env))
	}
	if restArm {
		g.fire("catch.rest")
		e.Arms = append(e.Arms, g.handler(want, nil, d-1, env))
	}
	return g.boundary(e)
}

// groups splits the handled tags into arms: one tag each, except that an
// or-pattern may join a tag to the arm before it when the emitter-gap patterns are on.
func (g *generator) groups(handled []string) [][]string {
	var out [][]string
	for _, tag := range handled {
		if g.openArms && len(out) > 0 && g.src.Pick(3) == 0 {
			out[len(out)-1] = append(out[len(out)-1], tag)
			continue
		}
		out = append(out, []string{tag})
	}
	return out
}

// handler builds the arm for tags (none for the rest arm). The body usually prints
// which arm ran and, for a single tag, the message, so a wrong arm shows in the
// output. The rest arm binds the remaining error to a name half the time and writes
// `_` otherwise; the name has no usable type, so nothing reads it.
func (g *generator) handler(want Type, tags []string, d int, env scope) Arm {
	var arm Arm
	switch len(tags) {
	case 0:
		arm = Arm{}
		if g.src.Pick(2) == 1 {
			arm.Vars = []string{g.fresh()}
		}
	case 1:
		arm = tagArm(tags, g.fresh(), nil)
		env = env.with(arm.Vars[0], StrT())
	default:
		arm = tagArm(tags, "", nil)
	}
	body := g.expr(want, d, env)
	if g.src.Pick(4) != 0 && hasTag(want.Reqs, "out") {
		label := mk(NStrLit, StrT())
		label.Str = "arm " + strings.Join(tags, "|")
		text := label
		if len(tags) == 1 {
			text = mk(NBin, StrT(), label, mk(NVar, StrT()).named(arm.Vars[0])).named("++")
		}
		do := mk(NDo, want)
		do.Steps = []Step{{Expr: mk(NOut, printed, text).named("putStr")}, {Expr: body}}
		body = do
	}
	arm.Body = body
	return arm
}

// boundary wraps a match in a block that prints the value the match produced and
// yields it again, so a wrong value at this boundary shows whatever the code around it
// does with the value. A match that yields unit has no value to print, so its block
// prints the marker "unit": the boundary was reached.
func (g *generator) boundary(e *Expr) *Expr {
	g.fire("boundary")
	if e.Type.Elem.Kind == KUnit {
		do := mk(NDo, e.Type)
		do.Steps = []Step{{Expr: e}, {Expr: printText("unit")}}
		return do
	}
	name := g.fresh()
	value := mk(NVar, *e.Type.Elem).named(name)
	do := mk(NDo, e.Type)
	do.Steps = []Step{
		{Bind: name, Expr: e},
		{Expr: show(value, g.fresh)},
		{Expr: mk(NOk, e.Type, mk(NVar, *e.Type.Elem).named(name))},
	}
	return do
}

// do builds a do block of up to four steps. Each step but the last is an effect whose
// row lies in the block's, may be a let around an effect, and binds its result or
// discards it; the last step has the block's type. The block's row may hold tags no
// step raises.
func (g *generator) do(want Type, d int, env scope, last func(scope) *Expr) *Expr {
	e := mk(NDo, want)
	for n := g.src.Pick(4); n > 0; n-- {
		errs := g.someOf(want.Errs)
		bound := EffT(errs, chosen(g.simpleType(0))).Needing(g.someOf(want.Reqs)...)
		var step *Expr
		if g.src.Pick(4) == 0 {
			g.fire("do.let")
			step = g.let(bound, d, env)
		} else {
			step = g.expr(bound, d, env)
		}
		// A name bound to an effect that only fails has no success type of its own:
		// its uses would have to give one, and an operator on it is ambiguous
		// (grammar protocol resolution). Such a result is discarded.
		if discard := g.src.Pick(5) == 0; discard || !fixesSuccessType(step) {
			e.Steps = append(e.Steps, Step{Expr: step})
			continue
		}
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

// serviceMember is a member of a declared service with the service it belongs to.
type serviceMember struct {
	service *Service
	Member
}

// membersReturning lists the members of the services in reqs whose result is t.
func (g *generator) membersReturning(t Type, reqs []string) []serviceMember {
	var out []serviceMember
	for _, s := range g.p.Services {
		if !hasTag(reqs, s.Name) {
			continue
		}
		for _, m := range s.Members {
			if Equal(m.Result, t) {
				out = append(out, serviceMember{s, m})
			}
		}
	}
	return out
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
	case KFun:
		if body := inhabitant(p, *t.Elem); body != nil {
			e := mk(NLam, t, body)
			for i := range t.Args {
				e.Names = append(e.Names, "z"+string(rune('0'+i)))
			}
			return e
		}
	case KEff:
		if t.Elem.Kind == KUnit {
			// Unit has no literal in the tree; the only unit effect that cannot fail
			// is a print.
			if len(t.Errs) == 0 && hasTag(t.Reqs, "out") {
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

// someOf picks a random subset of names, each kept half the time.
func (g *generator) someOf(names []string) []string {
	var kept []string
	for _, name := range names {
		if g.src.Pick(2) == 1 {
			kept = append(kept, name)
		}
	}
	return kept
}
