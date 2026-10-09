// Package decider decides a refinement predicate at a flow point, so a value
// enters a refined type without Port.check when the predicate is provably true
// of it (design.md#refinement-decider). The fragment includes closed
// expressions and expressions over names with known intervals.
//
// Proof arithmetic is the emitted JavaScript's: a Quill int is a JavaScript
// Number, so a decimal literal rounds to IEEE-754 binary64 and +, -, * and
// negation run in binary64 (design.md#numbers-and-conditions). A proof holds of
// exactly the value the runtime computes.
//
// "Decide" is exact, never guessing: a predicate the fragment cannot fold to a
// constant is Unknown, and the checker treats Unknown exactly like NotProven,
// which is the existing diagnostic. Range information can prove more values,
// but only when the predicate holds for every value in the range
// (design.md#refined-types-are-nominal).
package decider

import (
	"math"
	"strconv"
	"strings"

	"quill/internal/syntax"
)

// Decision is the outcome of deciding one predicate over one value.
type Decision int

// Interval bounds one name at a flow point. Open bounds preserve strict
// comparisons in refined parameter declarations.
type Interval struct {
	Lo, Hi         float64
	LoOpen, HiOpen bool
	HiExpr         syntax.Expr
	HiExprOpen     bool
	HiExprs        []SymbolicUpperBound
}

type SymbolicUpperBound struct {
	Expr syntax.Expr
	Open bool
}

const (
	// Unknown means the fragment cannot decide the predicate. Always sound.
	Unknown Decision = iota
	// True means the predicate holds of the value.
	True
	// False means the predicate does not hold; the value is rejected.
	False
)

// Bindings maps a name occurrence to the identity of the binding it refers to.
// The checker records every local name it resolves, so two occurrences of one
// binding carry one id and a shadowing binding carries a different one. A name
// with no entry is a top-level name or a name in a directly built test
// predicate; it compares equal to itself by text alone. The decider never
// equates names that bind different values.
type Bindings map[*syntax.Name]int

const refinementBinderID = -1

const maxSafeInt = 9007199254740991

// Decide folds predicate with the refined type's binder bound to a closed
// value. Both inputs are syntax.Expr, so the decider never imports the checker.
func Decide(binder string, predicate, value syntax.Expr) Decision {
	v, ok := eval(value, "", 0, false)
	if !ok {
		// The value is not a closed integer expression, so no decision.
		return Unknown
	}
	return fold(predicate, binder, v)
}

// DecideEnv decides the predicate for every assignment in env. Arithmetic is
// evaluated as binary64. Multiplication of two varying intervals is unknown.
func DecideEnv(binder string, predicate, value syntax.Expr, env map[int]Interval, bindings Bindings) Decision {
	v, ok := intervalValue(value, binder, env, bindings)
	if !ok {
		return Unknown
	}
	flow := make(map[int]Interval, len(env)+1)
	for id, bounds := range env {
		flow[id] = bounds
	}
	flow[refinementBinderID] = v.bounds
	flowBindings := make(Bindings, len(bindings)+1)
	for name, id := range bindings {
		flowBindings[name] = id
	}
	bindPredicateName(predicate, binder, refinementBinderID, flowBindings)
	return foldInterval(predicate, "", flow, flowBindings)
}

// ClosedValue evaluates a closed numeric expression with emitted JavaScript
// Number arithmetic. It is used to read closed range endpoints.
func ClosedValue(x syntax.Expr) (float64, bool) {
	return eval(x, "", 0, false)
}

// ExpressionInterval bounds an arithmetic expression using known name ranges.
func ExpressionInterval(x syntax.Expr, env map[int]Interval, bindings Bindings) (Interval, bool) {
	v, ok := intervalValue(x, "", env, bindings)
	return v.bounds, ok
}

// DecidePredicateEnv decides a predicate over names with known intervals.
func DecidePredicateEnv(predicate syntax.Expr, env map[int]Interval, bindings Bindings) Decision {
	return foldInterval(predicate, "", env, bindings)
}

func bindPredicateName(expression syntax.Expr, name string, id int, bindings Bindings) {
	switch n := expression.(type) {
	case *syntax.Name:
		if n.Text == name {
			bindings[n] = id
		}
	case *syntax.Unary:
		bindPredicateName(n.Operand, name, id, bindings)
	case *syntax.Binary:
		bindPredicateName(n.Left, name, id, bindings)
		bindPredicateName(n.Right, name, id, bindings)
	case *syntax.Select:
		bindPredicateName(n.Value, name, id, bindings)
	case *syntax.Call:
		bindPredicateName(n.Function, name, id, bindings)
		for _, argument := range n.Arguments {
			bindPredicateName(argument, name, id, bindings)
		}
	}
}

func foldInterval(pred syntax.Expr, binder string, env map[int]Interval, bindings Bindings) Decision {
	switch n := pred.(type) {
	case *syntax.Binary:
		switch n.Operator {
		case syntax.And:
			return and(foldInterval(n.Left, binder, env, bindings), foldInterval(n.Right, binder, env, bindings))
		case syntax.Or:
			return or(foldInterval(n.Left, binder, env, bindings), foldInterval(n.Right, binder, env, bindings))
		case syntax.Equal:
		case syntax.NotEqual:
		case syntax.Less:
		case syntax.LessEqual:
		case syntax.Greater:
		case syntax.GreaterEqual:
		default:
			return Unknown
		}
		l, lok := intervalValue(n.Left, binder, env, bindings)
		r, rok := intervalValue(n.Right, binder, env, bindings)
		if !lok || !rok {
			return Unknown
		}
		return compareIntervals(l, r, n.Operator, bindings)
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			return not(foldInterval(n.Operand, binder, env, bindings))
		}
	}
	return Unknown
}

type numericInterval struct {
	bounds  Interval
	varying bool
	symbol  syntax.Expr
}

func intervalValue(x syntax.Expr, binder string, env map[int]Interval, bindings Bindings) (numericInterval, bool) {
	if value, ok := ClosedValue(x); ok {
		return numericInterval{bounds: Interval{Lo: value, Hi: value}}, true
	}
	for _, bounds := range env {
		if hasUpperExpr(bounds, x, bindings) {
			return numericInterval{symbol: x}, true
		}
	}
	switch n := x.(type) {
	case *syntax.Name:
		id, bound := bindings[n]
		bounds, ok := env[id]
		return numericInterval{bounds: bounds, varying: true}, bound && ok
	case *syntax.Unary:
		if n.Operator != syntax.Minus {
			return numericInterval{}, false
		}
		a, ok := intervalValue(n.Operand, binder, env, bindings)
		if !ok || a.symbol != nil {
			return numericInterval{}, false
		}
		bounds := Interval{Lo: -a.bounds.Hi, Hi: -a.bounds.Lo, LoOpen: a.bounds.HiOpen, HiOpen: a.bounds.LoOpen}
		return numericInterval{bounds: safeBounds(bounds), varying: a.varying}, true
	case *syntax.Binary:
		if n.Operator != syntax.Plus && n.Operator != syntax.Minus && n.Operator != syntax.Star {
			return numericInterval{}, false
		}
		a, aok := intervalValue(n.Left, binder, env, bindings)
		b, bok := intervalValue(n.Right, binder, env, bindings)
		if !aok || !bok || a.symbol != nil || b.symbol != nil {
			return numericInterval{}, false
		}
		if n.Operator == syntax.Star && a.varying && b.varying {
			return numericInterval{}, false
		}
		if n.Operator == syntax.Star && (symbolic(a) || symbolic(b)) {
			return numericInterval{}, false
		}
		if n.Operator == syntax.Plus {
			bounds := Interval{Lo: a.bounds.Lo + b.bounds.Lo, Hi: a.bounds.Hi + b.bounds.Hi, LoOpen: a.bounds.LoOpen || b.bounds.LoOpen, HiOpen: a.bounds.HiOpen || b.bounds.HiOpen}
			return numericInterval{bounds: safeBounds(bounds), varying: a.varying || b.varying}, true
		}
		if n.Operator == syntax.Minus {
			bounds := Interval{Lo: a.bounds.Lo - b.bounds.Hi, Hi: a.bounds.Hi - b.bounds.Lo, LoOpen: a.bounds.LoOpen || b.bounds.HiOpen, HiOpen: a.bounds.HiOpen || b.bounds.LoOpen}
			return numericInterval{bounds: safeBounds(bounds), varying: a.varying || b.varying}, true
		}
		products := []float64{a.bounds.Lo * b.bounds.Lo, a.bounds.Lo * b.bounds.Hi, a.bounds.Hi * b.bounds.Lo, a.bounds.Hi * b.bounds.Hi}
		lo, hi := products[0], products[0]
		for _, p := range products[1:] {
			if p < lo {
				lo = p
			}
			if p > hi {
				hi = p
			}
		}
		return numericInterval{bounds: safeBounds(Interval{Lo: lo, Hi: hi}), varying: a.varying || b.varying}, true
	}
	return numericInterval{}, false
}

// safeBounds drops an edge outside JavaScript's exact integer range. A proof
// may use a bound only when every runtime value represented by it stays exact.
// A closed expression is not bounded this way: it folds in binary64, the
// arithmetic the emitted JavaScript runs, so its value is the runtime value.
func safeBounds(bounds Interval) Interval {
	if bounds.Lo < -maxSafeInt || bounds.Lo > maxSafeInt {
		bounds.Lo, bounds.LoOpen = math.Inf(-1), false
	}
	if bounds.Hi < -maxSafeInt || bounds.Hi > maxSafeInt {
		bounds.Hi, bounds.HiOpen = math.Inf(1), false
	}
	return bounds
}

func compareIntervals(a, b numericInterval, op syntax.Kind, bindings Bindings) Decision {
	if op == syntax.Greater || op == syntax.GreaterEqual {
		reversed := syntax.Less
		if op == syntax.GreaterEqual {
			reversed = syntax.LessEqual
		}
		return compareIntervals(b, a, reversed, bindings)
	}
	if open, matches := symbolicUpperOpen(a.bounds, b.symbol, bindings); matches {
		switch op {
		case syntax.Less, syntax.LessEqual:
			if open || op == syntax.LessEqual {
				return True
			}
		case syntax.Greater, syntax.GreaterEqual:
			if open {
				return False
			}
		case syntax.Equal:
			if open {
				return False
			}
		case syntax.NotEqual:
			if open {
				return True
			}
		}
	}
	if symbolic(a) || symbolic(b) {
		// A known lower edge can prove 0 <= i even when i has a symbolic
		// upper edge. Other nonmatching comparisons need the unknown upper.
		if op == syntax.LessEqual && a.symbol == nil && b.symbol == nil && a.bounds.HiExpr == nil && a.bounds.Hi <= b.bounds.Lo {
			return True
		}
		return Unknown
	}
	x, y := a.bounds, b.bounds
	all, none := false, false
	switch op {
	case syntax.Less:
		all = x.Hi < y.Lo || (x.Hi == y.Lo && (x.HiOpen || y.LoOpen))
		none = x.Lo >= y.Hi
	case syntax.LessEqual:
		all = x.Hi <= y.Lo
		none = x.Lo > y.Hi || (x.Lo == y.Hi && (x.LoOpen || y.HiOpen))
	case syntax.Equal:
		all = x.Lo == x.Hi && y.Lo == y.Hi && x.Lo == y.Lo && !x.LoOpen && !x.HiOpen && !y.LoOpen && !y.HiOpen
		none = x.Hi < y.Lo || y.Hi < x.Lo
	case syntax.NotEqual:
		return not(compareIntervals(a, b, syntax.Equal, bindings))
	}
	if all {
		return True
	}
	if none {
		return False
	}
	return Unknown
}

func symbolicUpperOpen(bounds Interval, expr syntax.Expr, bindings Bindings) (bool, bool) {
	if expr == nil {
		return false, false
	}
	if bounds.HiExpr != nil && SameExpr(bounds.HiExpr, expr, bindings) {
		return bounds.HiExprOpen || bounds.HiOpen, true
	}
	for _, upper := range bounds.HiExprs {
		if SameExpr(upper.Expr, expr, bindings) {
			return upper.Open, true
		}
	}
	return false, false
}

func hasUpperExpr(bounds Interval, expr syntax.Expr, bindings Bindings) bool {
	_, found := symbolicUpperOpen(bounds, expr, bindings)
	return found
}

func symbolic(value numericInterval) bool {
	return value.bounds.HiExpr != nil || len(value.bounds.HiExprs) != 0 || value.symbol != nil
}

// SameExpr reports whether two expressions are the same value: structurally
// equal, with every name compared by the binding it refers to, never by its
// spelling. Two names with one text refer to one value only when neither is a
// shadowing binding (design.md#refinement-decider); the checker records that
// identity in bindings.
func SameExpr(left, right syntax.Expr, bindings Bindings) bool {
	switch a := left.(type) {
	case *syntax.Name:
		b, ok := right.(*syntax.Name)
		return ok && a.Text == b.Text && bindings[a] == bindings[b]
	case *syntax.Literal:
		b, ok := right.(*syntax.Literal)
		return ok && a.Kind == b.Kind && a.Value == b.Value
	case *syntax.Select:
		b, ok := right.(*syntax.Select)
		return ok && a.Field == b.Field && SameExpr(a.Value, b.Value, bindings)
	case *syntax.Call:
		b, ok := right.(*syntax.Call)
		if !ok || len(a.Arguments) != len(b.Arguments) || !SameExpr(a.Function, b.Function, bindings) {
			return false
		}
		for i := range a.Arguments {
			if !SameExpr(a.Arguments[i], b.Arguments[i], bindings) {
				return false
			}
		}
		return true
	case *syntax.Unary:
		b, ok := right.(*syntax.Unary)
		return ok && a.Operator == b.Operator && SameExpr(a.Operand, b.Operand, bindings)
	case *syntax.Binary:
		b, ok := right.(*syntax.Binary)
		return ok && a.Operator == b.Operator && SameExpr(a.Left, b.Left, bindings) && SameExpr(a.Right, b.Right, bindings)
	default:
		return false
	}
}

// eval folds an integer expression as a JavaScript Number: a literal rounds to
// IEEE-754 binary64, and +, - and * run in binary64. When bind is true, the
// name binder reads v; any other name and any call are unknown. There is no
// division: / is a float operation, not an int one (design.md#numbers-and-conditions),
// so a slash cannot appear in a well-typed closed int expression.
func eval(x syntax.Expr, binder string, v float64, bind bool) (float64, bool) {
	switch n := x.(type) {
	case *syntax.Literal:
		if n.Kind != syntax.IntLit {
			return 0, false
		}
		nv, err := strconv.ParseFloat(n.Value, 64)
		if err != nil {
			return 0, false
		}
		return nv, true
	case *syntax.Name:
		if bind && n.Text == binder {
			return v, true
		}
		return 0, false
	case *syntax.Unary:
		if n.Operator != syntax.Minus {
			return 0, false
		}
		o, ok := eval(n.Operand, binder, v, bind)
		return -o, ok
	case *syntax.Binary:
		switch n.Operator {
		case syntax.Plus:
			l, lo := eval(n.Left, binder, v, bind)
			r, ro := eval(n.Right, binder, v, bind)
			return l + r, lo && ro
		case syntax.Minus:
			l, lo := eval(n.Left, binder, v, bind)
			r, ro := eval(n.Right, binder, v, bind)
			return l - r, lo && ro
		case syntax.Star:
			l, lo := eval(n.Left, binder, v, bind)
			r, ro := eval(n.Right, binder, v, bind)
			return l * r, lo && ro
		}
	}
	return 0, false
}

// fold evaluates a bool predicate with the binder bound to v. and, or and not
// combine three-valued; a comparison folds when both sides fold; anything else —
// a call, a match, an Effect atom — is Unknown.
func fold(pred syntax.Expr, binder string, v float64) Decision {
	switch n := pred.(type) {
	case *syntax.Binary:
		switch n.Operator {
		case syntax.And:
			return and(fold(n.Left, binder, v), fold(n.Right, binder, v))
		case syntax.Or:
			return or(fold(n.Left, binder, v), fold(n.Right, binder, v))
		case syntax.Equal:
			return compare(n.Left, n.Right, binder, v, func(a, b float64) bool { return a == b })
		case syntax.NotEqual:
			return compare(n.Left, n.Right, binder, v, func(a, b float64) bool { return a != b })
		case syntax.Less:
			return compare(n.Left, n.Right, binder, v, func(a, b float64) bool { return a < b })
		case syntax.LessEqual:
			return compare(n.Left, n.Right, binder, v, func(a, b float64) bool { return a <= b })
		case syntax.Greater:
			return compare(n.Left, n.Right, binder, v, func(a, b float64) bool { return a > b })
		case syntax.GreaterEqual:
			return compare(n.Left, n.Right, binder, v, func(a, b float64) bool { return a >= b })
		}
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			return not(fold(n.Operand, binder, v))
		}
	}
	return Unknown
}

// compare folds one comparison. Either side may be the binder side; the other
// side must fold closed (a binder comparison is against a constant or a
// closed expression). A side that reads a name which is not the binder is
// unknown.
func compare(l, r syntax.Expr, binder string, v float64, rel func(float64, float64) bool) Decision {
	lb, lo := side(l, binder, v)
	rb, ro := side(r, binder, v)
	if !lo || !ro {
		return Unknown
	}
	if rel(lb, rb) {
		return True
	}
	return False
}

// side folds one side, binding the binder only if the side reads it.
func side(x syntax.Expr, binder string, v float64) (float64, bool) {
	return eval(x, binder, v, readsBinder(x, binder))
}

// readsBinder reports whether x mentions the binder, so a comparison with the
// binder on neither side still folds closed.
func readsBinder(x syntax.Expr, binder string) bool {
	switch n := x.(type) {
	case *syntax.Name:
		return n.Text == binder
	case *syntax.Literal:
		return false
	case *syntax.Unary:
		return readsBinder(n.Operand, binder)
	case *syntax.Binary:
		return readsBinder(n.Left, binder) || readsBinder(n.Right, binder)
	}
	return false
}

func and(a, b Decision) Decision {
	if a == False || b == False {
		return False
	}
	if a == True && b == True {
		return True
	}
	return Unknown
}

// Entails reports whether demand follows from the known facts (design.md#implication):
// the same atom (by binding identity, never spelling), `A and B` gives A, A
// gives `A or B`, and `not C` gives the comparison C denies — the form a false
// branch records its condition in. Facts are atoms — a bool expression or a
// check call — so a conjunction in a fact contributes both of its conjuncts.
// On top of that
// propositional part, it decides equality by congruence closure and numeric
// comparisons by difference bounds, joined with each other
// (design.md#refinement-decider): from `a == b` the closure knows `f(a) == f(b)`
// and passes each derived equality between itself and the bounds, so an equality
// substitutes one side for the other inside a bound. The join is sound and
// incomplete. Alias expansion and result facts are the checker's concern and are
// folded into the facts before this runs, after the checker has first compared
// the demand by name.
func Entails(demand syntax.Expr, facts []syntax.Expr, bindings Bindings, pureCalls ...func(*syntax.Call) bool) bool {
	var pureCall func(*syntax.Call) bool
	if len(pureCalls) != 0 {
		pureCall = pureCalls[0]
	}
	return entails(demand, closeFacts(facts), bindings, pureCall)
}

// closeFacts adds the forms of a fact the decider can read, so a demand meets
// them without a search of its own: the conjuncts of every `A and B`
// (design.md#implication: `A and B` gives A, applied transitively — a fact `A and (B and C)`
// makes A, B and C each known), and the comparison every `not C` denies. A
// false branch records its condition as `not (n <= 0)`, which is the fact
// `n > 0`; a fact only in its negated form would otherwise reach no rule at
// all. The negated form stays in the set beside its comparison, so a demand of
// either still matches, and `not (not C)` unwraps to C.
func closeFacts(facts []syntax.Expr) []syntax.Expr {
	closed := make([]syntax.Expr, 0, len(facts))
	var flatten func(syntax.Expr)
	flatten = func(fact syntax.Expr) {
		switch n := fact.(type) {
		case *syntax.Binary:
			if n.Operator == syntax.And {
				flatten(n.Left)
				flatten(n.Right)
				return
			}
		case *syntax.Unary:
			if n.Operator == syntax.Not {
				if inner, ok := n.Operand.(*syntax.Unary); ok && inner.Operator == syntax.Not {
					flatten(inner.Operand)
					return
				}
				closed = append(closed, fact)
				if comparison, ok := complement(n.Operand); ok {
					closed = append(closed, comparison)
				}
				return
			}
		}
		closed = append(closed, fact)
	}
	for _, fact := range facts {
		flatten(fact)
	}
	return closed
}

// complement returns the comparison equivalent to `not x`, when x is one: the
// negation of each ordering and of each equality, over the same two operands.
// It states no more than the fact it comes from, so it is sound whatever the
// operands hold; the whole-number step of a strict bound happens where the
// bound is recorded, in narrowFact.
func complement(x syntax.Expr) (syntax.Expr, bool) {
	comparison, ok := x.(*syntax.Binary)
	if !ok {
		return nil, false
	}
	var denied syntax.Kind
	switch comparison.Operator {
	case syntax.Less:
		denied = syntax.GreaterEqual
	case syntax.LessEqual:
		denied = syntax.Greater
	case syntax.Greater:
		denied = syntax.LessEqual
	case syntax.GreaterEqual:
		denied = syntax.Less
	case syntax.Equal:
		denied = syntax.NotEqual
	case syntax.NotEqual:
		denied = syntax.Equal
	default:
		return nil, false
	}
	return &syntax.Binary{Operator: denied, Left: comparison.Left, Right: comparison.Right}, true
}

// entails splits the facts once, builds one congruence closure over their
// equalities, and decides. Equality facts seed the closure; numeric comparison
// facts become difference bounds; everything else is an atom matched by syntax.
// The demand's subterms join the closure before it closes, so a term the demand
// introduces still takes part in congruence.
func entails(demand syntax.Expr, facts []syntax.Expr, bindings Bindings, pureCall func(*syntax.Call) bool) bool {
	cc := newCongruence(bindings, pureCall)
	var comparisons []*syntax.Binary
	for _, fact := range facts {
		binary, ok := fact.(*syntax.Binary)
		if !ok {
			continue
		}
		switch binary.Operator {
		case syntax.Equal:
			cc.unionExpr(binary.Left, binary.Right)
		case syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual:
			comparisons = append(comparisons, binary)
			cc.index(binary.Left)
			cc.index(binary.Right)
		}
	}
	for i, left := range comparisons {
		if left.Operator != syntax.LessEqual {
			continue
		}
		for _, right := range comparisons[i+1:] {
			if right.Operator == syntax.LessEqual && cc.equal(left.Left, right.Right) && cc.equal(left.Right, right.Left) {
				cc.unionExpr(left.Left, left.Right)
			}
		}
	}
	cc.index(demand)
	cc.close()
	return entailsClosed(demand, facts, comparisons, cc, bindings)
}

// entailsClosed decides one demand against the shared closure and bounds. A
// conjunction and a disjunction recurse. An equality reads the closure, and a
// numeric comparison reads the difference bounds after the closure canonicalises
// its operands. Any other demand is an atom: it is matched by binding identity
// against the facts, never by congruence, because congruence is sound only for
// pure values and an atom can be a check (design.md#fact-atoms).
func entailsClosed(demand syntax.Expr, facts []syntax.Expr, comparisons []*syntax.Binary, cc *congruence, bindings Bindings) bool {
	if binary, ok := demand.(*syntax.Binary); ok {
		switch binary.Operator {
		case syntax.And:
			return entailsClosed(binary.Left, facts, comparisons, cc, bindings) &&
				entailsClosed(binary.Right, facts, comparisons, cc, bindings)
		case syntax.Or:
			return entailsClosed(binary.Left, facts, comparisons, cc, bindings) ||
				entailsClosed(binary.Right, facts, comparisons, cc, bindings)
		case syntax.Equal:
			return cc.equal(binary.Left, binary.Right)
		case syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual:
			return intervalEntails(binary, comparisons, cc, bindings)
		}
	}
	for _, fact := range facts {
		if SameExpr(demand, fact, bindings) {
			return true
		}
	}
	return false
}

// intervalEntails decides a numeric comparison from the difference bounds the
// comparison facts state. Each fact's operands and the demand's operands are
// canonicalised through the closure first, so an equality fact substitutes one
// expression for the other inside a bound (the equality/difference-bound
// exchange of design.md#refinement-decider).
func intervalEntails(demand *syntax.Binary, comparisons []*syntax.Binary, cc *congruence, bindings Bindings) bool {
	env := make(map[int]Interval, len(comparisons))
	for _, cmp := range comparisons {
		narrowFact(env, cc.canonical(cmp.Left), cc.canonical(cmp.Right), cmp.Operator, bindings)
	}
	canonical := &syntax.Binary{
		Operator: demand.Operator,
		Left:     cc.canonical(demand.Left),
		Right:    cc.canonical(demand.Right),
	}
	return DecidePredicateEnv(canonical, env, bindings) == True
}

// narrowFact records one numeric comparison as an interval bound on its name
// side. The bound side is a closed int (a literal bound) or, for an upper edge,
// a symbolic expression carried in HiExpr, as the checker does for array lengths
// (design.md#refinement-decider). A symbolic lower edge has no representation and is
// dropped: the join stays sound by staying incomplete.
func narrowFact(env map[int]Interval, left, right syntax.Expr, op syntax.Kind, bindings Bindings) {
	name, ok := left.(*syntax.Name)
	bound := right
	if !ok {
		name, ok = right.(*syntax.Name)
		bound = left
		op = reverseComparison(op)
	}
	if !ok {
		return
	}
	id, recorded := bindings[name]
	if !recorded {
		return
	}
	if value, closed := ClosedValue(bound); closed {
		// A closed bound is int arithmetic, and int holds an integer
		// (design.md#numbers-and-conditions), so the comparison's other side is
		// an int too — float and int do not unify. A strict bound therefore
		// closes by one: `n > 0` is `n >= 1`, and `n < 5` is `n <= 4`. Without
		// the step the negated form of `n <= 0` proves nothing of `n`.
		var interval Interval
		switch op {
		case syntax.Greater:
			interval = Interval{Lo: value + 1, Hi: math.Inf(1)}
		case syntax.GreaterEqual:
			interval = Interval{Lo: value, Hi: math.Inf(1)}
		case syntax.Less:
			interval = Interval{Lo: math.Inf(-1), Hi: value - 1}
		case syntax.LessEqual:
			interval = Interval{Lo: math.Inf(-1), Hi: value}
		default:
			return
		}
		mergeBound(env, id, interval)
		return
	}
	if op == syntax.Less || op == syntax.LessEqual {
		mergeBound(env, id, Interval{Lo: math.Inf(-1), Hi: math.Inf(1), HiOpen: op == syntax.Less, HiExprOpen: op == syntax.Less, HiExpr: bound})
	}
}

// mergeBound tightens one name's interval in place, keeping the tightest lower
// and upper edges, as the checker's intersectBound does.
func mergeBound(env map[int]Interval, id int, next Interval) {
	prior, ok := env[id]
	if !ok {
		env[id] = next
		return
	}
	if next.HiExpr != nil {
		if prior.HiExpr != nil && SameExpr(prior.HiExpr, next.HiExpr, nil) {
			prior.HiExprOpen = prior.HiExprOpen || next.HiExprOpen || next.HiOpen
		} else if !hasUpperExpr(prior, next.HiExpr, nil) {
			prior.HiExprs = append(prior.HiExprs, SymbolicUpperBound{Expr: next.HiExpr, Open: next.HiExprOpen || next.HiOpen})
		} else if next.HiExprOpen || next.HiOpen {
			for i := range prior.HiExprs {
				if SameExpr(prior.HiExprs[i].Expr, next.HiExpr, nil) {
					prior.HiExprs[i].Open = true
				}
			}
		}
	}
	for _, upper := range next.HiExprs {
		if !hasUpperExpr(prior, upper.Expr, nil) {
			prior.HiExprs = append(prior.HiExprs, upper)
		} else if upper.Open {
			if prior.HiExpr != nil && SameExpr(prior.HiExpr, upper.Expr, nil) {
				prior.HiExprOpen = true
			}
			for i := range prior.HiExprs {
				if SameExpr(prior.HiExprs[i].Expr, upper.Expr, nil) {
					prior.HiExprs[i].Open = true
				}
			}
		}
	}
	if next.Lo > prior.Lo || (next.Lo == prior.Lo && next.LoOpen) {
		prior.Lo, prior.LoOpen = next.Lo, next.LoOpen
	}
	if next.Hi < prior.Hi || (next.Hi == prior.Hi && next.HiOpen && !prior.HiOpen) {
		prior.Hi, prior.HiOpen = next.Hi, next.HiOpen
		if next.HiExpr != nil {
			prior.HiExpr = next.HiExpr
			prior.HiExprOpen = next.HiExprOpen || next.HiOpen
		}
	}
	env[id] = prior
}

func reverseComparison(op syntax.Kind) syntax.Kind {
	switch op {
	case syntax.Greater:
		return syntax.Less
	case syntax.GreaterEqual:
		return syntax.LessEqual
	case syntax.Less:
		return syntax.Greater
	case syntax.LessEqual:
		return syntax.GreaterEqual
	default:
		return op
	}
}

// congruence is a congruence closure over expression terms: union-find plus the
// closure step that merges two applications whose functions and arguments are
// already merged (design.md#refinement-decider, from Nelson and Oppen, JACM 1980). A
// term is a name, a literal, a field select, a call, a unary or a binary; names
// are identified by the binding they refer to, never by spelling. Any other node
// is an opaque leaf, distinct from every other node, so it only ever merges by
// an explicit equality.
type congruence struct {
	bindings Bindings
	pureCall func(*syntax.Call) bool
	byKey    map[string]int
	opaque   map[syntax.Expr]int
	terms    []cterm
	parent   []int
	rank     []uint8
}

// cterm is one term in the closure. The kind names which fields hold; args holds
// the child term indexes for the compound kinds (a call's first child is its
// function). expr is the first node that introduced the term, used to
// canonicalise an operand back to syntax.
type cterm struct {
	kind    ctermKind
	key     string
	text    string
	id      int
	litKind syntax.Kind
	value   string
	op      syntax.Kind
	field   string
	args    []int
	expr    syntax.Expr
}

type ctermKind uint8

const (
	ctName ctermKind = iota
	ctLiteral
	ctSelect
	ctCall
	ctUnary
	ctBinary
	ctOpaque
)

func newCongruence(bindings Bindings, pureCall func(*syntax.Call) bool) *congruence {
	return &congruence{bindings: bindings, pureCall: pureCall, byKey: map[string]int{}, opaque: map[syntax.Expr]int{}}
}

// index returns the term index for x, creating it and its subterms, deduplicated
// by structure so that two structurally equal expressions are one term.
func (c *congruence) index(x syntax.Expr) int {
	switch n := x.(type) {
	case *syntax.Name:
		return c.atom(ctName, nameKey(n.Text, c.bindings[n]), n.Text, c.bindings[n], 0, "", x)
	case *syntax.Literal:
		return c.atom(ctLiteral, literalKey(n.Kind, n.Value), "", 0, n.Kind, n.Value, x)
	case *syntax.Select:
		v := c.index(n.Value)
		key := "S" + n.Field + "#" + strconv.Itoa(v)
		if i, ok := c.byKey[key]; ok {
			return i
		}
		i := c.newTerm(cterm{kind: ctSelect, key: key, field: n.Field, args: []int{v}, expr: x})
		c.byKey[key] = i
		return i
	case *syntax.Call:
		if c.pureCall == nil || !c.pureCall(n) {
			return c.opaqueTerm(x)
		}
		f := c.index(n.Function)
		args := make([]int, len(n.Arguments))
		key := c.callKey(f, n.Arguments, args)
		if i, ok := c.byKey[key]; ok {
			return i
		}
		all := make([]int, 0, len(args)+1)
		all = append(all, f)
		all = append(all, args...)
		i := c.newTerm(cterm{kind: ctCall, key: key, args: all, expr: x})
		c.byKey[key] = i
		return i
	case *syntax.Construct:
		name, ok := n.Constructor.(*syntax.Name)
		if !ok {
			return c.opaqueTerm(x)
		}
		args := make([]int, len(n.Fields))
		key := "K" + name.Text
		for i, field := range n.Fields {
			args[i] = c.index(field.Value)
			key += "#" + field.Name + "=" + strconv.Itoa(args[i])
		}
		if i, ok := c.byKey[key]; ok {
			return i
		}
		termArgs := append([]int(nil), args...)
		i := c.newTerm(cterm{kind: ctCall, key: key, text: name.Text, args: termArgs, expr: x})
		c.byKey[key] = i
		return i
	case *syntax.Unary:
		o := c.index(n.Operand)
		key := "U" + strconv.Itoa(int(n.Operator)) + "#" + strconv.Itoa(o)
		if i, ok := c.byKey[key]; ok {
			return i
		}
		i := c.newTerm(cterm{kind: ctUnary, key: key, op: n.Operator, args: []int{o}, expr: x})
		c.byKey[key] = i
		return i
	case *syntax.Binary:
		l := c.index(n.Left)
		r := c.index(n.Right)
		key := "B" + strconv.Itoa(int(n.Operator)) + "#" + strconv.Itoa(l) + "#" + strconv.Itoa(r)
		if i, ok := c.byKey[key]; ok {
			return i
		}
		i := c.newTerm(cterm{kind: ctBinary, key: key, op: n.Operator, args: []int{l, r}, expr: x})
		c.byKey[key] = i
		return i
	default:
		return c.opaqueTerm(x)
	}
}

func (c *congruence) opaqueTerm(x syntax.Expr) int {
	if i, ok := c.opaque[x]; ok {
		return i
	}
	i := c.newTerm(cterm{kind: ctOpaque, expr: x})
	c.opaque[x] = i
	return i
}

// callKey builds a call's structural key while filling args with the argument
// term indexes, so the key and the children are computed in one walk.
func (c *congruence) callKey(f int, arguments []syntax.Expr, args []int) string {
	var sb strings.Builder
	sb.WriteString("C")
	sb.WriteString(strconv.Itoa(len(arguments)))
	sb.WriteByte('#')
	sb.WriteString(strconv.Itoa(f))
	for i, a := range arguments {
		args[i] = c.index(a)
		sb.WriteByte('#')
		sb.WriteString(strconv.Itoa(args[i]))
	}
	return sb.String()
}

// atom returns the term index for a name or a literal, deduplicated by key.
func (c *congruence) atom(kind ctermKind, key, text string, id int, litKind syntax.Kind, value string, x syntax.Expr) int {
	if i, ok := c.byKey[key]; ok {
		return i
	}
	i := c.newTerm(cterm{kind: kind, key: key, text: text, id: id, litKind: litKind, value: value, expr: x})
	c.byKey[key] = i
	return i
}

func (c *congruence) newTerm(t cterm) int {
	i := len(c.terms)
	c.terms = append(c.terms, t)
	c.parent = append(c.parent, i)
	c.rank = append(c.rank, 0)
	return i
}

// nameKey identifies a name by its text and the binding it refers to, so a
// shadowing binding of one spelling is a different term.
func nameKey(text string, id int) string {
	return "N" + strconv.Itoa(id) + "#" + text
}

func literalKey(kind syntax.Kind, value string) string {
	return "L" + strconv.Itoa(int(kind)) + "#" + value
}

func (c *congruence) find(i int) int {
	for c.parent[i] != i {
		c.parent[i] = c.parent[c.parent[i]]
		i = c.parent[i]
	}
	return i
}

func (c *congruence) union(a, b int) bool {
	ra, rb := c.find(a), c.find(b)
	if ra == rb {
		return false
	}
	if c.rank[ra] < c.rank[rb] {
		ra, rb = rb, ra
	}
	c.parent[rb] = ra
	if c.rank[ra] == c.rank[rb] {
		c.rank[ra]++
	}
	return true
}

// unionExpr merges the terms for two expressions, indexing both.
func (c *congruence) unionExpr(a, b syntax.Expr) bool {
	return c.union(c.index(a), c.index(b))
}

// close runs the congruence step to a fixed point: any two compound terms whose
// operator matches and whose children are pairwise merged become one class.
func (c *congruence) close() {
	for changed := true; changed; {
		changed = false
		sig := make(map[string]int, len(c.terms))
		for i := range c.terms {
			if !compound(c.terms[i].kind) {
				continue
			}
			s := c.signature(i)
			if j, ok := sig[s]; ok {
				if c.union(i, j) {
					changed = true
				}
			} else {
				sig[s] = i
			}
		}
	}
}

func compound(kind ctermKind) bool {
	return kind == ctSelect || kind == ctCall || kind == ctUnary || kind == ctBinary
}

// signature names a compound term by its operator and the class of each child.
func (c *congruence) signature(i int) string {
	t := c.terms[i]
	var sb strings.Builder
	switch t.kind {
	case ctSelect:
		sb.WriteString("S")
		sb.WriteString(t.field)
	case ctCall:
		sb.WriteString("C")
	default:
		sb.WriteString(strconv.Itoa(int(t.op)))
	}
	for _, a := range t.args {
		sb.WriteByte('#')
		sb.WriteString(strconv.Itoa(c.find(a)))
	}
	return sb.String()
}

// equal reports whether two expressions are in one class after closure.
func (c *congruence) equal(a, b syntax.Expr) bool {
	return c.find(c.index(a)) == c.find(c.index(b))
}

// canonical rewrites an expression to the first node of its class, so two equal
// expressions become one node and an equality substitutes inside a bound.
func (c *congruence) canonical(x syntax.Expr) syntax.Expr {
	return c.terms[c.find(c.index(x))].expr
}

func or(a, b Decision) Decision {
	if a == True || b == True {
		return True
	}
	if a == False && b == False {
		return False
	}
	return Unknown
}

func not(a Decision) Decision {
	switch a {
	case True:
		return False
	case False:
		return True
	}
	return Unknown
}
