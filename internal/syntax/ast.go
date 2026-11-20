package syntax

import (
	"slices"
	"strings"

	"quill/internal/types"
)

// File contains terms and type values. Unions are the deferred S13 questions:
// a row-variable hole in a written type refers to the Union with that Result.
// Every member remains a types.Type; there is no second tree of type syntax.
type File struct {
	Name         string
	Source       string
	Declarations []Decl
	Unions       []Union
}

type Union struct {
	Span    Span
	Result  types.Type
	Members []types.Type
}

type Decl interface{ declaration() }

type ValueDecl struct {
	Span        Span
	Public      bool
	Name        string
	Type        types.Type
	Constraints []ProtocolConstraint
	Body        Expr
}

// RecDecl is P17c (`let rec`), P17d (`let bounded`) and P17g (`let stacksafe`). The three
// productions differ in one fact, the Promise the binding carries, so they are one node and
// not three nodes with the same fields (design.md#stack-safe-recursion, design.md#stacksafe).
type RecDecl struct {
	Span   Span
	Public bool
	// Promise changes no scope rule: every RecDecl is bound inside its own body. The checker
	// checks the promise, not the grammar.
	Promise     Promise
	Name        string
	Type        types.Type
	Constraints []ProtocolConstraint
	Body        Expr
}
type MainDecl struct {
	Span        Span
	Type        types.Type
	Constraints []ProtocolConstraint
	Body        Expr
}

// BuildStepDecl is P17i: `name <- effect` at the top of a module. It runs the Effect
// when the module builds and binds name to its value, and its error enters the E of
// the builder. It makes its module a resource module (design.md#build-steps).
type BuildStepDecl struct {
	Span     Span
	Name     string
	NameSpan Span
	Body     Expr
}

// TestDecl is P17e: `test "name" = body`. The body is an Effect whose requirements
// are empty and whose value is unit (S24). The declaration binds no name, so no
// other declaration can refer to it, and a production build emits none of it.
type TestDecl struct {
	Span Span
	Name string
	Body Expr
}

// RejectsDecl is P17f: `rejects "diagnostic" { Expr }`. The braced Expr must fail
// to check with a diagnostic whose message contains the string. Like a test it
// binds no name, and a production build emits none of it.
type RejectsDecl struct {
	Span       Span
	Diagnostic string
	Body       Expr
}
type TypeSig struct {
	Span        Span
	Public      bool
	Name        string
	Type        types.Type
	Constraints []ProtocolConstraint
	// Assume marks `assume name : Type`: the module states the result facts of Type that
	// the body does not prove (design.md#assume).
	Assume bool
}
type ServiceDecl struct {
	Span    Span
	Public  bool
	Name    string
	Type    types.Type
	Default string
}

// ProtocolConstraint is syntax retained for the checker; parsing does not
// resolve protocol names, check arity, or establish an instance.
type ProtocolConstraint struct {
	Span     Span
	Protocol string
	Args     []types.Type
}

type ProtocolDecl struct {
	Span   Span
	Public bool
	Name   string
	// Params and every occurrence of a declared parameter share the same Var
	// identity. Method-local variables with the same spelling also share a Var
	// across methods; the checker generalizes each method scheme separately and
	// instantiation renames them independently.
	Params   []types.Var
	Fundeps  []FunctionalDependency
	Requires []ProtocolConstraint
	Methods  []ProtocolMethod
	// Facts are the associated predicates each implementation defines and a method's
	// `requires` may name (design.md#protocol-declarations).
	Facts []ProtocolFact
}

// ProtocolFact is `fact divisible(x: a, y: b)` inside a protocol: a predicate named
// for the protocol, over parameters typed by the protocol's own type parameters.
// Params and Types have one entry for each parameter, in order.
type ProtocolFact struct {
	Span   Span
	Name   string
	Params []string
	Types  []types.Type
}

// FunctionalDependency names the parameters whose types determine the others.
// Names remain syntax: the checker verifies that they are protocol parameters.
type FunctionalDependency struct {
	Span        Span
	Determining []string
	Determined  []string
}

type ProtocolMethod struct {
	Span        Span
	Name        string
	Type        types.Type
	Constraints []ProtocolConstraint
}

type ImplementDecl struct {
	Span     Span
	Context  []ProtocolConstraint
	Protocol string
	Args     []types.Type
	Methods  []ImplementationMethod
	// Facts define each fact of the protocol for this implementation.
	Facts []ImplementationFact
	// DerivedFrom is the declaration whose trailing `derive` clause wrote this
	// implementation, and nil for one the programmer wrote. A derived implementation
	// has no Methods: its body is the emitter's walk over the declaration's fields
	// (design.md#derived-and-automatic-protocols).
	DerivedFrom *TypeDecl
}

// ImplementationFact is `fact divisible(x, y) = y != 0` inside an implementation: a pure
// predicate over its parameters, written as a module fact with a body is.
type ImplementationFact struct {
	Span   Span
	Name   string
	Params []string
	Body   types.PredicateExpr
}

type ImplementationMethod struct {
	Span Span
	Name string
	Body Expr
}

// ImportDecl is P19b. Path is the StringLit contents (no quotes). Names are the
// bare bindings brought into the importer; the target module's public
// requirements row is added regardless of which names are listed. Braced is
// false for an import without a brace list, which brings every public name of
// the target instead of the listed ones. Namespace is the UpperName of
// `import "<path>" as <Namespace>`, written at NamespaceSpan: such an import
// binds every public name of the target as `<Namespace>.<name>` and nothing
// bare (design.md#namespace-imports).
type ImportDecl struct {
	Span          Span
	Path          string
	Braced        bool
	Names         []ImportedName
	Namespace     string
	NamespaceSpan Span
}

// Wildcard reports whether the import brings every public name of its target
// bare: it has neither a brace list nor a namespace.
func (d *ImportDecl) Wildcard() bool { return !d.Braced && d.Namespace == "" }

// Qualified is the name the importer binds for the target's public name: the name
// itself, or `<Namespace>.<name>` under a namespace.
func (d *ImportDecl) Qualified(name string) string {
	if d.Namespace == "" {
		return name
	}
	return d.Namespace + "." + name
}

// DeclaredName is the name a qualified name refers to: `Red` for `Time.Red`,
// and the name itself for a bare one. A qualified name never renames what it
// names, so a constructor's tag is its DeclaredName.
func DeclaredName(name string) string {
	if dot := strings.LastIndexByte(name, '.'); dot >= 0 {
		return name[dot+1:]
	}
	return name
}

// ImportedName is P19c: a LowerName or UpperName from the target module.
type ImportedName struct {
	Span Span
	Text string
	Kind Kind
}

// ForeignDecl is P19d. It binds names into the file the way P19b does, but the
// names come from another host rather than from another Quill module, so it names
// no path this compiler resolves and takes no part in the module graph.
//
// Host names the host the members come from, which the parser reads and the
// checker requires: `js` is the only host, and which hosts exist is a question
// about the world rather than about the shape of a declaration. Global says the
// members are read from the global object; otherwise Path is the package
// specifier. Public exports every member and foreign type through an ordinary
// import of this module (design.md#foreign-export); a block without pub stays private.
type ForeignDecl struct {
	Span     Span
	Public   bool
	Host     string
	HostSpan Span
	Global   bool
	Path     string
	// Runtime says the block is `import runtime`: its members are exports of the
	// compiler's runtime, bound as they stand (design.md#runtime-block). Host is js
	// and Path is empty.
	Runtime bool
	Members []ForeignMember
}

// ForeignKind is what a member of a P19d block is to the host. The marker is part
// of the form the declaration is written in, so it is read here and carried to
// the checker, which records it because emission is what acts on it.
type ForeignKind uint8

const (
	// ForeignValue is a plain member: a JS value or function, called directly.
	ForeignValue ForeignKind = iota
	// ForeignMethod is called receiver first: gl.drawArrays(a, b, c) in Quill is
	// drawArrays(gl, a, b, c).
	ForeignMethod
	// ForeignProperty reads through the receiver: length(xs) in Quill reads
	// xs.length.
	ForeignProperty
	// ForeignDefault binds a module's default export.
	ForeignDefault
	// ForeignType declares an opaque JS type. It binds no value, so it carries no
	// Type and no JS name.
	ForeignType
)

// ForeignMember is one entry of a P19d brace list.
//
// The Kind says which of the other fields the member has: a ForeignType carries
// Params and nothing else, and every other kind carries a Type. JSName is the
// `as` target, empty when the member names its own JS binding.
type ForeignMember struct {
	Span   Span
	Kind   ForeignKind
	Name   string
	Params []types.Param
	Type   types.Type
	JSName string
	// Assume marks `assume name : Type` in a foreign block: the module states the facts of
	// the result, because the host cannot be checked (design.md#assume).
	Assume bool
	// Pure marks `pure name : Type`: the member reaches no host and no state outside the
	// call, so touching it does not make a function a member of its module's service
	// (design.md#foreign-is-authority). Only the compiler's own modules may write it (S30).
	Pure bool
}

// TypeDecl is P14 and may declare type parameters (design.md#type-parameters). Params holds them in
// declaration order, and it is what makes the declaration a constructor of that
// arity: an application of this name elsewhere in the file is resolved against
// these, so the checker is handed a constructor that agrees with its own
// arguments.
//
// Every parameter is invariant, and the programmer writes no variance and no row
// marker, so the grammar claims nothing beyond "a type". The parameter's kind —
// a plain type or a row — is not fixed here: the checker infers it from the
// declaration's body or its uses (design.md#protocols), so a row parameter such as
// `Fiber<e, a>`'s `e` is possible. A variance annotation on P14a is a separate
// amendment.
type TypeDecl struct {
	Span   Span
	Public bool
	Name   string
	Params []types.Param
	// Constructors may include one named for the type, as `type Name = { … }`
	// always does; the pair shares the name (design.md#type-and-constructor-share-a-name).
	Constructors []Constructor
	// Opaque says the declaration was written `opaque type`: only the declaring
	// module builds or reads the type's values, in an expression or a pattern
	// (design.md#opaque-types).
	Opaque bool
	// Derives are the implementations its trailing `derive (…)` clause stands for,
	// one per protocol named. The parser appends each to the file after this
	// declaration, so the checker reads a derived implementation as it reads a
	// written one.
	Derives []*ImplementDecl
}

// AliasDecl is P14i. An alias is a type-level name for a type: `alias Name<a> = Type`.
// The checker expands it away wherever a type is written, so nothing else reads Target
// except the checker (design.md#type-aliases).
type AliasDecl struct {
	Span   Span
	Public bool
	Name   string
	Params []types.Param
	Target types.Type
}

// PredicateAliasDecl is the other form of `alias`: a name for a predicate over
// value parameters, `alias mayRead(user, path) = P` (design.md#predicate-aliases). The
// parameters are the names P reads, so an application substitutes the predicate's
// arguments for them. It is a name for the checker only and emits nothing, and it
// is distinct from AliasDecl because it binds value names, not type names.
type PredicateAliasDecl struct {
	Span   Span
	Public bool
	Name   string
	Params []string
	Body   types.PredicateExpr
}

// FactDecl is `fact canSee(who, post) = P` or the bodiless `fact isOwnerOf(who, org)`
// (design.md#module-facts-two-kinds). A fact with a body is a predicate any module
// proves by ordinary checking and expands as a predicate alias does. A bodiless
// fact (Body nil) is an uninterpreted predicate: only its declaring module
// introduces it. Both name a predicate for the checker and emit nothing.
type FactDecl struct {
	Span   Span
	Public bool
	Name   string
	Params []string
	Body   types.PredicateExpr
}

// RefinedDecl is a named refined type: `type Port = int where p -> p >= 0`, or
// over a record base `type Range = { start: int, end: int } where r -> r.start < r.end`.
// The base, binder and predicate are the refined type's own; the checker binds the
// name to a Refined type carrying the base, and gives the name a `check` value,
// `Port.check : int -> Option<Port>`, whose body is the predicate. The predicate
// is an ordinary expression in the AST; the checker checks it once with the
// binder bound to the base (design.md#no-silent-casts).
type RefinedDecl struct {
	Span      Span
	Public    bool
	Name      string
	Params    []types.Param
	Base      types.Type
	Binder    string
	Predicate Expr
}
type ErrorDecl struct {
	Span   Span
	Public bool
	Name   string
	Fields []TypeField
}
type Constructor struct {
	Span   Span
	Name   string
	Fields []TypeField
}
type TypeField struct {
	Span Span
	Name string
	Type types.Type
}

func (*ValueDecl) declaration()          {}
func (*RecDecl) declaration()            {}
func (*MainDecl) declaration()           {}
func (*TestDecl) declaration()           {}
func (*BuildStepDecl) declaration()      {}
func (*RejectsDecl) declaration()        {}
func (*TypeSig) declaration()            {}
func (*ServiceDecl) declaration()        {}
func (*TypeDecl) declaration()           {}
func (*AliasDecl) declaration()          {}
func (*PredicateAliasDecl) declaration() {}
func (*FactDecl) declaration()           {}
func (*RefinedDecl) declaration()        {}
func (*ErrorDecl) declaration()          {}
func (*ImportDecl) declaration()         {}
func (*ForeignDecl) declaration()        {}
func (*ProtocolDecl) declaration()       {}
func (*ImplementDecl) declaration()      {}

// ExprInfo always has a type. Computed terms start with a variable for inference;
// literals have their known primitive type and lambdas have a function type.
type ExprInfo struct {
	Span Span
	Type types.Type
}

func (e *ExprInfo) Info() *ExprInfo { return e }

type Expr interface {
	Info() *ExprInfo
	expression()
}

type Name struct {
	ExprInfo
	Text string
	Kind Kind
	// Module is the declaring module of the fact this name calls, copied from the predicate
	// it came from; empty for any other name. Facts of one name in two modules differ.
	Module string
}
type Literal struct {
	ExprInfo
	Kind  Kind
	Value string
}
type Lambda struct {
	ExprInfo
	Parameters []Binding
	Body       Expr
}
type Call struct {
	ExprInfo
	Function  Expr
	Arguments []Expr
}
type Construct struct {
	ExprInfo
	Constructor Expr
	Fields      []PayloadField
}
type RecordExpr struct {
	ExprInfo
	Base Expr
	// Overlay is the second spread of `{ ...base, ...overlay }`; its fields replace
	// the base's (design.md#record-update). A record has Fields or an Overlay, never both.
	Overlay Expr
	Fields  []PayloadField
}
type Select struct {
	ExprInfo
	Value Expr
	Field string
	// Constraint is the protocol constraint whose dictionary defines the fact this
	// selection names. Only a checked build's clause sets it (types.PredCall.Constraint).
	Constraint *types.Predicate
	// Constructor names the constructor of a union value whose field this selection reads.
	// A field of a union exists per constructor, so the name is part of the selection's
	// identity. Only the checker's constructorSelection sets it; it is empty for a record or
	// a single-constructor type, where the field is unambiguous.
	Constructor string
}
type Unary struct {
	ExprInfo
	Operator Kind
	Operand  Expr
}
type Binary struct {
	ExprInfo
	Operator    Kind
	Left, Right Expr
	// Identity marks an equation the compiler made, which says its two sides are
	// one value. An `==` written in a program, or read from a type, is not marked:
	// for floats it is IEEE equality, which -0.0 == 0.0 satisfies although the
	// two differ (design.md#numbers-and-conditions).
	Identity bool
}

// RangeExpr is a half-open range: `lo..hi` reads a lazy sequence of ints lo to
// hi-1 (P37h). It is a value of a sequence type, not a comparison, so it is a
// node of its own rather than a Binary.
type RangeExpr struct {
	ExprInfo
	Lo, Hi Expr
}
type MatchExpr struct {
	ExprInfo
	Value Expr
	Arms  []Arm
}
type DoExpr struct {
	ExprInfo
	Steps  []Step
	Result Expr
}
type ProvideExpr struct {
	ExprInfo
	Layers Expr
	Body   Expr
}
type LetExpr struct {
	ExprInfo
	Bindings []LetBinding
	Body     Expr
}
type LetBinding struct {
	Span  Span
	Name  string
	Value Expr
}
type IfExpr struct {
	ExprInfo
	Condition Expr
	Then      Expr
	Else      Expr
}

// Array is P52: an array literal. Every element has one type, which is the
// element type of the array the literal builds; the checker unifies them and the
// emitter writes a JavaScript array literal.
type Array struct {
	ExprInfo
	Elements []ArrayElement
}
type ArrayElement struct {
	Value  Expr
	Spread bool
}

// Tuple is a value of two or three elements, `(a, b)` or `(a, b, c)` (design.md#tuples).
// A tuple holds values by position, so its elements are a fixed list and the
// checker gives it a Tuple2 or Tuple3 type; the emitter writes a JavaScript
// array. `(a, b) -> e` is a lambda, not a tuple, and the parser reads past the
// closing parenthesis to tell them apart.
type Tuple struct {
	ExprInfo
	Elements []Expr
}
type Binding struct {
	Span Span
	Name string
	Type types.Var
	// Unit marks the parameter of a lambda written `() -> body`: its type is unit
	// and it binds no name the body can use.
	Unit bool
}
type PayloadField struct {
	Span  Span
	Name  string
	Value Expr
}
type Arm struct {
	Span      Span
	Pattern   Pattern
	Guard     Expr
	GuardSpan Span
	Body      Expr
}

// PatternKind says which form a pattern has. Every field of Pattern belongs to
// one kind and no other, so a reader of one arm cannot read a field a different
// form set and believe it means something.
type PatternKind uint8

const (
	// ConstructorPattern is a constructor name, `true`, or `false`, with optional
	// named field patterns.
	ConstructorPattern PatternKind = iota
	// ArrayPattern is a bracketed shape: fixed element patterns, and a rest
	// pattern as its last element when it has one.
	ArrayPattern
	// VariablePattern binds the value it matches to a name.
	VariablePattern
	// RestPattern is the `...name` element of an array pattern. It matches every
	// length from its own index on and binds a copy of the elements from there.
	RestPattern
	// LiteralPattern matches one integer, float, or string literal.
	LiteralPattern
	// WildcardPattern matches any value and binds no name.
	WildcardPattern
	// OrPattern matches any one of its alternatives.
	OrPattern
	// TuplePattern matches a tuple of two or three elements by position, `(p, q)`.
	// It states one sub-pattern per element, no more, so a tuple is a fixed
	// product rather than a length the way an array pattern is (design.md#tuples).
	TuplePattern
	// TypedPattern matches the case of a value union whose type is Type, `n : int`,
	// and binds it to Binding at that type; `_ : int` binds nothing
	// (design.md#union-narrowing).
	TypedPattern
)

// Pattern is one match pattern. Array elements and constructor fields can hold
// nested patterns of every kind.
type Pattern struct {
	Span Span
	Kind PatternKind
	// Name is a constructor name, or the bound name of a VariablePattern.
	Name string
	// Value is the literal a LiteralPattern matches.
	Value *Literal
	// Alternatives are an OrPattern's branches in source order.
	Alternatives []Pattern
	// Binding is the name this pattern binds: a variable pattern's name, or an
	// array pattern's rest. It is nil when the pattern binds none, which is what
	// `..._` writes.
	Binding *Binding
	// Fields are the fields a ConstructorPattern binds.
	Fields []PatternField
	// Elements are an ArrayPattern's parts in source order: its fixed shapes,
	// then its RestPattern when it has one.
	Elements []Pattern
	// Type is the case type a TypedPattern matches, as written.
	Type types.Type
	// Tests is the run-time tests that pick out the values of a TypedPattern's
	// case, the ones Distinct compares (types.Unifier.CaseTests). The checker
	// fills it after resolving aliases and declared types, which the emitter
	// cannot do; it is nil on every other pattern.
	Tests []string
}

// DeclaredPattern is a copy of p in which every constructor is named by its
// DeclaredName, which is the tag the emitter tests. It reports false, and returns
// p itself, when p names no constructor through a namespace.
func DeclaredPattern(p Pattern) (Pattern, bool) {
	qualified := false
	var copyOf func(Pattern) Pattern
	copyOf = func(p Pattern) Pattern {
		out := p
		if p.Kind == ConstructorPattern && DeclaredName(p.Name) != p.Name {
			out.Name, qualified = DeclaredName(p.Name), true
		}
		out.Fields = slices.Clone(p.Fields)
		for i, field := range p.Fields {
			if field.Pattern != nil {
				nested := copyOf(*field.Pattern)
				out.Fields[i].Pattern = &nested
			}
		}
		for _, list := range []*[]Pattern{&out.Elements, &out.Alternatives} {
			*list = slices.Clone(*list)
			for i := range *list {
				(*list)[i] = copyOf((*list)[i])
			}
		}
		return out
	}
	out := copyOf(p)
	if !qualified {
		return p, false
	}
	return out, true
}

type PatternField struct {
	Span Span
	Name string
	// Binding holds a simple lower-name pattern. Pattern holds every other
	// recursive field pattern. Exactly one form is present.
	Binding Binding
	Pattern *Pattern
}

// Shape is what an array pattern matches: exactly Fixed lengths, or every length
// from Fixed up when Rest is set. The checker decides exhaustiveness from it and
// the emitter writes the JavaScript test for it, so the pattern is read once.
func (p Pattern) Shape() (fixed int, rest bool) {
	for _, element := range p.Elements {
		if element.Kind == RestPattern {
			rest = true
			continue
		}
		fixed++
	}
	return fixed, rest
}

// BoundNames lists every name the pattern binds, in source order, including an
// element pattern's and a nested array pattern's. A walk over a body's
// references has to treat them as bound, or it reads a name the pattern
// introduced as a reference to something outside.
func (p Pattern) BoundNames() []string {
	var names []string
	switch p.Kind {
	case ConstructorPattern:
		for _, field := range p.Fields {
			if field.Pattern != nil {
				names = append(names, field.Pattern.BoundNames()...)
			} else {
				names = append(names, field.Binding.Name)
			}
		}
	case VariablePattern, TypedPattern:
		if p.Binding != nil {
			names = append(names, p.Binding.Name)
		}
	case RestPattern:
		if p.Binding != nil {
			names = append(names, p.Binding.Name)
		}
	case ArrayPattern:
		for _, element := range p.Elements {
			names = append(names, element.BoundNames()...)
		}
	case TuplePattern:
		for _, element := range p.Elements {
			names = append(names, element.BoundNames()...)
		}
	case OrPattern:
		if len(p.Alternatives) != 0 {
			names = append(names, p.Alternatives[0].BoundNames()...)
		}
	}
	return names
}

// Kind records whether a step binds an unexecuted value, executes an Effect,
// or evaluates an expression without keeping its value. The checker assigns
// the runtime meaning from the expression type.
type Step struct {
	Span    Span
	Binding *Binding
	Value   Expr
	Kind    StepKind
}

type StepKind uint8

const (
	EffectStep StepKind = iota
	ValueStep
	DiscardStep
)

func (*Name) expression()        {}
func (*Literal) expression()     {}
func (*Lambda) expression()      {}
func (*Call) expression()        {}
func (*Construct) expression()   {}
func (*RecordExpr) expression()  {}
func (*Select) expression()      {}
func (*Unary) expression()       {}
func (*Binary) expression()      {}
func (*RangeExpr) expression()   {}
func (*MatchExpr) expression()   {}
func (*DoExpr) expression()      {}
func (*ProvideExpr) expression() {}
func (*LetExpr) expression()     {}
func (*IfExpr) expression()      {}
func (*Array) expression()       {}
func (*Tuple) expression()       {}

// Promise is the marker a recursive binding carries. The three values are mutually
// exclusive: `let rec` promises nothing, `let bounded` (P17d) promises constant stack and
// `let stacksafe` (P17g) promises that the host stack does not overflow.
type Promise int

const (
	PromiseNone Promise = iota
	PromiseBounded
	PromiseStacksafe
)
