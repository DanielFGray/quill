package checker

import (
	"maps"
	"slices"
	"sort"
	"strings"

	"quill/internal/types"
)

// InlineSite names one inline refinement as a use of it sees it: the refinement itself and
// the type of each enclosing parameter its predicate names. The typed test of a predicate
// depends on those and on nothing else, so the site is the key of Program.InlineTests
// (design.md#checked-run item 4). A type cannot hold a checker expression, and a path
// through a declared type would need the checker and the emitter to walk that type the
// same way; a site needs only what the emitter already holds where it lowers the guard.
type InlineSite string

// SiteOf is the site of inline when the parameters in scope have the given types.
func SiteOf(inline types.Where, inlineBase types.Type, scope map[string]types.Type) InlineSite {
	var text strings.Builder
	text.WriteString(types.Print(types.Qualify(inlineBase, inline)))
	for _, name := range scopedNames(inline, scope) {
		text.WriteString("|" + name + ":" + types.Print(scope[name]))
	}
	return InlineSite(text.String())
}

// scopedNames is the names in scope, other than the binder, that inline's predicate reads,
// in sorted order.
func scopedNames(inline types.Where, scope map[string]types.Type) []string {
	var names []string
	mapPredNames(inline.Predicate, func(name types.PredName) types.PredicateExpr {
		if _, inScope := scope[name.Name]; inScope && name.Name != inline.Binder && !slices.Contains(names, name.Name) {
			names = append(names, name.Name)
		}
		return name
	})
	sort.Strings(names)
	return names
}

// resultFact is the testable part of an inline refinement: the conjuncts of its predicate
// (the right side of `b => P`) that a run can decide, those that name no bodiless fact,
// joined. It reports false when nothing is testable.
func resultFact(bodiless map[FactKey]bool, predicate types.PredicateExpr) (types.PredicateExpr, bool) {
	if implies, isImplies := predicate.(types.PredImplies); isImplies {
		predicate = implies.Right
	}
	conjuncts := TestableConjuncts(bodiless, predicate)
	if len(conjuncts) == 0 {
		return nil, false
	}
	return Conjoin(conjuncts), true
}

// inlineTests types the testable predicate of every inline refinement in the result of t,
// for the checked build's result guards (assume declarations and foreign members). scope
// holds the enclosing parameters, which a predicate may name.
func (c *Checker) inlineTests(t types.Type, scope map[string]types.Type, bodiless map[FactKey]bool, out map[InlineSite]*CheckedClause) {
	switch t := c.u.Resolve(t).(type) {
	case types.Func:
		inner := maps.Clone(scope)
		if inner == nil {
			inner = map[string]types.Type{}
		}
		for i, name := range t.ParameterNames() {
			if name != "" && i < len(t.Parameters()) {
				inner[name] = t.Parameters()[i]
			}
		}
		c.inlineTests(t.Result(), inner, bodiless, out)
	case types.RecordType:
		for row := t.Row(); ; {
			member, isMember := row.(types.RowExtend)
			if !isMember {
				return
			}
			c.inlineTests(member.Value(), scope, bodiless, out)
			row = member.Tail()
		}
	case types.Apply:
		for _, argument := range t.Args {
			c.inlineTests(argument, scope, bodiless, out)
		}
	case types.Slotted:
		if inline, inlineBase, isInline := types.WhereOuter(t); isInline {
			c.inlineTest(inline, inlineBase, scope, bodiless, out)
		}
	}
}

// inlineTest types one inline refinement's predicate, with the binder bound to the base and
// each named parameter to its type. A refinement with nothing testable has no entry. One
// the checker could not type has an entry with no Test, and the emitter refuses it.
func (c *Checker) inlineTest(inline types.Where, inlineBase types.Type, scope map[string]types.Type, bodiless map[FactKey]bool, out map[InlineSite]*CheckedClause) {
	tested, ok := resultFact(bodiless, inline.Predicate)
	site := SiteOf(inline, inlineBase, scope)
	if _, done := out[site]; done || !ok {
		return
	}
	names := append([]string{inline.Binder}, scopedNames(inline, scope)...)
	nameTypes := make([]types.Type, len(names))
	nameTypes[0] = inlineBase
	for i, name := range names[1:] {
		nameTypes[i+1] = scope[name]
	}
	clause := &CheckedClause{Predicate: tested, Params: names}
	expanded, problems := c.expandProtocolFacts(c.expandPredicateAliasExpr(tested), factScopeOf(names, nameTypes, nil))
	if len(problems) == 0 {
		clause.Test = c.typedTest(expanded, names, nameTypes, types.Qualified{Type: types.Bool})
	}
	out[site] = clause
}

// derivedInlineTests types the inline refinements of a derived implementation's shape.
// Such a predicate names the binder alone.
func (c *Checker) derivedInlineTests(shape types.Type, bodiless map[FactKey]bool, out map[InlineSite]*CheckedClause) {
	types.MapInlines(shape, func(inline types.Where, inlineBase types.Type, _ []string) types.Where {
		c.inlineTest(inline, inlineBase, nil, bodiless, out)
		return inline
	})
}

// checkedInlineTests types the inline refinements a checked build tests: the result facts
// of each `assume`d binding and foreign member, the claim of each lemma, and the refinements inside a derived
// implementation's shape.
func (c *Checker) checkedInlineTests(program *Program) map[InlineSite]*CheckedClause {
	out := map[InlineSite]*CheckedClause{}
	assumed := map[string]bool{}
	for _, obligation := range c.obligations {
		if obligation.Declaration {
			assumed[obligation.Binding] = true
		}
	}
	for _, binding := range program.Bindings {
		if assumed[binding.Name] || binding.Lemma {
			c.inlineTests(binding.Type, nil, program.BodilessFacts, out)
		}
	}
	for _, member := range c.foreign {
		if assumed[member.Name] {
			c.inlineTests(member.Type, nil, program.BodilessFacts, out)
		}
	}
	for _, implementation := range program.Implementations {
		if implementation.Derived != nil {
			c.derivedInlineTests(implementation.Derived.Shape, program.BodilessFacts, out)
		}
	}
	return out
}
