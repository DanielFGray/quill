package types

import (
	"errors"
	"slices"
)

// The run-time tests of a union case are what the checker's Distinct predicate
// compares (design.md#value-unions): types erase, so two cases are told apart only
// by a test the emitted JavaScript already makes.

// DeclareCases records the run-time tests that pick out a value of the declared
// type con: the tag of each constructor for a tagged type, "a string" for a type
// whose values are strings. A type with no test (one constructor, a plain
// object) is declared with none.
func (u *Unifier) DeclareCases(con Con, tests []string) {
	if u.cases == nil {
		u.cases = map[declaredType][]string{}
	}
	u.cases[declaredType{con.Module, con.Name}] = tests
}

// TaggedTests is the tests of a type whose values carry a _tag: one per
// constructor name.
func TaggedTests(constructors []string) []string {
	tests := make([]string, len(constructors))
	for i, name := range constructors {
		tests[i] = TaggedPrefix + name
	}
	return tests
}

// StringTest is the test of a value that is a string at run time: a string, or
// a value of a type whose constructors are all nullary.
const StringTest = "a string"

// The tests of the other primitive cases and of an Array. A tagged type's tests
// are TaggedTests, each starting with TaggedPrefix.
const (
	NumberTest  = "a number"
	BooleanTest = "a boolean"
	ArrayTest   = "an array"
	// TaggedPrefix starts the test of one constructor's _tag.
	TaggedPrefix = "tagged "
)

// CaseTests is the run-time tests that pick out a value of t as a union case,
// and false when no test does: a function, a record, a type variable, or a
// declared type with no tag.
func (u *Unifier) CaseTests(t Type) ([]string, bool) {
	switch t := u.deref(t).(type) {
	case Primitive:
		switch t {
		case Int, Float:
			return []string{NumberTest}, true
		case String:
			return []string{StringTest}, true
		case Bool:
			return []string{BooleanTest}, true
		}
	case Slotted:
		if _, named := t.Outer().(Named); named || isQVar(t.Outer()) {
			return u.CaseTests(t.Rest())
		}
	case Apply:
		if _, ok := ArrayElement(t); ok {
			return []string{ArrayTest}, true
		}
		tests := u.cases[declaredType{t.Con.Module, t.Con.Name}]
		return tests, len(tests) > 0
	}
	return nil, false
}

type declaredType struct{ module, name string }

// Distinct(ρ) is the constraint every value union carries: each case of ρ has a
// run-time test, and two entries share a test only when they are one label with
// equal types (design.md#value-unions). The unifier owns it. A union is made only
// by Unifier.Union or by a copy the unifier makes (instantiation, substitution),
// and each one registers its row here. The constraint is suspended on the
// variables of the row and checked again whenever the unifier binds one of them,
// so a case that arrives by any unification is checked where it arrives. E rows
// carry none: a row becomes constrained only by standing in a union.

// Union makes the union of row and registers its Distinct constraint. The error
// is the constraint's failure on the cases the row already holds.
func (u *Unifier) Union(row Type) (UnionType, error) {
	union := UnionType{parts: []Type{row}}
	return union, u.watchUnion(row)
}

// Checked is an option for New: a unifier over types that are already checked,
// such as the emitter's, registers no Distinct constraint. A checked program
// has nothing left to prove, and such a unifier does not know the run-time tests
// of the program's declared types.
func Checked(u *Unifier) { u.checked = true }

// watchUnion registers the constraint of a new union, checks it on the cases the
// row holds now, and suspends it on the row's variables. Registration is on the
// trail, so an aborted transaction leaves no constraint behind.
func (u *Unifier) watchUnion(row Type) error {
	if u.checked {
		return nil
	}
	if message, _ := u.reduceDistinct(row); message != "" {
		return u.distinctMismatch(message)
	}
	u.constraints = append(u.constraints, row)
	u.record(func() { u.constraints = u.constraints[:len(u.constraints)-1] })
	u.suspend(len(u.constraints)-1, row)
	return nil
}

// CopiedUnion makes the union of row for a copy of a type, such as a rebuild
// with new children, and registers its Distinct constraint like Union. A copy
// cannot fail the constraint: every union that exists passed it (the checker
// drops a union Union refuses), a copy only renames the variables of its row,
// and no source form passes a ground row to a row parameter. So a failure here
// is a compiler bug.
func (u *Unifier) CopiedUnion(row Type) UnionType {
	if err := u.watchUnion(row); err != nil {
		panic("types: a copied union failed Distinct, but every union passed it and a copy only renames its row's variables: " + err.(*MismatchError).Reason)
	}
	return UnionType{parts: []Type{row}}
}

// wake checks every live constraint suspended on a variable the unifier just
// bound, and suspends each one that still holds on the variables its row has
// now. A failure names its constraint, so the checker can mark it reported.
func (u *Unifier) wake(name string) error {
	// A step that logs its bindings gives them slots first, then expands their pending
	// flows itself (settleBound).
	if u.bindLog == nil {
		u.expandPending(name)
	}
	for _, id := range u.watching[name] {
		if u.failed[id] {
			continue
		}
		row := u.constraints[id]
		if message, _ := u.reduceDistinct(row); message != "" {
			err := u.distinctMismatch(message)
			err.constraint = &id
			return err
		}
		u.suspend(id, row)
	}
	return nil
}

// Reported marks failed the Distinct constraint whose failure err is, once the
// checker has reported it, so a later bind does not wake it and report it again.
// The mark follows the report, not the failed unification: a unification the
// checker tries and drops reports nothing. The mark is on the trail, so an
// enclosing transaction that aborts removes it.
func (u *Unifier) Reported(err error) {
	var mismatch *MismatchError
	if !errors.As(err, &mismatch) || mismatch.constraint == nil {
		return
	}
	id := *mismatch.constraint
	if u.failed == nil {
		u.failed = map[int]bool{}
	}
	u.failed[id] = true
	u.record(func() { delete(u.failed, id) })
}

// suspend adds constraint id to each variable of row, on the trail. Once bound,
// a variable is not bound again, and a check of a row that no longer holds the
// variable reads the row as it is.
func (u *Unifier) suspend(id int, row Type) {
	if u.watching == nil {
		u.watching = map[string][]int{}
	}
	ContainsType(u.Resolve(row), func(node Type) bool {
		name, _, _, _, ok := variableName(node)
		if ok && !slices.Contains(u.watching[name], id) {
			u.watching[name] = append(u.watching[name], id)
			u.record(func() { u.watching[name] = u.watching[name][:len(u.watching[name])-1] })
		}
		return false
	})
}

// distinctMismatch is a failed Distinct as a unification failure, whose reason is
// the whole message.
func (u *Unifier) distinctMismatch(message string) *MismatchError {
	return &MismatchError{Left: u.outer, Right: u.outerRight, Reason: message}
}

// reduceDistinct checks the known cases of a row, in source words, and reports
// whether the row can still change: an open tail, or a case that is still a
// type variable.
func (u *Unifier) reduceDistinct(row Type) (message string, open bool) {
	type holder struct {
		label string
		typ   Type
	}
	held := map[string]holder{}
	row = u.Resolve(row)
	for {
		cell, ok := row.(RowCase)
		if !ok {
			break
		}
		row = cell.Tail()
		value := u.Resolve(cell.Value())
		if _, variable := value.(Var); variable {
			open = true
			continue
		}
		tests, ok := u.CaseTests(value)
		if !ok {
			return u.noTest(value), false
		}
		for _, test := range tests {
			prior, taken := held[test]
			switch {
			case !taken:
				held[test] = holder{cell.Label, value}
			case Equal(prior.typ, value) && prior.label != cell.Label:
				return "the union has two cases of type " + Print(value) + ", and no test tells them apart", false
			case !Equal(prior.typ, value):
				// The pair is named in one order, so the same fault met from either
				// case reads the same.
				pair := []string{Print(prior.typ), Print(value)}
				slices.Sort(pair)
				return pair[0] + " and " + pair[1] + " are both " + test + " at run time, so no test tells them apart as cases of one union", false
			}
		}
	}
	if _, closed := row.(RowEmpty); !closed {
		open = true
	}
	return "", open
}

// noTest says, in source words, why no run-time test picks a type out of a union.
// A declared type with no tests is one whose values carry no tag.
func (u *Unifier) noTest(t Type) string {
	if app, ok := t.(Apply); ok {
		if _, declared := u.cases[declaredType{app.Con.Module, app.Con.Name}]; declared {
			return app.Con.Name + " has one constructor, so its values carry no tag and a union cannot tell it from another case; give it a second constructor or make it an error"
		}
	}
	return Print(t) + " has no tag at run time, so it cannot be a case of a union"
}

// DistinctOver returns, as unions, the open constraints suspended on a variable
// of t that no union in t states. A declaration's scheme keeps them:
// instantiating the scheme copies each union, and the copy registers the
// constraint over the caller's variables. A union in t registers itself when t
// is copied, so storing it again would check one constraint twice.
func (u *Unifier) DistinctOver(t Type) []UnionType {
	var ids []int
	var stated []Type
	ContainsType(u.Resolve(t), func(node Type) bool {
		if union, ok := node.(UnionType); ok {
			stated = append(stated, union.Row())
		}
		if name, _, _, _, ok := variableName(node); ok {
			for _, id := range u.watching[name] {
				if !slices.Contains(ids, id) {
					ids = append(ids, id)
				}
			}
		}
		return false
	})
	slices.Sort(ids)
	var unions []UnionType
	for _, id := range ids {
		row := u.Resolve(u.constraints[id])
		if slices.ContainsFunc(stated, func(s Type) bool { return Equal(s, row) }) {
			continue
		}
		if _, open := u.reduceDistinct(row); open && !u.failed[id] {
			unions = append(unions, UnionType{parts: []Type{row}})
		}
	}
	return unions
}
