package checker

import (
	"slices"

	"quill/internal/syntax"
	"quill/internal/types"
)

// CheckedClause is the part of a binding's `requires` clause that a checked build
// tests at entry (design.md#checked-run). Test is the clause as a typed bool
// expression over the function's parameters, which the emitter lowers as it lowers
// any expression; its dictionaries are resolved against the binding's own, as a body
// call's are. Predicate is the same clause as the checker's predicate form, for the
// violation message. Test is nil when the checker could not type the clause, and the
// emitter refuses the build then.
type CheckedClause struct {
	Predicate types.PredicateExpr
	// Params names the parameters Test reads, in the order of the function's.
	Params []string
	Test   Expr
}

// FactMember is the dictionary member that holds a protocol fact. The `$` keeps it
// apart from a method of the protocol.
func FactMember(fact string) string {
	return "$fact_" + fact
}

// TestableConjuncts is the top-level conjuncts of a clause that a checked build can
// test. A conjunct that names a bodiless fact is left out: no body decides it at run
// time, so the checker's proof and the module's obligation list are the whole audit
// (design.md#assume).
func TestableConjuncts(bodiless map[FactKey]bool, clause types.PredicateExpr) []types.PredicateExpr {
	var tested []types.PredicateExpr
	for _, conjunct := range splitConjuncts(clause) {
		if !namesBodilessFact(bodiless, conjunct) {
			tested = append(tested, conjunct)
		}
	}
	return tested
}

// Conjoin joins parts with `and`. parts is not empty.
func Conjoin(parts []types.PredicateExpr) types.PredicateExpr {
	joined := parts[0]
	for _, part := range parts[1:] {
		joined = types.PredBinary{Op: "and", Left: joined, Right: part}
	}
	return joined
}

func splitConjuncts(pred types.PredicateExpr) []types.PredicateExpr {
	if binary, ok := pred.(types.PredBinary); ok && binary.Op == "and" {
		return append(splitConjuncts(binary.Left), splitConjuncts(binary.Right)...)
	}
	return []types.PredicateExpr{pred}
}

func namesBodilessFact(bodiless map[FactKey]bool, pred types.PredicateExpr) bool {
	switch p := pred.(type) {
	case types.PredCall:
		if name, ok := p.Function.(types.PredName); ok && bodiless[FactKey{Module: name.Module, Name: name.Name}] {
			return true
		}
		for _, argument := range p.Arguments {
			if namesBodilessFact(bodiless, argument) {
				return true
			}
		}
	case types.PredBinary:
		return namesBodilessFact(bodiless, p.Left) || namesBodilessFact(bodiless, p.Right)
	case types.PredUnary:
		return namesBodilessFact(bodiless, p.Operand)
	}
	return false
}

// checkedClause types the testable conjuncts of a binding's expanded `requires`
// clause (Binding.Requires) as one bool expression, in a scope that binds each
// parameter to its declared type with the signature's type variables held rigid, as
// typeSignaturePredicate does. It reports nothing: the lambda check already reported
// what the clause demands and what is malformed. It returns nil when no conjunct can
// be tested.
func (c *Checker) checkedClause(binding Binding, bodiless map[FactKey]bool) *CheckedClause {
	function, ok := c.u.Head(binding.Type).(types.Func)
	if !ok || binding.Imported || binding.Requires == nil || function.Precondition() == nil {
		return nil
	}
	tested := TestableConjuncts(bodiless, binding.Requires)
	if len(tested) == 0 {
		return nil
	}
	precondition := function.Precondition()
	clause := &CheckedClause{Predicate: Conjoin(tested), Params: precondition.Params}
	if len(precondition.Params) != len(function.Parameters()) {
		return clause
	}
	local := map[string]localBinding{}
	for i, name := range precondition.Params {
		c.bindLocal(local, name, function.Parameters()[i])
	}
	diagnostics, demands, constraints := len(c.diagnostics), c.demands, c.activePredicates
	c.demands = nil
	c.u.Rigidly(types.Qualified{Type: binding.Type, Predicates: binding.Dictionaries}, func() {
		tree := c.inferPredicate(clause.Predicate, precondition.Params, local, syntax.Span{})
		// The uses in the clause meet the constraints the binding already holds, which fix
		// the types that a use alone leaves open (a functional dependency's result).
		c.improveToFixpoint(append(slices.Clone(binding.Dictionaries), c.activePredicates...))
		c.resolveTypes(tree, c.u.Resolver())
		c.elaborateDictionaries(tree, binding.Dictionaries)
		clause.Test = tree
	})
	for _, d := range c.diagnostics[diagnostics:] {
		println("DBG", d.Message)
	}
	typed := len(c.diagnostics) == diagnostics
	c.diagnostics, c.demands, c.activePredicates = c.diagnostics[:diagnostics], demands, constraints
	if !typed {
		clause.Test = nil
	}
	return clause
}

// WalkExpr visits every node of x, depth first in source order.
func WalkExpr(x Expr, visit func(Expr)) {
	walkExpr(x, nil, func(node, _ Expr) { visit(node) })
}

// improveToFixpoint resolves predicates until a round fixes no further type. One round
// improves each pair of uses once, so a chain of arithmetic uses, each reading the
// last one's result, needs a round per link.
func (c *Checker) improveToFixpoint(predicates []types.Predicate) {
	for round := 0; round <= len(predicates); round++ {
		var before []string
		for _, predicate := range predicates {
			before = append(before, predicate.Module+constraintKey(predicate))
		}
		predicates = c.resolvePredicates(predicates, syntax.Span{})
		var after []string
		for _, predicate := range predicates {
			after = append(after, predicate.Module+constraintKey(predicate))
		}
		if slices.Equal(before, after) {
			return
		}
	}
}
