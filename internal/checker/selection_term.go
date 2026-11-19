package checker

import (
	"maps"
	"slices"

	"quill/internal/syntax"
	"quill/internal/types"
)

// selectionDepth bounds how far a refined parameter's fields are searched for
// refinements: a record nests finitely, and a type that names itself through a
// single-constructor field must not loop.
const selectionDepth = 4

// selectedFieldType is the type of a field selection `base.field` over a bound
// name or another selection, read from the checker's types. It is nil when the
// base has no type here or no such field. The selection is a decider term of
// that type, keyed by its base name and field path (design.md#refinement-decider).
// A selection that records its own type has it: a checked source selection, or one
// built for a constructor (constructorSelection).
func (c *Checker) selectedFieldType(selection *syntax.Select) types.Type {
	// A type still a variable says nothing yet (inference may not have solved it),
	// so the base's fields answer instead.
	if recorded := selection.Type; recorded != nil {
		if resolved := c.u.Resolve(recorded); !isTypeVar(resolved) {
			return resolved
		}
	}
	base := c.termType(selection.Value)
	if base == nil {
		return nil
	}
	for _, field := range c.fieldsOf(base) {
		if field.Label == selection.Field {
			return field.Type
		}
	}
	return nil
}

// fieldsOf lists the fields of a record type or a single-constructor type,
// reading through a refinement to its base. It lists nothing for any other type.
func (c *Checker) fieldsOf(t types.Type) []types.Entry {
	resolved := c.u.Head(t)
	if c.isRefinement(resolved) {
		resolved = c.refinementBase(resolved)
	}
	if record, ok := resolved.(types.RecordType); ok {
		resolved = c.u.Resolve(record.Row())
	}
	switch n := resolved.(type) {
	case types.RowExtend:
		var fields []types.Entry
		for row := n; ; {
			fields = append(fields, types.Entry{Label: row.Label, Type: c.u.Resolve(row.Value())})
			next, ok := c.u.Resolve(row.Tail()).(types.RowExtend)
			if !ok {
				return fields
			}
			row = next
		}
	case types.Apply:
		constructors := c.constructorsOf(constructorID(n.Con))
		if len(constructors) != 1 {
			return nil
		}
		return c.constructorFields(n, constructors[0])
	}
	return nil
}

// constructorFields lists the fields of one constructor at the instance of its type
// that resolved names. The instance's type arguments reach the fields through
// unification with a fresh copy of the constructor's result, as field inference does.
func (c *Checker) constructorFields(resolved types.Type, constructor constructor) []types.Entry {
	result, named := c.instantiateConstructor(constructor)
	if function, ok := result.(types.Func); ok {
		result = function.Result()
	}
	if c.u.Unify(resolved, result) != nil {
		return nil
	}
	fields := make([]types.Entry, 0, len(named))
	for _, label := range constructor.order {
		if field, ok := named[label]; ok {
			fields = append(fields, types.Entry{Label: label, Type: c.u.Resolve(field)})
		}
	}
	return fields
}

// selectionFacts lists the refinements that the fields of value hold, at any
// depth: each refined field's predicate over the selection that reads it. The
// fields of a record parameter are as known as the parameter itself.
func (c *Checker) selectionFacts(value syntax.Expr, t types.Type, depth int) []fact {
	if depth == 0 {
		return nil
	}
	var facts []fact
	for _, field := range c.fieldsOf(t) {
		selection := &syntax.Select{Value: value, Field: field.Label}
		facts = append(facts, c.refinementFacts(selection, field.Type, depth-1)...)
	}
	return facts
}

// refinementFacts is the predicate of t's refinement over value, then the
// refinements of value's own fields. A named refinement states its condition; so
// does an inline value refinement `int where v -> v > 5`, and an inline over a
// named refinement states both (design.md#refined-types-are-nominal).
func (c *Checker) refinementFacts(value syntax.Expr, t types.Type, depth int) []fact {
	var facts []fact
	switch refined := c.u.Head(t).(type) {
	case types.Slotted:
		if nominal, _, ok := types.NamedOuter(refined); ok {
			if info, ok := c.refinementNamed(nominal.Name); ok {
				facts = append(facts, fact{atom: substituteName(info.predicate, info.binder, value)})
			}
			break
		}
		inline, inlineBase, _ := types.WhereOuter(refined)
		if stated, ok := c.inlineConditionFact(inline, inlineBase, value); ok {
			facts = append(facts, stated)
		}
		facts = append(facts, c.refinementFacts(value, inlineBase, 0)...)
	}
	return append(facts, c.selectionFacts(value, t, depth)...)
}

// inlineConditionFact is the condition an inline value refinement states about
// value, with its binder replaced by value. A result fact `b => P` and a proof
// `unit where _ -> P` state a fact about a call or an argument, not about the
// value itself, so they give none here.
func (c *Checker) inlineConditionFact(inline types.Where, inlineBase types.Type, value syntax.Expr) (fact, bool) {
	if _, implies := inline.Predicate.(types.PredImplies); implies || types.Equal(inlineBase, types.Unit) || inline.Binder == "" {
		return fact{}, false
	}
	args := map[string]syntax.Expr{inline.Binder: value}
	c.bindTaggedNames(inline.Predicate, args)
	return fact{atom: predicateToSyntax(inline.Predicate, args)}, true
}

// constructorSelection builds `value.field` for a field of the constructor named
// name, typed by that constructor: the field's type at value's instance of the
// constructor's type. A union has no one type for a label, so a selection built for
// one constructor carries its type with it, and selectedFieldType reads it back.
// With no known type for value the field has the constructor's own declared type. Of a
// union with several constructors the selection also names the constructor (Select.Constructor).
func (c *Checker) constructorSelection(value syntax.Expr, name, field string) *syntax.Select {
	selection := &syntax.Select{Value: value, Field: field}
	con, ok := c.constructorNamed(name)
	if !ok {
		return selection
	}
	if len(c.constructorsOf(con.parent)) > 1 {
		selection.Constructor = name
	}
	var entries []types.Entry
	if base := c.termType(value); base != nil {
		entries = c.constructorFields(c.u.Head(base), con)
	} else {
		_, named := c.instantiateConstructor(con)
		for label, typ := range named {
			entries = append(entries, types.Entry{Label: label, Type: c.u.Resolve(typ)})
		}
	}
	for _, entry := range entries {
		if entry.Label == field {
			selection.Type = entry.Type
		}
	}
	return selection
}

func isTypeVar(t types.Type) bool {
	_, ok := t.(types.Var)
	return ok
}

// siblingNames lists the declared names of a type's constructors in declaration order, so a
// reading that visits each constructor gives one verdict whatever the map order.
func (c *Checker) siblingNames(parent DeclarationID) []string {
	ordinals := map[string]int{}
	for name, con := range c.declaredConstructors() {
		if con.parent == parent {
			ordinals[name] = con.ordinal
		}
	}
	names := slices.Collect(maps.Keys(ordinals))
	slices.SortFunc(names, func(a, b string) int { return ordinals[a] - ordinals[b] })
	return names
}

// selectionTermFacts lists the refinements that every selection in goal holds, read from the
// type of the selection's base now: a refined field's predicate is a fact about `base.field`
// whatever bound the base (a parameter, a let, a match arm, a do binding, a lambda) and
// however late its type was solved (design.md#refinement-decider).
func (c *Checker) selectionTermFacts(goal syntax.Expr) []fact {
	var facts []fact
	var walk func(x syntax.Expr)
	walk = func(x syntax.Expr) {
		switch n := x.(type) {
		case *syntax.Unary:
			walk(n.Operand)
		case *syntax.Binary:
			walk(n.Left)
			walk(n.Right)
		case *syntax.Call:
			for _, argument := range n.Arguments {
				walk(argument)
			}
		case *syntax.Select:
			walk(n.Value)
			if field := c.selectedFieldType(n); field != nil {
				facts = append(facts, c.refinementFacts(n, field, selectionDepth)...)
			}
		}
	}
	walk(goal)
	return facts
}

// factsFor lists the facts in hand at this point as atoms, with the refinements of the
// selections that goal reads.
func (c *Checker) factsFor(goal syntax.Expr) []syntax.Expr {
	known := c.knownFactsAt(nil)
	for _, f := range c.selectionTermFacts(goal) {
		known = append(known, f.atom)
	}
	return known
}
