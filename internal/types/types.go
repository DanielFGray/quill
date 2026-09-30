// Package types represents the types of Quill and prints them readably.
//
// Effect<A, E, R> is the central type, and both E and R are rows, so a row is a
// form of its own here rather than a shape hidden inside an application. A
// constructor says what each of its arguments is - a plain type or a row - and
// which way each may be specialised, so Effect can say that R is an input.
package types

import (
	"slices"
	"strings"
)

// Type is a Quill type.
//
// The interface is closed: only the variants in this file satisfy it, so a
// switch over Type covers every type there is, and no caller can build a
// combination the language has no name for.
type Type interface {
	isType()
}

// Primitive is one of the built-in types. The name is unexported because the
// five values below are the only primitives there are.
type Primitive struct {
	name string
}

func (Primitive) isType() {}

// The primitive types.
var (
	Int    Type = Primitive{name: "int"}
	String Type = Primitive{name: "string"}
	Bool   Type = Primitive{name: "bool"}
	Float  Type = Primitive{name: "float"}
	Unit   Type = Primitive{name: "unit"}
)

// Var is a unification variable for a type. Name is the variable's identity, so
// two Vars with one name are the same variable. Level is the depth the variable
// was made at, and the occurs check reads it to decide whether binding it would
// build a type that contains itself.
type Var struct {
	Name  string
	Level int
}

func (Var) isType() {}

// RowVar is a unification variable for a row: a set of labelled entries that is
// not known yet. It is a variant of its own rather than a Var with a flag on it,
// because a Var stands for one type and a RowVar stands for a set of them.
//
// The lacks-constraint that a later slice will add - the labels a row variable
// is known not to have - belongs on this struct as a field beside Name and
// Level, and on nothing else. A constraint travels with its variable as that
// variable is substituted, so a constraint held anywhere but here would have to
// be rewritten on every substitution.
type RowVar struct {
	Name  string
	Level int
}

func (RowVar) isType() {}

// RowEmpty is the empty row. It prints as `never`, which is both the empty row
// and the empty type: one value, because a type that produces nothing and a row
// with no members are the same thing.
type RowEmpty struct{}

func (RowEmpty) isType() {}

// RowExtend is a row with one labelled member and the rest of the row behind it.
// A row is a cons list, so adding a member is a cons and walking a row is a
// walk, and the order the members were added in says nothing about the row.
type RowExtend struct {
	Label string
	Value Type
	Tail  Type
}

func (RowExtend) isType() {}

// RowCase is a row of union cases. It holds the same members as a RowExtend and
// prints as a union instead of a record, because a case is a tag that a pattern
// match reads, not a field a reader looks up by name.
//
// One row must not mix the two forms: the head cell says how the whole row
// prints, so a chain that changes form halfway is a state the unifier must not
// build.
type RowCase struct {
	Label string
	Value Type
	Tail  Type
}

func (RowCase) isType() {}

// IsRow reports whether t is a row: an empty row, a row variable, or a chain of
// row members. It answers a question about one value rather than inferring kinds
// for a whole environment, and the checker asks it wherever a type is read as a
// row.
func IsRow(t Type) bool {
	switch t.(type) {
	case RowEmpty, RowVar, RowExtend, RowCase:
		return true
	}
	return false
}

// Func is a function type.
type Func struct {
	Domain   Type
	Codomain Type
}

func (Func) isType() {}

// Entry is one labelled member of a row. It is the pair Record takes, and the
// pair a flattened row comes back as.
type Entry struct {
	Label string
	Type  Type
}

// Union builds a closed row of cases from their names, each case standing for
// the named type. No cases is the empty row, which is `never`.
//
// A case that has a shape of its own belongs in a record row instead, where the
// label and the type are printed together and neither is lost.
func Union(cases ...string) Type {
	if len(cases) == 0 {
		return RowEmpty{}
	}
	row := Type(RowEmpty{})
	for i := len(cases) - 1; i >= 0; i-- {
		row = RowCase{Label: cases[i], Value: Apply{Con: NewCon(cases[i])}, Tail: row}
	}
	return row
}

// Record builds a closed row of labelled members. No members is the empty row,
// which is `never`.
//
// The members are consed in the order given, and that order is not part of the
// row: Equal ignores it and Print sorts by label, so a row built here is the
// same row whichever way round the members were listed.
func Record(members ...Entry) Type {
	row := Type(RowEmpty{})
	for i := len(members) - 1; i >= 0; i-- {
		row = RowExtend{Label: members[i].Label, Value: members[i].Type, Tail: row}
	}
	return row
}

// Variance says which way a type argument may be specialised.
type Variance uint8

const (
	// Invariant accepts no specialisation at all.
	Invariant Variance = iota
	// Covariant may move to a wider type.
	Covariant
	// Contravariant may move to a narrower type.
	Contravariant
)

func (v Variance) String() string {
	switch v {
	case Invariant:
		return "invariant"
	case Covariant:
		return "covariant"
	case Contravariant:
		return "contravariant"
	}
	return "unknown"
}

// A Param is what a constructor says about one of its arguments.
type Param struct {
	// Variance is the direction the argument may be specialised in.
	Variance Variance
	// Row says the argument is a row rather than a plain type. Koka makes this
	// claim with a kind on the constructor; a flag makes it without a kind
	// system to infer, which is the point of keeping the claim beside the name.
	Row bool
}

// Con is a type constructor. Params holds one entry per argument, so the length
// of Params is the arity, and Params[i] is everything the constructor claims
// about argument i.
//
// Both claims live here, beside the name, because a constructor that lies about
// its own arguments is the failure this package exists to rule out. Effect v4
// marks R covariant, which lets a requirements row widen where it must narrow,
// and marks Layer's arguments the wrong way round, which nothing about the name
// could catch.
type Con struct {
	Name   string
	Params []Param
}

// Effect is the central type: a computation that produces an A, may fail with an
// E, and needs the capabilities in R.
//
// A and E are outputs, so they are covariant. R is an input, so it is
// contravariant. E and R are both rows and they are independent: nothing in the
// representation lets a label from R satisfy E, or the other way round, so the
// two cannot be quietly merged into one effect.
var Effect = Con{
	Name: "Effect",
	Params: []Param{
		{Variance: Covariant},
		{Variance: Covariant, Row: true},
		{Variance: Contravariant, Row: true},
	},
}

// NewCon makes a type constructor of any name and arity. A constructor with no
// params takes no arguments, which makes it a named type such as Io.
func NewCon(name string, params ...Param) Con {
	return Con{Name: name, Params: params}
}

// Apply is a type constructor applied to arguments. A constructor with no
// arguments is a named type, so Io is an Apply of no arguments and prints as
// itself.
type Apply struct {
	Con  Con
	Args []Type
}

func (Apply) isType() {}

// Equal reports whether two types are the same type. Two rows that differ only
// in the order of their members are the same row, because a row is a set.
func Equal(a, b Type) bool {
	switch a := a.(type) {
	case Primitive:
		o, ok := b.(Primitive)
		return ok && a == o
	case Var:
		o, ok := b.(Var)
		return ok && a == o
	case RowVar:
		o, ok := b.(RowVar)
		return ok && a == o
	case RowEmpty:
		_, ok := b.(RowEmpty)
		return ok
	case RowExtend:
		o, ok := b.(RowExtend)
		return ok && sameRow(a, o)
	case RowCase:
		o, ok := b.(RowCase)
		return ok && sameRow(a, o)
	case Apply:
		o, ok := b.(Apply)
		return ok && sameCon(a.Con, o.Con) && sameArgs(a.Args, o.Args)
	case Func:
		o, ok := b.(Func)
		return ok && Equal(a.Domain, o.Domain) && Equal(a.Codomain, o.Codomain)
	default:
		// The only value that reaches here is a nil Type, which is not a type.
		// Equal answers for it rather than leaving the caller to find out.
		return b == nil
	}
}

// flattenRow breaks a row into its members in label order, and whatever stands
// for the rest of it. A closed row has no rest.
//
// The members come back sorted. A row is a cons list, so the order it was built
// in is not part of the row, and printing and comparing both go through here:
// that is what makes two equal rows print the same way.
func flattenRow(t Type) ([]Entry, Type) {
	members, tail := collectRow(t)
	slices.SortStableFunc(members, byLabel)
	return members, tail
}

// collectRow walks a row's cons list, newest member first, and leaves the order
// alone. It recurses into itself rather than into flattenRow, so one row is
// sorted once by its caller instead of once per member.
func collectRow(t Type) ([]Entry, Type) {
	switch row := t.(type) {
	case RowExtend:
		members, tail := collectRow(row.Tail)
		return append(members, Entry{Label: row.Label, Type: row.Value}), tail
	case RowCase:
		members, tail := collectRow(row.Tail)
		return append(members, Entry{Label: row.Label, Type: row.Value}), tail
	case RowVar:
		return nil, row
	case RowEmpty:
		return nil, nil
	}
	// Anything else is not a row, which only a caller that skipped IsRow can
	// build. Handing it back as the rest of the row keeps every caller total.
	return nil, t
}

// sameRow compares two rows member by member in label order, so the order a
// caller consed them in cannot decide whether they are the same row. The head
// cells have already told the caller apart: a union row is never a record row.
func sameRow(a, b Type) bool {
	am, at := flattenRow(a)
	bm, bt := flattenRow(b)
	if len(am) != len(bm) {
		return false
	}
	for i := range am {
		if am[i].Label != bm[i].Label || !Equal(am[i].Type, bm[i].Type) {
			return false
		}
	}
	if at == nil || bt == nil {
		return at == nil && bt == nil
	}
	return Equal(at, bt)
}

// sameArgs compares argument lists pairwise, so a shorter list is never equal to
// a longer one.
func sameArgs(a, b []Type) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !Equal(a[i], b[i]) {
			return false
		}
	}
	return true
}

// sameCon compares two constructors by value. Nothing interns a constructor, so
// its name and the claims it makes about its arguments are what identify one.
func sameCon(a, b Con) bool {
	return a.Name == b.Name && slices.Equal(a.Params, b.Params)
}

// byLabel orders members by label.
func byLabel(a, b Entry) int { return strings.Compare(a.Label, b.Label) }
