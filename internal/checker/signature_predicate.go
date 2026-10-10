package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// checkPredicateDemands checks a signature's predicate (a `requires` clause or a
// Proof goal) as a bool expression over the function's parameters, so every call
// inside it meets its own `requires` through the ordinary demand code: an index
// read `Array.at(xs, i)` needs its bounds from the conjuncts to its left, and a
// user function needs its demand likewise (design.md#predicate-demands). Predicate
// aliases expand first. A predicate that names a parameter the lambda does not
// bind is left alone, as the assumed-fact code leaves it. So is a predicate with a
// fact atom, an Effect-valued check call such as `mayRead(user, path)`: it is not a
// bool expression, so the ordinary path cannot type it (design.md#predicate-demands). span is where a
// diagnostic points: the predicate holds no source positions.
func (c *Checker) checkPredicateDemands(pred types.PredicateExpr, params []string, local map[string]localBinding, span syntax.Span) {
	for _, name := range params {
		if _, bound := local[name]; !bound {
			return
		}
	}
	pred = c.expandPredicateAliasExpr(pred)
	expression := c.constructorTerms(c.predicateSyntaxAt(pred, params, local, c.signatureSpan(span)))
	if c.hasFactAtom(expression) {
		return
	}
	// The enclosing binding's queued demands are not solved yet; this predicate's
	// are discharged on their own.
	queued := c.demands
	c.demands = nil
	c.infer(expression, local, nil)
	c.dischargeDemands()
	c.demands = queued
}

// predicateSyntaxAt is predicateSyntax with every node placed at span.
func (c *Checker) predicateSyntaxAt(pred types.PredicateExpr, params []string, local map[string]localBinding, span syntax.Span) syntax.Expr {
	return placeAt(c.predicateSyntax(pred, params, local), span)
}

// placeAt gives every node without a position the span, and every literal its
// type, as the parser does for a written expression.
func placeAt(expression syntax.Expr, span syntax.Span) syntax.Expr {
	walkSyntaxUntil(expression, func(node syntax.Expr) bool {
		if node.Info().Span.Start.Line == 0 {
			node.Info().Span = span
		}
		if literal, ok := node.(*syntax.Literal); ok && literal.Type == nil {
			switch literal.Kind {
			case syntax.IntLit:
				literal.Type = types.Int
			case syntax.StringLit:
				literal.Type = types.String
			}
		}
		return false
	})
	return expression
}

// signatureSpan is where a diagnostic about the current binding's signature
// predicate points: the start of its type signature, or of the lambda when the
// binding has none. The span is empty, so a diagnostic names its operands by
// value instead of quoting source text that is not the predicate.
func (c *Checker) signatureSpan(fallback syntax.Span) syntax.Span {
	for _, declaration := range c.currentDeclarations {
		if signature, ok := declaration.(*syntax.TypeSig); ok && signature.Name == c.currentBindingName {
			return syntax.Span{Start: signature.Span.Start, End: signature.Span.Start}
		}
	}
	return syntax.Span{Start: fallback.Start, End: fallback.Start}
}

// hasFactAtom reports whether a predicate calls a function whose result is an
// Effect: a check atom, true only once its check has run.
func (c *Checker) hasFactAtom(expression syntax.Expr) bool {
	return walkSyntaxUntil(expression, func(node syntax.Expr) bool {
		call, ok := node.(*syntax.Call)
		if !ok {
			return false
		}
		if member, ok := call.Function.(*syntax.Select); ok {
			// A service method always runs as an Effect.
			if qualifier, ok := member.Value.(*syntax.Name); ok && c.bindings[qualifier] == 0 {
				if _, service := c.services[qualifier.Text]; service {
					return true
				}
			}
		}
		result := c.callResultType(call)
		if result == nil {
			return false
		}
		_, _, _, effect := types.EffectParts(c.u.Resolve(result))
		return effect
	})
}
