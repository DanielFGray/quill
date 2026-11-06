package gen

import "fmt"

// lemmas appends the lemma block: lemmas over the functions the program already has,
// and entries that call each lemma on generated arguments (design.md#lemmas). It runs
// last, so the bytes it reads are the ones the rest of the generator leaves, and a
// program without the block keeps the text it had before the block existed.
//
// Three shapes, each a claim the checker can prove only by unfolding functions, and each
// true by construction unless the generator perturbs it:
//
//   - unfold: f(a) == the body of f with a for the parameters. The proof splits the cases
//     the body splits (its if conditions and match scrutinees), so the checker can decide
//     the branch it unfolds. A requires clause on an int parameter narrows the cases.
//   - induct: f(a) == f'(a), where f' is a copy of the recursive f. The proof matches a
//     and, on each field of the same type, calls the lemma itself: the induction step.
//   - restate: the claim and requires clause of an earlier lemma, proved by calling it.
//
// A perturbed claim (one literal or operator changed) is usually false. The checker
// must reject it, and when it accepts a claim that is false on a call's arguments the
// oracle reports a finding (oracle_test.go).
func (g *generator) lemmas() {
	if g.src.Pick(3) == 0 {
		return
	}
	g.fire("lemmas")
	for n := g.src.Pick(2) + 1; n > 0; n-- {
		l := g.lemma()
		if l == nil {
			g.stats.Discarded++
			continue
		}
		g.p.Lemmas = append(g.p.Lemmas, l)
		for calls := g.src.Pick(2) + 1; calls > 0; calls-- {
			g.lemmaCall(l)
		}
	}
}

// lemma builds one lemma of a shape the program can support, or nil. Each shape writes
// the function it is about first, so the function is one unfolding can read.
func (g *generator) lemma() *Func {
	type shape struct {
		name  string
		build func() *Func
	}
	shapes := []shape{{"lemma.unfold", func() *Func { return g.unfoldLemma(g.subject()) }}, {"lemma.unfold", func() *Func { return g.unfoldLemma(g.subject()) }}}
	if d, ok := g.recursiveData(); ok {
		induct := func() *Func { return g.inductLemma(g.foldSubject(d)) }
		shapes = append(shapes, shape{"lemma.induct", induct}, shape{"lemma.induct", induct})
	}
	if len(g.p.Lemmas) > 0 {
		shapes = append(shapes, shape{"lemma.restate", func() *Func { return g.restateLemma(g.p.Lemmas[g.src.Pick(len(g.p.Lemmas))]) }})
	}
	picked := shapes[g.src.Pick(len(shapes))]
	g.fire(picked.name)
	return picked.build()
}

// recursiveData returns a data type with a constructor that holds a value of the type.
func (g *generator) recursiveData() (Data, bool) {
	for _, d := range g.p.Datas {
		if recursiveCtor(d) >= 0 {
			return d, true
		}
	}
	return Data{}, false
}

// subject declares a function a lemma is about: one to two parameters, a scalar result,
// and a body in the fragment the prover unfolds (generator.unfoldable).
func (g *generator) subject() *Func {
	f := &Func{Name: fmt.Sprintf("f%d", len(g.p.Funcs)), Result: []Type{IntT(), BoolT(), StrT()}[g.src.Pick(3)]}
	env := scope{}
	for n := g.src.Pick(2) + 1; n > 0; n-- {
		p := Param{Name: fmt.Sprintf("p%d", len(f.Params)), Type: IntT()}
		if g.src.Pick(3) == 0 {
			p.Type = g.simpleType(1)
		}
		f.Params = append(f.Params, p)
		env = env.with(p.Name, p.Type)
	}
	g.unfolding(func() {
		g.budget = bodyBudget
		f.Body = g.expr(f.Result, bodyDepth, env)
	})
	g.declareUnfoldable(f)
	return f
}

// foldSubject declares a structurally recursive function over d, in the same fragment.
func (g *generator) foldSubject(d Data) *Func {
	scalar := []Type{IntT(), BoolT(), StrT()}[g.src.Pick(3)]
	var f *Func
	g.unfolding(func() { f = g.foldFunc(d, &scalar) })
	g.declareUnfoldable(f)
	return f
}

// unfolding runs write with generator.unfoldable set, and puts the previous value back.
func (g *generator) unfolding(write func()) {
	previous := g.unfoldable
	g.unfoldable = true
	defer func() { g.unfoldable = previous }()
	write()
}

// declareUnfoldable adds f, written in the unfoldable fragment, to the program.
func (g *generator) declareUnfoldable(f *Func) {
	g.unfoldableFuncs[f.Name] = true
	g.p.Funcs = append(g.p.Funcs, f)
}

// unfoldLemma states a fact about a call of f that only unfolding f can prove. The
// claim is a predicate, which has no if, let, match or lambda (internal/syntax,
// PredicateFromExpr), so a body of those is stated through its value: a body made of
// plain terms is equated with itself, and any other body is evaluated at a pinned
// argument and equated with the result.
func (g *generator) unfoldLemma(f *Func) *Func {
	if plainTerm(f.Body) && g.src.Pick(2) == 0 {
		return g.universalLemma(f)
	}
	if l := g.groundLemma(f); l != nil {
		return l
	}
	if plainTerm(f.Body) {
		return g.universalLemma(f)
	}
	return nil
}

// universalLemma states f(a) == the body of f, for every a.
func (g *generator) universalLemma(f *Func) *Func {
	l := &Func{Name: fmt.Sprintf("l%d", len(g.p.Lemmas)), Result: ProofT()}
	sub := map[string]*Expr{}
	scope := map[string]bool{}
	call := mk(NCall, f.Result).named(f.Name)
	var ints []string
	for i, p := range f.Params {
		name := fmt.Sprintf("a%d", i)
		l.Params = append(l.Params, Param{Name: name, Type: p.Type})
		sub[p.Name] = mk(NVar, p.Type).named(name)
		scope[name] = true
		call.Kids = append(call.Kids, mk(NVar, p.Type).named(name))
		if p.Type.Kind == KInt {
			ints = append(ints, name)
		}
	}
	rhs := substituted(f.Body, sub)
	if g.src.Pick(4) == 0 {
		g.fire("lemma.false")
		g.perturb(rhs)
	}
	l.Claim = compare("==", call, rhs)
	if len(ints) > 0 && g.src.Pick(2) == 0 {
		x, y, bound := g.pairOf(ints)
		l.Requires = g.compareBound(x, y, bound)
	}
	l.Body = g.split(f.Body, sub, scope, 4)
	if l.Body.Tag == NProof && len(ints) > 0 && g.src.Pick(3) == 0 {
		// A split the body does not ask for: both branches still prove the claim.
		x, y, bound := g.pairOf(ints)
		l.Body = mk(NIf, ProofT(), g.compareBound(x, y, bound), mk(NProof, ProofT()), mk(NProof, ProofT()))
	}
	return l
}

// groundLemma states f(a, v) == r, where the int parameters of f are the lemma's, a
// requires clause pins each to a range, v are closed values for the other parameters,
// and r is the value the evaluator computes at the bottom of the range. It is nil when
// f has no int parameter or the evaluator cannot run it.
func (g *generator) groundLemma(f *Func) *Func {
	l := &Func{Name: fmt.Sprintf("l%d", len(g.p.Lemmas)), Result: ProofT()}
	sub := map[string]*Expr{}
	scope := map[string]bool{}
	call := mk(NCall, f.Result).named(f.Name)
	point := mk(NCall, f.Result).named(f.Name)
	for i, p := range f.Params {
		if p.Type.Kind != KInt {
			value := g.closed(p.Type, 2)
			sub[p.Name] = value
			call.Kids = append(call.Kids, value)
			point.Kids = append(point.Kids, value.Clone())
			continue
		}
		name := fmt.Sprintf("a%d", i)
		l.Params = append(l.Params, Param{Name: name, Type: p.Type})
		sub[p.Name] = mk(NVar, p.Type).named(name)
		scope[name] = true
		call.Kids = append(call.Kids, mk(NVar, p.Type).named(name))
		lo := int64(g.src.Pick(11)) - 5
		hi := lo + int64(g.src.Pick(3)/2)
		point.Kids = append(point.Kids, intLit(lo))
		bounds := compare("and", compare(">=", intVar(name), intLit(lo)), compare("<=", intVar(name), intLit(hi)))
		if l.Requires != nil {
			bounds = compare("and", l.Requires, bounds)
		}
		l.Requires = bounds
	}
	if len(l.Params) == 0 {
		return nil
	}
	value, err := g.p.valueOf(point)
	if err != nil {
		return nil
	}
	if g.src.Pick(4) == 0 {
		g.fire("lemma.false")
		g.perturb(value)
	}
	l.Claim = compare("==", call, value)
	l.Body = g.split(f.Body, sub, scope, 4)
	return l
}

// closed builds a value of type t from literals and constructors alone, nesting a
// recursive constructor up to depth times. A call of a function on it can then be
// unfolded all the way down.
func (g *generator) closed(t Type, depth int) *Expr {
	switch t.Kind {
	case KRec:
		e := mk(NRec, t)
		for _, f := range t.Fields {
			e.Names = append(e.Names, f.Name)
			e.Kids = append(e.Kids, g.closed(f.Type, depth))
		}
		return e
	case KData:
		data, _ := g.p.DataNamed(t.Name)
		c := data.Ctors[g.src.Pick(len(data.Ctors))]
		if depth <= 0 && hasSelf(c, data.Name) {
			return g.leaf(t, scope{})
		}
		e := mk(NCtor, t).named(c.Name)
		for _, f := range c.Fields {
			e.Names = append(e.Names, f.Name)
			e.Kids = append(e.Kids, g.closed(f.Type, depth-1))
		}
		return e
	}
	return g.leaf(t, scope{})
}

// valueOf evaluates a closed call and returns its result as a literal.
func (p *Program) valueOf(call *Expr) (*Expr, error) {
	ev := p.newEvaluator()
	v, err := ev.eval(call, nil)
	if err != nil {
		return nil, err
	}
	switch v.Kind {
	case KInt:
		return intLit(v.I), nil
	case KBool:
		e := mk(NBoolLit, BoolT())
		e.Bool = v.B
		return e, nil
	}
	e := mk(NStrLit, StrT())
	e.Str = v.S
	return e, nil
}

// plainTerm reports whether e is a term a predicate can hold: literals, names,
// operators and calls.
func plainTerm(e *Expr) bool {
	plain := true
	e.Walk(func(x *Expr) {
		switch x.Tag {
		case NIntLit, NBoolLit, NStrLit, NVar, NBin, NNot, NNeg, NCall:
		default:
			plain = false
		}
	})
	return plain
}

// split writes the case analysis of a function body as the body of a lemma, following
// the order in which the prover unfolds it: where the body branches (an if on a
// condition, a match on a value) at any depth, the proof branches the same way, and a
// let gives its name the value it was bound to, so a later condition that reads the name
// is written in terms the lemma can name (the parameters, the fields an arm binds, a call
// of a function). The proof is Proof at the leaves. It stops at a form the proof cannot
// name (a lambda, a condition that reads an unbound name) and after depth branches.
func (g *generator) split(body *Expr, sub map[string]*Expr, scope map[string]bool, depth int) *Expr {
	return g.cases(body, sub, scope, depth, func(*Expr, map[string]*Expr, map[string]bool) *Expr { return mk(NProof, ProofT()) })
}

// cases splits e, then calls rest once on each path with the value e has there (nil when
// the proof cannot name it) and the names bound along the path.
func (g *generator) cases(e *Expr, sub map[string]*Expr, scope map[string]bool, depth int, rest func(*Expr, map[string]*Expr, map[string]bool) *Expr) *Expr {
	proof := func() *Expr { return mk(NProof, ProofT()) }
	switch e.Tag {
	case NIf:
		return g.cases(e.Kids[0], sub, scope, depth, func(cond *Expr, sub map[string]*Expr, scope map[string]bool) *Expr {
			if cond == nil || !readsOnly(cond, scope) {
				return proof()
			}
			if cond.Tag == NBoolLit {
				// The prover decides a literal condition without help.
				if cond.Bool {
					return g.cases(e.Kids[1], sub, scope, depth, rest)
				}
				return g.cases(e.Kids[2], sub, scope, depth, rest)
			}
			if depth == 0 {
				return proof()
			}
			return mk(NIf, ProofT(), cond, g.cases(e.Kids[1], sub, scope, depth-1, rest), g.cases(e.Kids[2], sub, scope, depth-1, rest))
		})
	case NMatch:
		return g.cases(e.Kids[0], sub, scope, depth, func(scrutinee *Expr, sub map[string]*Expr, scope map[string]bool) *Expr {
			if scrutinee == nil || !readsOnly(scrutinee, scope) {
				return proof()
			}
			if scrutinee.Tag == NCtor {
				// The prover reads the constructor itself; take the arm it matches.
				for _, arm := range e.Arms {
					if arm.Ctor == scrutinee.Name {
						inner := copySub(sub)
						for i, field := range arm.Fields {
							for j, name := range scrutinee.Names {
								if name == field && i < len(arm.Vars) && arm.Vars[i] != "" && arm.Vars[i] != "_" {
									inner[arm.Vars[i]] = scrutinee.Kids[j]
								}
							}
						}
						return g.cases(arm.Body, inner, scope, depth, rest)
					}
				}
				return proof()
			}
			if depth == 0 {
				return proof()
			}
			match := mk(NMatch, ProofT(), scrutinee)
			for _, arm := range e.Arms {
				inner := copyScope(scope)
				for _, v := range arm.Vars {
					inner[v] = true
				}
				match.Arms = append(match.Arms, Arm{Ctor: arm.Ctor, Fields: arm.Fields, Vars: arm.Vars, Body: g.cases(arm.Body, sub, inner, depth-1, rest)})
			}
			return match
		})
	case NLet:
		return g.cases(e.Kids[0], sub, scope, depth, func(value *Expr, sub map[string]*Expr, scope map[string]bool) *Expr {
			inner := copySub(sub)
			if value != nil {
				inner[e.Bind] = value
			} else {
				delete(inner, e.Bind)
			}
			return g.cases(e.Kids[1], inner, scope, depth, rest)
		})
	case NLam, NApply, NCapture, NProof:
		return proof()
	case NVar:
		return rest(substituted(e, sub), sub, scope)
	}
	if len(e.Kids) == 0 {
		return rest(e.Clone(), sub, scope)
	}
	// Any other form reads its operands in order; each may branch.
	values := make([]*Expr, len(e.Kids))
	var operand func(i int, sub map[string]*Expr, scope map[string]bool) *Expr
	operand = func(i int, sub map[string]*Expr, scope map[string]bool) *Expr {
		if i == len(e.Kids) {
			built := e.Clone()
			for j, v := range values {
				if v == nil {
					return rest(nil, sub, scope)
				}
				built.Kids[j] = v
			}
			return rest(built, sub, scope)
		}
		return g.cases(e.Kids[i], sub, scope, depth, func(v *Expr, sub map[string]*Expr, scope map[string]bool) *Expr {
			values[i] = v
			return operand(i+1, sub, scope)
		})
	}
	return operand(0, sub, scope)
}

func copyScope(m map[string]bool) map[string]bool {
	out := make(map[string]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// readsOnly reports whether e is a plain pure expression that names only scope.
func readsOnly(e *Expr, scope map[string]bool) bool {
	ok := true
	e.Walk(func(x *Expr) {
		switch x.Tag {
		case NVar:
			ok = ok && scope[x.Name]
		case NIntLit, NBoolLit, NStrLit, NBin, NNot, NNeg, NField, NCall, NRec, NCtor:
		default:
			ok = false
		}
	})
	return ok
}

// substituted copies e with each variable in sub replaced by a copy of its term.
func substituted(e *Expr, sub map[string]*Expr) *Expr {
	c := e.Clone()
	c.Walk(func(x *Expr) {
		if x.Tag == NVar {
			if term, ok := sub[x.Name]; ok {
				want := x.Want
				*x = *term.Clone()
				x.Want = want
			}
		}
	})
	return c
}

// perturb changes one literal or operator under e, in place, to another of the same
// type, so the tree stays well typed and its value usually changes.
func (g *generator) perturb(e *Expr) {
	var sites []*Expr
	e.Walk(func(x *Expr) {
		switch x.Tag {
		case NIntLit, NBoolLit, NStrLit:
			sites = append(sites, x)
		case NBin:
			if _, ok := swapped[x.Name]; ok {
				sites = append(sites, x)
			}
		}
	})
	if len(sites) == 0 {
		return
	}
	site := sites[g.src.Pick(len(sites))]
	switch site.Tag {
	case NIntLit:
		site.Int++
	case NBoolLit:
		site.Bool = !site.Bool
	case NStrLit:
		site.Str += "a"
	case NBin:
		site.Name = swapped[site.Name]
	}
}

// swapped maps an operator to one with the same operand and result types.
var swapped = map[string]string{
	"+": "-", "-": "+", "*": "+", "<": "<=", "<=": "<", ">": ">=", ">=": ">", "==": "!=", "!=": "==", "and": "or", "or": "and",
}

// inductLemma states that a recursive function over a data type equals a copy of
// itself, and proves it by structural induction.
func (g *generator) inductLemma(f *Func) *Func {
	twin := f.Clone()
	twin.Name = fmt.Sprintf("f%d", len(g.p.Funcs))
	twin.Body.Walk(func(x *Expr) {
		if x.Tag == NCall && x.Name == f.Name {
			x.Name = twin.Name
		}
	})
	switch g.src.Pick(4) {
	case 0:
		g.fire("lemma.false")
		g.perturb(twin.Body)
	case 1:
		commute(twin.Body)
	}
	g.p.Funcs = append(g.p.Funcs, twin)

	data, _ := g.p.DataNamed(f.Params[0].Type.Name)
	l := &Func{Name: fmt.Sprintf("l%d", len(g.p.Lemmas)), Result: ProofT(), Params: []Param{{Name: "a0", Type: f.Params[0].Type}}}
	arg := func() *Expr { return mk(NVar, l.Params[0].Type).named("a0") }
	l.Claim = compare("==", mk(NCall, f.Result, arg()).named(f.Name), mk(NCall, f.Result, arg()).named(twin.Name))
	// Each arm takes the names of the matching arm of f, calls the lemma on every field of
	// the data type (the induction hypothesis), and then splits the cases the arm of f splits.
	match := mk(NMatch, ProofT(), arg())
	for i, c := range data.Ctors {
		fArm := f.Body.Arms[i]
		arm := Arm{Ctor: c.Name, Fields: fArm.Fields, Vars: fArm.Vars}
		scope := map[string]bool{"a0": true}
		for _, v := range arm.Vars {
			scope[v] = true
		}
		sub := map[string]*Expr{f.Params[0].Name: arg()}
		body := g.split(fArm.Body, sub, scope, 4)
		for i := len(c.Fields) - 1; i >= 0; i-- {
			if field := c.Fields[i]; field.Type.Kind == KData && field.Type.Name == data.Name {
				step := mk(NCall, ProofT(), mk(NVar, field.Type).named(arm.Vars[i])).named(l.Name)
				body = mkLet(ProofT(), g.fresh(), step, body)
			}
		}
		arm.Body = body
		match.Arms = append(match.Arms, arm)
	}
	l.Body = match
	return l
}

// commute swaps the operands of the first + or * under e. The value is the same, and
// the checker has to see that.
func commute(e *Expr) {
	done := false
	e.Walk(func(x *Expr) {
		if !done && x.Tag == NBin && (x.Name == "+" || x.Name == "*") {
			x.Kids[0], x.Kids[1] = x.Kids[1], x.Kids[0]
			done = true
		}
	})
}

// restateLemma has the claim and the hypothesis of an earlier lemma and proves them by
// calling it.
func (g *generator) restateLemma(of *Func) *Func {
	l := of.Clone()
	l.Name = fmt.Sprintf("l%d", len(g.p.Lemmas))
	call := mk(NCall, ProofT()).named(of.Name)
	for _, p := range l.Params {
		call.Kids = append(call.Kids, mk(NVar, p.Type).named(p.Name))
	}
	l.Body = mkLet(ProofT(), g.fresh(), call, mk(NProof, ProofT()))
	return l
}

// lemmaCall appends an entry that calls l on generated arguments its requires clause
// accepts, and the line of main that prints it. Arguments for an int parameter are
// literals, which the checker's decider reads. The entry is dropped when the
// evaluator cannot run the program with it.
func (g *generator) lemmaCall(l *Func) {
	// The literals of the requires clause, and their neighbours, are the arguments most
	// likely to meet it.
	var pool []int64
	if l.Requires != nil {
		l.Requires.Walk(func(e *Expr) {
			if e.Tag == NIntLit {
				pool = append(pool, e.Int-1, e.Int, e.Int+1)
			}
		})
	}
	var args []*Expr
	for try := 0; try < 12 && args == nil; try++ {
		candidate := make([]*Expr, len(l.Params))
		for i, p := range l.Params {
			candidate[i] = g.argument(p.Type, pool)
		}
		if g.p.argumentsMeet(l, candidate) {
			args = candidate
		}
	}
	if args == nil {
		g.stats.Discarded++
		return
	}
	g.fire("lemma.call")
	call := mk(NCall, ProofT(), args...).named(l.Name)
	body := mkLet(IntT(), g.fresh(), call, intLit(int64(g.src.Pick(5))))
	e := &Entry{Name: fmt.Sprintf("e%d", len(g.p.Entries)), Type: IntT(), Body: body}
	g.p.Entries = append(g.p.Entries, e)
	g.p.Main = append(g.p.Main, observe(e, g.fresh))
	if _, err := g.p.Evaluate(); err != nil {
		g.p.Entries = g.p.Entries[:len(g.p.Entries)-1]
		g.p.Main = g.p.Main[:len(g.p.Main)-1]
		g.stats.Discarded++
	}
}

// argument is a closed value of type t: an int is a literal, drawn from pool when it is not empty.
func (g *generator) argument(t Type, pool []int64) *Expr {
	if t.Kind == KInt {
		if len(pool) > 0 && g.src.Pick(4) != 0 {
			return intLit(pool[g.src.Pick(len(pool))])
		}
		return intLit(int64(g.src.Pick(21)) - 10)
	}
	g.budget = bodyBudget / 2
	return g.expr(t, bodyDepth-1, scope{})
}

// argumentsMeet reports whether the requires clause of l holds for args, which are
// closed expressions. A clause the evaluator cannot run does not hold.
func (p *Program) argumentsMeet(l *Func, args []*Expr) bool {
	if l.Requires == nil {
		return true
	}
	ev := p.newEvaluator()
	var env *frame
	for i, arg := range args {
		v, err := ev.eval(arg, nil)
		if err != nil {
			return false
		}
		env = &frame{name: l.Params[i].Name, val: v, up: env}
	}
	held, err := ev.eval(l.Requires, env)
	return err == nil && held.B
}

func copySub(m map[string]*Expr) map[string]*Expr {
	out := make(map[string]*Expr, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}
