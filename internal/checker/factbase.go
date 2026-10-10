package checker

import (
	"quill/internal/decider"
	"quill/internal/syntax"
)

// factBase is the known facts of one unfolding, with a decider context that
// answers questions about them. The facts only grow while an entailment unfolds,
// so the contexts keep one closure that each new fact extends, where a closure
// built for every question would repeat the same work: an unfolding asks about
// the facts once for each branch condition and each match scrutinee of every
// body it opens.
type factBase struct {
	checker *Checker
	// converted holds each fact with constructor calls read as constructor terms.
	converted []syntax.Expr
	// constructs and arrays are the constructor terms and array literals that
	// occur in the facts, in the order a walk of the facts meets them.
	constructs []*syntax.Construct
	// constructTerms is constructs as expressions, to hand to the decider.
	constructTerms []syntax.Expr
	arrays         []*syntax.Array
	plain          *decider.Context
	// expanded reads the facts with predicate aliases expanded. It is built on the
	// first question the plain context cannot answer.
	expanded  *decider.Context
	expandedN int
}

func (c *Checker) newFactBase() *factBase {
	return &factBase{checker: c, plain: decider.NewContext(c.bindings, c.typing())}
}

// sync adds the facts of known that the base has not seen. known only grows by
// appending.
func (b *factBase) sync(known []syntax.Expr) {
	for _, fact := range known[len(b.converted):] {
		converted := b.checker.constructorTerms(fact)
		b.converted = append(b.converted, converted)
		walkSyntaxUntil(converted, func(node syntax.Expr) bool {
			switch n := node.(type) {
			case *syntax.Construct:
				b.constructs = append(b.constructs, n)
				b.constructTerms = append(b.constructTerms, n)
			case *syntax.Array:
				b.arrays = append(b.arrays, n)
			}
			return false
		})
		b.plain.Assume(converted)
	}
}

// entails decides a demand from the facts without unfolding: as written, then with
// predicate aliases expanded.
func (b *factBase) entails(demand syntax.Expr) bool {
	demand = b.checker.constructorTerms(demand)
	if b.plain.Entails(demand) {
		return true
	}
	return b.expandedContext().Entails(b.checker.expandPredicateAlias(demand))
}

// equalities decides `scrutinee == candidate` for each candidate, as entails does.
func (b *factBase) equalities(scrutinee syntax.Expr, candidates []syntax.Expr) []bool {
	scrutinee = b.checker.constructorTerms(scrutinee)
	answers := b.plain.Equalities(scrutinee, candidates)
	for _, answered := range answers {
		if answered {
			return answers
		}
	}
	expanded := make([]syntax.Expr, len(candidates))
	for i, candidate := range candidates {
		expanded[i] = b.checker.expandPredicateAlias(candidate)
	}
	return b.expandedContext().Equalities(b.checker.expandPredicateAlias(scrutinee), expanded)
}

func (b *factBase) expandedContext() *decider.Context {
	c := b.checker
	if b.expanded == nil {
		b.expanded = decider.NewContext(c.bindings, c.typing())
	}
	for _, fact := range b.converted[b.expandedN:] {
		b.expanded.Assume(c.expandPredicateAlias(fact))
	}
	b.expandedN = len(b.converted)
	return b.expanded
}
