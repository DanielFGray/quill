package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

// A field read on a value whose type is still an unsolved variable cannot pick a
// record yet: the variable may turn out to be a named record, a structural record
// or a single-constructor ADT, and each reads its field differently. The read
// records a fieldConstraint, "base has field of type result", and the checker
// solves it as soon as base is known (design.md#deferred-field-constraint).

// fieldConstraint is one pending field read.
type fieldConstraint struct {
	span   syntax.Span
	field  string
	base   types.Type
	result types.Type
}

// readField is the type of `field` read from a value of type base. It is the
// field's type when base decides it, and a fresh variable standing for the field's
// type when base is an unsolved variable: the read then waits in fieldConstraints.
func (c *Checker) readField(span syntax.Span, field string, base types.Type) types.Type {
	out := c.freshType()
	if t, decided := c.fieldType(span, field, base, out, true); decided {
		return t
	}
	c.fieldConstraints = append(c.fieldConstraints, fieldConstraint{span: span, field: field, base: base, result: out})
	return out
}

// fieldType decides the field read by the shape of base. out stands for the
// field's type wherever the read is refused or base is an open record that grows
// by the field. It reports false, deciding nothing, only when mayDefer holds and
// base is an unsolved variable; with mayDefer false that variable becomes the
// open record { field: out | r }.
func (c *Checker) fieldType(span syntax.Span, field string, base, out types.Type, mayDefer bool) (types.Type, bool) {
	resolved := c.u.Head(base)

	// A refinement (named or inline) over a record: field access reads the base
	// record's fields (design.md#refined-types-are-nominal). The result keeps a
	// refinement only when the field's own type is one.
	if c.isRefinement(resolved) {
		resolved = c.refinementBase(resolved)
	}
	if record, ok := resolved.(types.RecordType); ok {
		resolved = c.u.Resolve(record.Row())
	}
	if app, ok := resolved.(types.Apply); ok {
		if constructors := c.constructorsOf(constructorID(app.Con)); len(constructors) == 1 {
			if c.refuseOpaque(span, constructors[0]) {
				return out, true
			}
			ct, fields := c.instantiateConstructor(constructors[0])
			result := ct
			if f, ok := result.(types.Func); ok {
				result = f.Result()
			}
			if ft := fields[field]; ft != nil {
				c.unify(span, field, resolved, result)
				return c.u.Resolve(ft), true
			}
		}
		c.report(span, field, "S8: field access requires a record or single-constructor ADT field, and this type has no field "+field, nil, c.u.Resolve(resolved))
		return out, true
	}
	if row, ok := resolved.(types.RowExtend); ok {
		for {
			if row.Label == field {
				return c.instantiateServiceMember(row.Value()), true
			}
			tail, ok := c.u.Resolve(row.Tail()).(types.RowExtend)
			if !ok {
				break
			}
			row = tail
		}
		if _, open := c.u.Head(row.Tail()).(types.RowVar); !open {
			c.report(span, field, "S8: record has no such field", nil, c.u.Resolve(resolved))
			return out, true
		}
	} else if variable, isVariable := resolved.(types.Var); !isVariable {
		c.report(span, field, "S8: field access requires a record or single-constructor ADT", nil, c.u.Resolve(resolved))
		return out, true
	} else if mayDefer && !c.u.IsRigid(variable) {
		return nil, false
	}
	row := types.Record(types.Member(field, out, c.freshRow()))
	if !c.unify(span, field, base, row) {
		c.report(span, field, "S8: field access requires a record or single-constructor ADT", nil, resolved)
	}
	return out, true
}

// solveFieldConstraints solves every pending field read whose base is now known,
// and repeats while a solved read makes another's base known.
func (c *Checker) solveFieldConstraints() {
	if c.state.solvingFields || len(c.fieldConstraints) == 0 {
		return
	}
	c.state.solvingFields = true
	defer func() { c.state.solvingFields = false }()
	for progress := true; progress; {
		progress = false
		pending := c.fieldConstraints
		c.fieldConstraints = nil
		for _, k := range pending {
			t, decided := c.fieldType(k.span, k.field, k.base, k.result, true)
			if !decided {
				c.fieldConstraints = append(c.fieldConstraints, k)
				continue
			}
			c.unify(k.span, k.field, k.result, t)
			progress = true
		}
	}
}

// defaultFieldConstraints is where a declaration's inference ends: a read whose
// base is still unknown becomes the open record { field: t | r } that the eager
// rule built at the read, so a function such as `p -> p.id` keeps its
// row-polymorphic type when it generalizes. Reads default in source order, and
// each default can decide the reads after it.
func (c *Checker) defaultFieldConstraints() {
	c.solveFieldConstraints()
	for len(c.fieldConstraints) > 0 {
		k := c.fieldConstraints[0]
		c.fieldConstraints = c.fieldConstraints[1:]
		t, _ := c.fieldType(k.span, k.field, k.base, k.result, false)
		c.unify(k.span, k.field, k.result, t)
		c.solveFieldConstraints()
	}
}

// withOwnFieldConstraints runs a speculative inference whose diagnostics are
// discarded. The reads it leaves default at its end, as the eager rule bound them
// at the read, and the enclosing inference's pending reads stay untouched.
func (c *Checker) withOwnFieldConstraints(infer func()) {
	outer := c.fieldConstraints
	c.fieldConstraints = nil
	infer()
	c.defaultFieldConstraints()
	c.fieldConstraints = outer
}
