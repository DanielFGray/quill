package syntax

import "quill/internal/types"

// File contains terms and type values. Unions are the deferred S13 questions:
// a row-variable hole in a written type refers to the Union with that Result.
// Every member remains a types.Type; there is no second tree of type syntax.
type File struct {
	Name         string
	Declarations []Decl
	Unions       []Union
}

type Union struct {
	Span    Span
	Result  types.RowVar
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

// RecDecl is P17c, the recursive binding of D35. It is a distinct node and not
// a ValueDecl carrying a flag, so a checker that switches over declarations
// cannot omit the case where the name is bound inside its own body - which is
// the whole difference between this binding and a ValueDecl.
//
// Type is the binding's own annotation, or nil when it is absent (D16). The
// checker creates the inferred type variable. How a checker uses it is
// stated and not implemented here: assume Name : Type, infer Body, then unify
// with Type. The binding is monomorphic, so it is never generalised.
type RecDecl struct {
	Span        Span
	Public      bool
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
type TypeSig struct {
	Span        Span
	Public      bool
	Name        string
	Type        types.Type
	Constraints []ProtocolConstraint
}
type ServiceDecl struct {
	Span    Span
	Public  bool
	Name    string
	Type    types.Type
	Host    bool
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
	Requires []ProtocolConstraint
	Methods  []ProtocolMethod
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
}

type ImplementationMethod struct {
	Span Span
	Name string
	Body Expr
}

// ImportDecl is P19b. Path is the StringLit contents (no quotes). Names are the
// bare bindings brought into the importer; the target module's public
// requirements row is added regardless of which names are listed.
type ImportDecl struct {
	Span  Span
	Path  string
	Names []ImportedName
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
// specifier.
type ForeignDecl struct {
	Span     Span
	Host     string
	HostSpan Span
	Global   bool
	Path     string
	Members  []ForeignMember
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
	// ForeignEffect returns a runtime Effect value as is, where a plain member
	// whose type is an Effect performs when called.
	ForeignEffect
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
}

// TypeDecl is P14 and may declare type parameters (D38). Params holds them in
// declaration order, and it is what makes the declaration a constructor of that
// arity: an application of this name elsewhere in the file is resolved against
// these, so the checker is handed a constructor that agrees with its own
// arguments.
//
// Every parameter is invariant and is a plain type. The programmer writes no
// variance and no row marker, so the grammar claims nothing beyond "a type", and
// the conservative reading stands. A variance annotation on P14a is a separate
// amendment.
type TypeDecl struct {
	Span         Span
	Public       bool
	Name         string
	Params       []types.Param
	Constructors []Constructor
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

func (*ValueDecl) declaration()     {}
func (*RecDecl) declaration()       {}
func (*MainDecl) declaration()      {}
func (*TypeSig) declaration()       {}
func (*ServiceDecl) declaration()   {}
func (*TypeDecl) declaration()      {}
func (*ErrorDecl) declaration()     {}
func (*ImportDecl) declaration()    {}
func (*ForeignDecl) declaration()   {}
func (*ProtocolDecl) declaration()  {}
func (*ImplementDecl) declaration() {}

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
}
type Literal struct {
	ExprInfo
	Kind  Kind
	Value string
}
type Lambda struct {
	ExprInfo
	Parameter Binding
	Body      Expr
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
	Base   Expr
	Fields []PayloadField
}
type Select struct {
	ExprInfo
	Value Expr
	Field string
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
}
type MatchExpr struct {
	ExprInfo
	Value Expr
	Arms  []Arm
}
type DoExpr struct {
	ExprInfo
	Steps []Step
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
type Binding struct {
	Span Span
	Name string
	Type types.Var
}
type PayloadField struct {
	Span  Span
	Name  string
	Value Expr
}
type Arm struct {
	Span    Span
	Pattern Pattern
	Body    Expr
}
type Pattern struct {
	Span   Span
	Name   string
	Fields []PatternField
}
type PatternField struct {
	Span    Span
	Name    string
	Binding Binding
}

// A bare step has no binding. Its expression still has a type and must be
// checked as an Effect by S10; the parser does not decide that semantic rule.
type Step struct {
	Span    Span
	Binding *Binding
	Value   Expr
}

func (*Name) expression()        {}
func (*Literal) expression()     {}
func (*Lambda) expression()      {}
func (*Call) expression()        {}
func (*Construct) expression()   {}
func (*RecordExpr) expression()  {}
func (*Select) expression()      {}
func (*Unary) expression()       {}
func (*Binary) expression()      {}
func (*MatchExpr) expression()   {}
func (*DoExpr) expression()      {}
func (*ProvideExpr) expression() {}
func (*LetExpr) expression()     {}
func (*IfExpr) expression()      {}
