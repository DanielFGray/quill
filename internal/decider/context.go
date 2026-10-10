package decider

import "quill/internal/syntax"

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
			cc.unionExpr(binary.Left, binary.Right)
		case syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual:
			cc.index(binary.Left)
			cc.index(binary.Right)
		}
	}
	// A known pure call atom is the equation `call == true`, and a known
	// `not call` is `call == false`. The closure then matches the atom under
	// equal arguments, not only under identical spelling. An impure call is an
	// opaque term, so no other expression can merge with it.
	for _, fact := range facts {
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
		case *syntax.Call:
			cc.unionExpr(n, trueName)
		case *syntax.Unary:
			if call, ok := n.Operand.(*syntax.Call); ok && n.Operator == syntax.Not {
				cc.unionExpr(call, falseName)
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
			if right.Operator == syntax.LessEqual && x.cc.equal(left.Left, right.Right) && x.cc.equal(left.Right, right.Left) {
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
	return contradictoryBounds(x.comparisons, x.cc, x.bindings) || x.cc.equal(trueName, falseName)
}
