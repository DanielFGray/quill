// Package decider decides a refinement predicate at a flow point, so a value
// enters a refined type without Port.check when the predicate is provably true
// of it (design.md#refinement-decider). The fragment is a closed integer
// expression — literals and arithmetic over them.
//
// Proof arithmetic is the emitted JavaScript's: a Quill int is a JavaScript
// Number, so a decimal literal rounds to IEEE-754 binary64 and +, -, * and
// negation run in binary64 (design.md#numbers-and-conditions). A proof holds of
// exactly the value the runtime computes.
//
// "Decide" is exact, never guessing: a predicate the fragment cannot fold to a
// constant is Unknown, and the checker treats Unknown exactly like NotProven,
// which is the existing diagnostic. A later slice widens the fragment to
// variables with known ranges and difference bounds; widening is what makes a
// rejected program accepted, never the other way (design.md#refined-types-are-nominal:
// the rule stays one rule, and each slice widens it).
package decider

import (
	"strconv"

	"quill/internal/syntax"
)

// Decision is the outcome of deciding one predicate over one value.
type Decision int

const (
	// Unknown means the fragment cannot decide the predicate. Always sound.
	Unknown Decision = iota
	// True means the predicate holds of the value.
	True
	// False means the predicate does not hold; the value is rejected.
	False
)

// Decide folds predicate with the refined type's binder bound to value. The
// predicate is the parser's expression from the refined-type declaration;
// value is the expression at the flow point. Both are syntax.Expr, so the
// decider never imports the checker.
func Decide(binder string, predicate, value syntax.Expr) Decision {
	v, ok := eval(value, "", 0, false)
	if !ok {
		// The value is not a closed integer expression, so no decision.
		return Unknown
	}
	return fold(predicate, binder, v)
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
