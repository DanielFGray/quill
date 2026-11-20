package checker

import (
	"slices"

	"quill/internal/syntax"
	"quill/internal/types"
)

// finishRecursiveConstraints closes the constraint equations of a typing group.
// Open references share the member's type during inference; their predicates
// become known only after all member bodies have been checked.
func (c *Checker) finishRecursiveConstraints(group []int, declarations []syntax.Decl, checked map[int]Binding) {
	// Constraint propagation needs successful inference; incomplete types would
	// produce secondary diagnostics after the original inference error.
	if len(c.diagnostics) > 0 {
		return
	}
	members := map[DeclarationID]int{}
	for _, index := range group {
		bind := checked[index]
		if c.state.open[bind.Name] && c.scope.id(bind.Name) != (DeclarationID{}) {
			members[c.scope.id(bind.Name)] = index
		}
	}
	for changed := true; changed; {
		changed = false
		for _, index := range group {
			bind := checked[index]
			wanted := append([]types.Predicate(nil), bind.Dictionaries...)
			walkExpr(bind.Value, nil, func(expression, _ Expr) {
				name, ok := expression.(*Name)
				if !ok {
					return
				}
				target, ok := members[name.Declaration]
				if !ok {
					return
				}
				name.Predicates = checked[target].Dictionaries
				wanted = append(wanted, name.Predicates...)
			})
			wanted = c.resolvePredicates(wanted, bind.Value.Info().Span)
			var declared []types.Predicate
			if own := c.own(bind.Name); own != nil {
				declared = own.predicates
			}
			switch decl := declarations[index].(type) {
			case *syntax.ValueDecl:
				declared = append(declared, syntaxPredicates(decl.Constraints)...)
			case *syntax.RecDecl:
				declared = append(declared, syntaxPredicates(decl.Constraints)...)
			}
			if c.signatureOf(bind.Name) != nil || hasExplicitBindingType(declarations[index]) || len(declared) > 0 {
				for _, predicate := range wanted {
					if !c.predicateEntailed(bind.Dictionaries, predicate) {
						c.report(bind.Value.Info().Span, bind.Name, c.constraintDiagnostic("missing constraint", predicate), nil, nil)
					}
				}
				continue
			}
			if !slices.EqualFunc(wanted, bind.Dictionaries, func(a, b types.Predicate) bool { return predicateEqual(c.u, a, b) }) {
				for _, predicate := range wanted {
					if !c.predicateEntailed(bind.Dictionaries, predicate) && c.predicateHasAmbiguousVariable(predicate, bind.Type, wanted) {
						c.report(bind.Value.Info().Span, bind.Name, c.constraintDiagnostic("ambiguous constraint", predicate), nil, nil)
					}
				}
				bind.Dictionaries = wanted
				checked[index] = bind
				changed = true
			}
		}
	}
	for _, index := range group {
		bind := checked[index]
		c.define(bind.Name).scheme = &types.Qualified{Type: c.u.Resolve(bind.Type), Predicates: append(slices.Clip(bind.Dictionaries), c.distinctPredicates(bind.Type)...)}
	}
}
