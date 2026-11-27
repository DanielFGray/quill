// Package types represents the types of Quill and prints them readably.
//
// Effect<R, E, A> is the central type. E is a row and R is a record over a row, so a row is a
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

// Predicate is a protocol requirement over one or more type arguments.
// Protocol names are resolved by the checker; this value stays independent of
// any particular registry so qualified schemes can cross module boundaries.
type Predicate struct {
	// Module is the declaring module of Protocol, or empty before resolution.
	Module   string
	Protocol string
	Args     []Type
}

// Qualified pairs a value type with the protocol dictionaries required to use
// it. It is a scheme-level value, not a unifiable Type: the unifier solves Type
// and the checker proves Predicates separately.
type Qualified struct {
	Predicates []Predicate
	Type       Type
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
// Lacks is the constraint: the labels this variable is known not to hold. A row
// that got a label it lacks would hold that label twice, once where the
// constraint came from and once here, and a row is a set. The constraint sits on
// this struct and on nothing else because it travels with its variable as that
// variable is substituted, so a constraint held anywhere but here would have to
// be rewritten on every substitution.
//
// Lacks is sorted, and a variable with no labels to lack carries nil rather than
// an empty list, so one set of labels has one form however it was built.
type RowVar struct {
	Name  string
	Level int
	Lacks []string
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
//
// The two types behind the label live in one slice. That is what gives a row
// member an identity: two places that hold the same member hold the same slice, so
// a walk can recognise a member it has already seen instead of walking into it
// again. Replacing the slice with fixed Type fields removes that identity and
// makes a traversal revisit shared subterms once per path to them.
type RowExtend struct {
	Label    string
	Variance Variance
	parts    []Type
}

func (RowExtend) isType() {}

// Member builds a record row member: a label, the type it stands for, and the
// rest of the row.
func Member(label string, value, tail Type) RowExtend {
	return RowExtend{Label: label, parts: []Type{value, tail}}
}

// Value is the type the label stands for.
func (r RowExtend) Value() Type { return typePart(r.parts, 0) }

// Tail is whatever stands for the rest of the row.
func (r RowExtend) Tail() Type { return typePart(r.parts, 1) }

// RowCase is a row of union cases. It holds the same members as a RowExtend and
// prints as a union instead of a record, because a case is a tag that a pattern
// match reads, not a field a reader looks up by name.
//
// One row must not mix the two forms: the head cell says how the whole row
// prints, so a chain that changes form halfway is a state the unifier must not
// build.
type RowCase struct {
	Label    string
	Variance Variance
	parts    []Type
}

func (RowCase) isType() {}

// RecordType gives a record row value kind. An Effect's requirements and a
// record value have this same type; its tail alone has row kind.
type RecordType struct{ parts []Type }

func (RecordType) isType()       {}
func Record(row Type) RecordType { return RecordType{parts: []Type{row}} }
func (r RecordType) Row() Type   { return typePart(r.parts, 0) }

// UnionType is a value of one case of a case row (design.md#value-unions). It has
// kind *, and its row holds RowCase members, as an Effect's E does: a value drawn
// from E has type Union(E). A closed union of one case resolves to that case.
// Only the unifier makes one (Unifier.Union, and the copies it makes), so every
// union registers its Distinct constraint (cases.go).
type UnionType struct{ parts []Type }

func (UnionType) isType()     {}
func (u UnionType) Row() Type { return typePart(u.parts, 0) }

// Case builds a union row member: a label, the type the case stands for, and the
// rest of the row.
func Case(label string, value, tail Type) RowCase {
	return RowCase{Label: label, parts: []Type{value, tail}}
}

// Value is the type the case stands for.
func (r RowCase) Value() Type { return typePart(r.parts, 0) }

// Tail is whatever stands for the rest of the row.
func (r RowCase) Tail() Type { return typePart(r.parts, 1) }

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

// Func is a function type. All parameters and the result share one slice.
type Func struct {
	parts []Type
	names []string
	// precondition is the `requires` demand the function makes of its caller,
	// or nil when it makes none (design.md#preconditions). It is part of the
	// function type, so an alias inherits it and two function types unify only
	// when their preconditions do.
	precondition *Precondition
	// host marks a function a foreign call returned, which Quill spells `Host (a -> b)`
	// (design.md#foreign-host-type). Unification ignores it, so unmarked code calls and
	// passes the value as any function; a type that carries the function, such as a
	// let-bound name or a record field, carries the mark with it.
	host bool
}

func (Func) isType() {}

// Precondition is the demand `requires P` a function makes of its caller at
// every call (design.md#preconditions). P is a predicate over the function's
// parameter names, listed in Params in parameter order, so a call substitutes
// argument i for the name Params[i]. A function type with no parameter names
// names no parameter, so its Params holds none.
type Precondition struct {
	Params    []string
	Predicate PredicateExpr
}

// PredicateExpr is a precondition predicate: the fragment the refinement
// decider can decide (design.md#refinement-decider), built from comparisons,
// `and`/`or`/`not`, arithmetic, parameter names, pure calls, and literal values,
// including constructors, records, and arrays. It lives here because a precondition is part of a function type,
// and the types package cannot import the syntax package without a cycle.
type PredicateExpr interface {
	isPredicateExpr()
	// Source is the range the predicate node was read from, or the zero span for
	// a node the checker built.
	Source() Span
}

// PredName is a name in a predicate. A name a parameter stands for is written as
// the parameter's name with ID 0, and is read where the predicate is used. Once a
// call substitutes an argument for it, the argument's name carries the binding's
// ID, so the name keeps the binding it was written for (design.md#proof-values).
type PredName struct {
	Name string
	ID   int
	// Module is the module that declares the fact this name calls, or empty for any other
	// name. Two facts of one name in different modules are different facts.
	Module string
	At     Span
}

// PredInt is an integer literal, kept as written.
type PredInt struct {
	Text string
	At   Span
}

// PredString is a string literal in a predicate.
type PredString struct {
	Text string
	At   Span
}

// PredFloat is a float literal, kept as written.
type PredFloat struct {
	Text string
	At   Span
}

// PredBool is a boolean literal.
type PredBool struct {
	Value bool
	At    Span
}

// PredUnit is the unit value `()`, the argument of a check that takes no input:
// `range.clear(())`.
type PredUnit struct {
	At Span
}

// PredRecord is a constructor or record value. An empty Constructor names an
// anonymous record. Fields retain source order for stable printing and emission.
type PredRecord struct {
	Constructor string
	Fields      []PredField
	At          Span
}
type PredField struct {
	Name  string
	Value PredicateExpr
}

// PredArray is an array literal.
type PredArray struct {
	Elements []PredicateExpr
	At       Span
}

// PredUnary is `not` or a negation (`-`), with Op one of "not" or "-".
type PredUnary struct {
	Op      string
	Operand PredicateExpr
	At      Span
}

// PredBinary is a comparison, `and`/`or`, or an arithmetic operation. Op is the
// operator as Quill source spells it: "and", "or", "==", "!=", "<", "<=", ">",
// ">=", "+", "-", "*".
type PredBinary struct {
	Op          string
	Left, Right PredicateExpr
	At          Span
}

// PredSelect is a field read, as in `Array.length`.
type PredSelect struct {
	Value PredicateExpr
	Field string
	At    Span
}

// PredCall is a call, as in `Array.length(xs)`. It is also the form of a check
// atom: a call to a bool- or Effect-returning callee, which names a fact the
// checker knows once that call ran and returned true (design.md#fact-atoms).
//
// ArgTypes is the checker's record of each argument's type, parallel to Arguments,
// with nil where none is known. The parser leaves it nil. A protocol-fact use reads
// it to select an implementation by the types of its term arguments
// (design.md#protocol-facts). A type that still holds a variable is not recorded,
// because the predicate a function type stores is not instantiated with the type.
// Equality of predicates ignores it.
//
// Constraint and Dictionary serve a checked build, which calls a protocol fact that no
// implementation expands through the dictionary of a constraint. The checker sets
// Constraint on such a use where it knew the constraint: at the demand a binding's
// inferred precondition lifts, and where it prepares Binding.Requires. It then sets
// Dictionary on Binding.Requires to one more than the position of that constraint in the
// binding's Dictionaries, and leaves it zero when no one constraint is known.
// Equality ignores both.
type PredCall struct {
	Function   PredicateExpr
	Arguments  []PredicateExpr
	ArgTypes   []Type
	Constraint *Predicate
	Dictionary int
	At         Span
}

// PredImplies is the implication atom `a => b`: when a holds, b holds. In an
// inline refinement `bool where b -> b => c`, the left side is the binder and
// the right side is the fact the true result implies (design.md#result-facts).
type PredImplies struct {
	Left, Right PredicateExpr
	At          Span
}

// Span is the source range a predicate node was read from. A node built by the
// checker has the zero Span. types cannot import the syntax package, which owns the
// parser's span, so this mirrors it: the diagnostic that points at a predicate
// converts it back (design.md#predicate-demands).
type Span struct {
	Start, End Pos
}

// Pos is a point in the source file File: a byte offset, and the line and column
// the parser counts it at. The file is the one the parser read the point from,
// so a span from an imported module names that module.
type Pos struct {
	File                 string
	Offset, Line, Column int
}

func (PredName) isPredicateExpr()    {}
func (p PredName) Source() Span      { return p.At }
func (PredInt) isPredicateExpr()     {}
func (p PredInt) Source() Span       { return p.At }
func (PredString) isPredicateExpr()  {}
func (p PredString) Source() Span    { return p.At }
func (PredFloat) isPredicateExpr()   {}
func (p PredFloat) Source() Span     { return p.At }
func (PredBool) isPredicateExpr()    {}
func (p PredBool) Source() Span      { return p.At }
func (PredUnit) isPredicateExpr()    {}
func (p PredUnit) Source() Span      { return p.At }
func (PredRecord) isPredicateExpr()  {}
func (p PredRecord) Source() Span    { return p.At }
func (PredArray) isPredicateExpr()   {}
func (p PredArray) Source() Span     { return p.At }
func (PredUnary) isPredicateExpr()   {}
func (p PredUnary) Source() Span     { return p.At }
func (PredBinary) isPredicateExpr()  {}
func (p PredBinary) Source() Span    { return p.At }
func (PredSelect) isPredicateExpr()  {}
func (p PredSelect) Source() Span    { return p.At }
func (PredCall) isPredicateExpr()    {}
func (p PredCall) Source() Span      { return p.At }
func (PredImplies) isPredicateExpr() {}
func (p PredImplies) Source() Span   { return p.At }

// Function builds one function type from its parameters and result.
func Function(parameters []Type, result Type) Func {
	parts := append([]Type(nil), parameters...)
	return Func{parts: append(parts, result)}
}

// NamedFunction builds one function type and retains declared parameter names for diagnostics.
func NamedFunction(parameters []Type, names []string, result Type) Func {
	f := Function(parameters, result)
	if len(names) == len(parameters) {
		f.names = append([]string(nil), names...)
	}
	return f
}

// WithPrecondition returns f carrying a `requires` demand over the given
// parameter names: Params[i] is the name the predicate uses for parameter i, so
// the list names every parameter in order and uses the empty string for one the
// predicate does not use. A function type written without names, as `int -> int`,
// has none to give, and its predicate names no parameter either.
//
// The package takes the list as it is given and cannot tell a short one from a
// correct one, so a walk that pairs the demand with a call compares the two
// lengths rather than indexing into either (design.md#preconditions).
func (f Func) WithPrecondition(params []string, predicate PredicateExpr) Func {
	f.precondition = &Precondition{Params: append([]string(nil), params...), Predicate: predicate}
	return f
}

// WithResult replaces the function result and retains its declared parameters and demand.
func (f Func) WithResult(result Type) Func {
	parts := append([]Type(nil), f.parts...)
	parts[len(parts)-1] = result
	return Func{parts: parts, names: append([]string(nil), f.names...), precondition: f.precondition, host: f.host}
}

// Precondition returns the function's `requires` demand, or nil when it has none.
func (f Func) Precondition() *Precondition { return f.precondition }

// Map rebuilds the function with with applied to every parameter and to the
// result, keeping the declared parameter names and the precondition. It is the
// one place a walk over every position of a function type lives.
func (f Func) Map(with func(Type) Type) Func {
	parts := make([]Type, len(f.parts))
	for i, part := range f.parts {
		parts[i] = with(part)
	}
	return Func{parts: parts, names: append([]string(nil), f.names...), precondition: f.precondition, host: f.host}
}

// Parameters returns the parameter types in declaration order.
func (f Func) Parameters() []Type { return append([]Type(nil), f.parts[:len(f.parts)-1]...) }

// ParameterNames returns declared parameter names. Empty names mean unnamed parameters.
func (f Func) ParameterNames() []string { return append([]string(nil), f.names...) }

// Result is the value returned by the function.
func (f Func) Result() Type { return typePart(f.parts, len(f.parts)-1) }

// Entry keeps a row label, its type, and its variance declaration together.
// Record, substitution, and unification must preserve all three.
type Entry struct {
	Label    string
	Type     Type
	Variance Variance
}

// Row builds a closed row of labelled members. No members is the empty row,
// which is `never`.
//
// The members are consed in the order given, and that order is not part of the
// row: Equal ignores it and Print sorts by label, so a row built here is the
// same row whichever way round the members were listed.
func Row(members ...Entry) Type {
	row := Type(RowEmpty{})
	for i := len(members) - 1; i >= 0; i-- {
		cell := Member(members[i].Label, members[i].Type, row)
		cell.Variance = members[i].Variance
		row = cell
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
	// Name is what the constructor calls this argument, and it is empty when the
	// constructor names none. A unification failure inside a constructor is
	// reported by this name, so Effect can say that E did not unify rather than
	// that a type did not, which is the difference between a message a user can
	// act on and one they cannot.
	Name string
	// Variance is the direction the argument may be specialised in.
	Variance Variance
	// Row says the argument is a row rather than a plain type. Koka makes this
	// claim with a kind on the constructor; a flag makes it without a kind
	// system to infer, which is the point of keeping the claim beside the name.
	Row bool
	// Record says the argument is a record type, as Effect's R is
	// (design.md#r-is-a-record). Its kind stays *; the claim only chooses how a
	// bare variable written there reads: `r` means `{ | r }`, so a declared R
	// variable has the same shape as every inferred R.
	Record bool
	// Value is the type of a value parameter of an alias, `alias Located<tree: Array<Entry>>`
	// (design.md#value-parameters). It is nil for a type parameter. A use of the alias writes
	// a value in scope in this slot, and the alias's predicates name the parameter.
	Value Type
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
	// Module and Name identify the declaration. Name alone is the display name.
	Module string
	Name   string
	Params []Param
}

// Effect is the central type: a computation that produces an A, may fail with an
// E, and needs the capabilities in R.
//
// A and E are outputs, so they are covariant. R is an input, so it is
// contravariant. E is a union row and R is a record type. They are independent: nothing in the
// representation lets a label from R satisfy E, or the other way round, so the
// two cannot be quietly merged into one effect.
var Effect = Con{
	Module: "<core>",
	Name:   "Effect",
	Params: []Param{
		{Name: "R", Variance: Contravariant, Record: true},
		{Name: "E", Variance: Covariant, Row: true},
		{Name: "A", Variance: Covariant},
	},
}

// EffectOf builds Effect<R, E, A>.
func EffectOf(r, e, a Type) Type { return Apply{Con: Effect, Args: []Type{r, e, a}} }

// EffectParts splits Effect<R, E, A> into its requirement record type, error row,
// and value type.
func EffectParts(t Type) (r, e, a Type, ok bool) {
	x, ok := t.(Apply)
	if !ok || !sameCon(x.Con, Effect) || len(x.Args) != 3 {
		return nil, nil, nil, false
	}
	return x.Args[0], x.Args[1], x.Args[2], true
}

// Layer is a build that needs R, may fail with E, and gives A, a module's members
// (design.md#layer-type). It is its own constructor, so a Layer never unifies with an
// Effect: a provide takes a Layer for each module label, and a read of a module is an
// Effect. Its rows follow Effect's rules (RowParts). Effect 4.1.4's
// `Layer<in ROut, out E, out RIn>` (src/Layer.ts:56) is the prior art; Quill writes
// Effect's order, and A is the members, because a provide key names the label.
var Layer = Con{
	Module: "<core>",
	Name:   "Layer",
	Params: Effect.Params,
}

// LayerOf builds Layer<R, E, A>.
func LayerOf(r, e, a Type) Type { return Apply{Con: Layer, Args: []Type{r, e, a}} }

// LayerParts splits Layer<R, E, A> into its requirement record type, error row and
// members type.
func LayerParts(t Type) (r, e, a Type, ok bool) {
	x, ok := t.(Apply)
	if !ok || !sameCon(x.Con, Layer) || len(x.Args) != 3 {
		return nil, nil, nil, false
	}
	return x.Args[0], x.Args[1], x.Args[2], true
}

// RowParts splits an Effect or a Layer into R, E and A. The two describe work that
// needs R and may fail with E, so the row rules treat them alike: R and E open at a
// positive use and close at a boundary (design.md#effect-rows-open-at-each-use), and
// R's function types are signatures, not values the host hands back. Every other
// question asks EffectParts or LayerParts, so a Layer is never taken for an Effect.
func RowParts(t Type) (r, e, a Type, ok bool) {
	if r, e, a, ok = EffectParts(t); ok {
		return r, e, a, true
	}
	return LayerParts(t)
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

// ServiceLabelModule marks the placeholder the parser writes for a bare label in a
// record type, `{ sql }` (design.md#label-shorthand). The parser cannot resolve a
// name, so the checker replaces the placeholder with the surface of the service of
// that name before any check reads the type.
const ServiceLabelModule = "<service>"

// ServiceLabel is the placeholder for the bare label name in a record type.
func ServiceLabel(name string) Type {
	return Apply{Con: Con{Module: ServiceLabelModule, Name: name}}
}

// ModuleLabelModule marks the placeholder the parser writes for a module in R or a
// record type, written by the namespace name its file imports it under
// (design.md#module-label). The parser keys the entry by that name; the checker
// re-keys it by the module's identity and replaces the placeholder with the
// module's surface.
const ModuleLabelModule = "<module>"

// ModuleLabel is the placeholder for the module a namespace name writes.
func ModuleLabel(namespace string) Type {
	return Apply{Con: Con{Module: ModuleLabelModule, Name: namespace}}
}

// Slotted is a position's qualifier slot (doc/research/subtype-inference.md, section 3.1):
// the refinements a type carries over a base shape, outermost first. A position with no
// refinement has no Slotted node around it. The members are a stack in slice 2, so
// `Unify` reads the outermost one, as it read the outermost wrapper before; the solver
// reads the same list as a set. Qualify is the only way to build one, so the list is never
// empty and the base is never itself a Slotted.
type Slotted struct {
	members []Qualifier
	base    Type
}

func (Slotted) isType() {}

// Qualifier is one refinement in a slot: Named or Where.
type Qualifier interface {
	isQualifier()
}

// Named is a refinement the checker names, `type Port = int where p -> p >= 0`
// (design.md#refined-types-are-nominal). A value of it is its base at run time, and its
// identity is its module and name: unifying `Port` with `int` fails, and inside a type
// argument it follows the argument's declared variance. The module is the declaring one, so
// `implement Ord<Port>` keys and resolves like any nominal type.
type Named struct {
	Name   string
	Module string
}

// Where is an inline refinement, `bool where b -> b => c`. Its identity is its predicate
// under alpha-renaming of Binder, which names the refined value inside Predicate. It is
// checked by implication and never unified, and it erases to its base at run time.
type Where struct {
	Binder    string
	Predicate PredicateExpr
}

func (Named) isQualifier() {}
func (Where) isQualifier() {}

// Qualify puts members, outermost first, around base. With no members it is base. A base
// that is already slotted contributes its members after the new ones, so the result is
// one node however many refinements stack.
func Qualify(base Type, members ...Qualifier) Type {
	if len(members) == 0 {
		return base
	}
	if inner, ok := base.(Slotted); ok {
		return Slotted{members: append(slices.Clone(members), inner.members...), base: inner.base}
	}
	return Slotted{members: slices.Clone(members), base: base}
}

// Len is the number of members.
func (s Slotted) Len() int { return len(s.members) }

// At is member i, counted from the outermost.
func (s Slotted) At(i int) Qualifier { return s.members[i] }

// Shape is the base under every member.
func (s Slotted) Shape() Type { return s.base }

// Outer is the outermost member: the one `Unify` reads first.
func (s Slotted) Outer() Qualifier { return s.members[0] }

// Rest is the type under the outermost member: what that member refines. It builds a node
// when members remain, so a walk over all members goes by At and Shape instead.
func (s Slotted) Rest() Type { return s.below(0) }

// below is the type under member i: the members after it over the base.
func (s Slotted) below(i int) Type {
	if i+1 == len(s.members) {
		return s.base
	}
	return Slotted{members: s.members[i+1:], base: s.base}
}

// NamedOuter reads t as a named refinement of another type: the name and the type under it.
func NamedOuter(t Type) (Named, Type, bool) {
	if s, ok := t.(Slotted); ok {
		if named, isNamed := s.Outer().(Named); isNamed {
			return named, s.Rest(), true
		}
	}
	return Named{}, nil, false
}

// WhereOuter reads t as an inline refinement of another type: the refinement and the type
// under it.
func WhereOuter(t Type) (Where, Type, bool) {
	if s, ok := t.(Slotted); ok {
		if where, isWhere := s.Outer().(Where); isWhere {
			return where, s.Rest(), true
		}
	}
	return Where{}, nil, false
}

// Refine builds the named refinement of base.
func Refine(base Type, name, module string) Type {
	return Qualify(base, Named{Name: name, Module: module})
}

// InlineWhere builds an inline refinement: the base, the binder name, and the
// predicate the binder satisfies when the value holds (design.md#result-facts).
func InlineWhere(base Type, binder string, predicate PredicateExpr) Type {
	return Qualify(base, Where{Binder: binder, Predicate: predicate})
}

// ApplyVar is an application whose head is a type variable. Its arguments are
// stored together, just like a named Apply, so f<a, b> has one representation.
// Named constructors continue to use Apply, which retains declaration metadata.
type ApplyVar struct {
	Head Var
	Args []Type
}

func (ApplyVar) isType() {}

// Array is the language's sequence type: a JavaScript array, which a Quill
// program cannot change in place. Its constructor declares one plain argument,
// so `Array<int>` is an ordinary applied type (S11) and an array literal, an
// array pattern and Array's own functions all agree on it.
//
// The element argument is covariant: Array is immutable (design.md#arrays), so
// a refined element may widen to its base inside the array. A mutable cell such
// as Ref stays invariant so that widening cannot drop a fact the cell still
// holds.
var Array = Con{
	Module: "<core>",
	Name:   "Array",
	Params: []Param{{Name: "a", Variance: Covariant}},
}

// ArrayOf builds Array<a>.
func ArrayOf(element Type) Apply { return Apply{Con: Array, Args: []Type{element}} }

// ArrayElement returns the element type of an array and whether t is one. Every
// question the compiler asks of a type being an array goes through here: an
// array literal's type, an array match's scrutinee, and a pattern's element. The
// type it is given is already resolved: a variable that stands for an array
// stands for it only after unification, which the caller has done.
func ArrayElement(t Type) (Type, bool) {
	app, ok := t.(Apply)
	if !ok || !sameCon(app.Con, Array) || len(app.Args) != 1 {
		return nil, false
	}
	return app.Args[0], true
}

// Tuple2 and Tuple3 are the language's built-in tuple constructors, declared by
// the compiler as Array is (design.md#tuples). A tuple holds two or three values
// by position, so each constructor declares one plain parameter per element and
// a tuple of four or more is refused by the parser. The element parameters are
// covariant, as an array's is: a tuple is an immutable product, so a refined
// element may widen to its base there.
var (
	Tuple2 = Con{
		Module: "<core>",
		Name:   "Tuple2",
		Params: []Param{{Name: "a", Variance: Covariant}, {Name: "b", Variance: Covariant}},
	}
	Tuple3 = Con{
		Module: "<core>",
		Name:   "Tuple3",
		Params: []Param{
			{Name: "a", Variance: Covariant},
			{Name: "b", Variance: Covariant},
			{Name: "c", Variance: Covariant},
		},
	}
)

// TupleOf builds the tuple type whose elements are the given types. A caller
// passes two or three; the parser is what keeps the count within that range.
func TupleOf(elements ...Type) Type {
	if len(elements) == 2 {
		return Apply{Con: Tuple2, Args: elements}
	}
	return Apply{Con: Tuple3, Args: elements}
}

// TupleElements returns the element types of a tuple and whether t is one. Every
// question the compiler asks of a type being a tuple goes through here, as
// ArrayElement does for an array: a tuple literal's type, a tuple match's
// scrutinee, and a tuple pattern's elements.
func TupleElements(t Type) ([]Type, bool) {
	app, ok := t.(Apply)
	if !ok || !sameCon(app.Con, Tuple2) && !sameCon(app.Con, Tuple3) {
		return nil, false
	}
	return app.Args, true
}

// ContainsConstructor reports whether t contains an application of one of the
// declarations, including inside function and row types.
func ContainsConstructor(t Type, constructors ...Con) bool {
	return ContainsType(t, func(part Type) bool {
		app, ok := part.(Apply)
		if ok {
			for _, con := range constructors {
				if app.Con.Module == con.Module && app.Con.Name == con.Name {
					return true
				}
			}
		}
		return false
	})
}

// ContainsUnitRefinement reports whether t holds an inline refinement of unit
// anywhere, which is what a Proof<P> expands to.
func ContainsUnitRefinement(t Type) bool {
	return ContainsType(t, func(part Type) bool {
		slotted, ok := part.(Slotted)
		if !ok {
			return false
		}
		_, inline := slotted.At(slotted.Len() - 1).(Where)
		return inline && Equal(slotted.Shape(), Unit)
	})
}

// ContainsType reports whether any part of t, including inside function, row,
// record and refinement types, satisfies match.
func ContainsType(t Type, match func(Type) bool) bool {
	return containsType(t, match, map[any]bool{})
}

func containsType(t Type, match func(Type) bool, seen map[any]bool) bool {
	key := nodeKey(t)
	if key != nil {
		if seen[key] {
			return false
		}
		seen[key] = true
	}
	if match(t) {
		return true
	}
	for _, child := range typeChildren(t) {
		if containsType(child, match, seen) {
			return true
		}
	}
	return false
}

// HasFreeVariable reports whether t still holds an unbound variable after
// Resolve: a type variable or row variable no constraint pinned. A scheme
// quantifies its variables elsewhere, so call this on a closed type, not on a
// quantified one. It is what turns "the checker did not determine this" into a
// diagnostic instead of a silently open type.
func HasFreeVariable(t Type) bool {
	return hasFreeVariable(t, map[any]bool{})
}

func hasFreeVariable(t Type, seen map[any]bool) bool {
	key := nodeKey(t)
	if key != nil {
		if seen[key] {
			// A shared or cyclic subterm: the first visit walked it, so a free
			// variable there was already reported on that path.
			return false
		}
		seen[key] = true
	}
	switch t.(type) {
	case Var, RowVar, ApplyVar:
		return true
	}
	for _, child := range typeChildren(t) {
		if hasFreeVariable(child, seen) {
			return true
		}
	}
	return false
}

// Equal reports whether two types are the same type. Two rows that differ only
// in the order of their members are the same row, because a row is a set.
func Equal(a, b Type) bool {
	return equal(a, b, map[pairKey]bool{})
}

// equal remembers pairs, so shared nodes and representable cycles do not expand
// into repeated structural comparisons. Equality does not mutate the types.
func equal(a, b Type, seen map[pairKey]bool) bool {
	if app, ok := a.(Apply); ok {
		other, ok := b.(Apply)
		if !ok || !sameCon(app.Con, other.Con) {
			return false
		}
	}
	key := pairKey{left: nodeKey(a), right: nodeKey(b)}
	if key.left != nil && key.right != nil {
		if seen[key] {
			return true
		}
		seen[key] = true
	}
	switch a := a.(type) {
	case Primitive:
		o, ok := b.(Primitive)
		return ok && a == o
	case Var:
		o, ok := b.(Var)
		return ok && a == o
	case RowVar:
		o, ok := b.(RowVar)
		return ok && a.Name == o.Name && a.Level == o.Level && sameLabels(a.Lacks, o.Lacks)
	case RowEmpty:
		_, ok := b.(RowEmpty)
		return ok
	case RowExtend:
		o, ok := b.(RowExtend)
		return ok && sameRow(a, o, seen)
	case RowCase:
		o, ok := b.(RowCase)
		return ok && sameRow(a, o, seen)
	case RecordType:
		o, ok := b.(RecordType)
		return ok && equal(a.Row(), o.Row(), seen)
	case UnionType:
		o, ok := b.(UnionType)
		return ok && equal(a.Row(), o.Row(), seen)
	case Apply:
		o, ok := b.(Apply)
		return ok && sameArgs(a.Args, o.Args, seen)
	case ApplyVar:
		o, ok := b.(ApplyVar)
		return ok && a.Head == o.Head && sameArgs(a.Args, o.Args, seen)
	case Slotted:
		o, ok := b.(Slotted)
		if !ok || len(a.members) != len(o.members) || !equal(a.base, o.base, seen) {
			return false
		}
		for i, member := range a.members {
			if !SameQualifier(member, o.members[i]) {
				return false
			}
		}
		return true
	case Func:
		o, ok := b.(Func)
		return ok && len(a.Parameters()) == len(o.Parameters()) && sameArgs(a.parts, o.parts, seen) && equalPrecondition(a.precondition, o.precondition)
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

// collectRow leaves sorting to its caller. A repeated cons cell is returned as
// the tail so Print and Equal can identify a cycle without losing its prefix.
func collectRow(t Type) ([]Entry, Type) {
	var members []Entry
	seen := map[any]bool{}
	for {
		key := nodeKey(t)
		if key != nil && seen[key] {
			return members, t
		}
		seen[key] = true
		switch row := t.(type) {
		case RowExtend:
			members = append(members, Entry{Label: row.Label, Type: row.Value(), Variance: row.Variance})
			t = row.Tail()
		case RowCase:
			members = append(members, Entry{Label: row.Label, Type: row.Value(), Variance: row.Variance})
			t = row.Tail()
		case RowEmpty:
			return members, nil
		default:
			return members, t
		}
	}
}

// sameRow compares two rows member by member in label order, so the order a
// caller consed them in cannot decide whether they are the same row. The head
// cells have already told the caller apart: a union row is never a record row.
func sameRow(a, b Type, seen map[pairKey]bool) bool {
	am, at := flattenRow(a)
	bm, bt := flattenRow(b)
	if len(am) != len(bm) {
		return false
	}
	for i := range am {
		if am[i].Label != bm[i].Label || am[i].Variance != bm[i].Variance || !equal(am[i].Type, bm[i].Type, seen) {
			return false
		}
	}
	if at == nil || bt == nil {
		return at == nil && bt == nil
	}
	return equal(at, bt, seen)
}

// sameArgs compares argument lists pairwise, so a shorter list is never equal to
// a longer one.
func sameArgs(a, b []Type, seen map[pairKey]bool) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !equal(a[i], b[i], seen) {
			return false
		}
	}
	return true
}

// Exported structs have a Go zero value. Readers must remain total over those
// incomplete nodes; the unifier is responsible for rejecting them.
func typePart(parts []Type, i int) Type {
	if i >= len(parts) {
		return nil
	}
	return parts[i]
}

// sameCon compares declarations and their argument contracts.
func sameCon(a, b Con) bool {
	return a.Module == b.Module && a.Name == b.Name && slices.Equal(a.Params, b.Params)
}

// byLabel orders members by label.
func byLabel(a, b Entry) int { return strings.Compare(a.Label, b.Label) }

// nodeKey names a type node by the address of the slice it holds, which is the
// same on every visit to that node. Two places that hold the same node hold the
// same slice, so two keys are equal exactly when they are one node, and a walk
// that remembers the keys it is inside can tell a type it has already seen from a
// type that merely looks the same. Leaves have no children to revisit.
//
// This is the one place identity is taken from a type, and both the printer and
// the unifier read it, so they agree on what one node is.
func nodeKey(t Type) any {
	if id, ok := identity(t); ok {
		return id
	}
	return nil
}

// identity is nodeKey as a value, for a walk that compares or stores keys per
// node: boxing the key in an any allocates on each call.
func identity(t Type) (nodeIdentity, bool) {
	switch t := t.(type) {
	case RowExtend:
		return nodeIdentity{parts: sliceKey(t.parts), kind: 1, label: t.Label, variance: t.Variance, length: len(t.parts)}, true
	case RowCase:
		return nodeIdentity{parts: sliceKey(t.parts), kind: 2, label: t.Label, variance: t.Variance, length: len(t.parts)}, true
	case Func:
		// A function is its parts and what a walk must carry with them: the
		// parameter names and the `requires` demand (design.md#preconditions). Both are
		// fields a clone can change, so a key of the parts alone names one
		// function by another and the walk returns the wrong one.
		return nodeIdentity{parts: sliceKey(t.parts), kind: 3, length: len(t.parts), names: sliceKey(t.names), precondition: t.precondition}, true
	case RecordType:
		return nodeIdentity{parts: sliceKey(t.parts), kind: 6, length: len(t.parts)}, true
	case UnionType:
		return nodeIdentity{parts: sliceKey(t.parts), kind: 7, length: len(t.parts)}, true
	case Apply:
		if len(t.Args) != 0 {
			return nodeIdentity{parts: sliceKey(t.Args), kind: 4, length: len(t.Args), module: t.Con.Module, label: t.Con.Name, params: sliceKey(t.Con.Params), arity: len(t.Con.Params)}, true
		}
	case ApplyVar:
		return nodeIdentity{parts: sliceKey(t.Args), kind: 5, length: len(t.Args), label: t.Head.Name}, true
	}
	// A primitive, a row variable, and the empty row hold nothing to walk into.
	return nodeIdentity{}, false
}

// A nodeIdentity is one node: the storage its children live in, the kind that
// says how to read that storage, and beside it whatever the node carries that a
// copy of it can change. One kind carries two such fields. A function keeps its
// parameter names and its `requires` demand (design.md#preconditions), which are as much
// part of the node as its parts.
type nodeIdentity struct {
	parts    any
	kind     uint8
	module   string
	label    string
	length   int
	params   any
	arity    int
	variance Variance
	// names is the storage the declared parameter names live in and
	// precondition is the demand. Every other kind fills neither, so nil says the
	// function carries none.
	names        any
	precondition any
}

// A slice can appear under different labels or node forms. The header and length
// distinguish those nodes without comparing their descendants.
//
// A typed pointer retains the backing slice and gives copied nodes the same
// child-storage identity. Empty slices have no descendants to revisit.
func sliceKey[T any](s []T) any {
	if len(s) == 0 {
		return nil
	}
	return &s[0]
}

// sameLabels compares two sorted label sets. An empty set and an absent one are
// the same set, so a row variable written without Lacks is the row variable
// written with nothing in it.
func sameLabels(a, b []string) bool {
	if len(a) == 0 || len(b) == 0 {
		return len(a) == len(b)
	}
	return slices.Equal(a, b)
}

// equalPrecondition reports whether two preconditions are the same demand. A
// nil precondition equals only nil. Two preconditions are equal when they name
// the same parameters, in the same order, and their predicates are equal after
// renaming each parameter of a to the parameter of b at the same position. A
// name that is not a parameter (such as Array) compares literally. It reads the
// demand as written and never expands a protocol fact, so it is finer than the
// unifier's comparison, which expands facts under the known types: a fact that expands
// to `true` is Equal to no demand only after expansion. The unifier reaches this
// function with both sides already expanded.
func equalPrecondition(a, b *Precondition) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if len(a.Params) != len(b.Params) {
		return false
	}
	rename := make(map[string]string, len(a.Params))
	for i := range a.Params {
		rename[a.Params[i]] = b.Params[i]
	}
	return equalPredicate(a.Predicate, b.Predicate, rename)
}

// equalPredicate compares two predicate expressions in lockstep. A parameter
// name of a is renamed to the name of b that stands at the same position.
func equalPredicate(a, b PredicateExpr, rename map[string]string) bool {
	switch a := a.(type) {
	case PredName:
		o, ok := b.(PredName)
		if !ok {
			return false
		}
		if a.ID != o.ID {
			return false
		}
		if renamed, found := rename[a.Name]; found {
			return renamed == o.Name
		}
		return a.Name == o.Name
	case PredInt:
		o, ok := b.(PredInt)
		return ok && a.Text == o.Text
	case PredString:
		o, ok := b.(PredString)
		return ok && a.Text == o.Text
	case PredFloat:
		o, ok := b.(PredFloat)
		return ok && a.Text == o.Text
	case PredBool:
		o, ok := b.(PredBool)
		return ok && a.Value == o.Value
	case PredUnit:
		_, ok := b.(PredUnit)
		return ok
	case PredRecord:
		o, ok := b.(PredRecord)
		if !ok || a.Constructor != o.Constructor || len(a.Fields) != len(o.Fields) {
			return false
		}
		// A record's fields are named, so their written order does not matter.
		for _, field := range a.Fields {
			i := slices.IndexFunc(o.Fields, func(other PredField) bool { return other.Name == field.Name })
			if i < 0 || !equalPredicate(field.Value, o.Fields[i].Value, rename) {
				return false
			}
		}
		return true
	case PredArray:
		o, ok := b.(PredArray)
		if !ok || len(a.Elements) != len(o.Elements) {
			return false
		}
		for i := range a.Elements {
			if !equalPredicate(a.Elements[i], o.Elements[i], rename) {
				return false
			}
		}
		return true
	case PredUnary:
		o, ok := b.(PredUnary)
		return ok && a.Op == o.Op && equalPredicate(a.Operand, o.Operand, rename)
	case PredBinary:
		o, ok := b.(PredBinary)
		return ok && a.Op == o.Op && equalPredicate(a.Left, o.Left, rename) && equalPredicate(a.Right, o.Right, rename)
	case PredSelect:
		o, ok := b.(PredSelect)
		return ok && a.Field == o.Field && equalPredicate(a.Value, o.Value, rename)
	case PredCall:
		o, ok := b.(PredCall)
		if !ok || len(a.Arguments) != len(o.Arguments) || !equalPredicate(a.Function, o.Function, rename) {
			return false
		}
		for i := range a.Arguments {
			if !equalPredicate(a.Arguments[i], o.Arguments[i], rename) {
				return false
			}
		}
		return true
	case PredImplies:
		o, ok := b.(PredImplies)
		return ok && equalPredicate(a.Left, o.Left, rename) && equalPredicate(a.Right, o.Right, rename)
	}
	return false
}

// Representation is how a constructor's values look in the target. It is a fact about the
// declared type, never about one constructor: every value of one type shares it.
type Representation int

const (
	// NotData marks a node that is not a constructor value.
	NotData Representation = iota
	// TaggedObject is a flat object { _tag, ...fields }: any type with a field-carrying
	// constructor, and every error declaration.
	TaggedObject
	// StringLiteral is the constructor's name as a string: a type whose constructors are all
	// nullary (design.md#string-literal-unions).
	StringLiteral
	PlainObject
)

// unionOf is Union(row) with the singleton rule applied: a closed row of one case
// is a value of that case, so Union((B)) is B (design.md#value-unions).
func unionOf(row Type) Type {
	if only, ok := row.(RowCase); ok {
		if _, closed := only.Tail().(RowEmpty); closed {
			return only.Value()
		}
	}
	return UnionType{parts: []Type{row}}
}

// CaseLabel is the label a type takes as a case of a union row: the name its
// run-time test reads. An error or a tagged type is named by its declaration, a
// primitive by its own name, and Array by name. A function or a record has no
// run-time test, so it has no label.
func CaseLabel(t Type) (string, bool) {
	switch t := t.(type) {
	case Apply:
		return t.Con.Name, true
	case Primitive:
		return Print(t), true
	case Slotted:
		if named, ok := t.Outer().(Named); ok {
			return named.Name, true
		}
	}
	return "", false
}

// SameQualifier reports whether two slot members are the same refinement: one module and
// name (design.md#refined-types-are-nominal), or one predicate under alpha-renaming of the
// binder.
func SameQualifier(a, b Qualifier) bool {
	switch a := a.(type) {
	case Named:
		b, ok := b.(Named)
		return ok && a == b
	case Where:
		b, ok := b.(Where)
		return ok && equalPredicate(a.Predicate, b.Predicate, map[string]string{a.Binder: b.Binder})
	case QVar:
		b, ok := b.(QVar)
		return ok && a == b
	}
	return false
}
