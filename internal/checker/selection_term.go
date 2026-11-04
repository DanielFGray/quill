package checker

import (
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
func (c *Checker) selectedFieldType(selection *syntax.Select) types.Type {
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
		// The instance's type arguments reach the fields through unification with
		// a fresh copy of the constructor's result, as field inference does.
		result, named := c.instantiateConstructor(constructors[0])
		if function, ok := result.(types.Func); ok {
			result = function.Result()
		}
		if c.u.Unify(resolved, result) != nil {
			return nil
		}
		fields := make([]types.Entry, 0, len(named))
		for _, label := range constructors[0].order {
			if field, ok := named[label]; ok {
				fields = append(fields, types.Entry{Label: label, Type: c.u.Resolve(field)})
			}
		}
		return fields
	}
	return nil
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
// refinements of value's own fields.
func (c *Checker) refinementFacts(value syntax.Expr, t types.Type, depth int) []fact {
	var facts []fact
	if refined, ok := c.u.Head(t).(types.Refined); ok {
		if info, ok := c.refinements[refined.Name]; ok {
			facts = append(facts, fact{atom: substituteName(info.predicate, info.binder, value)})
		}
	}
	return append(facts, c.selectionFacts(value, t, depth)...)
}
