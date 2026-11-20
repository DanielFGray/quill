package checker

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// A value union carries the Distinct constraint, which the unifier owns
// (types/cases.go): every union the checker makes goes through c.u.Union, and the
// unifier checks the constraint again whenever it binds a variable of the
// union's row. A declaration's scheme keeps, as Distinct predicates, the open
// constraints over its type's variables, so a caller's instantiation registers
// them again. A Distinct predicate carries no evidence, so it never reaches a
// dictionary list.

// valueUnion builds the type a multi-member union denotes in a type slot: a value
// of one of its cases. A row variable member is the open tail; a plain type
// variable has no run-time test, so it is not a case here
// (design.md#one-row-variable-per-union).
func (c *Checker) valueUnion(u syntax.Union) types.Type {
	var cases []types.Type
	var tail types.Type = types.RowEmpty{}
	tails := 0
	addTail := func(t types.Type) {
		tails++
		tail = t
	}
	var add func(member types.Type)
	add = func(member types.Type) {
		switch x := member.(type) {
		case types.Var:
			if c.u.KindOfVariable(x) == "*" {
				c.report(u.Span, "S13", "the type variable "+headName(x)+" has no tag at run time, so it cannot be a case of a union; write its cases, or use a row variable for the rest", nil, nil)
				return
			}
			addTail(types.RowVar{Name: x.Name, Level: x.Level})
		case types.RowVar:
			addTail(x)
		case types.Apply:
			expanded := c.u.Resolve(c.expandAliases(x))
			if placeholder, ok := expanded.(types.Var); ok {
				c.bindValueUnion(placeholder.Name)
				expanded = c.u.Resolve(expanded)
			}
			if app, ok := expanded.(types.Apply); ok {
				app.Con = c.resolveConstructor(app.Con)
				expanded = app
			}
			if union, ok := expanded.(types.UnionType); ok {
				// An alias of a union contributes its cases and its tail.
				for _, inner := range unionCases(union.Row()) {
					add(inner)
				}
				if rest := rowRest(union.Row()); !types.Equal(rest, types.RowEmpty{}) {
					addTail(rest)
				}
				return
			}
			cases = append(cases, expanded)
		default:
			cases = append(cases, x)
		}
	}
	for _, member := range u.Members {
		add(member)
	}
	if tails > 1 {
		c.report(u.Span, "S13", "union members must be named cases or one row variable", nil, nil)
	}
	row := tail
	for i := len(cases) - 1; i >= 0; i-- {
		row = types.Case(unionLabel(cases[i]), cases[i], row)
	}
	union, ok := c.union(u.Span, "S13", row)
	if !ok {
		// Every union that exists has passed Distinct, so a copy of one cannot fail
		// (types.Unifier.CopiedUnion). A refused union is replaced by a fresh type,
		// as an unbound name is.
		return c.freshType()
	}
	return union
}

// inject is check mode against a union (design.md#union-joins): a value of a
// plain type τ meets Union(ρ) when ρ has the case label(τ), so the value is
// unified as Union((label(τ): τ | ρ′)) with ρ′ fresh. A union value unifies
// row for row. A case the row gains wakes its Distinct constraint.
func (c *Checker) inject(span syntax.Span, name string, expected types.UnionType, actual types.Type) bool {
	given := actual
	if _, ok := actual.(types.UnionType); !ok {
		// A case is labelled by its printed type, so it is made of the whole type.
		actual = c.u.Resolve(actual)
		union, ok := c.union(span, name, types.Case(unionLabel(actual), actual, c.freshRow()))
		if !ok {
			return false
		}
		given = union
	}
	return c.unify(span, name, expected, given)
}

// joinAsUnion is the join of two siblings that do not unify
// (design.md#union-joins): the union of their case sets, in a new row. A union
// operand contributes its cases and a plain operand one case, so the result does
// not depend on whether a branch was annotated; no branch's own row is extended.
// Equal labels merge and unify their entries. The tail is an operand's open tail
// (two open tails unify), a fresh one when both operands are plain, and closed
// when every operand union is closed. It leaves nothing bound and reports nothing when
// two instances of one type differ in their arguments; join then reports the
// plain mismatch. A case with no run-time test (a record, a function, unit, a
// one-constructor type) is refused with the Distinct message.
func (c *Checker) joinAsUnion(span syntax.Span, name string, a, b types.Type, at [2]syntax.Span) (types.Type, bool) {
	sides := [2]joinSide{c.joinSideOf(a, at[0]), c.joinSideOf(b, at[1])}
	var distinct error
	var cases []joinCase
	var tail types.Type = types.RowEmpty{}
	var result types.Type
	err := c.u.Transact(func() error {
		for _, side := range sides {
			for _, member := range side.cases {
				i := slices.IndexFunc(cases, func(have joinCase) bool { return have.label == member.label })
				if i < 0 {
					cases = append(cases, member)
					continue
				}
				if err := c.u.Unify(cases[i].typ, member.typ); err != nil {
					return err
				}
			}
		}
		switch {
		case !sides[0].union && !sides[1].union:
			tail = c.freshRow()
		case sides[0].open() && sides[1].open():
			if err := c.u.Unify(sides[0].tail, sides[1].tail); err != nil {
				return err
			}
			tail = sides[0].tail
		case sides[0].open():
			tail = sides[0].tail
		case sides[1].open():
			tail = sides[1].tail
		}
		row := tail
		for i := len(cases) - 1; i >= 0; i-- {
			row = types.Case(cases[i].label, cases[i].typ, row)
		}
		union, err := c.u.Union(row)
		result = union
		distinct = err
		return err
	})
	if distinct != nil {
		// A case with no run-time test is refused with the Distinct message, where
		// the branches meet.
		c.reportUnify(span, name, mismatchReason(distinct), nil, nil, distinct)
		return c.u.Resolve(a), true
	}
	if err != nil {
		return nil, false
	}
	if name, ok := tailName(c.u.Resolve(tail)); ok {
		origins := c.state.joinOrigins[name]
		if origins == nil {
			origins = map[string]syntax.Span{}
			if c.state.joinOrigins == nil {
				c.state.joinOrigins = map[string]map[string]syntax.Span{}
			}
			c.state.joinOrigins[name] = origins
		}
		for _, member := range cases {
			if member.at != (syntax.Span{}) {
				origins[member.label] = member.at
			}
		}
	}
	return c.u.Resolve(result), true
}

// A joinCase is one case of a join operand: its label, its type, and the span of
// the branch it came from.
type joinCase struct {
	label string
	typ   types.Type
	at    syntax.Span
}

// A joinSide is a join operand read as a case set.
type joinSide struct {
	cases []joinCase
	tail  types.Type
	union bool
}

func (s joinSide) open() bool {
	_, closed := s.tail.(types.RowEmpty)
	return s.union && !closed
}

// joinSideOf reads t as the cases of a join operand. at is the operand's own span,
// which names a plain operand's case; a union operand's cases keep the spans their
// join recorded.
func (c *Checker) joinSideOf(t types.Type, at syntax.Span) joinSide {
	t = c.u.Resolve(t)
	union, isUnion := t.(types.UnionType)
	if !isUnion {
		return joinSide{cases: []joinCase{{unionLabel(t), t, at}}, tail: types.RowEmpty{}}
	}
	row := c.u.Resolve(union.Row())
	origins := c.originsOf(rowRest(row))
	side := joinSide{union: true}
	for {
		cell, ok := row.(types.RowCase)
		if !ok {
			break
		}
		// A case whose join recorded no origin came from this operand as a whole.
		caseAt, known := origins[cell.Label]
		if !known {
			caseAt = at
		}
		side.cases = append(side.cases, joinCase{cell.Label, cell.Value(), caseAt})
		row = c.u.Resolve(cell.Tail())
	}
	side.tail = row
	return side
}

// tailName is the name of an open row's variable.
func tailName(tail types.Type) (string, bool) {
	switch v := tail.(type) {
	case types.RowVar:
		return v.Name, true
	case types.Var:
		return v.Name, true
	}
	return "", false
}

// originsOf is where each case of the join whose open tail is tail came from.
// An instance of a generalised join's type has copied tail variables, so the
// search follows each copy back to its source.
func (c *Checker) originsOf(tail types.Type) map[string]syntax.Span {
	name, ok := tailName(c.u.Resolve(tail))
	for ok {
		if origins, found := c.state.joinOrigins[name]; found {
			return origins
		}
		name, ok = c.u.CopiedFrom(name)
	}
	return nil
}

// joinOriginNote lists, for each case of a union row among the refused types, the
// branch it came from, as its join recorded. It is empty when the row is not a
// join's.
func (c *Checker) joinOriginNote(sides ...types.Type) string {
	var parts []string
	for _, side := range sides {
		types.ContainsType(side, func(t types.Type) bool {
			cell, ok := t.(types.RowCase)
			if !ok {
				return false
			}
			origins := c.originsOf(rowRest(c.u.Resolve(cell)))
			if at, found := origins[cell.Label]; found {
				part := fmt.Sprintf("%s from %d:%d", cell.Label, at.Start.Line, at.Start.Column)
				if !slices.Contains(parts, part) {
					parts = append(parts, part)
				}
			}
			return false
		})
	}
	if len(parts) == 0 {
		return ""
	}
	return " (branches: " + strings.Join(parts, ", ") + ")"
}

// valueSlotRows reads a row variable in a value slot as the value union over that
// row (design.md#value-unions). The parser reads a signature variable that fills
// a row slot anywhere as a row variable everywhere, so `(Option<a>, e) ->
// Effect<never, e, a>` arrives with `e` in the argument slot; the union makes it say
// what the inferred type of the same unsigned helper says. A variable that fills
// no row slot is a plain type variable and stays one.
func (c *Checker) valueSlotRows(t types.Type) types.Type {
	var value, row func(types.Type) types.Type
	value = func(node types.Type) types.Type {
		switch x := node.(type) {
		case types.RowVar:
			return c.u.CopiedUnion(x)
		case types.RecordType:
			return types.Record(row(x.Row()))
		case types.UnionType:
			return c.u.CopiedUnion(row(x.Row()))
		case types.Apply:
			args := make([]types.Type, len(x.Args))
			for i, arg := range x.Args {
				if i < len(x.Con.Params) && x.Con.Params[i].Row {
					args[i] = row(arg)
				} else {
					args[i] = value(arg)
				}
			}
			return types.Apply{Con: x.Con, Args: args}
		}
		return c.rebuild(node, value)
	}
	row = func(node types.Type) types.Type {
		switch x := node.(type) {
		case types.RowExtend:
			return types.Member(x.Label, value(x.Value()), row(x.Tail()))
		case types.RowCase:
			return types.Case(x.Label, value(x.Value()), row(x.Tail()))
		}
		return node
	}
	return value(t)
}

// union makes a union of row, reporting at span a case the row already holds
// that Distinct refuses.
func (c *Checker) union(span syntax.Span, name string, row types.Type) (types.UnionType, bool) {
	union, err := c.u.Union(row)
	if err != nil {
		c.reportUnify(span, name, mismatchReason(err), nil, nil, err)
		return union, false
	}
	return union, true
}

// unionLabel is a case's label: its type's name, or the printed type of one that
// has no name, which Distinct refuses.
func unionLabel(t types.Type) string {
	if label, ok := types.CaseLabel(t); ok {
		return label
	}
	return types.Print(t)
}

// distinctPredicates is the open Distinct constraints over t's variables, as
// predicates for t's scheme.
func (c *Checker) distinctPredicates(t types.Type) []types.Predicate {
	var predicates []types.Predicate
	for _, union := range c.u.DistinctOver(t) {
		predicates = append(predicates, types.Predicate{Module: CoreDistinctDeclarationID.Module, Protocol: CoreDistinctDeclarationID.Name, Args: []types.Type{union}})
	}
	return predicates
}

// withoutDistinct is the predicates of an instantiated scheme that need a
// dictionary. Instantiation already registered each Distinct predicate's union.
func withoutDistinct(predicates []types.Predicate) []types.Predicate {
	return slices.DeleteFunc(slices.Clone(predicates), func(predicate types.Predicate) bool {
		return predicateID(predicate) == CoreDistinctDeclarationID
	})
}

// mismatchReason is the unifier's reason alone, or the whole message when it
// gives none.
func mismatchReason(err error) string {
	var mismatch *types.MismatchError
	if errors.As(err, &mismatch) && mismatch.Reason != "" {
		return mismatch.Reason
	}
	return err.Error()
}

// declareCases records a declared type's constructors, and the run-time tests
// that pick out its values, which Distinct compares.
func (c *Checker) declareCases(id DeclarationID, constructors []string) {
	c.unionMembers[id] = constructors
	c.u.DeclareCases(types.Con{Module: id.Module, Name: id.Name}, c.caseTests(id))
}

// caseTests is the run-time tests of a declared type: its constructors' tags
// when its values carry _tag, StringTest when they are strings, none when they
// are plain objects.
func (c *Checker) caseTests(id DeclarationID) []string {
	names := c.unionMembers[id]
	if len(names) == 0 {
		return nil
	}
	first, _ := c.constructorNamed(names[0])
	switch first.repr {
	case types.TaggedObject:
		return types.TaggedTests(names)
	case types.StringLiteral:
		return []string{types.StringTest}
	}
	return nil
}

// unionCases lists the case types of a row, up to its tail.
func unionCases(row types.Type) []types.Type {
	var cases []types.Type
	for {
		cell, ok := row.(types.RowCase)
		if !ok {
			return cases
		}
		cases = append(cases, cell.Value())
		row = cell.Tail()
	}
}

// rowRest is the tail of a row after its cases.
func rowRest(row types.Type) types.Type {
	for {
		cell, ok := row.(types.RowCase)
		if !ok {
			return row
		}
		row = cell.Tail()
	}
}

// boundUnions binds every value union placeholder in t and resolves t, so a
// substitution into it reaches the union's cases and tail.
func (c *Checker) boundUnions(t types.Type) types.Type {
	types.ContainsType(t, func(node types.Type) bool {
		if placeholder, ok := node.(types.Var); ok {
			c.bindValueUnion(placeholder.Name)
		}
		return false
	})
	return c.u.Resolve(t)
}

// bindValueUnion binds a pending value union's placeholder to its type, once. It
// leaves the pending set before it is built, so a union that reaches itself
// through an alias sees an unbound placeholder rather than looping.
func (c *Checker) bindValueUnion(placeholder string) {
	u, ok := c.state.pendingUnions[placeholder]
	if !ok {
		return
	}
	delete(c.state.pendingUnions, placeholder)
	c.unify(u.Span, "S13", u.Result, c.valueUnion(u))
}

// closeMatchedUnion closes the row of a union scrutinee whose tail is still open
// to inference when no arm catches every value: the match fixes the cases, as
// OCaml infers a closed upper bound for a match on polymorphic variants
// (design.md#union-narrowing). A declared tail cannot be closed, so the try
// fails without a report and coverage asks for a catch-all arm.
func (c *Checker) closeMatchedUnion(scrutinee types.Type, arms []syntax.Arm) {
	union, ok := c.matchScrutineeType(scrutinee).(types.UnionType)
	if !ok {
		return
	}
	for _, arm := range arms {
		if arm.Guard == nil && catchesAll(arm.Pattern) {
			return
		}
	}
	_ = c.u.Unify(rowRest(c.u.Resolve(union.Row())), types.RowEmpty{})
}

// catchesAll reports whether a pattern matches every value: a binding, `_`, or
// an or-pattern with such an alternative.
func catchesAll(pattern syntax.Pattern) bool {
	if pattern.Kind == syntax.OrPattern {
		return slices.ContainsFunc(pattern.Alternatives, catchesAll)
	}
	return irrefutable(&pattern)
}
