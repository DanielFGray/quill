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
	if len(predicate.Args) != 1 {
		return implementationInfo{}, nil, false
	}
	head, concrete := typeConstructorID(predicate.Args[0])
	if !concrete {
		return implementationInfo{}, nil, false
	}
	key := ImplementationKey{Protocol: predicateID(predicate), Constructor: head}
	implementation, found := c.implementations[key]
	if !found {
		implementation, found = c.externalImplementations[key]
	}
	if !found || len(implementation.args) != 1 {
		return implementationInfo{}, nil, false
	}
	replacements := map[string]types.Type{}
	if !matchImplementationType(implementation.args[0], predicate.Args[0], replacements) {
		return implementationInfo{}, nil, false
	}
	context := make([]types.Predicate, len(implementation.context))
	for i, requirement := range implementation.context {
		arguments := make([]types.Type, len(requirement.Args))
		for j, argument := range requirement.Args {
			arguments[j] = types.Substitute(argument, replacements)
		}
		context[i] = types.Predicate{Module: requirement.Module, Protocol: requirement.Protocol, Args: arguments}
	}
	return implementation, context, true
}

// Implementation heads contain only distinct variables, so matching does not
// bind inference variables or mutate the unifier.
func matchImplementationType(pattern, wanted types.Type, replacements map[string]types.Type) bool {
	switch pattern := pattern.(type) {
	case types.Var:
		replacements[pattern.Name] = wanted
		return true
	case types.RowVar:
		replacements[pattern.Name] = wanted
		return true
	case types.Apply:
		actual, ok := wanted.(types.Apply)
		if !ok || constructorID(pattern.Con) != constructorID(actual.Con) || len(pattern.Args) != len(actual.Args) {
			return false
		}
		for i, argument := range pattern.Args {
			if !matchImplementationType(argument, actual.Args[i], replacements) {
				return false
			}
		}
		return true
	default:
		return types.Equal(pattern, wanted)
	}
}

// Reduction follows the Haskell 98 context rule: each recursive requirement
// selects a variable from the head, removing that head's constructor.
func (c *Checker) reducePredicate(predicate types.Predicate) ([]types.Predicate, *types.Predicate) {
	predicate = resolvePredicate(c.u, predicate)
	if len(predicate.Args) == 0 {
		return nil, &predicate
	}
	if _, concrete := typeConstructorID(predicate.Args[0]); !concrete {
		return []types.Predicate{predicate}, nil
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
			predicates[i].Args[j] = types.Substitute(argument, replacements)
		}
	}
	return predicates
}
