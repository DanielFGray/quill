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
	"strconv"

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
		if bounds.HiExpr != nil && SameExpr(bounds.HiExpr, x, bindings) {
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
		if !ok || a.bounds.HiExpr != nil || a.symbol != nil {
			return numericInterval{}, false
		}
		return numericInterval{bounds: Interval{Lo: -a.bounds.Hi, Hi: -a.bounds.Lo, LoOpen: a.bounds.HiOpen, HiOpen: a.bounds.LoOpen}, varying: a.varying}, true
	case *syntax.Binary:
		if n.Operator != syntax.Plus && n.Operator != syntax.Minus && n.Operator != syntax.Star {
			return numericInterval{}, false
		}
		a, aok := intervalValue(n.Left, binder, env, bindings)
		b, bok := intervalValue(n.Right, binder, env, bindings)
		if !aok || !bok || a.bounds.HiExpr != nil || b.bounds.HiExpr != nil || a.symbol != nil || b.symbol != nil {
			return numericInterval{}, false
		}
		if n.Operator == syntax.Star && a.varying && b.varying {
			return numericInterval{}, false
		}
		if n.Operator == syntax.Plus {
			return numericInterval{bounds: Interval{Lo: a.bounds.Lo + b.bounds.Lo, Hi: a.bounds.Hi + b.bounds.Hi, LoOpen: a.bounds.LoOpen || b.bounds.LoOpen, HiOpen: a.bounds.HiOpen || b.bounds.HiOpen}, varying: a.varying || b.varying}, true
		}
		if n.Operator == syntax.Minus {
			return numericInterval{bounds: Interval{Lo: a.bounds.Lo - b.bounds.Hi, Hi: a.bounds.Hi - b.bounds.Lo, LoOpen: a.bounds.LoOpen || b.bounds.HiOpen, HiOpen: a.bounds.HiOpen || b.bounds.LoOpen}, varying: a.varying || b.varying}, true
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
		return numericInterval{bounds: Interval{Lo: lo, Hi: hi}, varying: a.varying || b.varying}, true
	}
	return numericInterval{}, false
}

func compareIntervals(a, b numericInterval, op syntax.Kind, bindings Bindings) Decision {
	if op == syntax.Greater || op == syntax.GreaterEqual {
		reversed := syntax.Less
		if op == syntax.GreaterEqual {
			reversed = syntax.LessEqual
		}
		return compareIntervals(b, a, reversed, bindings)
	}
	if a.bounds.HiExpr != nil && b.symbol != nil && SameExpr(a.bounds.HiExpr, b.symbol, bindings) {
		switch op {
		case syntax.Less, syntax.LessEqual:
			if a.bounds.HiOpen || op == syntax.LessEqual {
				return True
			}
		case syntax.Greater, syntax.GreaterEqual:
			return False
		case syntax.Equal:
			return False
		case syntax.NotEqual:
			return True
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

func symbolic(value numericInterval) bool {
	return value.bounds.HiExpr != nil || value.symbol != nil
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

// Entails reports whether demand follows from the known facts by propositional
// implication over atoms (design.md#implication): the same atom (by binding
// identity, never spelling), `A and B` gives A, and A gives `A or B`. It decides
// the propositional part only; alias expansion and result facts are the checker's
// concern and are folded into the facts before this runs, after the checker has
// first compared the demand by name. Facts are atoms — a bool expression or a
// check call — so a conjunction in a fact contributes both of its conjuncts.
func Entails(demand syntax.Expr, facts []syntax.Expr, bindings Bindings) bool {
	return entails(demand, closeFacts(facts), bindings)
}

// closeFacts adds the conjuncts of every `A and B` fact to the fact set, so a
// demand of one conjunct matches its own atom (design.md#implication: `A and B` gives A,
// applied transitively — a fact `A and (B and C)` makes A, B and C each known).
func closeFacts(facts []syntax.Expr) []syntax.Expr {
	closed := make([]syntax.Expr, 0, len(facts))
	var flatten func(syntax.Expr)
	flatten = func(fact syntax.Expr) {
		if and, ok := fact.(*syntax.Binary); ok && and.Operator == syntax.And {
			flatten(and.Left)
			flatten(and.Right)
			return
		}
		closed = append(closed, fact)
	}
	for _, fact := range facts {
		flatten(fact)
	}
	return closed
}

func entails(demand syntax.Expr, facts []syntax.Expr, bindings Bindings) bool {
	if binary, ok := demand.(*syntax.Binary); ok {
		switch binary.Operator {
		case syntax.And:
			return entails(binary.Left, facts, bindings) && entails(binary.Right, facts, bindings)
		case syntax.Or:
			return entails(binary.Left, facts, bindings) || entails(binary.Right, facts, bindings)
		}
	}
	for _, fact := range facts {
		if SameExpr(demand, fact, bindings) {
			return true
		}
	}
	return false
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
