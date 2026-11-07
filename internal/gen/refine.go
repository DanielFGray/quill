package gen

import (
	"fmt"
	"math"
	"slices"
	"strings"
)

// Refinement: the generator's own judgement of the fragment the decider claims to
// decide (design.md#refinement-decider). A predicate here is a conjunction of
// comparisons between two int terms, each term a sum of variables and int literals,
// whose difference is a bound on one variable or on two (x < y, x - y <= 3,
// x + 2 >= y, x > 0). No `or`, no `not`, no product of variables, no call.
//
// The generator writes three forms. A refined type, `type R = int where n -> n >= 0`,
// is a parameter type. A guarded function carries `requires p0 < p1` over its int
// parameters. A call of a guarded function stands in the then-branch of an `if` whose
// condition establishes the demand (design.md#narrowing).
//
// This file decides, on the tree, whether a demand follows from the facts in scope.
// It is an exact shortest-path closure (Floyd-Warshall over the difference graph) and
// shares no code with internal/decider: the generator is the oracle for the decider,
// and a shared mistake would hide a decider bug.

// RefinedType is the declaration `type Name = int where Bound -> Pred`.
type RefinedType struct {
	Name  string
	Bound string
	// Pred is a bool tree over Bound and int literals.
	Pred *Expr
}

// guarded reports whether a call of f carries a demand.
func (f *Func) guarded() bool {
	return f.Requires != nil || slices.ContainsFunc(f.Params, func(p Param) bool { return p.Refined != "" })
}

func (p *Program) refinedType(name string) (RefinedType, bool) {
	for _, r := range p.Refined {
		if r.Name == name {
			return r, true
		}
	}
	return RefinedType{}, false
}

// ineq is the difference constraint `pos - neg + k <= 0`. An empty pos or neg stands
// for the constant 0, so `x <= 5` is {x, "", -5}.
type ineq struct {
	pos, neg string
	k        int64
}

// lin is an int term: a constant and a coefficient for each variable.
type lin struct {
	k    int64
	coef map[string]int64
}

func (l lin) plus(o lin, sign int64) lin {
	out := lin{k: l.k + sign*o.k, coef: map[string]int64{}}
	for v, c := range l.coef {
		out.coef[v] += c
	}
	for v, c := range o.coef {
		out.coef[v] += sign * c
	}
	return out
}

func (l lin) negated() lin { return lin{}.plus(l, -1) }

// scaled multiplies every part of l by k. It fails when a product leaves ±(2^53 - 1),
// the range in which the decider keeps an int term exact; plus needs no such check
// for a sign of ±1 because its operands are in range, and a sum of two in-range
// values does not wrap int64.
func (l lin) scaled(k int64) (lin, bool) {
	out := lin{coef: map[string]int64{}}
	var ok bool
	if out.k, ok = mulInRange(l.k, k); !ok {
		return lin{}, false
	}
	for v, c := range l.coef {
		if out.coef[v], ok = mulInRange(c, k); !ok {
			return lin{}, false
		}
	}
	return out, true
}

// inRange reports whether the constant and every coefficient lie within ±(2^53 - 1).
func (l lin) inRange() bool {
	if l.k > maxInt || l.k < -maxInt {
		return false
	}
	for _, c := range l.coef {
		if c > maxInt || c < -maxInt {
			return false
		}
	}
	return true
}

// mulInRange is a*b when both factors and the product lie within ±(2^53 - 1). Two
// in-range factors have a product below 2^106, so the check divides instead.
func mulInRange(a, b int64) (int64, bool) {
	if a == 0 || b == 0 {
		return 0, true
	}
	if a > maxInt || a < -maxInt || b > maxInt || b < -maxInt {
		return 0, false
	}
	p := a * b
	if p/b != a || p > maxInt || p < -maxInt {
		return 0, false
	}
	return p, true
}

// asIneq reads l <= 0 as a difference constraint; it fails when l is not one.
func (l lin) asIneq() (ineq, bool) {
	out := ineq{k: l.k}
	for v, c := range l.coef {
		switch {
		case c == 0:
		case c == 1 && out.pos == "":
			out.pos = v
		case c == -1 && out.neg == "":
			out.neg = v
		default:
			return ineq{}, false
		}
	}
	return out, true
}

// linOf reads an int term: literals, int variables, + and -, and a product with a closed
// factor. sub replaces a variable by a term; a variable sub does not name stays itself,
// unless strict, which fails on it (a callee's predicate may name only its own
// parameters). A term with a constant or coefficient outside ±(2^53 - 1) is outside the
// fragment, as the decider leaves such an expression whole (design.md#refinement-decider).
func linOf(e *Expr, sub map[string]lin, strict bool) (lin, bool) {
	l, ok := linTerm(e, sub, strict)
	return l, ok && l.inRange()
}

func linTerm(e *Expr, sub map[string]lin, strict bool) (lin, bool) {
	switch e.Tag {
	case NIntLit:
		return lin{k: e.Int, coef: map[string]int64{}}, true
	case NNeg:
		l, ok := linOf(e.Kids[0], sub, strict)
		return l.negated(), ok
	case NVar:
		if e.Type.Kind != KInt {
			return lin{}, false
		}
		if l, ok := sub[e.Name]; ok {
			return l, true
		}
		if strict {
			return lin{}, false
		}
		return lin{coef: map[string]int64{e.Name: 1}}, true
	case NBin:
		if e.Name == "*" {
			return productOf(e, sub, strict)
		}
		if e.Name != "+" && e.Name != "-" {
			return lin{}, false
		}
		l, lok := linOf(e.Kids[0], sub, strict)
		r, rok := linOf(e.Kids[1], sub, strict)
		if !lok || !rok {
			return lin{}, false
		}
		if e.Name == "-" {
			return l.plus(r, -1), true
		}
		return l.plus(r, 1), true
	}
	return lin{}, false
}

// productOf reads a product with a closed factor as that constant times the other
// factor, as the decider does (design.md#refinement-decider). A product of two
// non-constant terms is outside the fragment.
func productOf(e *Expr, sub map[string]lin, strict bool) (lin, bool) {
	for i := range 2 {
		c, closed := foldInt(e.Kids[i])
		if !closed {
			continue
		}
		l, ok := linOf(e.Kids[1-i], sub, strict)
		if !ok {
			return lin{}, false
		}
		return l.scaled(c)
	}
	return lin{}, false
}

// atomsOf reads a predicate as difference constraints: a comparison, or `and` of
// predicates. It fails on anything else.
func atomsOf(e *Expr, sub map[string]lin, strict bool) ([]ineq, bool) {
	if e.Tag != NBin {
		return nil, false
	}
	if e.Name == "and" {
		l, lok := atomsOf(e.Kids[0], sub, strict)
		r, rok := atomsOf(e.Kids[1], sub, strict)
		return append(l, r...), lok && rok
	}
	left, lok := linOf(e.Kids[0], sub, strict)
	right, rok := linOf(e.Kids[1], sub, strict)
	if !lok || !rok {
		return nil, false
	}
	d := left.plus(right, -1)
	if !d.inRange() {
		return nil, false
	}
	switch e.Name {
	case "==":
		// An equation is two difference constraints.
		low, high := d, d.negated()
		a, aok := low.asIneq()
		b, bok := high.asIneq()
		return []ineq{a, b}, aok && bok
	case "<":
		d.k++
	case "<=":
	case ">":
		d = d.negated()
		d.k++
	case ">=":
		d = d.negated()
	default:
		return nil, false
	}
	c, ok := d.asIneq()
	return []ineq{c}, ok
}

// assuming returns the scope inside the then-branch of `if cond`. A true `a and b`
// gives the facts of a and of b, each on its own, so a conjunct outside the fragment
// gives none and costs the others nothing; any other condition gives facts only when
// the whole of it is in the fragment. `not e` is the else-branch fact of e. A condition the
// checker reads as false leaves facts that no value satisfies (deadIfTrue).
func (s scope) assuming(cond *Expr) scope {
	if deadIfTrue(cond) {
		return s.unreachable()
	}
	if cond.Tag == NBin && cond.Name == "or" {
		// The checker splits a fact `a or b` into cases; the branch is dead when each
		// case has facts no value satisfies.
		if !consistent(s.assuming(cond.Kids[0]).facts) && !consistent(s.assuming(cond.Kids[1]).facts) {
			return s.unreachable()
		}
	}
	if cond.Tag == NNot {
		return s.refuting(cond.Kids[0])
	}
	if cond.Tag == NBin && cond.Name == "and" {
		// A true `a and b` gives a and b, each as a fact of its own, so a conjunct
		// outside the fragment loses only its own facts (design.md#narrowing).
		return s.assuming(cond.Kids[0]).assuming(cond.Kids[1])
	}
	atoms, ok := atomsOf(cond, nil, false)
	if !ok {
		return s
	}
	s.facts = append(slices.Clone(s.facts), atoms...)
	return s
}

// refuting returns the scope inside the else-branch of `if cond`. A false comparison
// gives its negation, and a false `or` gives the negation of each side that is a
// comparison in the fragment; a false `and` gives nothing. A false `not e` is a true
// e. A condition the checker reads as true leaves facts that no value satisfies
// (deadIfFalse; design.md#narrowing).
func (s scope) refuting(cond *Expr) scope {
	if deadIfFalse(cond) {
		return s.unreachable()
	}
	if cond.Tag == NNot {
		return s.assuming(cond.Kids[0])
	}
	s.facts = append(slices.Clone(s.facts), refutedAtoms(cond)...)
	return s
}

// deadIfTrue reports whether the facts of a true cond are contradictory: a fact with no
// free name is decided by evaluating it, so a conjunct that evaluates to false makes
// the branch dead (design.md#implication). `assuming` splits an `or` into its cases and
// is dead when each case is; `not e` is dead when e is dead if false.
func deadIfTrue(cond *Expr) bool {
	switch {
	case cond.Tag == NNot:
		return deadIfFalse(cond.Kids[0])
	case cond.Tag == NBin && cond.Name == "and":
		return deadIfTrue(cond.Kids[0]) || deadIfTrue(cond.Kids[1])
	}
	return foldsTo(cond, false)
}

// deadIfFalse reports whether the facts of a false cond are contradictory: `not e` is
// dead when e is dead if true, a false `or` refutes each side, and a condition that
// evaluates to true has the false fact `not true`.
func deadIfFalse(cond *Expr) bool {
	switch {
	case cond.Tag == NNot:
		return deadIfTrue(cond.Kids[0])
	case cond.Tag == NBin && cond.Name == "or":
		return deadIfFalse(cond.Kids[0]) || deadIfFalse(cond.Kids[1])
	}
	return foldsTo(cond, true)
}

func foldsTo(e *Expr, want bool) bool {
	v, ok := foldBool(e)
	return ok && v == want
}

// foldComparison evaluates a comparison of two terms made of literals: ints, or bools
// for `==` and `!=`.
func foldComparison(e *Expr) (value, closed bool) {
	if e.Tag != NBin || len(e.Kids) != 2 {
		return false, false
	}
	if e.Kids[0].Tag == NStrLit && e.Kids[1].Tag == NStrLit && (e.Name == "==" || e.Name == "!=") {
		// The decider tells two different strings apart only when neither holds a backslash,
		// because two spellings of one string may differ in escapes only.
		l, r := e.Kids[0].Str, e.Kids[1].Str
		if l != r && (strings.Contains(l, `\`) || strings.Contains(r, `\`)) {
			return false, false
		}
		return (l == r) == (e.Name == "=="), true
	}
	if e.Kids[0].Type.Kind == KBool && (e.Name == "==" || e.Name == "!=") {
		l, lok := foldBool(e.Kids[0])
		r, rok := foldBool(e.Kids[1])
		return (l == r) == (e.Name == "=="), lok && rok
	}
	l, lok := foldInt(e.Kids[0])
	r, rok := foldInt(e.Kids[1])
	if !lok || !rok {
		return false, false
	}
	switch e.Name {
	case "<":
		return l < r, true
	case "<=":
		return l <= r, true
	case ">":
		return l > r, true
	case ">=":
		return l >= r, true
	case "==":
		return l == r, true
	case "!=":
		return l != r, true
	}
	return false, false
}

// foldBool evaluates a bool term made of literals, `not`, `and`, `or` and comparisons.
func foldBool(e *Expr) (value, closed bool) {
	switch e.Tag {
	case NBoolLit:
		return e.Bool, true
	case NNot:
		v, ok := foldBool(e.Kids[0])
		return !v, ok
	case NBin:
		if e.Name == "and" || e.Name == "or" {
			l, lok := foldBool(e.Kids[0])
			r, rok := foldBool(e.Kids[1])
			if e.Name == "and" {
				return l && r, lok && rok
			}
			return l || r, lok && rok
		}
		return foldComparison(e)
	}
	return false, false
}

func foldInt(e *Expr) (int64, bool) {
	switch e.Tag {
	case NIntLit:
		return e.Int, true
	case NNeg:
		v, ok := foldInt(e.Kids[0])
		return -v, ok
	case NBin:
		if e.Name != "+" && e.Name != "-" && e.Name != "*" {
			return 0, false
		}
		l, lok := foldInt(e.Kids[0])
		r, rok := foldInt(e.Kids[1])
		if !lok || !rok {
			return 0, false
		}
		v, err := arithmetic(e.Name, l, r)
		return v.I, err == nil
	}
	return 0, false
}

func refutedAtoms(e *Expr) []ineq {
	if e.Tag != NBin {
		return nil
	}
	negated := map[string]string{"<": ">=", ">": "<=", "<=": ">", ">=": "<", "!=": "=="}
	if e.Name == "or" {
		return append(refutedAtoms(e.Kids[0]), refutedAtoms(e.Kids[1])...)
	}
	op, found := negated[e.Name]
	if !found {
		return nil
	}
	atoms, ok := atomsOf(compare(op, e.Kids[0], e.Kids[1]), nil, false)
	if !ok {
		return nil
	}
	return atoms
}

// unreachable returns the scope of code that never runs, such as the arm of a match on
// a constructor literal that names another constructor. It holds the fact 1 <= 0, which
// no int satisfies, so every demand follows there (design.md#implication).
func (s scope) unreachable() scope {
	s.facts = append(slices.Clone(s.facts), ineq{k: 1})
	return s
}

// follows reports whether the facts entail d. Facts with a negative cycle (no int
// satisfies them) describe a branch that never runs, and every demand holds there:
// design.md#implication, the same reading the checker takes.
func follows(facts []ineq, d ineq) bool {
	dist, index, ok := shortestPaths(facts, d)
	if !ok {
		return true
	}
	return dist[index[d.neg]][index[d.pos]] <= -d.k
}

// consistent reports whether some int assignment satisfies the facts. The generator
// uses it to keep a branch it writes from being dead.
func consistent(facts []ineq) bool {
	_, _, ok := shortestPaths(facts, ineq{})
	return ok
}

// shortestPaths is the all-pairs shortest-path closure of the facts' difference graph, over
// the names of the facts and of d. ok is false when the graph has a negative cycle.
func shortestPaths(facts []ineq, d ineq) (dist [][]int64, index map[string]int, ok bool) {
	index = map[string]int{"": 0}
	node := func(name string) int {
		i, found := index[name]
		if !found {
			i = len(index)
			index[name] = i
		}
		return i
	}
	for _, f := range facts {
		node(f.pos)
		node(f.neg)
	}
	node(d.pos)
	node(d.neg)
	n := len(index)
	const none = math.MaxInt64 / 4
	dist = make([][]int64, n)
	for i := range dist {
		dist[i] = slices.Repeat([]int64{none}, n)
		dist[i][i] = 0
	}
	// x_pos - x_neg <= -k is the edge neg -> pos of weight -k.
	for _, f := range facts {
		from, to := index[f.neg], index[f.pos]
		dist[from][to] = min(dist[from][to], -f.k)
	}
	for via := range n {
		for from := range n {
			for to := range n {
				if dist[from][via] < none && dist[via][to] < none {
					dist[from][to] = min(dist[from][to], dist[from][via]+dist[via][to])
				}
			}
		}
	}
	for i := range n {
		if dist[i][i] < 0 {
			return nil, nil, false
		}
	}
	return dist, index, true
}

// demandsOf lists the constraints a call of fn must meet, with the arguments written
// in the caller's variables: the predicate of each refined parameter with the
// argument for the bound variable, and the requires clause.
func demandsOf(p *Program, fn *Func, args []*Expr) ([]ineq, error) {
	sub := map[string]lin{}
	for i, param := range fn.Params {
		if l, ok := linOf(args[i], nil, false); ok {
			sub[param.Name] = l
		}
	}
	var out []ineq
	for i, param := range fn.Params {
		if param.Refined == "" {
			continue
		}
		r, _ := p.refinedType(param.Refined)
		arg, ok := sub[param.Name]
		if !ok {
			return nil, fmt.Errorf("argument %d of %s is not an int term, and %s asks for %s", i, fn.Name, param.Name, param.Refined)
		}
		atoms, ok := atomsOf(r.Pred, map[string]lin{r.Bound: arg}, true)
		if !ok {
			return nil, fmt.Errorf("refined type %s is outside the decided fragment", r.Name)
		}
		out = append(out, atoms...)
	}
	if fn.Requires != nil {
		atoms, ok := atomsOf(fn.Requires, sub, true)
		if !ok {
			return nil, fmt.Errorf("a demand of %s names an argument that is not an int term", fn.Name)
		}
		out = append(out, atoms...)
	}
	return out, nil
}

// bodyFacts are the facts a function's body starts with: its requires clause and the
// predicate of each refined parameter, as a requires does
// (design.md#precondition-discharge). Validate, the generator and lemma validation all
// read this one set, so a program is written against the facts the checker is given.
func (p *Program) bodyFacts(f *Func) []ineq {
	var facts []ineq
	if f.Requires != nil {
		facts, _ = atomsOf(f.Requires, nil, false)
	}
	for _, param := range f.Params {
		r, refined := p.refinedType(param.Refined)
		if !refined {
			continue
		}
		atoms, ok := atomsOf(r.Pred, map[string]lin{r.Bound: {coef: map[string]int64{param.Name: 1}}}, true)
		if ok {
			facts = append(facts, atoms...)
		}
	}
	return facts
}

// checkRefined holds the refined types and the guards of the functions to the
// fragment, and each name to a declaration.
func (v *validator) checkRefined() error {
	seen := map[string]bool{}
	for _, r := range v.p.Refined {
		if seen[r.Name] {
			return fmt.Errorf("refined type %s is declared twice", r.Name)
		}
		seen[r.Name] = true
		if _, clash := v.p.DataNamed(r.Name); clash {
			return fmt.Errorf("refined type %s has the name of a data type", r.Name)
		}
		if err := v.check(r.Pred, BoolT(), scope{}.with(r.Bound, IntT())); err != nil {
			return fmt.Errorf("refined type %s: %w", r.Name, err)
		}
		if _, ok := atomsOf(r.Pred, nil, false); !ok {
			return fmt.Errorf("refined type %s is outside the decided fragment", r.Name)
		}
	}
	for _, f := range v.p.Funcs {
		env := scope{}
		for _, param := range f.Params {
			if param.Refined != "" {
				if _, ok := v.p.refinedType(param.Refined); !ok || param.Type.Kind != KInt {
					return fmt.Errorf("parameter %s of %s names refined type %q", param.Name, f.Name, param.Refined)
				}
			}
			env = env.with(param.Name, param.Type)
		}
		if f.Requires == nil {
			continue
		}
		if err := v.check(f.Requires, BoolT(), env); err != nil {
			return fmt.Errorf("requires of %s: %w", f.Name, err)
		}
		if _, ok := atomsOf(f.Requires, nil, false); !ok {
			return fmt.Errorf("requires of %s is outside the decided fragment", f.Name)
		}
	}
	return nil
}

// checkDemands holds a call of a guarded function to the facts in scope: every demand
// must follow from them.
func (v *validator) checkDemands(e *Expr, fn *Func, env scope) error {
	if !fn.guarded() {
		return nil
	}
	demands, err := demandsOf(v.p, fn, e.Kids)
	if err != nil {
		return err
	}
	for _, d := range demands {
		if !follows(env.facts, d) {
			return fmt.Errorf("call of %s: %s does not follow from the facts in scope", fn.Name, d)
		}
	}
	return nil
}

func (d ineq) String() string {
	var parts []string
	if d.pos != "" {
		parts = append(parts, d.pos)
	}
	if d.neg != "" {
		parts = append(parts, "-"+d.neg)
	}
	return fmt.Sprintf("%s + %d <= 0", strings.Join(parts, " "), d.k)
}

// demandHolds is the evaluator's check of the demands of a call, with the callee's
// frame bound to the argument values. A false demand means the generator wrote a call
// the language forbids.
func (ev *evaluator) demandHolds(fn *Func, inner *frame) error {
	check := func(pred *Expr, frame *frame, what string) error {
		v, err := ev.eval(pred, frame)
		if err != nil {
			return err
		}
		if !v.B {
			return fmt.Errorf("%w: %s of %s", ErrDemand, what, fn.Name)
		}
		return nil
	}
	for _, param := range fn.Params {
		if param.Refined == "" {
			continue
		}
		r, _ := ev.refined[param.Refined]
		value := inner.lookup(param.Name)
		if err := check(r.Pred, &frame{name: r.Bound, val: value}, param.Refined+" for "+param.Name); err != nil {
			return err
		}
	}
	if fn.Requires != nil {
		return check(fn.Requires, inner, "requires")
	}
	return nil
}

// inBody is the type of p inside its function: a refined parameter is a RefinedIntT.
func (p Param) inBody() Type {
	if p.Refined != "" {
		return RefinedIntT(p.Refined)
	}
	return p.Type
}

// intNames lists the names in scope that hold an int, a refined parameter among them.
func (s scope) intNames() []string {
	var out []string
	for i := len(s.names) - 1; i >= 0; i-- {
		if s.names[i].typ.Kind == KInt {
			out = append(out, s.names[i].name)
		}
	}
	return out
}

// checkOperand is check, except that a refined parameter may stand where an int
// operand, an int argument or an int record field goes.
func (v *validator) checkOperand(e *Expr, want Type, env scope) error {
	if e.Tag == NVar && want.Kind == KInt {
		if t, found := env.lookup(e.Name); found && t.Kind == KInt && t.Name != "" {
			if !Equal(e.Type, want) || !Equal(e.Want, want) {
				return fmt.Errorf("name %s has type %s, and its context requires %s", e.Name, e.Type, want)
			}
			return nil
		}
	}
	return v.check(e, want, env)
}

// refinedNames lists the names in scope that hold a refined parameter.
func (s scope) refinedNames() []string {
	var out []string
	for i := len(s.names) - 1; i >= 0; i-- {
		if t := s.names[i].typ; t.Kind == KInt && t.Name != "" {
			out = append(out, s.names[i].name)
		}
	}
	return out
}

// bound is s with name bound to value. A `let` of a pure int term makes `name == value`
// known in its body (design.md#let-equations), as two difference constraints when the
// term is in the fragment.
func (s scope) bound(name string, value *Expr) scope {
	s = s.with(name, value.Type)
	if value.Type.Kind != KInt {
		return s
	}
	term, ok := linOf(value, nil, false)
	if !ok {
		return s
	}
	self := lin{coef: map[string]int64{name: 1}}
	for _, d := range []lin{self.plus(term, -1), term.plus(self, -1)} {
		if c, ok := d.asIneq(); ok {
			s.facts = append(slices.Clone(s.facts), c)
		}
	}
	return s
}
