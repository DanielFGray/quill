package decider

import (
	"math"
	"strconv"

	"quill/internal/syntax"
)

// Context is a congruence closure over a growing set of facts, for a caller that
// asks many questions of facts that mostly stay put. Assume adds facts; Entails
// and Equalities answer from the closure they share, where the package-level
// Entails builds a closure for each demand.
//
// Sharing is sound because a term a question adds only extends the closure with
// equalities that follow from the facts, and a fact only adds. A shared closure
// can prove a demand that a closure built for that demand alone could not, when
// the proof runs through a term an earlier question added; it never proves one
// the facts do not entail.
type Context struct {
	bindings    Bindings
	typing      Typing
	cc          *congruence
	facts       []syntax.Expr
	comparisons []*syntax.Binary
	// merged is the closure's merge count when the difference graph was built; a
	// merge makes the graph's vertex classes stale.
	merged int
}

// NewContext returns a context that assumes nothing.
func NewContext(bindings Bindings, typing Typing) *Context {
	return &Context{bindings: bindings, typing: typing, cc: newCongruence(bindings, typing)}
}

// Assume adds facts to the context. Each conjunct of an `A and B` fact and the
// comparison that a `not C` fact denies is read as in Entails.
func (x *Context) Assume(facts ...syntax.Expr) {
	facts = closeFacts(facts, x.typing)
	cc := x.cc
	x.facts = append(x.facts, facts...)
	added := len(x.comparisons)
	for _, fact := range facts {
		if binary, ok := fact.(*syntax.Binary); ok {
			switch binary.Operator {
			case syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual:
				x.comparisons = append(x.comparisons, binary)
			case syntax.Equal:
				// An equation that cannot merge still orders its sides.
				if !x.identical(binary) {
					x.comparisons = append(x.comparisons,
						&syntax.Binary{Operator: syntax.LessEqual, Left: binary.Left, Right: binary.Right},
						&syntax.Binary{Operator: syntax.LessEqual, Left: binary.Right, Right: binary.Left})
				}
			}
		}
	}
	for _, fact := range facts {
		binary, ok := fact.(*syntax.Binary)
		if !ok {
			continue
		}
		switch binary.Operator {
		case syntax.Equal:
			if x.identical(binary) {
				cc.unionExpr(binary.Left, binary.Right)
			}
		case syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual:
			cc.index(binary.Left)
			cc.index(binary.Right)
		}
	}
	// A known bool name `b` is the equation `b == true`, so a demand `b == true`
	// is met by `if b`; `not b` likewise gives `b == false`.
	// A known pure call atom is the equation `call == true`, and a known
	// `not call` is `call == false`. The closure then matches the atom under
	// equal arguments, not only under identical spelling. An impure call is an
	// opaque term, so no other expression can merge with it.
	for _, fact := range facts {
		// A fact with no free name has one value, so it is decided by evaluating
		// it; a fact that evaluates to false holds nowhere (design.md#implication).
		if foldInterval(fact, "", nil, x.bindings) == False {
			cc.unionExpr(falseName, trueName)
		}
		switch n := fact.(type) {
		case *syntax.Binary:
			// The comparison `p == q` is itself a bool term, so a branch
			// condition that tests it meets the fact through congruence.
			switch n.Operator {
			case syntax.Equal:
				cc.unionExpr(n, trueName)
			case syntax.NotEqual:
				cc.unionExpr(&syntax.Binary{Operator: syntax.Equal, Left: n.Left, Right: n.Right}, falseName)
				cc.unionExpr(&syntax.Binary{Operator: syntax.Equal, Left: n.Right, Right: n.Left}, falseName)
			}
		case *syntax.Literal:
			// The fact `false` holds nowhere, so the facts entail every demand.
			if n.Kind == syntax.False {
				cc.unionExpr(falseName, trueName)
			}
		case *syntax.Call, *syntax.Name:
			cc.unionExpr(n, trueName)
		case *syntax.Unary:
			if n.Operator != syntax.Not {
				break
			}
			switch atom := n.Operand.(type) {
			case *syntax.Call, *syntax.Name:
				cc.unionExpr(atom, falseName)
			}
		}
	}
	if len(x.comparisons) > added {
		x.antisymmetry()
	}
	cc.differences = nil
}

// antisymmetry merges the two sides of `a <= b` with `b <= a`.
func (x *Context) antisymmetry() {
	for i, left := range x.comparisons {
		if left.Operator != syntax.LessEqual {
			continue
		}
		for _, right := range x.comparisons[i+1:] {
			if right.Operator == syntax.LessEqual && x.cc.equal(left.Left, right.Right) && x.cc.equal(left.Right, right.Left) && x.floatFree(left.Left) && x.floatFree(left.Right) {
				x.cc.unionExpr(left.Left, left.Right)
			}
		}
	}
}

// Entails reports whether the assumed facts entail the demand.
func (x *Context) Entails(demand syntax.Expr) bool {
	if x.settle(demand) {
		return true
	}
	return entailsClosed(demand, x.facts, x.comparisons, x.cc, x.bindings)
}

// Equalities decides, for each candidate, whether the facts entail
// `scrutinee == candidate`.
func (x *Context) Equalities(scrutinee syntax.Expr, candidates []syntax.Expr) []bool {
	x.cc.index(scrutinee)
	answers := make([]bool, len(candidates))
	if x.settle(candidates...) {
		for i := range answers {
			answers[i] = true
		}
		return answers
	}
	for i, candidate := range candidates {
		answers[i] = entailsClosed(&syntax.Binary{Operator: syntax.Equal, Left: scrutinee, Right: candidate}, x.facts, x.comparisons, x.cc, x.bindings)
	}
	return answers
}

// settle indexes the terms a question names and closes the closure over them. It
// reports whether the facts contradict themselves, which entails every demand.
func (x *Context) settle(terms ...syntax.Expr) bool {
	before := x.cc.merges
	for _, term := range terms {
		x.cc.index(term)
	}
	x.cc.close()
	if x.cc.merges != before {
		x.cc.differences = nil
	}
	return contradictoryBounds(x.comparisons, x.cc, x.bindings) || x.cc.equal(trueName, falseName) || x.cc.inconsistent()
}

// identical reports whether an equation may merge its two sides into one class.
// The closure treats equal terms as one value, so it needs identity. An equation
// the compiler made is one. A written `==` is IEEE equality for a float, which
// -0.0 and 0.0 satisfy while 1.0 / -0.0 and 1.0 / 0.0 differ, so it merges only
// when each side holds no float or one side is a nonzero number: IEEE equality
// with a nonzero number is identity. Without a merge it still gives the order
// facts, `a <= b` and `b <= a`, to the bounds (design.md#numbers-and-conditions;
// SMT-LIB keeps fp.eq apart from =, Brain, Tinelli, Ruemmer and Wahl, ARITH 2015).
func (x *Context) identical(equation *syntax.Binary) bool {
	if equation.Identity {
		return true
	}
	if x.floatFree(equation.Left) && x.floatFree(equation.Right) {
		return true
	}
	return x.nonzero(equation.Left) || x.nonzero(equation.Right)
}

// nonzero reports whether a closed expression is a finite number other than zero.
func (x *Context) nonzero(e syntax.Expr) bool {
	value, closed := ClosedValue(e)
	if !closed {
		value, closed = floatLiteralValue(e)
	}
	return closed && value != 0 && !math.IsNaN(value) && !math.IsInf(value, 0)
}

// floatLiteralValue reads a float literal, or its negation.
func floatLiteralValue(e syntax.Expr) (float64, bool) {
	switch n := e.(type) {
	case *syntax.Literal:
		if n.Kind != syntax.FloatLit {
			return 0, false
		}
		value, err := strconv.ParseFloat(n.Value, 64)
		return value, err == nil
	case *syntax.Unary:
		if n.Operator == syntax.Minus {
			value, ok := floatLiteralValue(n.Operand)
			return -value, ok
		}
	}
	return 0, false
}

// floatFree reports whether the emitted == is identity on a term: its type is
// neither a float scalar nor a bare type variable. A record, a union value or an
// array compares with DataEqual, which tells -0.0 from 0.0 and holds a NaN equal to
// itself, whatever its fields hold.
func (x *Context) floatFree(e syntax.Expr) bool {
	return x.cc.noFloat(e)
}
