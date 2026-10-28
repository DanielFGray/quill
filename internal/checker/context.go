package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

func implementationContextPredicateValid(implementation *syntax.ImplementDecl, predicate syntax.ProtocolConstraint) bool {
	if len(predicate.Args) == 0 {
		return false
	}
	for _, argument := range predicate.Args {
		variable, ok := argument.(types.Var)
		if !ok {
			return false
		}
		found := false
		for _, head := range implementation.Args {
			found = found || typeMentionsVar(head, variable.Name)
		}
		if !found {
			return false
		}
	}
	return true
}

func implementationContextVariablesValid(implementation *syntax.ImplementDecl) bool {
	for _, predicate := range implementation.Context {
		if !implementationContextPredicateValid(implementation, predicate) {
			return false
		}
	}
	return true
}

func (c *Checker) implementationFor(predicate types.Predicate) (implementationInfo, []types.Predicate, bool) {
	protocol := c.protocols[predicateID(predicate)].declaration
	if protocol == nil || len(predicate.Args) != len(protocol.Params) {
		return implementationInfo{}, nil, false
	}
	var constructors []DeclarationID
	for _, index := range determiningParameters(protocol) {
		constructor, concrete := typeConstructorID(c.u.Resolve(predicate.Args[index]))
		if !concrete {
			return implementationInfo{}, nil, false
		}
		constructors = append(constructors, constructor)
	}
	key := NewImplementationKey(predicateID(predicate), constructors...)
	implementation, found := c.implementations[key]
	if !found {
		implementation, found = c.externalImplementations[key]
	}
	if !found {
		return implementationInfo{}, nil, false
	}
	// One tuple unification shares instance variables across every operand and
	// output. A mismatch rolls back the whole match, including output improvement.
	scheme := c.u.InstantiateQualified(types.Qualified{Type: types.Function(implementation.args, types.Unit), Predicates: implementation.context})
	if err := c.u.UnifyTypes(scheme.Type.(types.Func).Parameters(), predicate.Args); err != nil {
		return implementationInfo{}, nil, false
	}
	return implementation, scheme.Predicates, true
}

// Call inference needs determined results before field access. Failed searches
// remain constraints and receive their diagnostic when the binding finishes.
// A predicate that reduces to nothing is discharged: its instance or derived
// output is already unified, so it leaves the working set. Reducing a Gather
// again would build a new row tail that only renames the one the first
// reduction bound, and the fixpoint test on printed constraints would read
// that renaming as progress without end.
func (c *Checker) improveKnownInstances(predicates []types.Predicate) {
	pending := predicates
	for len(pending) > 0 {
		before := make([]string, len(pending))
		for i, predicate := range pending {
			before[i] = constraintKey(resolvePredicate(c.u.Resolve, predicate))
		}
		var open []types.Predicate
		for _, predicate := range pending {
			reduced, failed := c.reducePredicate(predicate)
			if len(reduced) > 0 || failed != nil {
				open = append(open, predicate)
			}
		}
		changed := false
		for i, predicate := range pending {
			changed = changed || before[i] != constraintKey(resolvePredicate(c.u.Resolve, predicate))
		}
		if !changed {
			return
		}
		pending = open
	}
}

// Reduction follows the Haskell 98 context rule: each recursive requirement
// selects a variable from the head, removing that head's constructor.
func (c *Checker) reducePredicate(predicate types.Predicate) ([]types.Predicate, *types.Predicate) {
	predicate = resolvePredicate(c.u.Resolve, predicate)
	if predicateID(predicate) == CoreGatherDeclarationID {
		reduced, failed, _ := c.reduceGather(predicate)
		return reduced, failed
	}
	if len(predicate.Args) == 0 {
		return nil, &predicate
	}
	protocol := c.protocols[predicateID(predicate)].declaration
	if protocol == nil || len(predicate.Args) != len(protocol.Params) {
		return nil, &predicate
	}
	for _, index := range determiningParameters(protocol) {
		if _, concrete := typeConstructorID(predicate.Args[index]); !concrete {
			if c.improveDependencyInstances(predicate, protocol) {
				return c.reducePredicate(predicate)
			}
			return []types.Predicate{predicate}, nil
		}
	}
	_, context, found := c.implementationFor(predicate)
	if !found {
		return nil, &predicate
	}
	var reduced []types.Predicate
	for _, requirement := range context {
		predicates, failed := c.reducePredicate(requirement)
		if failed != nil {
			return nil, failed
		}
		reduced = append(reduced, predicates...)
	}
	return reduced, nil
}

func (c *Checker) implementationSuperclassPredicates(implementation implementationInfo) []types.Predicate {
	protocol := c.protocols[implementation.key.Protocol].declaration
	replacements := map[string]types.Type{}
	for i, parameter := range protocol.Params {
		replacements[parameter.Name] = implementation.args[i]
	}
	predicates := append([]types.Predicate(nil), c.protocols[implementation.key.Protocol].requires...)
	for i, predicate := range predicates {
		predicates[i].Args = make([]types.Type, len(predicate.Args))
		for j, argument := range predicate.Args {
			predicates[i].Args[j] = c.u.Substitute(argument, replacements)
		}
	}
	return predicates
}
