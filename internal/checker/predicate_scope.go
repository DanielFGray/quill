package checker

import (
	"slices"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// A refinement predicate may call the module's pure functions and the functions it
// imports (design.md#predicate-calls). Its scope is the module's values, so the
// predicate is typed after every value has its type (checkRefinedDecl), and the values it
// reaches are typed before the rest (valueOrders).

// checkPredicateCycles reports a refined type whose predicate reaches a function whose
// type names a refined type of this module, when that type is the one the predicate
// defines or reaches the first again. `type D = string where s -> ok(s)` with
// `ok : (d: D) -> bool` would define D by a function that already assumes D, so no value
// of D could be told apart from one that is not.
func (c *Checker) checkPredicateCycles(decls []syntax.Decl) {
	names := map[string]int{}
	for i, d := range decls {
		if name, _, ok := valueDeclName(d); ok {
			if _, dup := names[name]; !dup {
				names[name] = i
			}
		}
	}
	refined := map[string]*syntax.RefinedDecl{}
	for _, d := range decls {
		if r, ok := d.(*syntax.RefinedDecl); ok {
			refined[r.Name] = r
		}
	}
	for _, d := range decls {
		start, ok := d.(*syntax.RefinedDecl)
		if !ok {
			continue
		}
		if path := c.predicateCycle(start.Name, start.Name, refined, decls, names, map[string]bool{}); path != nil {
			c.report(start.Span, start.Name, "refinement cycle: "+strings.Join(path, " -> ")+
				". A predicate can call only a function whose type does not name the type it defines", nil, nil)
		}
	}
}

// predicateCycle finds a path from the predicate of refined type `at` back to `target`: the
// type, a function its predicate reaches, a refined type that function's type names, and
// so on. It returns the names along the path, or nil.
func (c *Checker) predicateCycle(target, at string, refined map[string]*syntax.RefinedDecl, decls []syntax.Decl, names map[string]int, visited map[string]bool) []string {
	if visited[at] {
		return nil
	}
	visited[at] = true
	declaration := refined[at]
	roots := references(declaration.Predicate, map[string]bool{declaration.Binder: true})
	reached := valueReach(decls, names, roots)
	for _, i := range sortedKeys(reached) {
		function, _, _ := valueDeclName(decls[i])
		signature, typed := c.valueType(function)
		if !typed {
			continue
		}
		resolved := c.u.Resolve(signature)
		for _, other := range sortedKeys(refined) {
			if !namesRefinement(resolved, c.file, other) {
				continue
			}
			if other == target {
				return []string{at, function, target}
			}
			if rest := c.predicateCycle(target, other, refined, decls, names, visited); rest != nil {
				return append([]string{at, function}, rest...)
			}
		}
	}
	return nil
}

// namesRefinement reports whether t holds the refined type module.name anywhere.
func namesRefinement(t types.Type, module, name string) bool {
	return types.ContainsType(t, func(part types.Type) bool {
		slotted, ok := part.(types.Slotted)
		if !ok {
			return false
		}
		for i := range slotted.Len() {
			if named, ok := slotted.At(i).(types.Named); ok && named.Name == name && named.Module == module {
				return true
			}
		}
		return false
	})
}

func sortedKeys[K ~int | ~string, V any](m map[K]V) []K {
	keys := make([]K, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// qualifiedPredicate is a refined type's predicate with each value it names marked with the
// module that declares the value. An importer reads the predicate in its own scope, where
// the same spelling can mean another function (or none), so the names carry their module
// (syntax.Name.Module) and the decider and the evaluator find the declaring module's
// function. A constructor, a core namespace and the binder keep their plain names.
func (c *Checker) qualifiedPredicate(info refinementInfo) syntax.Expr {
	var qualify func(x syntax.Expr) syntax.Expr
	qualify = func(x syntax.Expr) syntax.Expr {
		switch n := x.(type) {
		case *syntax.Name:
			if n.Module != "" || n.Text == info.binder {
				return n
			}
			if _, constructor := c.constructorNamed(n.Text); constructor {
				return n
			}
			id, declared := c.scope.lookup(n.Text)
			if !declared || id.Module == coreModule || id.Module == "" {
				return n
			}
			return &syntax.Name{ExprInfo: n.ExprInfo, Text: id.Name, Kind: n.Kind, Module: id.Module}
		case *syntax.Unary:
			return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: qualify(n.Operand)}
		case *syntax.Binary:
			return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: qualify(n.Left), Right: qualify(n.Right), Identity: n.Identity}
		case *syntax.Select:
			return &syntax.Select{ExprInfo: n.ExprInfo, Value: qualify(n.Value), Field: n.Field, Constraint: n.Constraint, Constructor: n.Constructor}
		case *syntax.Call:
			arguments := make([]syntax.Expr, len(n.Arguments))
			for i, argument := range n.Arguments {
				arguments[i] = qualify(argument)
			}
			return &syntax.Call{ExprInfo: n.ExprInfo, Function: qualify(n.Function), Arguments: arguments}
		}
		return x
	}
	return qualify(info.predicate)
}
