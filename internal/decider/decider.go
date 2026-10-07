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
}

const (
	// Unknown means the fragment cannot decide the predicate. Always sound.
	Unknown Decision = iota
	// True means the predicate holds of the value.
	True
	// False means the predicate does not hold; the value is rejected.
	False
)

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
func DecideEnv(binder string, predicate, value syntax.Expr, env map[string]Interval) Decision {
	v, ok := intervalValue(value, binder, env)
	if !ok {
		return Unknown
	}
	flow := make(map[string]Interval, len(env)+1)
	for name, bounds := range env {
		flow[name] = bounds
	}
	flow[binder] = v.bounds
	return foldInterval(predicate, binder, flow)
}

// ClosedValue evaluates a closed numeric expression with emitted JavaScript
// Number arithmetic. It is used to read closed range endpoints.
func ClosedValue(x syntax.Expr) (float64, bool) {
	return eval(x, "", 0, false)
}

// ExpressionInterval bounds an arithmetic expression using known name ranges.
func ExpressionInterval(x syntax.Expr, env map[string]Interval) (Interval, bool) {
	v, ok := intervalValue(x, "", env)
	return v.bounds, ok
}

func foldInterval(pred syntax.Expr, binder string, env map[string]Interval) Decision {
	switch n := pred.(type) {
	case *syntax.Binary:
		switch n.Operator {
		case syntax.And:
			return and(foldInterval(n.Left, binder, env), foldInterval(n.Right, binder, env))
		case syntax.Or:
			return or(foldInterval(n.Left, binder, env), foldInterval(n.Right, binder, env))
		case syntax.Equal:
		case syntax.NotEqual:
		case syntax.Less:
		case syntax.LessEqual:
		case syntax.Greater:
		case syntax.GreaterEqual:
		default:
			return Unknown
		}
		l, lok := intervalValue(n.Left, binder, env)
		r, rok := intervalValue(n.Right, binder, env)
		if !lok || !rok {
			return Unknown
		}
		return compareIntervals(l, r, n.Operator)
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			return not(foldInterval(n.Operand, binder, env))
		}
	}
	return Unknown
}

type numericInterval struct {
	bounds  Interval
	varying bool
}

func intervalValue(x syntax.Expr, binder string, env map[string]Interval) (numericInterval, bool) {
	if value, ok := ClosedValue(x); ok {
		return numericInterval{bounds: Interval{Lo: value, Hi: value}}, true
	}
	switch n := x.(type) {
	case *syntax.Name:
		bounds, ok := env[n.Text]
		return numericInterval{bounds: bounds, varying: true}, ok
	case *syntax.Unary:
		if n.Operator != syntax.Minus {
			return numericInterval{}, false
		}
		a, ok := intervalValue(n.Operand, binder, env)
		if !ok {
			return numericInterval{}, false
		}
		return numericInterval{bounds: Interval{Lo: -a.bounds.Hi, Hi: -a.bounds.Lo, LoOpen: a.bounds.HiOpen, HiOpen: a.bounds.LoOpen}, varying: a.varying}, true
	case *syntax.Binary:
		if n.Operator != syntax.Plus && n.Operator != syntax.Minus && n.Operator != syntax.Star {
			return numericInterval{}, false
		}
		a, aok := intervalValue(n.Left, binder, env)
		b, bok := intervalValue(n.Right, binder, env)
		if !aok || !bok {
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

func compareIntervals(a, b numericInterval, op syntax.Kind) Decision {
	x, y := a.bounds, b.bounds
	all, none := false, false
	switch op {
	case syntax.Less:
		all = x.Hi < y.Lo || (x.Hi == y.Lo && (x.HiOpen || y.LoOpen))
		none = x.Lo >= y.Hi
	case syntax.LessEqual:
		all = x.Hi <= y.Lo
		none = x.Lo > y.Hi || (x.Lo == y.Hi && (x.LoOpen || y.HiOpen))
	case syntax.Greater:
		return compareIntervals(b, a, syntax.Less)
	case syntax.GreaterEqual:
		return compareIntervals(b, a, syntax.LessEqual)
	case syntax.Equal:
		all = x.Lo == x.Hi && y.Lo == y.Hi && x.Lo == y.Lo && !x.LoOpen && !x.HiOpen && !y.LoOpen && !y.HiOpen
		none = x.Hi < y.Lo || y.Hi < x.Lo
	case syntax.NotEqual:
		return not(compareIntervals(a, b, syntax.Equal))
	}
	if all {
		return True
	}
	if none {
		return False
	}
	return Unknown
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
