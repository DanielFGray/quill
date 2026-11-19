// Package checker infers expression types and checks static program rules.
package checker

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

// Expr is a checked expression. It deliberately has its own nodes so inference
// never writes into the parser's tree.
type Expr interface{ Info() *ExprInfo }
type ExprInfo struct {
	Span         syntax.Span
	Type         types.Type
	Dictionaries []DictionaryArgument
	Predicates   []types.Predicate
}

// DictionaryArgument is a resolved source for one dictionary at a use site,
// including applications of implementations to their context dictionaries.
type DictionaryArgument interface{ dictionaryArgument() }

type ImplementationDictionary struct {
	Key    ImplementationKey
	Module string
}
type AppliedImplementationDictionary struct {
	Key       ImplementationKey
	Module    string
	Arguments []DictionaryArgument
}
type ParameterDictionary struct{ Index int }
type ProjectionDictionary struct {
	Index int
	Path  []DeclarationID
}

// GatherRecordDictionary is compiler-owned evidence for core Gather over a
// closed record of Effects. Emission calls native All(Inherit, record); no
// forged implementation key or nominal Record type is involved.
type GatherRecordDictionary struct{}

func (ImplementationDictionary) dictionaryArgument()        {}
func (AppliedImplementationDictionary) dictionaryArgument() {}
func (ParameterDictionary) dictionaryArgument()             {}
func (ProjectionDictionary) dictionaryArgument()            {}
func (GatherRecordDictionary) dictionaryArgument()          {}

func (e *ExprInfo) Info() *ExprInfo { return e }

type Name struct {
	ExprInfo
	Text           string
	Representation types.Representation // set when Text names a constructor
	Declaration    DeclarationID
	Intrinsic      Intrinsic
	// ServiceRead is the service label when this name reads the whole service
	// surface as an Effect (design.md#services, reading a service as a value).
	ServiceRead string
}

// DeclarationID identifies the module that introduced one global name.
type DeclarationID struct {
	Module string
	Name   string
}

type Intrinsic uint8

const (
	NoIntrinsic Intrinsic = iota
	OkIntrinsic
	ErrIntrinsic
	ExpectIntrinsic
	SyncIntrinsic
	TrySyncIntrinsic
	PromiseIntrinsic
	TryPromiseIntrinsic
)

const coreModule = "<core>"

var (
	coreOK     = DeclarationID{Module: coreModule, Name: "ok"}
	coreErr    = DeclarationID{Module: coreModule, Name: "err"}
	coreProof  = DeclarationID{Module: coreModule, Name: "proof"}
	coreExpect = DeclarationID{Module: coreModule, Name: "expect"}

	// The entry forms (design.md#effect-members).
	coreSync       = DeclarationID{Module: coreModule, Name: "sync"}
	coreTrySync    = DeclarationID{Module: coreModule, Name: "trySync"}
	corePromise    = DeclarationID{Module: coreModule, Name: "promise"}
	coreTryPromise = DeclarationID{Module: coreModule, Name: "tryPromise"}
)

var (
	CoreArrayDeclarationID = DeclarationID{Module: coreModule, Name: "Array"}
	CoreMapDeclarationID   = DeclarationID{Module: coreModule, Name: "Map"}
	CoreRefDeclarationID   = DeclarationID{Module: coreModule, Name: "Ref"}
	CoreSeqDeclarationID   = DeclarationID{Module: coreModule, Name: "Seq"}
	// The String and Int namespaces hold kernels the emitter writes as the
	// JavaScript they name (design.md#core-kernels), so emission asks for them by
	// the identity their declaration gives rather than by their spelling.
	CoreStringDeclarationID = DeclarationID{Module: coreModule, Name: "String"}
	CoreIntDeclarationID    = DeclarationID{Module: coreModule, Name: "Int"}
	CoreFloatDeclarationID  = DeclarationID{Module: coreModule, Name: "Float"}
	CoreOrdDeclarationID    = DeclarationID{Module: coreModule, Name: "Ord"}
	CoreGatherDeclarationID = DeclarationID{Module: coreModule, Name: "Gather"}
	// Distinct is the compiler-owned predicate every value union implies: its cases
	// can be told apart at run time (design.md#value-unions). No source declares it.
	CoreDistinctDeclarationID = DeclarationID{Module: coreModule, Name: "Distinct"}
	CoreAddDeclarationID      = DeclarationID{Module: coreModule, Name: "Add"}
	CoreSubDeclarationID      = DeclarationID{Module: coreModule, Name: "Sub"}
	CoreMulDeclarationID      = DeclarationID{Module: coreModule, Name: "Mul"}
	CoreDivDeclarationID      = DeclarationID{Module: coreModule, Name: "Div"}
	CoreRemDeclarationID      = DeclarationID{Module: coreModule, Name: "Rem"}
	CoreNegDeclarationID      = DeclarationID{Module: coreModule, Name: "Neg"}
	CoreAppendDeclarationID   = DeclarationID{Module: coreModule, Name: "Append"}
	CoreTrueDeclarationID     = DeclarationID{Module: coreModule, Name: "true"}
	CoreFalseDeclarationID    = DeclarationID{Module: coreModule, Name: "false"}
	PreludeOptionDeclID       = DeclarationID{Module: syntax.PreludePath, Name: "Option"}
	PreludeEncodeDeclID       = DeclarationID{Module: syntax.PreludePath, Name: "Encode"}
	PreludeDecodeDeclID       = DeclarationID{Module: syntax.PreludePath, Name: "Decode"}
)

// isOrdPrimitive reports the types whose comparisons emit the plain JavaScript
// operator with no Ord dictionary (design.md#ord).
func isOrdPrimitive(t types.Type) bool {
	return types.Equal(t, types.Int) || types.Equal(t, types.Float) || types.Equal(t, types.String)
}

func isAppendPrimitive(t types.Type) bool {
	if types.Equal(t, types.String) {
		return true
	}
	applied, ok := t.(types.Apply)
	return ok && applied.Con.Name == types.Array.Name && applied.Con.Module == types.Array.Module
}

// arithmeticProtocol names the core protocol an arithmetic operator resolves
// through (design.md#operator-protocols).
func arithmeticProtocol(op syntax.Kind) DeclarationID {
	switch op {
	case syntax.Plus:
		return CoreAddDeclarationID
	case syntax.Minus:
		return CoreSubDeclarationID
	case syntax.Star:
		return CoreMulDeclarationID
	case syntax.Slash:
		return CoreDivDeclarationID
	case syntax.Percent:
		return CoreRemDeclarationID
	}
	return DeclarationID{}
}

// operatorPredicate is the constraint a use of an operator adds for one type.
func operatorPredicate(protocol DeclarationID, argument types.Type) types.Predicate {
	return types.Predicate{Module: protocol.Module, Protocol: protocol.Name, Args: []types.Type{argument}}
}

type Literal struct {
	ExprInfo
	Value string
}

// Range is a checked closed range `lo..hi`: a lazy sequence of ints from lo to
// hi-1 (P37h). It is a loop form: Seq.fold is its only consumer, so the checker
// rejects a range that is not the first argument of Seq.fold.
type Range struct {
	ExprInfo
	Lo, Hi Expr
}
type Lambda struct {
	ExprInfo
	Parameters []string
	Body       Expr
	// Requires is the `requires` clause the checker inferred against the lambda's
	// expected type, with each comparison's operand type set. Nil when the lambda
	// has no precondition.
	Requires types.PredicateExpr
}
type Call struct {
	ExprInfo
	Function  Expr
	Arguments []Expr
}
type Construct struct {
	ExprInfo
	Constructor    string
	Fields         []RecordField // declaration order
	Representation types.Representation
}
type Record struct {
	ExprInfo
	Fields []RecordField
}
type Update struct {
	ExprInfo
	Base   Expr
	Fields []RecordField
}
type RecordField struct {
	Label string
	Value Expr
}
type Select struct {
	ExprInfo
	Value        Expr
	Field        string
	Protocol     string
	ServiceLabel string
}
type Unary struct {
	ExprInfo
	Operator syntax.Kind
	Operand  Expr
}
type Binary struct {
	ExprInfo
	Operator    syntax.Kind
	Left, Right Expr
}
type Match struct {
	ExprInfo
	Value Expr
	Arms  []Arm
}
type Arm struct {
	Pattern syntax.Pattern
	// Guard is the checked guard condition, or nil when the arm is unguarded.
	Guard Expr
	// ElementRepresentation records how every constructor pattern is represented
	// in the target, keyed by its own pattern node. This includes array and tuple
	// elements and constructors nested in fields. The emitter needs this fact for
	// tag tests and cannot reconstruct it because it reads no type declarations.
	ElementRepresentation map[*syntax.Pattern]types.Representation
	Body                  Expr
}
type Do struct {
	ExprInfo
	Steps []Step
}
type LayerService struct {
	Label string
	Type  types.Type
}
type Layer struct {
	Name     string
	Type     types.Type
	Value    Expr
	Needs    []LayerService
	Provides []LayerService
}
type HostService struct {
	Label   string
	Methods []types.Entry
}
type Provide struct {
	ExprInfo
	LayersExpr Expr
	Layers     []Layer
	Body       Expr
}
type Let struct {
	ExprInfo
	Bindings []LetBinding
	Body     Expr
}
type LetBinding struct {
	Name  string
	Value Expr
}
type If struct {
	ExprInfo
	Condition Expr
	Then      Expr
	Else      Expr
}
type Array struct {
	ExprInfo
	Elements []ArrayElement
}
type ArrayElement struct {
	Value  Expr
	Spread bool
}
type Tuple struct {
	ExprInfo
	Elements []Expr
}
type Step struct {
	Name  string
	Value Expr
	Kind  syntax.StepKind
}

type Binding struct {
	Name         string
	Type         types.Type
	Value        Expr
	Public       bool
	Imported     bool // bound from another module; emitter must not redefine it
	Dictionaries []types.Predicate
	// Requires is the function's `requires` predicate with predicate aliases
	// expanded, or nil when the function has none. A checked build renders it
	// (design.md#checked-run); the alias table stays in the checker.
	Requires types.PredicateExpr
	// Clause is the part of Requires a checked build tests, typed as an expression
	// (design.md#checked-run), or nil when there is none.
	Clause *CheckedClause
	// Lemma says the binding is a lemma: a function whose result is Proof<P>
	// (design.md#lemmas). A checked build tests P where the lemma returns.
	Lemma bool
}

// Test is one checked P17e declaration. Value is an Effect with empty
// requirements and a unit value (S24). A production build never emits it; a test
// build emits it as an exported Effect the runner executes.
// A Test is one test declaration or rejects form. A test carries its checked body
// in Value. A rejects form has no Value: its braced code is never emitted, and its
// verdict is decided at check time and carried in Failure, where "" means it
// passed and any other text is the message the test fails with.
type Test struct {
	Name    string
	Span    syntax.Span
	Type    types.Type
	Value   Expr
	Failure string
}

// ImportRef records one P19b for the emitter.
type ImportRef struct {
	Path  string // resolved module path (File.Name of the target)
	Names []string
}

type Program struct {
	ModulePath string
	// ModulePaths is the shared source set, including embedded imports, needed
	// to derive the same output paths in every emitted module.
	ModulePaths     []string
	Bindings        []Binding
	Implementations []CheckedImplementation
	Main            *Binding
	// Lemmas holds the declaration of every top-level lemma the program names, this module's
	// and imported (design.md#lemmas): what isLemma accepts, keyed by Name.Declaration. A
	// production build erases a direct call whose callee is in it (item 7).
	Lemmas map[DeclarationID]bool
	// Tests are the file's test declarations, in source order. They bind no name,
	// so no binding refers to them, and Order does not hold them.
	Tests []Test
	Order [][]string
	// BoundedGroups maps every member of a `let bounded` recursive group to true.
	// The checker verified the promise for these groups and rejects the ones that
	// cannot hold it, so the emitter runs them as one driver loop and must not
	// emit a group here as plain calls (design.md#stack-safe-recursion).
	BoundedGroups map[string]bool
	// Marked names every `let stacksafe` function of this module, when the marking rules
	// hold (design.md#stacksafe-rules). ImportedMarked names the imported bindings whose
	// interface carries the marked bit (design.md#stacksafe-exports).
	Marked         map[string]bool
	ImportedMarked map[string]bool
	PublicRow      types.Type // inferred capabilities of this module's pub surface
	Requirements   types.Type // PublicRow plus imported modules' PublicRows (and main's R)
	Imports        []ImportRef
	Foreign        []ForeignBinding // every `import foreign` member, in source order
	foreignTrusted int
	// dataShape answers Program.DataShape from the checker that built the program.
	dataShape     func(types.Apply) (*Derivation, bool)
	DefaultLayers []Layer
	HostServices  []HostService
	// RefinedTypes are the named refined types this module declares. The emitter
	// writes a `check` function for each, in declaration order.
	RefinedTypes []RefinedType
	// Refinements maps every refined type this module can name, declared here or
	// imported, to its declaring module and predicate. A check that a module calls
	// for a type it imports goes through an import of the declaring module, so the
	// predicate is emitted once, where it is declared.
	Refinements map[string]Refinement
	// BodilessFacts names every bodiless fact this module declares or imports. A checked
	// build cannot test one at run time, so it leaves a `requires` conjunct naming one
	// unchecked (design.md#module-facts-two-kinds).
	BodilessFacts map[FactKey]bool
	// PrimitiveFacts holds the facts of the core operator implementations, which are no
	// module bindings: the emitter writes their dictionaries inline, and a checked build
	// adds these facts to them.
	PrimitiveFacts map[ImplementationKey][]CheckedFact
	// InlineTests holds the typed test of each inline refinement a checked build tests: an
	// `assume`d result fact and a derived Decode's refinement (design.md#checked-run item 4).
	InlineTests map[InlineSite]*CheckedClause
	// Obligations lists every result fact this module states by `assume`, with its location
	// (design.md#assume).
	Obligations []Obligation
	// UnfollowedApplications maps each function the module's lemmas reach, across modules, to
	// the number of function-value applications in its body, by "module:name". The totality
	// check does not follow one (design.md#lemmas item 5), so each is a call it accepts without
	// reading. A caller that joins several modules merges the maps, so a function that two
	// modules' lemmas reach counts once. A function with none is left out.
	UnfollowedApplications map[string]int
}

// RefinedType is one named refined type this module declares: its name, its
// base, and the predicate already checked with the binder bound to the base.
type RefinedType struct {
	Name      string
	Base      types.Type
	Binder    string
	Predicate Expr // checked predicate, binder as a free name
}

// Refinement is one refined type a module can name: the module that declares it,
// and its predicate as written there.
type Refinement struct {
	Module string
	Text   string
}

// CheckedImplementation contains method bodies after type checking and
// dictionary selection, ready for lowering without another inference pass.
type CheckedImplementation struct {
	Key          ImplementationKey
	Module       string
	Head         types.Type
	Context      []types.Predicate
	Superclasses []DictionaryArgument
	Methods      []CheckedMethod
	// Facts are the facts the implementation defines, with typed bodies. A checked build
	// puts each in the dictionary, where a generic function's fact check calls it.
	Facts []CheckedFact
	// Derived is set when a derive clause wrote this implementation. Methods is then
	// empty, and the emitter's walk writes the body from Derived. Nil for a written
	// implementation.
	Derived *Derivation
}

// Derivation is the declared type that a derived implementation's body is written from.
type Derivation struct {
	// Representation is how the declared type's values look at run time.
	Representation types.Representation
	// Shape is the declared type as types.Describe reads it: the record of its fields
	// for a types.PlainObject, and otherwise the row of its constructors.
	Shape types.Type
}

type CheckedMethod struct {
	Name         string
	Type         types.Type
	Value        Expr
	Dictionaries []types.Predicate
}
type Diagnostic struct {
	File string
	Span syntax.Span
	// Source is the text of File when File is the core or the prelude, which is
	// not among the user's files; empty otherwise.
	Source      string
	Name        string
	Left, Right types.Type
	Message     string
	// Mismatch is the unifier's error when this diagnostic came from a failed
	// unification. Its message already names the pair, so Error does not repeat it.
	Mismatch *types.MismatchError
	// Note names where each case of a joined union came from, when the refused
	// type is one (design.md#union-joins), as the suffix already in Message.
	Note string
	// Part marks a diagnostic about one part of a literal, which a call that
	// received the literal names the parameter for.
	Part bool
}

func (d Diagnostic) Error() string {
	msg := d.Message
	if d.Mismatch == nil && (d.Left != nil || d.Right != nil) {
		msg += ": " + types.Print(d.Left) + " and " + types.Print(d.Right)
	}
	return fmt.Sprintf("%s:%d:%d: %s", d.File, d.Span.Start.Line, d.Span.Start.Column, msg)
}

type constructor struct {
	typ     types.Type
	fields  map[string]types.Type
	order   []string // field names in declaration order
	parent  DeclarationID
	ordinal int                  // position among the parent's constructors, in declaration order
	opaque  bool                 // the parent type is `opaque type`: only parent.Module uses this constructor
	repr    types.Representation // decided once for the whole declaring type, so an import of one constructor still knows it
}

// typeRepresentation answers the representation of a declared type.
func typeRepresentation(d *syntax.TypeDecl) types.Representation {
	if len(d.Constructors) == 1 {
		return types.PlainObject
	}
	for _, ctor := range d.Constructors {
		if len(ctor.Fields) > 0 {
			return types.TaggedObject
		}
	}
	return types.StringLiteral
}

func fieldOrder(fields []syntax.TypeField) []string {
	order := make([]string, len(fields))
	for i, f := range fields {
		order[i] = f.Name
	}
	return order
}

// localBinding is one name bound in a local scope: its type, the identity of
// the binding that introduced it, and the facts a true value of it establishes.
// The identity is a fresh id per introduction, so a name that shadows another
// has a different id from the name it shadows. The decider reads the id to
// prove array bounds by the value a name refers to, never by its spelling
// (design.md#refinement-decider). The facts are what `ok <- c` records (design.md#narrowing):
// `if ok` makes them known. They live on the binding, not in a side map, so the
// narrowing's facts and the binding they belong to are one record.
type localBinding struct {
	typ                 types.Type
	id                  int
	facts               []fact
	trustedFunction     bool
	trustedEffectResult bool
}

// fact is one fact a true value of a binding establishes, or one fact known at a
// point: a check atom (design.md#fact-atoms), and optionally the result fact a check's result
// type declares. atom is the syntax form the decider compares by binding identity;
// the rest name it in a diagnostic (design.md#implication), where checkText is the check that
// implied it, factPred is the result fact over the check's parameter names, and
// argTexts maps those names to the call's argument source text.
type fact struct {
	atom      syntax.Expr
	checkText string
	factPred  types.PredicateExpr
	argTexts  map[string]string
	// origin names the top-level function whose result this fact states, or is empty. The
	// totality check drops a fact whose origin is in the recursive group it checks, so a
	// lemma's own claim never helps prove that the lemma terminates (design.md#lemmas).
	origin string
}

// resultFactCheck is set while the checker holds a function body to its declared
// result predicate (design.md#result-facts). Every successful tail path must
// establish it, checked by implication, never structural equality.
type resultFactCheck struct {
	name      string              // the binding name, for the diagnostic
	predicate types.PredicateExpr // P, the fact a true result implies
	when      types.PredicateExpr // the antecedent of a boolean implication (the binder), nil for any other result
	binder    string              // the result name in a value refinement
	params    []string            // the function's parameter names, which P reads
	expected  types.Type          // the type every returned tail must meet
	assumed   bool                // the function is returned by an `assume`d binding, as its body or a member
	lambda    syntax.Expr         // the function; the key of the assumption's returned members
}

type Checker struct {
	file                string
	source              string // the file's text, for value and predicate source spans
	u                   *types.Unifier
	fresh               int
	env                 map[string]types.Type
	monomorphic         map[string]bool
	open                map[string]bool // group members still being inferred; uses share their type
	constructors        map[string]constructor
	namedTypeShapes     map[DeclarationID]*namedTypeShape
	typeParams          map[DeclarationID][]types.Param
	typeOwners          map[DeclarationID]string
	identities          map[string]DeclarationID
	shadowableCore      map[DeclarationID]bool
	signatures          map[string]types.Type
	signaturePredicates map[string][]types.Predicate
	publicSigs          map[string]bool
	ambiguousImports    map[string][]string           // names two brace-less imports bring at different identities; unbound here
	namespaces          map[string]*syntax.ImportDecl // the import that binds each namespace (design.md#namespace-imports)
	importedMarked      map[string]bool               // imported bindings whose interface carries the stacksafe mark
	aliases             map[string]aliasInfo
	predicateAliases    map[string]predicateAliasInfo
	valueExpanding      map[FactKey]bool // predicates whose body is being checked as a value
	facts               map[string]factInfo
	allFacts            map[FactKey]factInfo
	refinements         map[string]refinementInfo
	declaredRefinements map[FactKey]refinementInfo // every refined type this module's types can name, imported ones included, by declaring module and name
	writtenAliases      map[string][]string
	unionMembers        map[DeclarationID][]string        // exported to another module; exhaustiveness reads constructors
	joinOrigins         map[string]map[string]syntax.Span // where each case of a join came from, by the join's open tail variable and case label
	// pendingUnions is the value unions of this file not yet bound, by the name of
	// their placeholder, so a union that names an alias of another builds it first.
	pendingUnions map[string]syntax.Union
	// unionHoles names the placeholder of every union this file writes. A hole is
	// bound to the author's union, so a service surface leaves it alone.
	unionHoles              map[string]bool
	diagnostics             []Diagnostic
	services                map[string]serviceInfo
	adtNames                map[DeclarationID]bool
	protocols               map[DeclarationID]protocolInfo
	implementations         map[ImplementationKey]implementationInfo
	externalImplementations map[ImplementationKey]implementationInfo
	currentDeclarations     []syntax.Decl
	schemes                 map[string]types.Qualified
	foreign                 []ForeignBinding
	foreignMembers          map[string]ForeignBinding
	foreignTrusted          int
	activePredicates        []types.Predicate
	// fieldConstraints are the field reads waiting on an unsolved base type (field_constraint.go).
	fieldConstraints []fieldConstraint
	solvingFields    bool
	// lambdaParameters holds the binding id of each parameter of a lambda, so a demand in
	// its body can be traced to the parameters it names (inferred_precondition.go).
	lambdaParameters map[*syntax.Lambda][]int
	// recursiveDemand is the precondition the binding being inferred will gain, while its
	// body is checked: a recursive call queues its demand against it.
	recursiveDemand *types.Precondition
	bounds          map[decider.Key]decider.Interval
	bindings        decider.Bindings
	// exprKeys memoises structuralExprKey over bindings: a key does not change
	// once the node is bound.
	exprKeys   map[syntax.Expr]string
	bindingSeq int
	// bindingTypes maps a binding id to its type, so the decider can ask whether a
	// name is an int (decider.Typing).
	bindingTypes map[int]types.Type
	// clonedKinds holds the kind of each fresh binding id an unfolding makes.
	clonedKinds map[int]bindingKind
	// callTypes holds the result type inference gave each call node. Purity is read
	// from it after unification (pureCall), and a copy of a call node carries it.
	callTypes map[*syntax.Call]types.Type
	// demands holds the `requires` obligations of the calls in the module. They are
	// discharged once every body is inferred (dischargeDemands), because purity of
	// a call depends on its solved type, and a type can depend on any binding.
	demands []deferredDemand
	// unfoldBodies indexes the functions of the module by name, and unfoldNote is what the
	// last unfolding run left for a proof that failed (unfold.go).
	unfoldBodies map[string]unfoldDeclaration
	unfoldNote   string
	// totality is the state the lemma totality check keeps (totality.go).
	totality     totalityState
	branchFacts  []branchFact
	lambdaBounds map[int]decider.Interval
	// entry is the kind of entry-form thunk the lambda being inferred sits in, and
	// pendingEntry the kind the next lambda inferred will take (entry.go).
	entry, pendingEntry hostEntry
	factTail            syntax.Expr
	// knownFacts is the set of check atoms known at the current point
	// (design.md#fact-lifetime): a check tested true by `if ok`. A `requires`
	// naming one of them is discharged by implication.
	knownFacts []fact
	// resultFact is set while a function body is held to its declared result fact.
	resultFact *resultFactCheck
	// assumed names the `assume`d bindings of the module; assumption is the one being checked; obligations
	// lists every result fact the module states without proof (design.md#assume).
	assumed     map[string]bool
	assumption  *assumption
	obligations []Obligation
	// assumeCalls holds each `assume(value, P)` expression read so far. A demand reads one as
	// its value (design.md#assume).
	assumeCalls map[*syntax.Call]bool
	// slotCheck is set while validateType expands a declared type (design.md#value-parameters).
	slotCheck *valueSlotCheck
	// resultFactTail says the current expression is a tail path of the function
	// whose result fact is being enforced.
	resultFactTail bool
	// currentBindingName is the name of the binding whose body is being inferred,
	// so a result-fact diagnostic names the function it belongs to.
	currentBindingName string
	// readingPredicate is set while a signature predicate is checked as an
	// expression: a call whose result is Effect<R, E, bool> is a fact atom there,
	// and reads as the bool it reports (design.md#predicate-demands).
	readingPredicate bool
	// config is the Config that started this check.
	config Config
	// core is the core this check runs with: the embedded one, or the parse of
	// config.CoreSource, shared by every module of one check.
	core []syntax.Decl
	// coreUnions are the core signatures' deferred unions, bound with the file's own.
	coreUnions []syntax.Union
	// unfoldHints holds why calls could not be unfolded during the latest entails
	// query. A call that cannot unfold stays an atom, so the hints matter only when
	// the goal then fails.
	unfoldHints []string
}

type branchFact struct {
	expression syntax.Expr
	value      bool
}

type serviceInfo struct {
	defaultLayer string
	typ          types.Type
	span         syntax.Span
}

// refinementInfo is one named refined type collected before checking: its base,
// the binder the predicate reads, and the parser's predicate expression. The
// checker checks the predicate once and keeps the checked form for the
// emitter's check function; diagnostics print the predicate from its source
// span, keyed here by the type's name.
type refinementInfo struct {
	base      types.Type
	binder    string
	predicate syntax.Expr
	checked   Expr // predicate checked with the binder bound to the base
	// text is the predicate as written. An importing module reads it here, since
	// the predicate's span is offsets into the declaring module's source.
	text   string
	span   syntax.Span
	module string
}

// Check checks a parsed file with the zero Config. Files that import other
// modules should be checked with CheckAll so those imports resolve.
func Check(file *syntax.File) (*Program, []Diagnostic) {
	return Config{}.Check(file)
}

func newChecker(file string) *Checker {
	return newConfiguredChecker(file, Config{}, syntax.Core(), syntax.CoreUnions())
}

func newConfiguredChecker(file string, config Config, core []syntax.Decl, coreUnions []syntax.Union) *Checker {
	c := &Checker{
		file: file, config: config, core: core, coreUnions: coreUnions, u: types.New(), env: map[string]types.Type{}, monomorphic: map[string]bool{}, open: map[string]bool{}, constructors: map[string]constructor{},
		typeParams: map[DeclarationID][]types.Param{}, typeOwners: map[DeclarationID]string{}, identities: map[string]DeclarationID{}, shadowableCore: map[DeclarationID]bool{}, signatures: map[string]types.Type{}, assumed: map[string]bool{}, namedTypeShapes: map[DeclarationID]*namedTypeShape{},
		publicSigs: map[string]bool{}, namespaces: map[string]*syntax.ImportDecl{}, aliases: map[string]aliasInfo{}, predicateAliases: map[string]predicateAliasInfo{}, valueExpanding: map[FactKey]bool{}, facts: map[string]factInfo{}, allFacts: map[FactKey]factInfo{}, refinements: map[string]refinementInfo{}, declaredRefinements: map[FactKey]refinementInfo{}, writtenAliases: map[string][]string{}, signaturePredicates: map[string][]types.Predicate{}, unionMembers: map[DeclarationID][]string{}, services: map[string]serviceInfo{},
		adtNames:  map[DeclarationID]bool{},
		protocols: map[DeclarationID]protocolInfo{}, implementations: map[ImplementationKey]implementationInfo{}, externalImplementations: map[ImplementationKey]implementationInfo{}, schemes: map[string]types.Qualified{},
		foreignMembers: map[string]ForeignBinding{}, bounds: map[decider.Key]decider.Interval{}, bindings: decider.Bindings{}, exprKeys: map[syntax.Expr]string{},
		bindingTypes: map[int]types.Type{}, clonedKinds: map[int]bindingKind{}, callTypes: map[*syntax.Call]types.Type{},
	}
	c.u.ExpandPreconditionFacts(c.expandedPrecondition)
	c.installPreludeBuiltins()
	c.collectDeclarations(c.core)
	c.bindCore()
	return c
}
func (c *Checker) freshType() types.Var {
	c.fresh++
	return types.Var{Name: fmt.Sprintf("%s/check/t%d", c.file, c.fresh), Level: 1}
}
func (c *Checker) freshRow() types.RowVar {
	c.fresh++
	return types.RowVar{Name: fmt.Sprintf("%s/check/r%d", c.file, c.fresh), Level: 1}
}
func (c *Checker) report(span syntax.Span, name, message string, left, right types.Type) {
	c.diagnostics = append(c.diagnostics, c.diagnostic(span, name, message, left, right))
}
func (c *Checker) diagnostic(span syntax.Span, name, message string, left, right types.Type) Diagnostic {
	file := c.file
	var source string
	if syntax.BuiltinFile(span.Start.File) {
		file = span.Start.File
		if file == syntax.CoreFileName && c.config.CoreSource != "" {
			source = c.config.CoreSource
		} else {
			source, _ = syntax.BuiltinSource(file)
		}
	}
	return Diagnostic{File: file, Span: span, Source: source, Name: name, Message: message, Left: left, Right: right}
}

// reportUnify reports a failed unification, and it is the one way an error from
// the unifier becomes a diagnostic. A unifier mismatch keeps its error on the
// diagnostic, so a caller that rewrites the sentence can keep its detail, and the
// unifier marks a refused Distinct constraint as reported, so a later bind does
// not report it again.
func (c *Checker) reportUnify(span syntax.Span, name, message string, a, b types.Type, err error) {
	m, ok := err.(*types.MismatchError)
	if !ok {
		// A diagnostic prints its types later, after more unification, so it
		// keeps them as they resolve now. A mismatch arrives resolved already.
		c.report(span, name, message, c.u.Resolve(a), c.u.Resolve(b))
		return
	}
	d := c.diagnostic(span, name, message, m.Left, m.Right)
	d.Mismatch = m
	d.Note = c.joinOriginNote(m.Left, m.Right)
	d.Message += d.Note
	c.diagnostics = append(c.diagnostics, d)
	c.u.Reported(m)
}
func (c *Checker) unify(span syntax.Span, name string, a, b types.Type) bool {
	if err := c.unifyAt(unifySite{span: span, name: name}, a, b); err != nil {
		// A caller may pass types with bound variables in them. The failed
		// Unify rewound to the bindings of this call, so resolving the pair now
		// names what they stood for, as a caller that resolved first would.
		if m, ok := err.(*types.MismatchError); ok {
			m.Left, m.Right = c.u.Resolve(m.Left), c.u.Resolve(m.Right)
		}
		c.reportUnify(span, name, err.Error(), a, b, err)
		return false
	}
	return true
}
func (c *Checker) unifyRule(span syntax.Span, name, rule string, a, b types.Type) bool {
	if err := c.unifyAt(unifySite{span: span, name: name, rule: rule}, a, b); err != nil {
		c.reportUnify(span, name, rule+": "+err.Error(), a, b, err)
		return false
	}
	return true
}

// unifySite is where a unification is reported. A precondition comparison the unifier
// puts off until the module's types are solved reports at the site it was made from.
type unifySite struct {
	span       syntax.Span
	name, rule string
}

func (c *Checker) unifyAt(site unifySite, a, b types.Type) error {
	c.u.Site = site
	defer func() { c.u.Site = nil }()
	err := c.u.Unify(a, b)
	if err == nil {
		c.solveFieldConstraints()
	}
	return err
}

// settlePreconditions reports the function types that unified with preconditions which
// turned out to differ once the module's types were solved (design.md#precondition-discharge).
func (c *Checker) settlePreconditions() {
	for _, failed := range c.u.SettlePreconditions() {
		site, _ := failed.Site.(unifySite)
		message := failed.Err.Error()
		if site.rule != "" {
			message = site.rule + ": " + message
		}
		c.reportUnify(site.span, site.name, message, failed.Err.Left, failed.Err.Right, failed.Err)
	}
}

// rewriteMismatch replaces the diagnostic flow reported at index start with
// sentence and the unifier's detail, when that diagnostic came from a unifier
// mismatch. Any other diagnostic, such as a refinement message, is left as flow
// reported it.
func (c *Checker) rewriteMismatch(start int, span syntax.Span, sentence string) {
	if start >= len(c.diagnostics) || c.diagnostics[start].Mismatch == nil {
		return
	}
	d := &c.diagnostics[start]
	d.Span = span
	d.Message = sentence + d.Mismatch.Detail() + d.Note
}

// flow checks that the value v, of inferred type actual, meets the expected
// type (design.md#refined-types-are-nominal). A refined type is nominal during inference: unifying `Port`
// with `int` fails, and a refinement inside a type argument is invariant. The
// subtype rule lives here, and every point where a value meets an expected
// type calls here: a call argument, an operator operand, a binding's declared
// type, a constructor field, and a lambda body against its declared result.
// Two sibling values with no direction between them combine with join instead.
// Symmetric unification, where either side is still unknown, stays unify. A
// refined actual R against its expected base widens, because a refined value
// is its base at run time. Any other actual against an expected refined R is
// the refinement diagnostic, which names the value, the predicate from its
// source span, and the `R.check` escape.
func (c *Checker) flow(span syntax.Span, name string, expected, actual types.Type, value syntax.Expr) bool {
	return c.comparingReturned(value, func() bool { return c.flowValue(span, name, expected, actual, value) })
}

// flowValue is the subtype relation by edges (doc/research/subtype-inference.md, section
// 3.2): the shapes unify with their slots left out, an unknown that meets a refined
// position takes a slot of its own, and each pair of positions adds the edge of its
// variance. An edge between two constants is decided here, where the value's facts are
// known; an edge that holds a qualifier variable is the solver's, at the end of the
// declaration. Two rules come first. A union's cases are labelled by their printed
// types, refinements included, so a value meets a union as one of its cases, and an
// unknown or another union meets it whole (design.md#union-joins). A single-constructor
// ADT meets the record a field access inferred through its one constructor's fields
// (design.md#field-access).
func (c *Checker) flowValue(span syntax.Span, name string, expected, actual types.Type, value syntax.Expr) bool {
	expected, actual = c.u.Head(expected), c.u.Head(actual)
	expectedUnion, isUnion := expected.(types.UnionType)
	_, actualUnion := actual.(types.UnionType)
	_, actualVar := actual.(types.Var)
	if isUnion && !actualVar {
		return c.inject(span, name, expectedUnion, actual)
	}
	if isUnion || actualUnion {
		return c.unify(span, name, expected, actual)
	}
	if view, ok := c.singleConstructorRecord(expected, actual); ok {
		return c.unify(span, name, expected, view)
	}
	if _, record := expected.(types.RecordType); record {
		if app, ok := actual.(types.Apply); ok && len(c.constructorsOf(constructorID(app.Con))) > 1 {
			c.report(span, name, "S8: field access requires a record or single-constructor ADT, and "+types.Print(c.u.Resolve(actual))+" has more than one constructor. Annotate the parameter with its type", nil, nil)
			return false
		}
	}
	site := c.newFlowSite(span, name, value, actual, expected)
	c.u.Site = unifySite{span: span, name: name}
	err := c.u.Subtype(actual, expected, site)
	c.u.Site = nil
	if err != nil {
		// The shapes were unified with their slots left out; the message names the types
		// as written, refinements included.
		if m, ok := err.(*types.MismatchError); ok {
			m.Left, m.Right = c.u.Resolve(expected), c.u.Resolve(actual)
			if reason, ok := c.recordForNamedRecord(expected, actual); ok {
				m.Reason = reason
			}
		}
		c.reportUnify(span, name, err.Error(), expected, actual, err)
		return false
	}
	return c.decideConstantEdges(site)
}

// recordForNamedRecord is the mismatch reason for a record where a named record
// type is expected: the sentence says what to write, because the two printed
// types do not. A named record type is a single-constructor ADT, which is built
// by its constructor and not by a bare record literal.
func (c *Checker) recordForNamedRecord(expected, actual types.Type) (string, bool) {
	if _, record := c.u.Head(actual).(types.RecordType); !record {
		return "", false
	}
	app, ok := c.u.Head(expected).(types.Apply)
	if !ok {
		return "", false
	}
	// The constructor's name is its key in c.constructors, and it may differ from
	// the type's: `type Wrapper = | Box { v: int }` is built as Box { v: ... }.
	parent := constructorID(app.Con)
	var conName string
	var con constructor
	count := 0
	for n, k := range c.constructors {
		if k.parent == parent {
			conName, con, count = n, k, count+1
		}
	}
	if count != 1 || c.foreignOpaque(con) || len(con.order) == 0 {
		return "", false
	}
	fields := make([]string, 0, len(con.order))
	for _, field := range con.order {
		fields = append(fields, field+": ...")
	}
	name := app.Con.Name
	return name + " is a named record type; build it as " + conName + " { " + strings.Join(fields, ", ") +
		" }, or declare " + name + " with alias for a structural record", true
}

// flowPart is flow for one part of a literal whose expected type is known: a
// record field, a tuple element or an array element. The part meets its expected
// part by the subtype rule, so a refined value widens to its base, a base value
// enters a nominal refined type only with its predicate proven, and a part meets
// an inline refinement by implication. The literal takes the expected part as its
// type. It stays apart from flow's own lifting through records (Unifier.Subtype) because
// it reads the part's expression, which proving a base value into a refined part
// needs (design.md#refined-types-are-nominal).
func (c *Checker) flowPart(span syntax.Span, name string, expected types.Type, value Expr, part syntax.Expr) types.Type {
	actual := value.Info().Type
	if expected == nil {
		return actual
	}
	start := len(c.diagnostics)
	if !c.flow(span, name, expected, actual, part) {
		text := c.sourceSlice(part.Info().Span)
		if text == "" {
			text = "this value"
		}
		sentence := fmt.Sprintf("%s expects %s, but %s has type %s", name,
			types.PrintHoles(c.u.Resolve(expected)), text, types.PrintHoles(c.u.Resolve(actual)))
		c.rewriteMismatch(start, span, sentence)
	}
	for i := start; i < len(c.diagnostics); i++ {
		c.diagnostics[i].Part = true
	}
	return expected
}

// constructorsOf lists the constructors of the named type, in no fixed order.
func (c *Checker) constructorsOf(typeName DeclarationID) []constructor {
	var found []constructor
	for _, con := range c.constructors {
		if con.parent == typeName {
			found = append(found, con)
		}
	}
	return found
}

// singleConstructorRecord is the record a single-constructor ADT presents where a
// record is expected: its one constructor's fields, in declaration order. It
// applies only when expected is a record and actual is that ADT. A multi-constructor
// type has no such record, because its values carry a tag.
func (c *Checker) singleConstructorRecord(expected, actual types.Type) (types.Type, bool) {
	if _, record := c.u.Head(expected).(types.RecordType); !record {
		return nil, false
	}
	app, ok := c.u.Head(actual).(types.Apply)
	if !ok {
		return nil, false
	}
	constructors := c.constructorsOf(constructorID(app.Con))
	if len(constructors) != 1 || c.foreignOpaque(constructors[0]) {
		return nil, false
	}
	_, fields := c.instantiateConstructor(constructors[0])
	var row types.Type = types.RowEmpty{}
	order := constructors[0].order
	for i := len(order) - 1; i >= 0; i-- {
		row = types.Member(order[i], fields[order[i]], row)
	}
	return types.Record(row), true
}

// inlineImplied reports whether the predicate an inline refinement states, read
// at value, follows from the facts in hand (design.md#refined-types-are-nominal,
// design.md#result-facts, design.md#proof-values). The refinement's binder
// stands for the value, so `bool where b -> b => P` asks whether `value => P`
// holds, and a proof `unit where _ -> P` asks whether P does.
func (c *Checker) inlineImplied(inline types.Where, inlineBase types.Type, value syntax.Expr) bool {
	args := map[string]syntax.Expr{}
	if inline.Binder != "" {
		args[inline.Binder] = c.assumeAsValue(value)
	}
	c.bindTaggedNames(inline.Predicate, args)
	facts := c.knownFactsAt(nil)
	if implies, ok := inline.Predicate.(types.PredImplies); ok {
		// `L => R` holds where R follows from the facts and L.
		return c.entails(predicateToSyntax(implies.Right, args), append(facts, predicateToSyntax(implies.Left, args)))
	}
	return c.entails(predicateToSyntax(inline.Predicate, args), facts)
}

// inlineFactPred returns the fact an inline refinement states: the right side of
// a result fact `b => c`, or the whole predicate of a proof `unit where _ -> P`
// (design.md#proof-values). It reports false for an inline that states neither.
func inlineFactPred(inline types.Where, inlineBase types.Type) (types.PredicateExpr, bool) {
	if implies, ok := inline.Predicate.(types.PredImplies); ok {
		return implies.Right, true
	}
	if types.Equal(inlineBase, types.Unit) {
		return inline.Predicate, true
	}
	return nil, false
}

// joinEffects is the join of two Effect values whose types differ: the join of
// their success types, with their requirements and error rows composed as the
// arms of an Effect match compose them.
func (c *Checker) joinEffects(span syntax.Span, name string, a, b types.Type, sides [2]sibling) (types.Type, bool) {
	leftR, leftE, leftA, leftOK := c.effectRows(a)
	rightR, rightE, rightA, rightOK := c.effectRows(b)
	if !leftOK || !rightOK {
		return nil, false
	}
	// A success type is no one expression, so neither side carries a value to prove over.
	joined := c.joinBranches(span, name, leftA, rightA, [2]sibling{{span: sides[0].span}, {span: sides[1].span}})
	return types.EffectOf(types.Record(c.composeRows(span, []types.Type{leftR, rightR})), c.composeRows(span, []types.Type{leftE, rightE}), joined), true
}

// refinementBase reads through every refinement to the base: a refined operand
// runs as its base value, so an operator reads the base to decide the result. A
// stacked refinement, an inline over a named one, reads through both.
func (c *Checker) refinementBase(t types.Type) types.Type {
	for {
		slotted, ok := c.u.Head(t).(types.Slotted)
		if !ok {
			return c.u.Resolve(t)
		}
		t = slotted.Rest()
	}
}

// widenedOperands reads two operator operands through any refinement: a
// refined operand runs as its base value, so the pair is decided on bases.
// Operands without a refinement pass through untouched, keeping the exact
// types unification reports on.
func (c *Checker) widenedOperands(left, right types.Type) (types.Type, types.Type) {
	if c.isRefinement(left) {
		left = c.refinementBase(left)
	}
	if c.isRefinement(right) {
		right = c.refinementBase(right)
	}
	return left, right
}

// ordResolutionType returns the type on which Ord should be resolved for a
// comparison operand: the operand as written, walking a named refinement to its
// base only when no Ord implementation exists for it. A refined scalar honors
// its own Ord when one is declared, and falls back to its base's comparison
// only when none is (design.md#ord).
func (c *Checker) ordResolutionType(operand types.Type) types.Type {
	resolved := c.u.Resolve(operand)
	if r, rBase, ok := types.NamedOuter(resolved); ok {
		if r.Module != "" {
			pred := types.Predicate{Module: CoreOrdDeclarationID.Module, Protocol: CoreOrdDeclarationID.Name, Args: []types.Type{resolved}}
			if c.hasImplementation(pred) {
				return resolved
			}
		}
		return c.ordResolutionType(rBase)
	}
	// Inline refinements are structural and always widen to their base.
	if _, rBase, ok := types.WhereOuter(resolved); ok {
		return c.ordResolutionType(rBase)
	}
	return resolved
}

// hasImplementation reports whether an implementation exists for the predicate.
func (c *Checker) hasImplementation(pred types.Predicate) bool {
	key := NewImplementationKey(DeclarationID{Module: pred.Module, Name: pred.Protocol}, typeConstructorIDs(pred.Args)...)
	_, ok := c.externalImplementations[key]
	return ok
}

func typeConstructorIDs(args []types.Type) []DeclarationID {
	var ids []DeclarationID
	for _, arg := range args {
		id, concrete := typeConstructorID(arg)
		if concrete {
			ids = append(ids, id)
		} else {
			ids = append(ids, DeclarationID{})
		}
	}
	return ids
}

func (c *Checker) isRefinement(t types.Type) bool {
	switch c.u.Head(t).(type) {
	case types.Slotted:
		return true
	default:
		return false
	}
}

// valueText names the value a diagnostic is about: the expression's source
// text when it is a name or a literal, else "this value". The check argument is
// the same text, or "n" when the value has no text to reuse.
func (c *Checker) valueText(value syntax.Expr) (naming, check string) {
	if value != nil {
		switch v := value.(type) {
		case *syntax.Name:
			return v.Text, v.Text
		case *syntax.Literal:
			if text := c.sourceSlice(v.Info().Span); text != "" {
				return text, text
			}
			return v.Value, v.Value
		}
		// A term (arithmetic, a member read, a call: what a predicate can hold) short
		// enough to read inside a sentence is named by its own text, so the advice is a
		// call the reader can paste. A branch or a block reads better as "this value".
		if _, term := syntax.PredicateFromExpr(value); term {
			if text := c.sourceSlice(value.Info().Span); text != "" && len(text) <= maxNamedValueText && !strings.ContainsRune(text, '\n') {
				return text, text
			}
		}
	}
	return "this value", "n"
}

// maxNamedValueText is the longest expression a diagnostic quotes in place of "this value".
const maxNamedValueText = 40

// declaredAt names where a predicate is declared when that is another module. A
// demand that fails at a call reports at the call, so this is how the reader
// finds the requires that asked for it. A predicate of this module, a predicate
// of an embedded source, or one the checker built, names nothing.
func (c *Checker) declaredAt(pred types.PredicateExpr) string {
	start := pred.Source().Start
	if start.File == "" || normalizePath(start.File) == c.file || syntax.BuiltinFile(start.File) {
		return ""
	}
	return fmt.Sprintf(" (declared at %s:%d:%d)", start.File, start.Line, start.Column)
}

// sourceSlice reads one span back out of the file being checked. Spans outside
// the source read as empty, so a diagnostic never slices out of range. A span
// read from another module (an imported signature's predicate) has offsets into
// that module's source, so it reads as empty here too.
func (c *Checker) sourceSlice(span syntax.Span) string {
	if normalizePath(span.Start.File) != c.file {
		return ""
	}
	start, end := span.Start.Offset, span.End.Offset
	if start < 0 || end < start || end > len(c.source) {
		return ""
	}
	return c.source[start:end]
}

// registerRefinement records a refined type this module declares. The text is read
// from this module's source here, because a span read later by an importer indexes
// the declaring module's source, not its own.
func (c *Checker) registerRefinement(name string, info refinementInfo) {
	info.module = c.file
	info.text = c.sourceSlice(info.predicate.Info().Span)
	c.refinements[name] = info
	c.declaredRefinements[FactKey{c.file, name}] = info
}

// predicateText prints a named refined type's predicate as its declaring module wrote
// it. The type may be one this module never imports by name, reached through a field
// of an imported type, so it is found by module and name.
func (c *Checker) predicateText(r types.Named) string {
	return c.declaredRefinements[FactKey{r.Module, r.Name}].text
}

// refinementMessage names the refined type, its predicate and the check escape:
// `70000 is int, and Port needs p >= 0 and p < 65536. Check it:
// Port.check(70000) returns Option<Port>.`
func (c *Checker) refinementMessage(r types.Named, actual types.Type, value syntax.Expr) string {
	naming, check := c.valueText(value)
	predicate := c.predicateText(r)
	refused := ""
	if info, ok := c.declaredRefinements[FactKey{r.Module, r.Name}]; ok && value != nil {
		if call := c.refusedCall(substituteName(info.predicate, info.binder, value)); call != "" {
			refused = " " + call + " is false."
		}
	}
	return naming + " is " + types.Print(actual) + ", and " + r.Name + " needs " + predicate + "." + refused + " Check it: " + r.Name + ".check(" + check + ") returns Option<" + r.Name + ">."
}

// demandSite is where a `requires` demand applies: the span a diagnostic points at, the
// callee's name, the arguments the demand's parameter names stand for, and what selects
// a protocol fact's implementation (the callee's parameter types and constraints). A call
// and a binary operator both describe themselves this way, so one path discharges both.
type demandSite struct {
	Span        syntax.Span
	Callee      string
	Arguments   []syntax.Expr
	Parameters  []types.Type
	Constraints []types.Predicate
	// Note is appended to a diagnostic of this demand: why the demand stays here.
	Note string
}

// dischargePrecondition checks a function's `requires` demand at a call site
// (design.md#preconditions). It expands the protocol facts the selected implementations
// define, substitutes the site's arguments for the precondition's parameter names and
// asks the decider and the implication steps, using the binding identities the checker
// recorded rather than name text.
func (c *Checker) dischargePrecondition(site demandSite, precondition *types.Precondition, local map[string]localBinding) {
	open := c.expandDemand(site, precondition)
	for _, problem := range open.problems {
		c.report(site.Span, "call", site.Callee+": "+problem, nil, nil)
	}
	demandPredicate, conjuncts, unproven, args := open.expanded, open.conjuncts, open.unproven, open.args
	if len(unproven) == 0 {
		return
	}
	// Only the unproven conjuncts reach the checks below, so the atom the
	// bound-untested and near-fact checks read is the one that failed.
	unprovenDemand := conjoinPredicates(unproven)
	predicate := predicateToSyntax(unprovenDemand, args)
	replace := make(map[string]string, len(precondition.Params))
	for i, name := range precondition.Params {
		if i < len(site.Arguments) {
			replace[name] = c.argumentText(site.Arguments[i])
		}
	}
	demand := types.PredicateString(unprovenDemand, replace)
	partial := len(unproven) < len(conjuncts)
	// With nothing proven, the demand is printed as the callee states it, so an alias
	// keeps its name.
	subject := site.Callee + " requires " + types.PredicateString(demandPredicate, replace)
	if partial {
		// The whole demand stays in the text so the reader sees what the callee asks
		// for; the clause names the conjuncts that are not proven.
		subject = site.Callee + " requires " + types.PredicateString(demandPredicate, replace) +
			", of which " + demand + " " + notKnownVerb(len(unproven)) + " not known here"
	}
	subject += c.declaredAt(precondition.Predicate)
	if ok := c.boundButUntested(predicate, local); ok != "" {
		c.report(site.Span, "call", subject+". "+ok+" is true only if it holds, but nothing here tests "+ok+". Use if "+ok+" then ...", nil, nil)
		return
	}
	if near, found := c.nearFact(predicate); found {
		c.report(site.Span, "call", subject+". "+c.nearFactMessage(near, predicate), nil, nil)
		return
	}
	if partial {
		c.report(site.Span, "call", subject+site.Note, nil, nil)
		return
	}
	c.report(site.Span, "call", subject+", which is not known here"+site.Note, nil, nil)
}

// expandedDemand is a demand with its protocol facts expanded under the site's selected
// implementations: the conjuncts of the expansion, those the facts in hand do not prove,
// the site's arguments by parameter name, and the problems the expansion found. A demand
// that expands to `true` has no conjuncts.
type expandedDemand struct {
	expanded            types.PredicateExpr
	conjuncts, unproven []types.PredicateExpr
	holds               []bool // holds[i]: conjuncts[i] is proven
	args                map[string]syntax.Expr
	problems            []string
}

func (c *Checker) expandDemand(site demandSite, precondition *types.Precondition) expandedDemand {
	d := expandedDemand{args: make(map[string]syntax.Expr, len(precondition.Params))}
	for i, name := range precondition.Params {
		if i < len(site.Arguments) {
			d.args[name] = site.Arguments[i]
		}
	}
	d.expanded, d.problems = c.expandProtocolFacts(precondition.Predicate, factScopeOf(precondition.Params, site.Parameters, site.Constraints))
	if d.expanded = simplifyTrue(d.expanded); d.expanded == nil {
		return d
	}
	d.conjuncts = c.demandConjuncts(d.expanded, map[FactKey]bool{})
	for _, conjunct := range d.conjuncts {
		holds := c.demandHolds(predicateToSyntax(conjunct, d.args))
		d.holds = append(d.holds, holds)
		if !holds {
			d.unproven = append(d.unproven, conjunct)
		}
	}
	return d
}

// demandHolds reports whether one conjunct of a requires demand is already
// proven at the call: the facts in hand entail it, or the decider decides it.
func (c *Checker) demandHolds(conjunct syntax.Expr) bool {
	conjunct = c.foldClosedCalls(c.assumeAsValue(conjunct))
	if c.entails(conjunct, c.factsFor(conjunct)) {
		return true
	}
	return decider.DecidePredicateEnv(conjunct, c.bounds, c.bindings) == decider.True
}

// predicateConjuncts splits a demand at its top-level `and`s, so each conjunct
// is proven or reported on its own. A demand with no `and` is its own only conjunct.
func predicateConjuncts(pred types.PredicateExpr) []types.PredicateExpr {
	if b, ok := pred.(types.PredBinary); ok && b.Op == "and" {
		return append(predicateConjuncts(b.Left), predicateConjuncts(b.Right)...)
	}
	return []types.PredicateExpr{pred}
}

// demandConjuncts is predicateConjuncts that also splits through a predicate alias whose
// body is a conjunction, so a call that meets one part of `alias go(p) = A(p) and B(p)` is
// told which part it lacks. An alias whose body is one conjunct stays whole, keeping its
// name in the diagnostic. seen stops a recursive alias at the revisit.
func (c *Checker) demandConjuncts(pred types.PredicateExpr, seen map[FactKey]bool) []types.PredicateExpr {
	var out []types.PredicateExpr
	for _, conjunct := range predicateConjuncts(pred) {
		if body, key, ok := c.conjunctionAliasBody(conjunct); ok && !seen[key] {
			seen[key] = true
			out = append(out, c.demandConjuncts(body, seen)...)
			delete(seen, key)
			continue
		}
		out = append(out, conjunct)
	}
	return out
}

// conjunctionAliasBody reads pred as a call of a predicate alias whose body has more than
// one conjunct, and gives that body with the call's arguments in place of the parameters.
func (c *Checker) conjunctionAliasBody(pred types.PredicateExpr) (types.PredicateExpr, FactKey, bool) {
	call, ok := pred.(types.PredCall)
	if !ok {
		return nil, FactKey{}, false
	}
	name, ok := call.Function.(types.PredName)
	if !ok {
		return nil, FactKey{}, false
	}
	info, ok := c.aliasFor(name.Name, name.Module)
	if !ok || !info.fitsPredicates(call.Arguments) || len(predicateConjuncts(info.body)) < 2 {
		return nil, FactKey{}, false
	}
	replacements := make(map[string]types.PredicateExpr, len(info.params))
	for i, param := range info.params {
		replacements[param] = call.Arguments[i]
	}
	return substitutePredicate(info.body, replacements), FactKey{name.Module, name.Name}, true
}

// syntaxConjuncts splits a fact at its top-level `and`s, left to right. A fact
// with no `and` is its own only conjunct; each caller handles `not` and `or` itself.
func syntaxConjuncts(fact syntax.Expr) []syntax.Expr {
	if conjunction, ok := fact.(*syntax.Binary); ok && conjunction.Operator == syntax.And {
		return append(syntaxConjuncts(conjunction.Left), syntaxConjuncts(conjunction.Right)...)
	}
	return []syntax.Expr{fact}
}

// conjoinPredicates joins conjuncts back into one `and` demand, left to right.
// A single conjunct is returned as it is, so a one-atom demand keeps its text.
func conjoinPredicates(parts []types.PredicateExpr) types.PredicateExpr {
	joined := parts[0]
	for _, part := range parts[1:] {
		joined = types.PredBinary{Op: "and", Left: joined, Right: part}
	}
	return joined
}

// notKnownVerb agrees "is" or "are" with the count of unproven conjuncts.
func notKnownVerb(count int) string {
	if count == 1 {
		return "is"
	}
	return "are"
}

// nearFact finds a known result fact that names the same predicate as the demand
// but for different arguments: the fact in hand a check's result declares, for
// values the demand does not name (design.md#implication). It returns the fact and whether one
// exists. A direct check atom is not a near fact: its mismatch is the ordinary
// "not known here" (a shadowed argument is not the same binding, not a different
// value).
func (c *Checker) nearFact(demand syntax.Expr) (fact, bool) {
	call, ok := demand.(*syntax.Call)
	if !ok {
		return fact{}, false
	}
	name, ok := call.Function.(*syntax.Name)
	if !ok {
		return fact{}, false
	}
	for _, f := range c.knownFacts {
		if f.factPred == nil {
			continue
		}
		fcall, ok := f.atom.(*syntax.Call)
		if !ok {
			continue
		}
		fname, ok := fcall.Function.(*syntax.Name)
		if !ok || fname.Text != name.Text || len(fcall.Arguments) != len(call.Arguments) {
			continue
		}
		for i := range call.Arguments {
			if !decider.SameExpr(call.Arguments[i], fcall.Arguments[i], c.bindings) {
				return f, true
			}
		}
	}
	return fact{}, false
}

// nearFactMessage renders the variant-2 diagnostic body: the check in hand, the
// result fact it implies, and the parameter it differs from the demand on
// (design.md#implication).
func (c *Checker) nearFactMessage(near fact, demand syntax.Expr) string {
	call := demand.(*syntax.Call)
	name := call.Function.(*syntax.Name)
	differing := c.differingParameter(name.Text, near.atom, demand)
	factText := types.PredicateString(near.factPred, near.argTexts)
	return "Known here: " + near.checkText + ", which implies " + factText + ". The " + differing + "s differ."
}

// differingParameter names the predicate parameter a known fact and the demand
// differ on, by the alias's declared parameter names when the demand names one.
func (c *Checker) differingParameter(aliasName string, factAtom, demand syntax.Expr) string {
	fcall := factAtom.(*syntax.Call)
	dcall := demand.(*syntax.Call)
	for i := range dcall.Arguments {
		if !decider.SameExpr(dcall.Arguments[i], fcall.Arguments[i], c.bindings) {
			if info, ok := c.predicateAliases[aliasName]; ok && i < len(info.params) {
				return info.params[i]
			}
			return "argument"
		}
	}
	return "argument"
}

// entailsPlain reports whether demand follows from the facts in hand by implication
// (design.md#implication): the same atom compared by binding identity, an alias name compared
// before its expansion and expanded after, `A and B` gives A, and A gives
// `A or B`. The decider decides the propositional part over syntax atoms; alias
// expansion is the checker's.
func (c *Checker) entailsPlain(demand syntax.Expr, facts []syntax.Expr) bool {
	demand = c.constructorTerms(demand)
	convertedFacts := make([]syntax.Expr, len(facts))
	for i, fact := range facts {
		convertedFacts[i] = c.constructorTerms(fact)
	}
	facts = convertedFacts
	if c.decide(demand, facts) {
		return true
	}
	expandedDemand := c.expandPredicateAlias(demand)
	expandedFacts := make([]syntax.Expr, len(facts))
	for i, f := range facts {
		expandedFacts[i] = c.expandPredicateAlias(f)
	}
	return c.decide(expandedDemand, expandedFacts)
}

func (c *Checker) constructorTerms(expression syntax.Expr) syntax.Expr {
	switch n := expression.(type) {
	case *syntax.Binary:
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: c.constructorTerms(n.Left), Right: c.constructorTerms(n.Right), Identity: n.Identity}
	case *syntax.Unary:
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: c.constructorTerms(n.Operand)}
	case *syntax.Construct:
		fields := make([]syntax.PayloadField, len(n.Fields))
		for i, field := range n.Fields {
			fields[i] = syntax.PayloadField{Span: field.Span, Name: field.Name, Value: c.constructorTerms(field.Value)}
		}
		return &syntax.Construct{ExprInfo: n.ExprInfo, Constructor: n.Constructor, Fields: fields}
	case *syntax.RecordExpr:
		fields := make([]syntax.PayloadField, len(n.Fields))
		for i, field := range n.Fields {
			fields[i] = syntax.PayloadField{Span: field.Span, Name: field.Name, Value: c.constructorTerms(field.Value)}
		}
		var base syntax.Expr
		if n.Base != nil {
			base = c.constructorTerms(n.Base)
		}
		var overlay syntax.Expr
		if n.Overlay != nil {
			overlay = c.constructorTerms(n.Overlay)
		}
		return &syntax.RecordExpr{ExprInfo: n.ExprInfo, Base: base, Overlay: overlay, Fields: fields}
	case *syntax.Array:
		// A spread array here comes from an array pattern fact. Keep that shape as
		// written; it describes a prefix and a rest binding, not an array literal.
		for _, element := range n.Elements {
			if element.Spread {
				return n
			}
		}
		elements := make([]syntax.ArrayElement, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = syntax.ArrayElement{Value: c.constructorTerms(element.Value)}
		}
		return &syntax.Array{ExprInfo: n.ExprInfo, Elements: elements}
	case *syntax.Tuple:
		elements := make([]syntax.Expr, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = c.constructorTerms(element)
		}
		return &syntax.Tuple{ExprInfo: n.ExprInfo, Elements: elements}
	case *syntax.Call:
		name, namedFunction := n.Function.(*syntax.Name)
		if namedFunction {
			if term, constructor := constructorValue(name, n.Arguments, c.constructors, c.bindings); constructor {
				term.ExprInfo = n.ExprInfo
				for i := range term.Fields {
					term.Fields[i].Value = c.constructorTerms(term.Fields[i].Value)
				}
				return term
			}
		}
		args := make([]syntax.Expr, len(n.Arguments))
		for i, argument := range n.Arguments {
			args[i] = c.constructorTerms(argument)
		}
		return c.copyCallType(n, &syntax.Call{ExprInfo: n.ExprInfo, Function: n.Function, Arguments: args})
	case *syntax.Select:
		return &syntax.Select{ExprInfo: n.ExprInfo, Value: c.constructorTerms(n.Value), Field: n.Field, Constructor: n.Constructor, Constraint: n.Constraint}
	case *syntax.Name:
		if term, constructor := constructorValue(n, nil, c.constructors, c.bindings); constructor {
			return term
		}
		return expression
	default:
		return expression
	}
}

// constructorValue gives constructor values one representation before declaration
// names are canonicalised. A bound name can shadow a constructor.
func constructorValue(name *syntax.Name, arguments []syntax.Expr, constructors map[string]constructor, bindings decider.Bindings) (*syntax.Construct, bool) {
	con, found := constructors[name.Text]
	if !found || bindings[name] != 0 || len(arguments) != len(con.order) {
		return nil, false
	}
	fields := make([]syntax.PayloadField, len(arguments))
	for i, argument := range arguments {
		fields[i] = syntax.PayloadField{Name: con.order[i], Value: argument}
	}
	return &syntax.Construct{ExprInfo: name.ExprInfo, Constructor: name, Fields: fields}, true
}

// typing gives the decider what syntax does not show: which calls are pure and
// which terms are ints or hold no float.
func (c *Checker) typing() decider.Typing {
	// The decider asks about the same node many times, and the answer reads the
	// type environment, so purity and kind are kept for the life of one entailment.
	pure := map[*syntax.Call]bool{}
	kinds := map[syntax.Expr]bindingKind{}
	kindOf := func(x syntax.Expr) bindingKind {
		kind, known := kinds[x]
		if !known {
			kind = c.termKind(x)
			kinds[x] = kind
		}
		return kind
	}
	return decider.Typing{
		Pure: func(call *syntax.Call) bool {
			answer, known := pure[call]
			if !known {
				answer = c.pureCall(call)
				pure[call] = answer
			}
			return answer
		},
		IsInt:   func(x syntax.Expr) bool { return kindOf(x)&kindInt != 0 },
		NoFloat: func(x syntax.Expr) bool { return kindOf(x)&kindNoFloat != 0 },
	}
}

// bindingKind says what the types show of a term: it is an int, or its type is
// neither a float scalar nor a bare type variable, so the emitted == is identity on
// it. A term of unknown type has neither, so rules that need either stay off for it.
type bindingKind uint8

const (
	kindInt bindingKind = 1 << iota
	kindNoFloat
)

// termKind reads the kind of a name, a field selection, a call or an array length from the checker's types.
func (c *Checker) termKind(x syntax.Expr) bindingKind {
	switch n := x.(type) {
	case *syntax.Name:
		if id := c.bindings[n]; id != 0 {
			return c.bindingKindOf(id)
		}
		if callee := c.calleeType(n); callee != nil {
			return c.typeKind(callee)
		}
	case *syntax.Select:
		// A selection is a term of its field's type, as a name is of its own
		// (design.md#refinement-decider).
		if field := c.selectedFieldType(n); field != nil {
			return c.typeKind(field)
		}
	case *syntax.Call:
		if c.isArrayLength(n) {
			return kindInt | kindNoFloat
		}
		if name, ok := n.Function.(*syntax.Name); ok && c.bindings[name] == 0 {
			if callee := c.calleeType(name); callee != nil {
				if function, ok := c.u.Resolve(callee).(types.Func); ok {
					return c.resultKind(function, n.Arguments)
				}
			}
			return 0
		}
		// A call through a parameter or a record field has no declaration; its
		// instantiated result type is the evidence.
		if result := c.callResultType(n); result != nil {
			return c.typeKind(result)
		}
	}
	return 0
}

// resultKind is the kind of a call's value. A result that is a bare type variable
// is the type of the arguments that share it, so the call has that argument's kind.
func (c *Checker) resultKind(function types.Func, arguments []syntax.Expr) bindingKind {
	result := c.u.Resolve(function.Result())
	if variable, ok := result.(types.Var); ok {
		for i, parameter := range function.Parameters() {
			if shared, same := c.u.Head(parameter).(types.Var); same && shared.Name == variable.Name && i < len(arguments) {
				return c.termKind(arguments[i])
			}
		}
		return 0
	}
	return c.typeKind(result)
}

// bindingKindOf is the kind of a binding id bound here, or of a fresh copy of
// such a binding made by an unfolding.
func (c *Checker) bindingKindOf(id int) bindingKind {
	if kind, cloned := c.clonedKinds[id]; cloned {
		return kind
	}
	if typ, ok := c.bindingTypes[id]; ok {
		return c.typeKind(typ)
	}
	return 0
}

func (c *Checker) typeKind(t types.Type) bindingKind {
	resolved := c.u.Resolve(t)
	// A refined int is an int at run time (design.md#refined-types-are-nominal), so
	// the decider reads arithmetic and comparisons over it as it reads them over an int.
	for {
		_, refinedBase, ok := types.NamedOuter(resolved)
		if !ok {
			break
		}
		resolved = c.u.Resolve(refinedBase)
	}
	if types.Equal(resolved, types.Int) {
		return kindInt | kindNoFloat
	}
	if c.equalsItself(resolved) {
		return kindNoFloat
	}
	return 0
}

// equalsItself reports whether a value of type t is equal to itself under the
// emitted ==. A float scalar is compared with ===, which is false for NaN. Any
// value of a declared type or an array, whatever its contents, is compared with
// DataEqual, which holds a NaN equal to itself. A bare type variable stays
// unknown: a fact over it is read at every instantiation, including a float
// scalar. An Effect and a function are not data. The kind keeps its historical
// name kindNoFloat.
func (c *Checker) equalsItself(t types.Type) bool {
	switch n := c.u.Head(t).(type) {
	case types.Primitive:
		return !types.Equal(n, types.Float)
	case types.Slotted:
		if _, refinedBase, ok := types.NamedOuter(n); ok {
			return c.equalsItself(refinedBase)
		}
	case types.Apply:
		return constructorID(n.Con) != constructorID(types.Effect)
	}
	return false
}

// calleeType is the declared type of a top-level function named by a call.
func (c *Checker) calleeType(name *syntax.Name) types.Type {
	// A name marked with another module is that module's value (qualifiedPredicate); this
	// module's environment says nothing of it, so its call stays an opaque term.
	if name.Module != "" && name.Module != c.file {
		return nil
	}
	return c.env[name.Text]
}

// pureCall reports whether a call is pure: its value has a type other than
// Effect (design.md#refinement-decider). The type is the call expression's own
// type after unification (callTypes / inferPredicateCall), not the callee's
// declared result alone: a result m<a> or a generic apply(f, x) can be Effect
// once the arguments are applied, and a declared-only shortcut disagreed with
// that (council 2026-10-09). A result that is still a type variable is opaque:
// it could be an Effect. The test is the same for every call, a foreign function
// and a function value included: a foreign member's declared type is the
// contract, and the checker trusts it (design.md#implication item 10).
func (c *Checker) pureCall(call *syntax.Call) bool {
	result := c.callResultType(call)
	if result == nil {
		return false
	}
	resolved := c.u.Resolve(result)
	if _, unresolved := resolved.(types.Var); unresolved {
		return false
	}
	_, _, _, effectful := types.EffectParts(resolved)
	return !effectful
}

// callResultType is the type of the call expression, or nil when it has none.
// Inference records the type of each call it visits. A call built from a
// declared predicate (`requires f(x)`) is typed the same way when it is first
// asked about: the callee is instantiated and unified with the argument types.
func (c *Checker) callResultType(call *syntax.Call) types.Type {
	if typ, ok := c.callTypes[call]; ok {
		return typ
	}
	typ := c.inferPredicateCall(call)
	if typ != nil {
		c.callTypes[call] = typ
	}
	return typ
}

// inferPredicateCall infers a call that no body contains. An argument whose
// type is not at hand leaves its parameter free, so a generic result stays a
// type variable and the call is opaque.
func (c *Checker) inferPredicateCall(call *syntax.Call) types.Type {
	var callee types.Type
	switch function := call.Function.(type) {
	case *syntax.Name:
		if con, constructor := c.constructors[function.Text]; constructor {
			result, _ := c.instantiateConstructor(con)
			return result
		}
		if id := c.bindings[function]; id != 0 {
			callee = c.bindingTypes[id]
		} else if declared := c.calleeType(function); declared != nil {
			callee = declared
			if !c.monomorphic[function.Text] {
				callee = c.u.Instantiate(declared)
			}
		}
	case *syntax.Select:
		callee = c.memberFunctionType(function)
	}
	if callee == nil {
		return nil
	}
	function, ok := c.u.Resolve(callee).(types.Func)
	if !ok || len(function.Parameters()) != len(call.Arguments) {
		return nil
	}
	for i, parameter := range function.Parameters() {
		if argument := c.termType(call.Arguments[i]); argument != nil {
			// A mismatch leaves this argument unconstrained; flow rules, not purity, report it.
			_ = c.u.Unify(parameter, argument)
		}
	}
	return function.Result()
}

// termType is the type of a predicate argument when the checker has it: a bound
// name, a declared function, a literal or a call. It is nil otherwise.
func (c *Checker) termType(x syntax.Expr) types.Type {
	switch n := x.(type) {
	case *syntax.Name:
		if id := c.bindings[n]; id != 0 {
			return c.bindingTypes[id]
		}
		if declared := c.calleeType(n); declared != nil && !c.monomorphic[n.Text] {
			return c.u.Instantiate(declared)
		} else {
			return declared
		}
	case *syntax.Literal:
		return n.Type
	case *syntax.Call:
		return c.callResultType(n)
	case *syntax.Select:
		return c.selectedFieldType(n)
	}
	return nil
}

// copyCallType gives a copy of a call node the type recorded for the original.
func (c *Checker) copyCallType(from, to *syntax.Call) *syntax.Call {
	if typ, ok := c.callTypes[from]; ok {
		c.callTypes[to] = typ
	}
	return to
}

// deferredDemand is a call's `requires` obligation with the facts that held at
// the call. The facts are copies: the scopes that built them are gone by the time
// the demand is discharged.
type deferredDemand struct {
	site         demandSite
	precondition *types.Precondition
	local        map[string]localBinding
	known        []fact
	branch       []branchFact
	bounds       map[decider.Key]decider.Interval
	binding      string
}

// deferDemand queues a call site's `requires` obligation for dischargeDemands.
func (c *Checker) deferDemand(site demandSite, precondition *types.Precondition, local map[string]localBinding) {
	c.demands = append(c.demands, deferredDemand{
		site: site, precondition: precondition, local: maps.Clone(local),
		known: slices.Clone(c.knownFacts), branch: slices.Clone(c.branchFacts),
		bounds: copyBounds(c.bounds), binding: c.currentBindingName,
	})
}

// dischargeDemands checks the queued obligations under the facts each call had,
// once the enclosing binding's types are solved.
func (c *Checker) dischargeDemands() {
	queued := c.demands
	c.demands = nil
	known, branch, bounds, binding := c.knownFacts, c.branchFacts, c.bounds, c.currentBindingName
	for _, d := range queued {
		c.knownFacts, c.branchFacts, c.bounds, c.currentBindingName = d.known, d.branch, d.bounds, d.binding
		c.dischargePrecondition(d.site, d.precondition, d.local)
	}
	c.knownFacts, c.branchFacts, c.bounds, c.currentBindingName = known, branch, bounds, binding
}

// knownFactsAt lists the facts known at the current point as atoms: the check
// atoms and result facts from `if ok`, the pure facts from `if e`, and a check
// the tail expression ran (design.md#fact-lifetime, design.md#result-facts).
func (c *Checker) knownFactsAt(tail syntax.Expr) []syntax.Expr {
	facts := make([]syntax.Expr, 0, len(c.knownFacts)+len(c.branchFacts)+1)
	for _, f := range c.knownFacts {
		facts = append(facts, f.atom)
	}
	for _, b := range c.branchFacts {
		if b.value {
			facts = append(facts, b.expression)
		} else {
			facts = append(facts, &syntax.Unary{Operator: syntax.Not, Operand: b.expression})
		}
	}
	if tail != nil {
		if _, isCheck := c.checkAtom(tail); isCheck {
			facts = append(facts, tail)
		}
	}
	return facts
}

// boundButUntested returns the name of a boolean binding in scope whose fact is
// the demand, when the demand is not already known: `ok <- c` bound ok, but no
// `if ok` tested it (design.md#narrowing).
func (c *Checker) boundButUntested(demand syntax.Expr, local map[string]localBinding) string {
	for name, binding := range local {
		for _, f := range binding.facts {
			if decider.SameExpr(demand, f.atom, c.bindings) {
				return name
			}
		}
	}
	return ""
}

// introduceImplication makes the facts a boolean condition implies known, when
// the condition is a name whose binding carries them. `if ok` on `ok <- c` makes
// c, and any result fact c's type declares, known in the then-branch (design.md#narrowing).
func (c *Checker) introduceImplication(condition syntax.Expr, local map[string]localBinding, prior []fact) []fact {
	name, ok := condition.(*syntax.Name)
	if !ok {
		return prior
	}
	binding, bound := local[name.Text]
	if !bound || len(binding.facts) == 0 {
		return prior
	}
	return append(append([]fact(nil), prior...), binding.facts...)
}

// predicateToSyntax converts a precondition predicate to a syntax expression,
// replacing each parameter name with the call argument that stands for it. The
// argument expressions keep their own binding identities, so the decider
// compares names by binding, not spelling.
func predicateToSyntax(pred types.PredicateExpr, args map[string]syntax.Expr) syntax.Expr {
	switch p := pred.(type) {
	case types.PredName:
		if arg, ok := args[predBindingKey(p)]; ok {
			return arg
		}
		return &syntax.Name{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Text: p.Name, Module: p.Module}
	case types.PredInt:
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At), Type: types.Int}, Kind: syntax.IntLit, Value: p.Text}
	case types.PredString:
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At), Type: types.String}, Kind: syntax.StringLit, Value: p.Text}
	case types.PredFloat:
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At), Type: types.Float}, Kind: syntax.FloatLit, Value: p.Text}
	case types.PredBool:
		kind, value := syntax.False, "false"
		if p.Value {
			kind, value = syntax.True, "true"
		}
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At), Type: types.Bool}, Kind: kind, Value: value}
	case types.PredUnit:
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At), Type: types.Unit}, Kind: syntax.Unit}
	case types.PredRecord:
		fields := make([]syntax.PayloadField, len(p.Fields))
		for i, field := range p.Fields {
			fields[i] = syntax.PayloadField{Name: field.Name, Value: predicateToSyntax(field.Value, args)}
		}
		if p.Constructor == "" {
			return &syntax.RecordExpr{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Fields: fields}
		}
		name := &syntax.Name{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Text: p.Constructor, Kind: syntax.UpperName}
		return &syntax.Construct{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Constructor: name, Fields: fields}
	case types.PredArray:
		elements := make([]syntax.ArrayElement, len(p.Elements))
		for i, element := range p.Elements {
			elements[i] = syntax.ArrayElement{Value: predicateToSyntax(element, args)}
		}
		return &syntax.Array{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Elements: elements}
	case types.PredUnary:
		return &syntax.Unary{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Operator: predicateOp(p.Op), Operand: predicateToSyntax(p.Operand, args)}
	case types.PredBinary:
		return &syntax.Binary{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Operator: predicateOp(p.Op), Left: predicateToSyntax(p.Left, args), Right: predicateToSyntax(p.Right, args)}
	case types.PredSelect:
		value := predicateToSyntax(p.Value, args)
		if field := literalRecordField(value, p.Field); field != nil {
			return field
		}
		return &syntax.Select{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Value: value, Field: p.Field}
	case types.PredCall:
		arguments := make([]syntax.Expr, len(p.Arguments))
		for i, argument := range p.Arguments {
			arguments[i] = predicateToSyntax(argument, args)
		}
		function := predicateToSyntax(p.Function, args)
		if selected, isSelect := function.(*syntax.Select); isSelect && p.Dictionary > 0 {
			selected.Constraint = p.Constraint
		}
		return &syntax.Call{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Function: function, Arguments: arguments}
	case types.PredImplies:
		return &syntax.Binary{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Operator: syntax.FatArrow, Left: predicateToSyntax(p.Left, args), Right: predicateToSyntax(p.Right, args)}
	}
	return nil
}

func literalRecordField(value syntax.Expr, field string) syntax.Expr {
	var fields []syntax.PayloadField
	switch record := value.(type) {
	case *syntax.RecordExpr:
		if record.Base != nil {
			return nil
		}
		fields = record.Fields
	case *syntax.Construct:
		fields = record.Fields
	default:
		return nil
	}
	for _, candidate := range fields {
		if candidate.Name == field {
			return candidate.Value
		}
	}
	return nil
}

// checkAtom returns the predicate form of a check atom: the call a `<-` step
// runs, whose result is the value a later `if` tests. It is a call to a
// bool-returning callee (design.md#fact-atoms), which the caller has already seen
// produce a bool result.
func (c *Checker) checkAtom(value syntax.Expr) (types.PredicateExpr, bool) {
	call, ok := value.(*syntax.Call)
	if !ok {
		return nil, false
	}
	return syntax.PredicateFromExpr(call)
}

// checkAtomSyntax is checkAtom widened to the value's type: a name whose type is
// an Effect returning bool is a check passed as a value, and its atom is the name
// itself (design.md#fact-atoms, design.md#proof-values).
func (c *Checker) checkAtomSyntax(value syntax.Expr, typ types.Type) (types.PredicateExpr, bool) {
	if call, ok := value.(*syntax.Call); ok {
		return c.checkAtom(call)
	}
	if _, ok := value.(*syntax.Name); ok && c.isEffectBool(typ) {
		return syntax.PredicateFromExpr(value)
	}
	return nil, false
}

// isEffectBool reports whether t is an Effect whose result is a bool, bare or
// refined (design.md#fact-atoms).
func (c *Checker) isEffectBool(t types.Type) bool {
	if _, _, valueType, isEffect := types.EffectParts(c.u.Resolve(t)); isEffect {
		return isBoolResult(valueType)
	}
	return false
}

// isBoolResult reports whether a check's result is a bool, bare or refined with
// an inline result fact (design.md#fact-atoms, design.md#result-facts).
func isBoolResult(t types.Type) bool {
	if types.Equal(t, types.Bool) {
		return true
	}
	if _, inlineBase, ok := types.WhereOuter(t); ok {
		return types.Equal(inlineBase, types.Bool)
	}
	return false
}

// narrowFacts computes the facts a true value of the check `value` establishes
// (design.md#narrowing, design.md#result-facts): the check atom itself, and any result fact the
// check's result type declares, with the check's arguments substituted for its
// parameter names. checked is the check's checked call.
func (c *Checker) narrowFacts(value syntax.Expr, checked Expr) []fact {
	facts := []fact{{atom: value, checkText: c.sourceSlice(value.Info().Span)}}
	checkedCall, ok := checked.(*Call)
	if !ok {
		return facts
	}
	function, ok := c.u.Resolve(checkedCall.Function.Info().Type).(types.Func)
	if !ok {
		return facts
	}
	result := function.Result()
	if _, _, valueType, isEffect := types.EffectParts(c.u.Resolve(result)); isEffect {
		result = valueType
	}
	inline, _, ok := types.WhereOuter(c.u.Resolve(result))
	if !ok {
		return facts
	}
	implies, ok := inline.Predicate.(types.PredImplies)
	if !ok {
		return facts
	}
	call, ok := value.(*syntax.Call)
	if !ok {
		return facts
	}
	args := make(map[string]syntax.Expr, len(call.Arguments))
	argTexts := make(map[string]string, len(call.Arguments))
	names := function.ParameterNames()
	for i, name := range names {
		if i < len(call.Arguments) {
			args[name] = call.Arguments[i]
			argTexts[name] = c.argumentText(call.Arguments[i])
		}
	}
	facts = append(facts, fact{
		atom:      predicateToSyntax(implies.Right, args),
		checkText: c.sourceSlice(value.Info().Span),
		factPred:  implies.Right,
		argTexts:  argTexts,
	})
	return facts
}

// addProofResultFact introduces the fact a Proof-valued result states, when the
// step or let that produced it runs it (design.md#proof-values). The result's
// predicate already names the bindings it is about (design.md#proof-values), so
// the fact is the predicate itself. The one exception is a call whose proof is a
// parameter's check: that check's own result fact needs the call's argument syntax.
func (c *Checker) addProofResultFact(result types.Type, source syntax.Expr, checked Expr) {
	inline, inlineBase, isProof := types.WhereOuter(c.u.Resolve(result))
	if !isProof || !types.Equal(inlineBase, types.Unit) {
		return
	}
	if call, isCall := source.(*syntax.Call); isCall {
		if checkedCall, isCheckedCall := checked.(*Call); isCheckedCall {
			if facts, narrowed := c.narrowProofCall(call, checkedCall); narrowed {
				c.knownFacts = append(c.knownFacts, facts...)
				return
			}
		}
	}
	before := len(c.knownFacts)
	c.knownFacts = append(c.knownFacts, c.proofFact(inline.Predicate))
	c.tagOrigin(before, source)
}

// addReturnedResultFact makes a pure value refinement available after a checked
// Quill call has been bound. General Effect results remain unsupported here.
func (c *Checker) addReturnedResultFact(result types.Type, source syntax.Expr, name string, local map[string]localBinding) bool {
	if !c.trustedResultCall(source, local) {
		return false
	}
	before := len(c.knownFacts)
	added := c.addKnownReturnedResultFact(result, name, local)
	c.tagOrigin(before, source)
	return added
}

// tagOrigin marks the facts from index `from` on as the result of the function that
// `source` calls.
func (c *Checker) tagOrigin(from int, source syntax.Expr) {
	call, ok := source.(*syntax.Call)
	if !ok {
		return
	}
	callee, ok := call.Function.(*syntax.Name)
	if !ok {
		return
	}
	for i := from; i < len(c.knownFacts); i++ {
		c.knownFacts[i].origin = callee.Text
	}
}

func (c *Checker) addKnownReturnedResultFact(result types.Type, name string, local map[string]localBinding) bool {
	inline, inlineBase, ok := types.WhereOuter(c.u.Resolve(result))
	if !ok || inline.Binder == "" || types.Equal(inlineBase, types.Unit) || types.Equal(inlineBase, types.Bool) {
		return false
	}
	binding, ok := local[name]
	if !ok {
		return false
	}
	predicate := mapPredNames(inline.Predicate, func(predName types.PredName) types.PredicateExpr {
		if predName.Name == inline.Binder && predName.ID == 0 {
			return types.PredName{Name: name, ID: binding.id, At: predName.At}
		}
		return predName
	})
	c.knownFacts = append(c.knownFacts, c.proofFact(predicate))
	return true
}

// addDirectResultFact makes a checked pure call's result predicate available at
// the call expression. The fact contains the call itself, so it is valid for
// strict operators without inventing a local binding identity.
func (c *Checker) addDirectResultFact(source syntax.Expr, checked Expr, local map[string]localBinding) {
	call, ok := source.(*syntax.Call)
	if !ok || !c.trustedResultCall(source, local) {
		return
	}
	defer c.tagOrigin(len(c.knownFacts), source)
	checkedCall, ok := checked.(*Call)
	if !ok {
		return
	}
	function, ok := c.u.Resolve(checkedCall.Function.Info().Type).(types.Func)
	if !ok {
		return
	}
	result := c.u.Resolve(function.Result())
	if _, _, _, isEffect := types.EffectParts(result); isEffect {
		return
	}
	inline, inlineBase, ok := types.WhereOuter(result)
	if !ok || inline.Binder == "" || types.Equal(inlineBase, types.Unit) || types.Equal(inlineBase, types.Bool) {
		return
	}
	parameterArgs := make(map[string]syntax.Expr, len(call.Arguments))
	parameterNames := make(map[string]bool, len(function.ParameterNames()))
	for i, name := range function.ParameterNames() {
		parameterNames[name] = true
		if i < len(call.Arguments) {
			parameterArgs[name] = call.Arguments[i]
		}
	}
	args := make(map[string]syntax.Expr, len(parameterArgs)+1)
	valid := true
	mapPredNames(inline.Predicate, func(name types.PredName) types.PredicateExpr {
		if name.Name == inline.Binder && name.ID == 0 {
			args[predBindingKey(name)] = call
		} else if argument, ok := parameterArgs[name.Name]; ok {
			args[predBindingKey(name)] = argument
		} else if parameterNames[name.Name] {
			valid = false
		} else if name.ID != 0 {
			node := &syntax.Name{Text: name.Name}
			c.bindings[node] = name.ID
			args[predBindingKey(name)] = node
		}
		return name
	})
	if !valid {
		return
	}
	predicate := predicateToSyntax(inline.Predicate, args)
	c.knownFacts = append(c.knownFacts, fact{atom: predicate, checkText: c.sourceSlice(source.Info().Span)})
}

// trustedResultCall accepts only calls to functions whose implementation Quill
// checked. Function parameters and host functions can carry written types but no
// checked body at this call site. A member of a service in scope is trusted too:
// a layer that implements the surface must produce each fact the member states
// (design.md#any-implementation-valid).
func (c *Checker) trustedResultCall(source syntax.Expr, local map[string]localBinding) bool {
	call, ok := source.(*syntax.Call)
	if !ok {
		return false
	}
	if member, isSelect := call.Function.(*syntax.Select); isSelect {
		if label, isName := member.Value.(*syntax.Name); isName {
			_, shadowed := local[label.Text]
			_, isService := c.services[label.Text]
			return isService && !shadowed
		}
		return false
	}
	name, ok := call.Function.(*syntax.Name)
	if !ok {
		return false
	}
	if binding, found := local[name.Text]; found {
		return binding.trustedFunction
	}
	if c.currentBindingName == name.Text {
		return true
	}
	return c.foreignMembers[name.Text].Name == ""
}

func (c *Checker) bindLocalValue(local map[string]localBinding, name string, value syntax.Expr, typ types.Type) {
	trustedFunction := c.trustedFunctionValue(value, local)
	trustedEffectResult := c.trustedEffectResultValue(value, typ, local)
	c.bindLocal(local, name, typ)
	binding := local[name]
	binding.trustedFunction = trustedFunction
	binding.trustedEffectResult = trustedEffectResult
	local[name] = binding
}

func (c *Checker) trustedEffectResultValue(value syntax.Expr, typ types.Type, local map[string]localBinding) bool {
	_, _, result, isEffect := types.EffectParts(c.u.Resolve(typ))
	if !isEffect {
		return false
	}
	inline, inlineBase, ok := types.WhereOuter(c.u.Resolve(result))
	if !ok || inline.Binder == "" || types.Equal(inlineBase, types.Unit) || types.Equal(inlineBase, types.Bool) {
		return false
	}
	switch source := value.(type) {
	case *syntax.Call:
		return c.trustedResultCall(source, local)
	case *syntax.Name:
		binding, ok := local[source.Text]
		return ok && binding.trustedEffectResult
	default:
		return false
	}
}

func (c *Checker) trustedFunctionValue(value syntax.Expr, local map[string]localBinding) bool {
	switch expression := value.(type) {
	case *syntax.Lambda:
		return true
	case *syntax.Name:
		if binding, found := local[expression.Text]; found {
			return binding.trustedFunction
		}
		return c.foreignMembers[expression.Text].Name == ""
	}
	return false
}

// widenResultBinding erases the carried refinement from an ordinary value's
// type after addReturnedResultFact has moved its predicate into the local facts.
// Operators can then use the base type without discarding the checked fact.
func (c *Checker) widenResultBinding(name string, local map[string]localBinding) {
	binding, ok := local[name]
	if !ok {
		return
	}
	_, inlineBase, ok := types.WhereOuter(c.u.Resolve(binding.typ))
	if !ok || types.Equal(inlineBase, types.Unit) || types.Equal(inlineBase, types.Bool) {
		return
	}
	binding.typ = inlineBase
	local[name] = binding
	c.bindingTypes[binding.id] = inlineBase
}

// resultFactOf reads the predicate a function result declares and holds its body
// to (design.md#result-facts, design.md#proof-values). General value predicates
// apply to pure results; Effects retain the existing proof and boolean-check
// contracts until their success payload can be validated safely.
func (c *Checker) resultFactOf(t types.Type) *resultFactCheck {
	t = c.u.Resolve(t)
	_, _, valueType, isEffect := types.EffectParts(t)
	if isEffect {
		t = valueType
	}
	inline, inlineBase, ok := types.WhereOuter(c.u.Resolve(t))
	if !ok {
		return nil
	}
	if isEffect && types.Equal(inlineBase, types.Bool) {
		if _, booleanImplication := inline.Predicate.(types.PredImplies); !booleanImplication {
			return nil
		}
	}
	predicate := inline.Predicate
	var when types.PredicateExpr
	// A boolean implication states its right side only when the result is true,
	// so a returned value owes the right side where its own value holds.
	// Other inline refinements state a predicate about the returned value itself.
	if implies, ok := predicate.(types.PredImplies); ok && types.Equal(inlineBase, types.Bool) {
		predicate, when = implies.Right, implies.Left
	}
	expected := types.Qualify(inlineBase, inline)
	if !types.Equal(inlineBase, types.Unit) {
		expected = inlineBase
	}
	return &resultFactCheck{predicate: predicate, when: when, binder: inline.Binder, expected: expected}
}

func widenEffectResultRefinement(t types.Type) types.Type {
	requirements, errors, result, isEffect := types.EffectParts(t)
	if !isEffect {
		return t
	}
	_, inlineBase, refined := types.WhereOuter(result)
	if !refined || types.Equal(inlineBase, types.Unit) {
		return t
	}
	return types.EffectOf(requirements, errors, inlineBase)
}

// resultFactSyntax renders a result fact as a syntax expression over the local
// bindings: each parameter name reads the parameter's binding, so the decider
// compares the fact's names by binding identity, never spelling.
func (c *Checker) resultFactSyntax(rf *resultFactCheck, local map[string]localBinding, result syntax.Expr) (fact, when syntax.Expr) {
	args := make(map[string]syntax.Expr, len(rf.params)+1)
	for _, name := range rf.params {
		if binding, ok := local[name]; ok {
			node := &syntax.Name{Text: name}
			c.bindings[node] = binding.id
			args[name] = node
		}
	}
	if rf.binder != "" {
		if call, ok := result.(*syntax.Call); ok && len(call.Arguments) == 1 && c.isBuiltinOKCall(call.Function, local) {
			result = call.Arguments[0]
		}
		args[rf.binder] = result
	}
	c.bindTaggedNames(rf.predicate, args)
	if rf.when != nil {
		when = predicateToSyntax(rf.when, args)
	}
	return predicateToSyntax(rf.predicate, args), when
}

// predicateSyntax renders a predicate over parameter names as a syntax expression
// over the local bindings: each parameter name reads the parameter's binding, so
// the decider compares the names by binding identity, never spelling.
func (c *Checker) predicateSyntax(pred types.PredicateExpr, params []string, local map[string]localBinding) syntax.Expr {
	args := make(map[string]syntax.Expr, len(params))
	for _, name := range params {
		if binding, ok := local[name]; ok {
			node := &syntax.Name{Text: name}
			c.bindings[node] = binding.id
			args[name] = node
		}
	}
	c.bindTaggedNames(pred, args)
	return predicateToSyntax(pred, args)
}

// checkResultFactTail checks one returned value against the declared result,
// then checks the result fact it promises (design.md#result-facts).
func (c *Checker) checkResultFactTail(tail syntax.Expr, actual types.Type, local map[string]localBinding) {
	rf := c.resultFact
	if rf == nil {
		return
	}
	// A tail that diverges (err) produces no value, so it produces no proof and
	// needs no fact (design.md#proof-values).
	if call, ok := tail.(*syntax.Call); ok && c.isBuiltinErrCall(call.Function, local) {
		return
	}
	if call, ok := tail.(*syntax.Call); ok && c.isBuiltinOKCall(call.Function, local) && len(call.Arguments) == 1 && resultTailChecksItself(call.Arguments[0]) {
		return
	}
	if _, _, value, isEffect := types.EffectParts(c.u.Resolve(actual)); isEffect {
		actual = value
	}
	_, unknownActual := c.u.Head(actual).(types.Var)
	if c.proofResult(rf.expected) && !c.proofResult(actual) && !unknownActual {
		c.report(tail.Info().Span, rf.name, fmt.Sprintf("declared Proof result (%s) cannot accept body of type %s", types.Print(rf.expected), types.Print(actual)), nil, nil)
		return
	}
	flowed := c.flow(tail.Info().Span, "result", rf.expected, actual, tail)
	if !flowed {
		return
	}
	if c.proofResult(rf.expected) {
		return
	}
	fact, when := c.resultFactSyntax(rf, local, tail)
	facts := c.knownFactsAt(tail)
	if when != nil {
		facts = append(facts, when)
	}
	if c.entails(fact, facts) {
		return
	}
	if c.assumeTail(tail, rf) {
		return
	}
	expanded := c.expandPredicateAliasExpr(rf.predicate)
	c.report(tail.Info().Span, rf.name, rf.name+"'s result must imply "+types.PredicateString(rf.predicate, nil)+"; in this branch nothing is known of "+types.PredicateString(expanded, nil)+c.ownerNote(rf.predicate), nil, nil)
}

func (c *Checker) proofResult(result types.Type) bool {
	if result == nil {
		return false
	}
	result = c.u.Head(result)
	if _, _, value, isEffect := types.EffectParts(result); isEffect {
		result = c.u.Head(value)
	}
	_, proofBase, ok := types.WhereOuter(result)
	return ok && types.Equal(c.u.Head(proofBase), types.Unit)
}

// predicateOp maps a precondition operator string to its syntax token kind.
func predicateOp(op string) syntax.Kind {
	switch op {
	case "and":
		return syntax.And
	case "or":
		return syntax.Or
	case "not":
		return syntax.Not
	case "==":
		return syntax.Equal
	case "!=":
		return syntax.NotEqual
	case "<":
		return syntax.Less
	case "<=":
		return syntax.LessEqual
	case ">":
		return syntax.Greater
	case ">=":
		return syntax.GreaterEqual
	case "+":
		return syntax.Plus
	case "-":
		return syntax.Minus
	case "*":
		return syntax.Star
	case "/":
		return syntax.Slash
	case "%":
		return syntax.Percent
	}
	return syntax.Invalid
}

// argumentText names a call argument in a diagnostic: its source text when the
// span is readable, else the name or literal it is.
func (c *Checker) argumentText(argument syntax.Expr) string {
	if text := c.sourceSlice(argument.Info().Span); text != "" {
		return text
	}
	naming, _ := c.valueText(argument)
	return naming
}

// preconditionCalleeName names the function a call discharges a precondition
// for, as the reader wrote it: `Array.at` for a direct call, `get` for an alias.
func (c *Checker) preconditionCalleeName(function syntax.Expr) string {
	switch function := function.(type) {
	case *syntax.Name:
		return function.Text
	case *syntax.Select:
		if base, ok := function.Value.(*syntax.Name); ok {
			return base.Text + "." + function.Field
		}
		return function.Field
	}
	return c.callName(function)
}

func (c *Checker) intervalForType(t types.Type) (decider.Interval, bool) {
	r, _, ok := types.NamedOuter(c.u.Head(t))
	if !ok {
		return decider.Interval{}, false
	}
	info, ok := c.refinements[r.Name]
	if !ok {
		return decider.Interval{}, false
	}
	return predicateInterval(info.binder, info.predicate)
}

// predicateInterval reads the bounded parameter shape without solving a
// predicate. It accepts conjunctions of binder-to-closed comparisons.
func predicateInterval(binder string, predicate syntax.Expr) (decider.Interval, bool) {
	interval := decider.Interval{Lo: math.Inf(-1), Hi: math.Inf(1)}
	lower, upper := false, false
	read := func(expr syntax.Expr) bool {
		comparison, ok := expr.(*syntax.Binary)
		if !ok {
			return false
		}
		name, leftName := comparison.Left.(*syntax.Name)
		other, rightName := comparison.Right.(*syntax.Name)
		var value float64
		var op syntax.Kind = comparison.Operator
		if leftName && name.Text == binder {
			v, closed := decider.ClosedValue(comparison.Right)
			if !closed {
				return false
			}
			value = v
		} else if rightName && other.Text == binder {
			v, closed := decider.ClosedValue(comparison.Left)
			if !closed {
				return false
			}
			value = v
			switch op {
			case syntax.Less:
				op = syntax.Greater
			case syntax.LessEqual:
				op = syntax.GreaterEqual
			case syntax.Greater:
				op = syntax.Less
			case syntax.GreaterEqual:
				op = syntax.LessEqual
			default:
				return false
			}
		} else {
			return false
		}
		switch op {
		case syntax.Greater, syntax.GreaterEqual:
			open := op == syntax.Greater
			if !lower || value > interval.Lo || (value == interval.Lo && !open && interval.LoOpen) {
				interval.Lo, interval.LoOpen = value, open
			}
			lower = true
		case syntax.Less, syntax.LessEqual:
			open := op == syntax.Less
			if !upper || value < interval.Hi || (value == interval.Hi && !open && interval.HiOpen) {
				interval.Hi, interval.HiOpen = value, open
			}
			upper = true
		default:
			return false
		}
		return true
	}
	for _, conjunct := range syntaxConjuncts(predicate) {
		if !read(conjunct) {
			return decider.Interval{}, false
		}
	}
	if !lower || !upper || interval.Lo > interval.Hi || (interval.Lo == interval.Hi && (interval.LoOpen || interval.HiOpen)) {
		return decider.Interval{}, false
	}
	return interval, true
}

// seqType builds the Seq type over one element type. Seq is a builtin type
// constructor, one parameter, like Ref and Map.
func (c *Checker) seqType(element types.Type) types.Type {
	return types.Apply{Con: c.namedConstructor("Seq"), Args: []types.Type{element}}
}
func (c *Checker) installPreludeBuiltins() {
	for _, name := range []string{"Ref", "Map", "bytes", "true", "false", "Tuple2", "Tuple3"} {
		id := DeclarationID{Module: coreModule, Name: name}
		c.identities[name] = id
	}
	c.typeParams[DeclarationID{Module: coreModule, Name: "bytes"}] = nil
	c.typeParams[DeclarationID{Module: coreModule, Name: "Tuple2"}] = types.Tuple2.Params
	c.typeParams[DeclarationID{Module: coreModule, Name: "Tuple3"}] = types.Tuple3.Params
	for _, name := range []string{"ok", "err", "acquireRelease", "expect"} {
		c.shadowableCore[DeclarationID{Module: coreModule, Name: name}] = true
	}
	refParameter := types.Param{}
	c.typeParams[c.identities["Ref"]] = []types.Param{refParameter}
	refType := func(value types.Type) types.Type {
		return types.Apply{Con: c.namedConstructor("Ref"), Args: []types.Type{value}}
	}
	cell := c.freshType()
	cellRef := refType(cell)
	c.env["Ref"] = types.Record(types.Row(
		types.Entry{Label: "new", Type: types.Function([]types.Type{cell}, cellRef)},
		types.Entry{Label: "get", Type: types.Function([]types.Type{cellRef}, cell)},
		types.Entry{Label: "set", Type: types.Function([]types.Type{cellRef, cell}, types.Unit)},
		types.Entry{Label: "eq", Type: types.Function([]types.Type{cellRef, cellRef}, types.Bool)},
	))
	keyParameter, valueParameter := types.Param{}, types.Param{}
	c.typeParams[c.identities["Map"]] = []types.Param{keyParameter, valueParameter}
	key, value := c.freshType(), c.freshType()
	table := types.Apply{Con: c.namedConstructor("Map"), Args: []types.Type{key, value}}
	c.env["Map"] = types.Record(types.Row(
		types.Entry{Label: "new", Type: types.Function([]types.Type{types.Unit}, table)},
		types.Entry{Label: "has", Type: types.Function([]types.Type{table, key}, types.Bool)},
		types.Entry{Label: "get", Type: types.Function([]types.Type{table, key, value}, value)},
		types.Entry{Label: "set", Type: types.Function([]types.Type{table, key, value}, types.Unit)},
		types.Entry{Label: "remove", Type: types.Function([]types.Type{table, key}, types.Bool)},
		types.Entry{Label: "values", Type: types.Function([]types.Type{table}, types.ArrayOf(value))},
		types.Entry{Label: "keys", Type: types.Function([]types.Type{table}, types.ArrayOf(key))},
		types.Entry{Label: "entries", Type: types.Function([]types.Type{table}, types.ArrayOf(types.TupleOf(key, value)))},
	))
	// Array is immutable, so its operations do not need a mutable-value restriction.
	arrayElement, mapped := c.freshType(), c.freshType()
	array := types.ArrayOf(arrayElement)
	partner := c.freshType()
	c.env[types.Array.Name] = types.Record(types.Row(
		types.Entry{Label: "sort", Type: types.Function([]types.Type{array, types.Function([]types.Type{arrayElement, arrayElement}, types.Int)}, array)},
		types.Entry{Label: "zip", Type: types.Function([]types.Type{array, types.ArrayOf(partner)}, types.ArrayOf(types.TupleOf(arrayElement, partner)))},
		types.Entry{Label: "map", Type: types.Function([]types.Type{array, types.Function([]types.Type{arrayElement}, mapped)}, types.ArrayOf(mapped))},
	))
	c.typeParams[CoreSeqDeclarationID] = syntax.CoreTypeParams("Seq")
	c.typeParams[CoreArrayDeclarationID] = types.Array.Params
	// true and false are parser keywords, so foreign declarations cannot name them.
	for _, name := range []string{"true", "false"} {
		c.env[name] = types.Bool
	}
}

// installPreludeOption binds the operations whose types name the prelude's
// Option: the Option namespace, Array.get, Array.head, Array.find, String.head, Int.parse,
// Int.fromFloat and Float.parse. The
// checker calls it only when the file binds the name Option to the prelude's
// declaration, so a file without that import has neither.
func (c *Checker) installPreludeOption() {
	// getOrElse, map and andThen are the operations the engine's null sites ask for;
	// isSome and isNone test the tag.
	absent, present := c.freshType(), c.freshType()
	optionCon := types.Con{Module: PreludeOptionDeclID.Module, Name: PreludeOptionDeclID.Name, Params: []types.Param{{Name: "a"}}}
	optionA := types.Apply{Con: optionCon, Args: []types.Type{absent}}
	optionB := types.Apply{Con: optionCon, Args: []types.Type{present}}
	// orFail turns a None into the failure it is given. The failure is a value union
	// over a fresh row, so its case is the error's own tag (design.md#value-unions).
	failures, _ := c.u.Union(c.freshRow())
	c.env["Option"] = types.Record(types.Row(
		types.Entry{Label: "orFail", Type: types.Function([]types.Type{optionA, failures}, types.EffectOf(types.Record(c.freshRow()), failures.Row(), absent))},
		types.Entry{Label: "getOrElse", Type: types.Function([]types.Type{optionA, absent}, absent)},
		types.Entry{Label: "map", Type: types.Function([]types.Type{optionA, types.Function([]types.Type{absent}, present)}, optionB)},
		types.Entry{Label: "andThen", Type: types.Function([]types.Type{optionA, types.Function([]types.Type{absent}, optionB)}, optionB)},
		types.Entry{Label: "isSome", Type: types.Function([]types.Type{optionA}, types.Bool)},
		types.Entry{Label: "isNone", Type: types.Function([]types.Type{optionA}, types.Bool)},
	))
	arrayElement := c.freshType()
	option := types.Apply{Con: optionCon, Args: []types.Type{arrayElement}}
	get := types.Record(types.Row(
		types.Entry{Label: "get", Type: types.Function([]types.Type{types.ArrayOf(arrayElement), types.Int}, option)},
		types.Entry{Label: "head", Type: types.Function([]types.Type{types.ArrayOf(arrayElement)}, option)},
		types.Entry{Label: "find", Type: types.Function([]types.Type{types.ArrayOf(arrayElement), types.Function([]types.Type{arrayElement}, types.Bool)}, option)},
	))
	// bindCore has already written Array's scheme, which field lookup reads, so
	// the record is updated in both places.
	merged := mergeCoreRecords(c.env[types.Array.Name], get)
	c.env[types.Array.Name] = merged
	c.schemes[types.Array.Name] = types.Qualified{Type: merged}

	// String.head, Int.parse, Int.fromFloat and Float.parse name Option, which the core cannot, so their
	// types are merged into the core namespaces the way get is merged into Array.
	// The emitter writes each call inline through the same kernel path the other
	// String and Int members use (design.md#core-kernels).
	head := types.Record(types.Row(
		types.Entry{Label: "head", Type: types.Function([]types.Type{types.String}, types.Apply{Con: optionCon, Args: []types.Type{types.String}})},
	))
	optionOf := func(t types.Type) types.Type { return types.Apply{Con: optionCon, Args: []types.Type{t}} }
	parseInt := types.Record(types.Row(
		types.Entry{Label: "parse", Type: types.Function([]types.Type{types.String}, optionOf(types.Int))},
		types.Entry{Label: "fromFloat", Type: types.Function([]types.Type{types.Float}, optionOf(types.Int))},
	))
	parseFloat := types.Record(types.Row(
		types.Entry{Label: "parse", Type: types.Function([]types.Type{types.String}, optionOf(types.Float))},
	))
	for _, ns := range []struct {
		name  string
		extra types.RecordType
	}{
		{"String", head}, {"Int", parseInt}, {"Float", parseFloat},
	} {
		m := mergeCoreRecords(c.env[ns.name], ns.extra)
		c.env[ns.name] = m
		c.schemes[ns.name] = types.Qualified{Type: m}
	}
}

func (c *Checker) bindCore() {
	arrayMethods := c.env[types.Array.Name]
	for _, declaration := range c.core {
		foreign, ok := declaration.(*syntax.ForeignDecl)
		if ok {
			c.foreign = append(c.foreign, c.bindForeignDecl(foreign, coreModule)...)
		}
	}
	if coreArray, ok := c.env[types.Array.Name].(types.RecordType); ok {
		if methods, ok := arrayMethods.(types.RecordType); ok {
			merged := mergeCoreRecords(coreArray, methods)
			c.env[types.Array.Name] = merged
			c.schemes[types.Array.Name] = types.Qualified{Type: merged}
		}
	}
}

func mergeCoreRecords(primary, extra types.Type) types.RecordType {
	entries := append(coreRecordEntries(primary), coreRecordEntries(extra)...)
	seen := make(map[string]bool, len(entries))
	unique := entries[:0]
	for _, entry := range entries {
		if !seen[entry.Label] {
			unique = append(unique, entry)
			seen[entry.Label] = true
		}
	}
	return types.Record(types.Row(unique...))
}

func coreRecordEntries(record types.Type) []types.Entry {
	value, ok := record.(types.RecordType)
	if !ok {
		return nil
	}
	var entries []types.Entry
	for row := value.Row(); ; {
		member, ok := row.(types.RowExtend)
		if !ok {
			break
		}
		entries = append(entries, types.Entry{Label: member.Label, Type: member.Value(), Variance: member.Variance})
		row = member.Tail()
	}
	return entries
}

// isCoreDecl reports whether d is one of the core declarations this check runs
// with, embedded or replacement.
func (c *Checker) isCoreDecl(d syntax.Decl) bool {
	return slices.Contains(c.core, d)
}

func (c *Checker) check(file *syntax.File) (*Program, []Diagnostic) {
	// Core declarations precede user declarations. Core names are reserved except
	// for the core values that support local shadowing. The prelude is not merged:
	// a file that imports it binds its names through the import.
	withCore := *file
	withCore.Declarations = append(slices.Clone(c.core), file.Declarations...)
	withCore.Unions = append(slices.Clone(c.coreUnions), file.Unions...)
	file = &withCore
	c.source = file.Source
	c.currentDeclarations = file.Declarations
	c.collectDeclarations(file.Declarations[len(c.core):])
	// An alias makes its parameters rigid inside the value unions it writes, so the
	// unions are known before aliases are collected and bound after.
	c.pendingUnions = map[string]syntax.Union{}
	c.unionHoles = map[string]bool{}
	for _, u := range file.Unions {
		if name, ok := variableOf(u.Result); ok {
			c.unionHoles[name] = true
		}
		if v, value := u.Result.(types.Var); value {
			c.pendingUnions[v.Name] = u
		}
	}
	for _, declaration := range file.Declarations {
		if alias, ok := declaration.(*syntax.AliasDecl); ok {
			c.collectAlias(alias)
		}
		if predicate, ok := declaration.(*syntax.PredicateAliasDecl); ok {
			c.collectPredicateAlias(predicate)
			c.validateIntPredicate(predicate.Body, predicate.Span)
		}
		if fact, ok := declaration.(*syntax.FactDecl); ok {
			c.collectFact(fact)
		}
	}
	c.qualifyFactBodies()
	for _, declaration := range file.Declarations {
		if d, ok := declaration.(*syntax.RefinedDecl); ok {
			c.registerRefinement(d.Name, refinementInfo{base: d.Base, binder: d.Binder, predicate: d.Predicate, span: d.Span})
		}
	}
	// Elaborate written types after all declaration identities are in scope.
	for _, d := range file.Declarations {
		origin := c.declarationOrigin(d)
		switch d := d.(type) {
		case *syntax.TypeDecl:
			seenParams := map[string]bool{}
			for _, p := range d.Params {
				if seenParams[p.Name] {
					c.report(d.Span, p.Name, "S12: duplicate type parameter", nil, nil)
				}
				seenParams[p.Name] = true
			}
			for _, ctor := range d.Constructors {
				seenFields := map[string]bool{}
				for _, field := range ctor.Fields {
					if seenFields[field.Name] {
						c.report(field.Span, field.Name, "S12: duplicate label", nil, nil)
					}
					seenFields[field.Name] = true
				}
			}
		case *syntax.ErrorDecl:
			seenFields := map[string]bool{}
			for _, field := range d.Fields {
				if seenFields[field.Name] {
					c.report(field.Span, field.Name, "S12: duplicate label", nil, nil)
				}
				seenFields[field.Name] = true
			}
		case *syntax.AliasDecl:
			seenParams := map[string]bool{}
			for _, p := range d.Params {
				if seenParams[p.Name] {
					c.report(d.Span, p.Name, "S12: duplicate type parameter", nil, nil)
				}
				seenParams[p.Name] = true
			}
		case *syntax.PredicateAliasDecl:
			seenParams := map[string]bool{}
			for _, name := range d.Params {
				if seenParams[name] {
					c.report(d.Span, name, "S12: duplicate predicate parameter", nil, nil)
				}
				seenParams[name] = true
			}
		case *syntax.FactDecl:
			seenParams := map[string]bool{}
			for _, name := range d.Params {
				if seenParams[name] {
					c.report(d.Span, name, "S12: duplicate predicate parameter", nil, nil)
				}
				seenParams[name] = true
			}
		case *syntax.RefinedDecl:
			seenParams := map[string]bool{}
			for _, p := range d.Params {
				if seenParams[p.Name] {
					c.report(d.Span, p.Name, "S12: duplicate type parameter", nil, nil)
				}
				seenParams[p.Name] = true
			}
			base := c.expandAliases(d.Base)
			c.registerRefinement(d.Name, refinementInfo{base: base, binder: d.Binder, predicate: d.Predicate, span: d.Span})
			c.env[d.Name] = refinedNamespace(c.file, d.Name, base)
		case *syntax.ValueDecl:
			if d.Type != nil {
				c.rememberWrittenAliases(d.Name, d.Type)
			}
		case *syntax.RecDecl:
			if d.Type != nil {
				c.rememberWrittenAliases(d.Name, d.Type)
			}
		case *syntax.MainDecl:
			c.rememberWrittenAliases("main", d.Type)
		case *syntax.ServiceDecl:
			serviceType := c.expandAliases(d.Type)
			_, valid := serviceSurface(serviceType)
			if !valid {
				c.report(d.Span, d.Name, "S9: service surface must be a record of function methods", nil, nil)
				continue
			}
			c.services[d.Name] = serviceInfo{defaultLayer: d.Default, typ: serviceType, span: d.Span}
		case *syntax.TypeSig:
			c.signatures[d.Name] = d.Type
			if d.Assume {
				c.assumed[d.Name] = true
			}
			c.rememberWrittenAliases(d.Name, d.Type)
			c.signaturePredicates[d.Name] = c.elaboratePredicates(syntaxPredicates(d.Constraints))
			if d.Public {
				c.publicSigs[d.Name] = true
			}
		case *syntax.ImportDecl:
			// CheckAll resolves imports before checking declarations.
		case *syntax.ForeignDecl:
			// Type members only: value signatures expand after inferParamKinds so
			// inferred row parameter kinds govern Instantiation (design.md#protocols).
			if !c.isCoreDecl(d) {
				c.foreign = append(c.foreign, c.collectForeignTypes(d, origin)...)
			}
		case *syntax.ProtocolDecl:
			c.protocols[c.identities[d.Name]] = c.prepareProtocol(d)
		case *syntax.ImplementDecl:
			// Implementations do not introduce value names. Their semantic
			// validation runs after protocol and type declarations are collected.
		}
	}
	c.inferParamKinds(file.Declarations)
	for _, d := range file.Declarations {
		fd, ok := d.(*syntax.ForeignDecl)
		if !ok || c.isCoreDecl(fd) {
			continue
		}
		c.foreign = append(c.foreign, c.bindForeignValues(fd, c.declarationOrigin(fd))...)
	}
	c.checkAliasCycles()
	for name, signature := range c.signatures {
		c.signatures[name] = c.valueSlotRows(c.expandAliases(signature))
		c.schemes[name] = types.Qualified{
			Type:       c.signatures[name],
			Predicates: c.signaturePredicates[name],
		}
	}
	c.validateProtocols(file.Declarations)
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			// The inferred params, not the parser's, state the kind of each
			// parameter: a row parameter is rigid as a RowVar so its kind and
			// lacks-set survive quantification (design.md#protocols).
			owner := c.identities[d.Name]
			params := c.typeParams[owner]
			con := c.namedConstructor(d.Name)
			app := types.Apply{Con: con}
			if len(params) > 0 {
				app.Args = make([]types.Type, len(params))
				for i, p := range params {
					if p.Row {
						app.Args[i] = c.u.Skolem(rigidParamName(owner, p.Name), true, nil)
						continue
					}
					app.Args[i] = c.u.Skolem(rigidParamName(owner, p.Name), false, nil)
				}
			}
			members := make([]string, 0, len(d.Constructors))
			for ordinal, ctor := range d.Constructors {
				fields := map[string]types.Type{}
				for _, f := range ctor.Fields {
					fields[f.Name] = c.rigid(c.expandAliases(f.Type), owner, params)
				}
				ct := types.Type(app)
				if len(ctor.Fields) > 0 {
					entries := make([]types.Entry, 0, len(ctor.Fields))
					for _, f := range ctor.Fields {
						entries = append(entries, types.Entry{Label: f.Name, Type: fields[f.Name]})
					}
					ct = types.Function([]types.Type{types.Record(types.Row(entries...))}, ct)
				}
				c.constructors[ctor.Name] = constructor{typ: ct, fields: fields, order: fieldOrder(ctor.Fields), parent: c.identities[d.Name], ordinal: ordinal, opaque: d.Opaque, repr: typeRepresentation(d)}
				c.env[ctor.Name] = ct
				members = append(members, ctor.Name)
			}
			c.declareCases(constructorID(app.Con), members)
		case *syntax.ErrorDecl:
			fields := map[string]types.Type{}
			for _, f := range d.Fields {
				fields[f.Name] = c.expandAliases(f.Type)
			}
			errType := types.Type(types.Apply{Con: c.namedConstructor(d.Name)})
			if len(d.Fields) > 0 {
				entries := []types.Entry{}
				for _, f := range d.Fields {
					entries = append(entries, types.Entry{Label: f.Name, Type: fields[f.Name]})
				}
				errType = types.Function([]types.Type{types.Record(types.Row(entries...))}, errType)
			}
			c.constructors[d.Name] = constructor{typ: errType, fields: fields, order: fieldOrder(d.Fields), parent: c.identities[d.Name], repr: types.TaggedObject}
			c.env[d.Name] = errType
			c.declareCases(c.identities[d.Name], []string{d.Name})
		}
	}
	// S11 and the row portion of S12 are checked while their source declaration
	// still identifies the scope in which type parameters are bound.
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.TypeDecl:
			for _, ctor := range d.Constructors {
				for _, f := range ctor.Fields {
					c.validateType(f.Type, d.Span)
				}
			}
		case *syntax.ErrorDecl:
			for _, f := range d.Fields {
				c.validateType(f.Type, d.Span)
			}
		case *syntax.ValueDecl:
			if d.Type != nil {
				c.validateType(d.Type, d.Span)
			}
		case *syntax.RecDecl:
			if d.Type != nil {
				c.validateType(d.Type, d.Span)
			}
		case *syntax.MainDecl:
			c.validateType(d.Type, d.Span)
		case *syntax.TypeSig:
			c.validateType(d.Type, d.Span)
		case *syntax.AliasDecl:
			c.validateTypeIn(d.Target, d.Span, aliasValueScope(d.Params))
		case *syntax.RefinedDecl:
			c.validateType(d.Base, d.Span)
		case *syntax.ServiceDecl:
			c.validateType(d.Type, d.Span)
			if methods, ok := serviceSurface(c.expandAliases(d.Type)); ok {
				for _, method := range methods {
					c.checkResultFacts(d.Span, d.Name+"."+method.Label, method.Type)
				}
			}
		case *syntax.ForeignDecl:
			for _, member := range d.Members {
				c.checkForeignMember(d, member)
			}
		}
	}
	c.validateProtocolConstraintKinds(file.Declarations)
	for _, u := range file.Unions {
		seen := map[string]bool{}
		for _, member := range u.Members {
			if app, ok := member.(types.Apply); ok {
				c.validateType(app, u.Span)
				label := syntax.DeclaredName(app.Con.Name)
				if seen[label] {
					c.report(u.Span, app.Con.Name, "S12: duplicate union label", nil, nil)
				}
				seen[label] = true
			}
		}
	}
	// Mark mutable-producing bindings before inference so forward references share
	// the eventual binding's type variables too.
	c.markMutableCandidates(file)
	// Bind every value before inference so declarations can refer forward.
	declarationSpans := map[string]syntax.Span{}
	for _, d := range file.Declarations {
		switch d := d.(type) {
		case *syntax.ValueDecl:
			declarationSpans[d.Name] = d.Span
			t := d.Type
			if t == nil {
				t = c.freshType()
			}
			if sig, ok := c.signatures[d.Name]; ok {
				t = sig
			}
			c.env[d.Name] = c.expandAliases(t)
		case *syntax.RecDecl:
			declarationSpans[d.Name] = d.Span
			t := d.Type
			if t == nil {
				t = c.freshType()
			}
			if sig, ok := c.signatures[d.Name]; ok {
				t = sig
			}
			c.env[d.Name] = c.expandAliases(t)
		case *syntax.MainDecl:
			declarationSpans["main"] = d.Span
			c.env["main"] = c.expandAliases(d.Type)
		}
	}
	// Every value is bound, so a predicate may call any of them. A signature's
	// precondition is typed once here, before any caller is checked.
	for _, d := range file.Declarations {
		if sig, ok := d.(*syntax.TypeSig); ok {
			scheme := c.schemes[sig.Name]
			typed := c.typeSignaturePredicate(scheme, sig.Span)
			c.signatures[sig.Name] = typed
			c.schemes[sig.Name] = types.Qualified{Type: typed, Predicates: scheme.Predicates}
			if _, bound := c.env[sig.Name]; bound {
				c.env[sig.Name] = c.expandAliases(typed)
			}
		}
	}
	// Deferred union syntax is checked before declarations consume its type variables.
	for _, u := range file.Unions {
		if v, value := u.Result.(types.Var); value {
			c.bindValueUnion(v.Name)
			continue
		}
		var names []string
		var cases []types.Type
		var tail types.Type = types.RowEmpty{}
		rowVars := 0
		valid := true
		for _, m := range u.Members {
			switch x := m.(type) {
			case types.Apply:
				names = append(names, x.Con.Name)
			case types.Var:
				// In a row slot, a bare variable is a case when its other uses make it
				// a plain type, and a row tail when they make it a row
				// (design.md#one-row-variable-per-union). valueUnion reads a * slot.
				// An unconstrained variable (no other use) defaults to the tail.
				switch c.u.KindOfVariable(x) {
				case "*":
					cases = append(cases, x)
				default:
					rowVars++
					if rowVars > 1 {
						valid = false
					}
					tail = types.RowVar{Name: x.Name, Level: x.Level}
				}
			case types.RowVar:
				rowVars++
				if rowVars > 1 {
					valid = false
				}
				tail = x
			default:
				valid = false
			}
		}
		for i, name := range names {
			if _, ok := c.constructors[name]; !ok {
				valid = false
			}
			for _, prior := range names[:i] {
				if syntax.DeclaredName(prior) == syntax.DeclaredName(name) {
					valid = false
				}
			}
		}
		if !valid {
			c.report(u.Span, "S13", "union members must be named cases or one row variable", nil, nil)
		}
		c.unify(u.Span, "S13", u.Result, c.makeUnion(names, cases, tail))
	}
	// A service surface is read by other modules, so it carries its bound unions.
	for label, service := range c.services {
		service.typ = c.u.Resolve(service.typ)
		c.services[label] = service
	}
	program := &Program{ModulePath: c.file, Foreign: c.resolvedForeign(), foreignTrusted: c.foreignTrusted, Refinements: map[string]Refinement{}, BodilessFacts: map[FactKey]bool{}, dataShape: c.dataShape}
	for key, fact := range c.allFacts {
		if fact.body == nil {
			program.BodilessFacts[key] = true
		}
	}
	// Values are inferred in dependency order, then listed in source order.
	checked := map[int]Binding{}
	typingOrder, hazardOrder, hazardCycles := c.valueOrders(file.Declarations)
	program.Order = hazardOrder
	c.totality.recordGroups(hazardOrder)
	for _, cycle := range hazardCycles {
		c.report(declarationSpans[cycle[0]], cycle[0], "S17: eager value cycle: "+strings.Join(cycle, " -> "), nil, nil)
	}
	for _, group := range typingOrder {
		// Inside a group a member without a signature is still being inferred, so a
		// use must share its type rather than instantiate a copy of a free variable.
		for _, i := range group {
			if name, _, _ := valueDeclName(file.Declarations[i]); c.signatures[name] == nil {
				c.open[name] = true
			}
		}
		for _, i := range group {
			checked[i] = c.checkValue(file.Declarations[i])
		}
		c.finishRecursiveConstraints(group, file.Declarations, checked)
		clear(c.open)
	}
	// A predicate reads the module's values, so it is typed once every value has its type.
	for _, d := range file.Declarations {
		refined, ok := d.(*syntax.RefinedDecl)
		if !ok {
			continue
		}
		c.checkRefinedDecl(refined)
		info := c.refinements[refined.Name]
		if info.checked != nil {
			c.resolveTypes(info.checked, c.u.Resolver())
		}
		program.RefinedTypes = append(program.RefinedTypes, RefinedType{Name: refined.Name, Base: info.base, Binder: info.binder, Predicate: info.checked})
		program.Refinements[refined.Name] = Refinement{Module: c.file, Text: info.text}
	}
	c.checkPredicateCycles(file.Declarations)
	program.Bindings = nil
	for i, d := range file.Declarations {
		switch d.(type) {
		case *syntax.ServiceDecl:
		case *syntax.ValueDecl, *syntax.RecDecl:
			program.Bindings = append(program.Bindings, checked[i])
		case *syntax.MainDecl:
			b := checked[i]
			program.Main = &b
		}
	}
	for i := range program.Bindings {
		b := &program.Bindings[i]
		b.Dictionaries = normalizePredicates(c.u, b.Dictionaries)
		c.resolveTypes(b.Value, c.u.Resolver())
		c.elaborateDictionaries(b.Value, b.Dictionaries)
	}
	// Implementation methods use the same finalized top-level schemes as other
	// bodies. Checking them before values are inferred leaves constrained aliases
	// without their predicates in scope.
	program.Implementations = c.checkImplementationMethods(file.Declarations)
	// The implementations' fact bodies are typed by now, so a fact an implementation
	// expands carries the operand types the emitter needs.
	for i := range program.Bindings {
		program.Bindings[i].Requires = c.checkedRequires(program.Bindings[i])
		program.Bindings[i].Clause = c.checkedClause(program.Bindings[i], program.BodilessFacts)
		_, program.Bindings[i].Lemma = c.lemmaPredicate(program.Bindings[i])
	}
	program.PrimitiveFacts = c.primitiveFacts()
	program.InlineTests = c.checkedInlineTests(program)
	c.auditResidualTypes(file, program)
	c.auditBounded(file, program)
	c.auditStacksafe(file, program)
	c.auditHostFields(program)
	c.auditTotality(program)
	// Tests come after the production audits, so a test body cannot be the use
	// that decides a production type the audit should have reported.
	for _, d := range file.Declarations {
		if test, ok := d.(*syntax.TestDecl); ok {
			program.Tests = append(program.Tests, c.checkTest(test))
		}
	}
	c.rangePositions(program)
	for i := range program.Implementations {
		for j := range program.Implementations[i].Methods {
			method := &program.Implementations[i].Methods[j]
			c.resolveTypes(method.Value, c.u.Resolver())
			method.Type = c.u.Resolve(method.Type)
			for k, predicate := range method.Dictionaries {
				method.Dictionaries[k] = resolvePredicate(c.u.Resolve, predicate)
			}
			c.elaborateDictionaries(method.Value, method.Dictionaries)
		}
	}
	// The instance rule reads the dictionaries these bodies hold, so it follows their elaboration.
	c.auditStacksafeInstances(program)
	for i := range program.Tests {
		if program.Tests[i].Value == nil {
			continue
		}
		c.resolveTypes(program.Tests[i].Value, c.u.Resolver())
		c.elaborateDictionaries(program.Tests[i].Value, nil)
	}
	c.auditLemmaReferences(program)
	defaultSpecs, defaultFor := c.serviceLayerSpecs(program.Bindings)
	mainRequirements := []string{}
	mainSpan := syntax.Span{}
	if program.Main != nil {
		c.resolveTypes(program.Main.Value, c.u.Resolver())
		c.elaborateDictionaries(program.Main.Value, nil)
		mainSpan = program.Main.Value.Info().Span
		if requirements, _, _, ok := types.EffectParts(c.u.Resolve(program.Main.Type)); ok {
			entries, _, _ := c.recordShape(mainSpan, "main services", requirements)
			for _, entry := range entries {
				mainRequirements = append(mainRequirements, entry.Label)
			}
		}
	}
	program.DefaultLayers = c.checkDefaultLayers(defaultSpecs, defaultFor, mainSpan)
	// Main's error boundary applies to effects in its body. Default layer errors
	// are rejected separately by checkDefaultLayers.
	if program.Main != nil {
		if _, errRow, _, ok := types.EffectParts(c.u.Resolve(program.Main.Type)); ok && !types.Equal(c.u.Resolve(errRow), types.RowEmpty{}) {
			c.report(mainSpan, "main", "S4: main leaves a typed error unhandled: "+types.Print(c.u.Resolve(errRow)), c.u.Resolve(errRow), types.RowEmpty{})
		}
	}
	program.HostServices = c.hostContract(mainRequirements, defaultFor, program.DefaultLayers, mainSpan)
	c.solveQualifiers()
	// Every body is inferred and every type is solved, so a call's purity is final.
	c.dischargeDemands()
	c.settlePreconditions()
	if len(c.demands) != 0 {
		panic("checker: a requires demand was queued after the module's demands were discharged")
	}
	program.Obligations = sortedObligations(c.obligations)
	return program, c.diagnostics
}

// checkTest infers one test body against Effect<{}, E, unit> (S24). The requirement
// record is closed and empty, so a service the body needs and no provide supplies
// fails to unify here, where the test is written, and not when the runner runs it.
func (c *Checker) checkTest(d *syntax.TestDecl) Test {
	c.activePredicates = nil
	t := types.EffectOf(types.Record(types.RowEmpty{}), c.freshRow(), types.Unit)
	c.currentBindingName = d.Name
	e := c.infer(d.Body, nil, t)
	c.currentBindingName = ""
	c.flow(d.Span, d.Name, t, e.Info().Type, d.Body)
	c.defaultFieldConstraints()
	c.closeEffects(d.Span, d.Name, t)
	c.solveQualifiers()
	if unresolved := c.resolvePredicates(c.activePredicates, d.Span); len(unresolved) > 0 {
		c.report(d.Span, d.Name, "protocol: test has unresolved constraint "+c.constraintDisplay(unresolved[0]), nil, nil)
	}
	return Test{Name: d.Name, Span: d.Span, Type: c.u.Resolve(t), Value: e}
}

// hostContract is what main still needs after every provide around it and
// every declaration default: the labels the embedding program must pass when it
// runs main (design.md#host-contract). A default is built at first read from the run root, so the
// needs of a default main reaches are in the contract too, and the walk follows
// them to the label that supplies each one.
func (c *Checker) hostContract(mainRequirements []string, defaultFor map[string]string, layers []Layer, mainSpan syntax.Span) []HostService {
	defaultNeeds := map[string][]LayerService{}
	for _, layer := range layers {
		for _, provided := range layer.Provides {
			defaultNeeds[provided.Label] = layer.Needs
		}
	}
	contract := []HostService{}
	seen := map[string]bool{}
	pending := append([]string(nil), mainRequirements...)
	for len(pending) > 0 {
		label := pending[0]
		pending = pending[1:]
		if seen[label] {
			continue
		}
		seen[label] = true
		if _, defaulted := defaultFor[label]; defaulted {
			pending = append(pending, labelsOf(defaultNeeds[label])...)
			continue
		}
		service, declared := c.services[label]
		if !declared {
			// Nothing supplies this label and no declaration gives it a surface, so
			// the host cannot pass one either.
			c.report(mainSpan, label, "S18: undeclared service "+label+" at main", nil, nil)
			continue
		}
		if methods, valid := serviceSurface(service.typ); valid {
			contract = append(contract, HostService{Label: label, Methods: methods})
		}
	}
	sort.Slice(contract, func(i, j int) bool { return contract[i].Label < contract[j].Label })
	return contract
}

func labelsOf(services []LayerService) []string {
	labels := make([]string, len(services))
	for i, service := range services {
		labels[i] = service.Label
	}
	return labels
}

// checkValue infers one value, let rec or main declaration against its
// signature when it has one.
func (c *Checker) checkValue(decl syntax.Decl) Binding {
	c.activePredicates = nil
	if m, ok := decl.(*syntax.MainDecl); ok {
		c.env["main"] = c.expandAliases(m.Type)
		c.currentBindingName = "main"
		e := c.infer(m.Body, nil, c.env["main"])
		c.currentBindingName = ""
		if !c.flow(m.Span, "main", c.env["main"], e.Info().Type, m.Body) {
			c.retainWrittenAliases("main")
		}
		c.defaultFieldConstraints()
		c.closeEffects(m.Span, "main", c.env["main"])
		c.solveQualifiers()
		t := c.u.Resolve(c.env["main"])
		if unresolved := c.resolvePredicates(c.activePredicates, m.Span); len(unresolved) > 0 {
			c.report(m.Span, "main", "protocol: main has unresolved constraint "+c.constraintDisplay(unresolved[0]), nil, nil)
		}
		if _, _, _, ok := types.EffectParts(t); !ok {
			c.report(m.Span, "main", "S4: main must have an Effect type", t, nil)
		}
		return Binding{Name: "main", Type: t, Value: e}
	}
	var (
		span   syntax.Span
		name   string
		public bool
		t      types.Type
		body   syntax.Expr
	)
	switch d := decl.(type) {
	case *syntax.ValueDecl:
		span, name, public, t, body = d.Span, d.Name, d.Public, d.Type, d.Body
	case *syntax.RecDecl:
		span, name, public, t, body = d.Span, d.Name, d.Public, d.Type, d.Body
	}
	if t == nil {
		t = c.env[name]
	}
	if sig, ok := c.signatures[name]; ok {
		t = sig
	}
	// Declared types name refinements through their constructors; expand them
	// here so inference meets Refined, not the unexpanded application.
	t = c.expandAliases(t)
	var e Expr
	check := func() {
		c.currentBindingName = name
		e = c.infer(body, nil, t)
		c.currentBindingName = ""
		// A mismatch against the binding's annotation marks the value, not the
		// whole declaration, and names the binding the way a call names its argument.
		bodySpan := body.Info().Span
		diagnosticStart := len(c.diagnostics)
		if !c.flow(bodySpan, name, t, e.Info().Type, body) {
			expr := c.sourceSlice(bodySpan)
			if expr == "" {
				expr = "this value"
			}
			sentence := fmt.Sprintf("%s is declared %s, but %s has type %s", name,
				c.u.PrintDeclared(t), expr, c.u.PrintDeclared(e.Info().Type))
			c.rewriteMismatch(diagnosticStart, bodySpan, sentence)
			if label := c.writtenServiceSurface(t); label != "" && diagnosticStart < len(c.diagnostics) && strings.Contains(c.diagnostics[diagnosticStart].Message, "stands for any type") {
				c.diagnostics[diagnosticStart].Message += "\nwrite { " + label + " } for the declared surface of the service " + label + ": a surface written out in a signature cannot name the type variables of its members"
			}
			c.retainWrittenAliases(name)
		}
		c.defaultFieldConstraints()
	}
	declared := c.signaturePredicates[name]
	if len(declared) == 0 {
		switch declaration := decl.(type) {
		case *syntax.ValueDecl:
			declared = syntaxPredicates(declaration.Constraints)
		case *syntax.RecDecl:
			declared = syntaxPredicates(declaration.Constraints)
		}
	}
	declared = c.elaboratePredicates(declared)
	c.checkFactSelection(span, name, t, declared)
	hasSignature := c.signatures[name] != nil || len(declared) > 0 || hasExplicitBindingType(decl)
	var resolved []types.Predicate
	solve := func() {
		// The solve runs inside the assumption, so a demand it decides may take a declared
		// refinement as stated (holds).
		c.checkAssumed(name, span, body, t, func() { check(); c.solveQualifiers() })
		declared = c.resolvePredicates(declared, span)
		if hasSignature {
			// A declared constraint fixes the output of the same operator at the same
			// operands, so a use inside the body, such as the inner `+` of
			// `(n + m) % m`, takes its output from it.
			c.improvePredicates(slices.Concat(declared, c.activePredicates), span)
		}
		resolved = c.resolvePredicates(c.activePredicates, span)
		if hasSignature {
			for _, predicate := range resolved {
				if !c.predicateEntailed(declared, predicate) {
					c.report(span, name, c.constraintDiagnostic("missing constraint", predicate), nil, nil)
				}
			}
		}
	}
	// Only a written type holds variables the caller chooses; an unwritten one is
	// a placeholder that inference fills. The written variables stay rigid until
	// the constraints are solved, because solving a constraint can bind a type
	// variable as surely as the body can.
	if hasSignature {
		c.u.Rigidly(types.Qualified{Type: t, Predicates: declared}, solve)
	} else {
		if _, isFunction := body.(*syntax.Lambda); isFunction {
			c.recursiveDemand = &types.Precondition{}
		}
		solve()
	}
	c.simplifyEffects(span, name, t, append(slices.Clip(declared), resolved...))
	t = c.u.Resolve(t)
	if !hasSignature {
		t = c.inferPrecondition(name, body, t, resolved)
	}
	constraints := resolved
	if hasSignature {
		for _, predicate := range declared {
			if c.predicateHasAmbiguousVariable(predicate, t, declared) {
				c.report(span, name, c.constraintDiagnostic("ambiguous constraint", predicate), nil, nil)
			}
		}
		constraints = declared
	} else if len(resolved) > 0 {
		if _, function := body.(*syntax.Lambda); !function {
			c.report(span, name, "protocol: value binding has unresolved constraint "+c.constraintDisplay(resolved[0])+"; add a signature or parameter", nil, nil)
		}
		for _, predicate := range resolved {
			if c.predicateHasAmbiguousVariable(predicate, t, resolved) {
				c.report(span, name, c.constraintDiagnostic("ambiguous constraint", predicate), nil, nil)
			}
		}
	}
	// A written type cannot say Host, so a body that returns a Host value would drop the
	// mark at the annotation (design.md#foreign-host-type).
	if body := c.u.Resolve(e.Info().Type); types.ContainsHost(body) {
		t = types.CarryHost(t, body)
	}
	c.env[name] = t
	c.monomorphic[name] = containsMutableType(t)
	c.schemes[name] = types.Qualified{Type: t, Predicates: append(slices.Clip(constraints), c.distinctPredicates(t)...)}
	return Binding{Name: name, Type: t, Value: e, Public: public || c.publicSigs[name], Dictionaries: constraints, Requires: c.expandedRequires(t, e)}
}

// expandedRequires is the `requires` predicate of a function type with its
// predicate aliases expanded, or nil for a type with no demand.
// expandedRequires is the binding's requires clause after alias expansion. A
// lambda body checked against the signature supplies the clause the checker
// inferred, whose comparisons carry their operand types; any other body keeps the
// parsed clause, whose comparisons carry none.
func (c *Checker) expandedRequires(t types.Type, e Expr) types.PredicateExpr {
	function, ok := c.u.Head(t).(types.Func)
	if !ok || function.Precondition() == nil {
		return nil
	}
	if lambda, isLambda := e.(*Lambda); isLambda && lambda.Requires != nil {
		return lambda.Requires
	}
	return c.expandPredicateAliasExpr(function.Precondition().Predicate)
}

func (c *Checker) serviceLayerSpecs(bindings []Binding) ([]layerSpec, map[string]string) {
	byName := make(map[string]Binding, len(bindings))
	for _, binding := range bindings {
		byName[binding.Name] = binding
	}
	labels := make([]string, 0, len(c.services))
	for label := range c.services {
		labels = append(labels, label)
	}
	sort.Strings(labels)
	specs := []layerSpec{}
	byLayer := map[string]bool{}
	defaults := map[string]string{}
	for _, label := range labels {
		service := c.services[label]
		if service.defaultLayer == "" {
			continue
		}
		if byLayer[service.defaultLayer] {
			defaults[label] = service.defaultLayer
			continue
		}
		binding, exists := byName[service.defaultLayer]
		if !exists {
			if typ, imported := c.env[service.defaultLayer]; imported {
				binding = Binding{Name: service.defaultLayer, Type: c.u.Resolve(typ), Imported: true}
				exists = true
			}
		}
		if !exists {
			c.report(service.span, label, "S18: service "+label+" default layer "+service.defaultLayer+" is not declared", nil, nil)
			continue
		}
		if _, _, _, ok := c.effectRows(c.u.Resolve(binding.Type)); !ok {
			c.report(service.span, label, "S18: service default must have an Effect type", c.u.Resolve(binding.Type), nil)
			continue
		}
		refSpan := service.span
		if binding.Value != nil {
			refSpan = binding.Value.Info().Span
		}
		ref := &Name{ExprInfo: ExprInfo{Type: c.u.Resolve(binding.Type), Span: refSpan}, Text: service.defaultLayer, Declaration: c.identities[service.defaultLayer]}
		specs = append(specs, layerSpec{name: service.defaultLayer, typ: c.u.Resolve(binding.Type), value: ref, span: service.span})
		byLayer[service.defaultLayer] = true
		defaults[label] = service.defaultLayer
	}
	return specs, defaults
}

func (c *Checker) buildLayerGraph(specs []layerSpec, span syntax.Span) layerGraph {
	graph := c.defineLayerGraph(specs, "provide")
	c.unifyLayerNeeds(graph, span)
	c.orderLayerGraph(&graph, span, "S18: provide: cyclic service ")
	return graph
}

func (c *Checker) checkDefaultLayers(specs []layerSpec, defaultFor map[string]string, mainSpan syntax.Span) []Layer {
	graph := c.defineLayerGraph(specs, "service default")
	serviceLabels := make([]string, 0, len(defaultFor))
	for label := range defaultFor {
		serviceLabels = append(serviceLabels, label)
	}
	sort.Strings(serviceLabels)
	for _, label := range serviceLabels {
		layerName := defaultFor[label]
		definition := graph.definitions[layerName]
		if definition == nil || serviceType(definition.provides, label) == nil {
			service := c.services[label]
			c.report(service.span, label, "S18: service default layer must provide service "+label, nil, nil)
			continue
		}
		errors := c.u.Resolve(definition.errors)
		if !types.Equal(errors, types.RowEmpty{}) {
			service := c.services[label]
			c.report(service.span, label, "S18: service "+label+" default layer "+layerName+" has errors "+types.Print(errors)+"; the default must handle its errors or the service must be supplied with provide", errors, types.RowEmpty{})
		}
	}
	c.unifyLayerNeeds(graph, mainSpan)
	c.orderLayerGraph(&graph, mainSpan, "S18: cyclic service default involving ")
	return graph.layers
}

func (c *Checker) defineLayerGraph(specs []layerSpec, kind string) layerGraph {
	graph := layerGraph{definitions: map[string]*layerDefinition{}, providers: map[string]string{}}
	sortedSpecs := append([]layerSpec(nil), specs...)
	sort.Slice(sortedSpecs, func(i, j int) bool { return sortedSpecs[i].name < sortedSpecs[j].name })
	for _, spec := range sortedSpecs {
		c.closeEffects(spec.span, spec.name, spec.typ)
		definition := &layerDefinition{name: spec.name, typ: spec.typ, value: spec.value, needs: map[string]types.Type{}, errors: types.RowEmpty{}}
		graph.definitions[spec.name] = definition
		requirements, errors, output, isEffect := c.effectRows(c.u.Resolve(spec.typ))
		if !isEffect {
			c.report(spec.span, spec.name, "S18: "+kind+": layer must be an Effect", spec.typ, nil)
			continue
		}
		definition.errors = errors
		graph.errors = append(graph.errors, errors)
		reqEntries, reqTail, reqOK := c.recordShape(spec.span, kind+" layer "+spec.name+" requirements", types.Record(requirements))
		if reqOK {
			if !types.Equal(c.u.Resolve(reqTail), types.RowEmpty{}) {
				c.report(spec.span, spec.name, "S18: "+kind+" layer requirements must be closed", reqTail, types.RowEmpty{})
			}
			for _, required := range reqEntries {
				definition.needs[required.Label] = c.u.Resolve(required.Type)
			}
		}
		providedEntries, outputTail, outputOK := c.recordShape(spec.span, kind+" layer "+spec.name+" output", output)
		if !outputOK {
			continue
		}
		if !types.Equal(c.u.Resolve(outputTail), types.RowEmpty{}) {
			c.report(spec.span, spec.name, "S18: "+kind+" layer output record must be closed", outputTail, types.RowEmpty{})
		}
		if len(providedEntries) == 0 {
			c.report(spec.span, spec.name, "S18: "+kind+" layer output record must provide a service", output, nil)
			continue
		}
		definition.provides = providedEntries
		for _, provided := range providedEntries {
			if service, declared := c.services[provided.Label]; declared {
				// The layer's members must be at least as general as declared: the
				// declared variables are held rigid, so a narrower member cannot bind them.
				c.unify(spec.span, provided.Label, provided.Type, c.declaredSurface(provided.Label, service))
			} else {
				c.report(spec.span, provided.Label, "S18: undeclared service "+provided.Label, provided.Type, nil)
			}
			if previous, exists := graph.providers[provided.Label]; exists {
				c.report(spec.span, provided.Label, "S18: "+kind+": duplicate service "+provided.Label+" from layers "+previous+" and "+spec.name, nil, nil)
				continue
			}
			graph.providers[provided.Label] = spec.name
		}
	}
	return graph
}

func (c *Checker) unifyLayerNeeds(graph layerGraph, span syntax.Span) {
	layerNames := make([]string, 0, len(graph.definitions))
	for name := range graph.definitions {
		layerNames = append(layerNames, name)
	}
	sort.Strings(layerNames)
	for _, name := range layerNames {
		definition := graph.definitions[name]
		needs := make([]string, 0, len(definition.needs))
		for label := range definition.needs {
			needs = append(needs, label)
		}
		sort.Strings(needs)
		for _, label := range needs {
			provider := graph.providers[label]
			if provider == "" || provider == name {
				continue
			}
			if provided := serviceType(graph.definitions[provider].provides, label); provided != nil {
				c.unify(span, label, definition.needs[label], provided)
			}
		}
	}
}

func (c *Checker) orderLayerGraph(graph *layerGraph, span syntax.Span, cyclePrefix string) {
	layerNames := make([]string, 0, len(graph.definitions))
	for name := range graph.definitions {
		layerNames = append(layerNames, name)
	}
	sort.Strings(layerNames)
	orderedNames, cycles := orderLayers(layerNames, graph.definitions, graph.providers)
	graph.cycles = cycles
	for _, label := range graph.cycles {
		c.report(span, label, cyclePrefix+label, nil, nil)
	}
	for _, name := range orderedNames {
		definition := graph.definitions[name]
		layer := Layer{Name: name, Type: definition.typ, Value: definition.value}
		needs := make([]string, 0, len(definition.needs))
		for label := range definition.needs {
			needs = append(needs, label)
		}
		sort.Strings(needs)
		for _, label := range needs {
			layer.Needs = append(layer.Needs, LayerService{Label: label, Type: definition.needs[label]})
		}
		for _, provided := range definition.provides {
			layer.Provides = append(layer.Provides, LayerService{Label: provided.Label, Type: provided.Type})
		}
		graph.layers = append(graph.layers, layer)
	}
}

func hasExplicitBindingType(declaration syntax.Decl) bool {
	switch declaration := declaration.(type) {
	case *syntax.ValueDecl:
		return declaration.Type != nil
	case *syntax.RecDecl:
		return declaration.Type != nil
	default:
		return false
	}
}

// rangePositions rejects every range that is not the first argument of
// Seq.fold. A closed range is a loop form — the lazy-sequence round
// (design.md#range-folds) adds take, map and the pull interface — so until
// then, binding one to a name or passing it anywhere else is an error, and a
// program cannot emit a sequence value no runtime has.
func (c *Checker) rangePositions(program *Program) {
	walkChecked(program, func(node, parent Expr) {
		if _, ok := node.(*Range); !ok {
			return
		}
		if call, ok := parent.(*Call); ok && isSeqFold(program, call) && len(call.Arguments) == 3 && call.Arguments[0] == node {
			return
		}
		c.report(node.Info().Span, "range", "a range is a loop form: Seq.fold(lo..hi, init, step) is its only use until the lazy-sequence round", nil, nil)
	})
}

// isSeqFold reports whether a call is Seq.fold.
func isSeqFold(program *Program, call *Call) bool {
	sel, ok := call.Function.(*Select)
	if !ok {
		return false
	}
	base, ok := sel.Value.(*Name)
	return ok && base.Declaration == CoreSeqDeclarationID && sel.Field == "fold"
}

// expressionRoots lists every expression the program owns: bindings, main, each
// implementation's methods, and each test. A whole-program walk takes its roots
// from here, so a new kind of expression declaration is walked when it is added
// here, and cannot be skipped by a rule that walks only some of them.
func (p *Program) expressionRoots() []Expr {
	var roots []Expr
	for _, binding := range p.Bindings {
		roots = append(roots, binding.Value)
	}
	if p.Main != nil {
		roots = append(roots, p.Main.Value)
	}
	for _, implementation := range p.Implementations {
		for _, method := range implementation.Methods {
			roots = append(roots, method.Value)
		}
	}
	for _, test := range p.Tests {
		if test.Value != nil {
			roots = append(roots, test.Value)
		}
	}
	return roots
}

// walkChecked visits every node of every expression root, with its parent, in
// the order the checker built them.
func walkChecked(program *Program, visit func(Expr, Expr)) {
	for _, root := range program.expressionRoots() {
		walkExpr(root, nil, visit)
	}
}

// RecursiveGroups maps every member of a top-level group to whether that group
// calls itself: some member's body holds a call to another member of the same
// group. A group with no such call is a constant or a plain function, it never
// re-enters itself, and any rewrite that turns recursion into a loop
// (design.md#stack-safe-recursion) has nothing to do with it.
//
// A call counts by scope, never by name: a call to a local that shadows a
// member is a different function, while a call through a transparent local
// alias is the same call. This is the same distinction the bounded audit and
// the emitter's planner draw.
//
// This is a question about the source, so it is answered from the checked tree
// and not from the emitted text. Emitted text answers a different and later
// question — whether the calls that are there became loops — and counting the
// two together would score a constant as a group saved from the stack.
func (p *Program) RecursiveGroups() map[string]bool {
	value := map[string]Expr{}
	for _, binding := range p.Bindings {
		value[binding.Name] = binding.Value
	}
	result := map[string]bool{}
	for _, group := range p.Order {
		if len(group) == 0 {
			continue
		}
		member := map[string]bool{}
		for _, name := range group {
			member[name] = true
		}
		recursive := false
		for _, name := range group {
			if CallsMember(value[name], member, checkedParams(value[name])) {
				recursive = true
				break
			}
		}
		for _, name := range group {
			result[name] = recursive
		}
	}
	return result
}

// checkedParams lists a binding's own leading lambda parameters, so a
// reference to one is a reference to a local, never to a member it shadows.
func checkedParams(x Expr) []string {
	var params []string
	for {
		lambda, ok := x.(*Lambda)
		if !ok {
			return params
		}
		params = append(params, lambda.Parameters...)
		x = lambda.Body
	}
}

// walkExpr visits every node of x, depth first in source order, with its
// parent. One walker serves every question asked of the tree, so a new node
// kind is walked by all of them at once rather than missed by all but one.
func walkExpr(x Expr, parent Expr, visit func(Expr, Expr)) {
	if x == nil {
		return
	}
	visit(x, parent)
	switch n := x.(type) {
	case *Range:
		walkExpr(n.Lo, x, visit)
		walkExpr(n.Hi, x, visit)
	case *Lambda:
		walkExpr(n.Body, x, visit)
	case *Call:
		walkExpr(n.Function, x, visit)
		for _, a := range n.Arguments {
			walkExpr(a, x, visit)
		}
	case *Construct:
		for _, f := range n.Fields {
			walkExpr(f.Value, x, visit)
		}
	case *Record:
		for _, f := range n.Fields {
			walkExpr(f.Value, x, visit)
		}
	case *Update:
		walkExpr(n.Base, x, visit)
		for _, f := range n.Fields {
			walkExpr(f.Value, x, visit)
		}
	case *Select:
		walkExpr(n.Value, x, visit)
	case *Unary:
		walkExpr(n.Operand, x, visit)
	case *Binary:
		walkExpr(n.Left, x, visit)
		walkExpr(n.Right, x, visit)
	case *If:
		walkExpr(n.Condition, x, visit)
		walkExpr(n.Then, x, visit)
		walkExpr(n.Else, x, visit)
	case *Match:
		walkExpr(n.Value, x, visit)
		for _, arm := range n.Arms {
			walkExpr(arm.Body, x, visit)
		}
	case *Do:
		for _, s := range n.Steps {
			walkExpr(s.Value, x, visit)
		}
	case *Let:
		for _, b := range n.Bindings {
			walkExpr(b.Value, x, visit)
		}
		walkExpr(n.Body, x, visit)
	case *Provide:
		walkExpr(n.LayersExpr, x, visit)
		walkExpr(n.Body, x, visit)
	case *Array:
		for _, e := range n.Elements {
			walkExpr(e.Value, x, visit)
		}
	case *Tuple:
		for _, e := range n.Elements {
			walkExpr(e, x, visit)
		}
	}
}

// auditResidualTypes flags a value-restricted binding whose type still holds a
// free variable at the end of checking. Value restriction forbids generalizing
// a type that contains Ref or Map, so such a variable must be pinned by an
// annotation or by a use; one that survives is a type the author left
// undetermined (design.md#no-silent-casts keeps the rule one rule: every slice
// widens accepted programs, never the other way). A pure binding is
// generalizable and needs no annotation.
func (c *Checker) auditResidualTypes(file *syntax.File, program *Program) {
	spans := make(map[string]syntax.Span, len(file.Declarations))
	for _, decl := range file.Declarations {
		switch d := decl.(type) {
		case *syntax.ValueDecl:
			spans[d.Name] = d.Span
		case *syntax.RecDecl:
			spans[d.Name] = d.Span
		}
	}
	for _, binding := range program.Bindings {
		if !c.monomorphic[binding.Name] {
			continue
		}
		if types.HasFreeVariable(c.u.Resolve(binding.Type)) {
			c.report(spans[binding.Name], binding.Name,
				"the type of "+binding.Name+" is not fully determined; annotate it ("+types.PrintHoles(c.u.Resolve(binding.Type))+")",
				binding.Type, nil)
		}
	}
}

// resolveTypes replaces every node's type with its final form. Inference leaves
// a node holding the variable that was current when it was visited, so a later
// consumer reading Info().Type would otherwise see an unresolved variable. One
// resolve serves the whole pass: no binding changes during it, so a type node
// that many expressions share is resolved once.
func (c *Checker) resolveTypes(x Expr, resolve func(types.Type) types.Type) {
	switch n := x.(type) {
	case nil:
		return
	case *Range:
		c.resolveTypes(n.Lo, resolve)
		c.resolveTypes(n.Hi, resolve)
	case *Lambda:
		c.resolveTypes(n.Body, resolve)
	case *Call:
		c.resolveTypes(n.Function, resolve)
		for _, a := range n.Arguments {
			c.resolveTypes(a, resolve)
		}
	case *Construct:
		for _, f := range n.Fields {
			c.resolveTypes(f.Value, resolve)
		}
	case *Record:
		for _, f := range n.Fields {
			c.resolveTypes(f.Value, resolve)
		}
	case *Update:
		c.resolveTypes(n.Base, resolve)
		for _, f := range n.Fields {
			c.resolveTypes(f.Value, resolve)
		}
	case *Select:
		c.resolveTypes(n.Value, resolve)
	case *Unary:
		c.resolveTypes(n.Operand, resolve)
	case *Binary:
		c.resolveTypes(n.Left, resolve)
		c.resolveTypes(n.Right, resolve)
	case *Let:
		for _, binding := range n.Bindings {
			c.resolveTypes(binding.Value, resolve)
		}
		c.resolveTypes(n.Body, resolve)
	case *If:
		c.resolveTypes(n.Condition, resolve)
		c.resolveTypes(n.Then, resolve)
		c.resolveTypes(n.Else, resolve)
	case *Array:
		for _, element := range n.Elements {
			c.resolveTypes(element.Value, resolve)
		}
	case *Tuple:
		for _, element := range n.Elements {
			c.resolveTypes(element, resolve)
		}
	case *Match:
		c.resolveTypes(n.Value, resolve)
		for _, arm := range n.Arms {
			c.resolveTypes(arm.Body, resolve)
		}
	case *Do:
		for _, s := range n.Steps {
			c.resolveTypes(s.Value, resolve)
		}
	case *Provide:
		c.resolveTypes(n.LayersExpr, resolve)
		c.resolveTypes(n.Body, resolve)
		for i := range n.Layers {
			n.Layers[i].Type = resolve(n.Layers[i].Type)
			for j := range n.Layers[i].Needs {
				n.Layers[i].Needs[j].Type = resolve(n.Layers[i].Needs[j].Type)
			}
			for j := range n.Layers[i].Provides {
				n.Layers[i].Provides[j].Type = resolve(n.Layers[i].Provides[j].Type)
			}
		}
	}
	if info := x.Info(); info != nil && info.Type != nil {
		info.Type = resolve(info.Type)
		for i, predicate := range info.Predicates {
			info.Predicates[i] = resolvePredicate(resolve, predicate)
		}
	}
}

func serviceSurface(declared types.Type) ([]types.Entry, bool) {
	surface, ok := declared.(types.RecordType)
	if !ok {
		return nil, false
	}
	row := surface.Row()
	methods := []types.Entry{}
	for {
		switch member := row.(type) {
		case types.RowExtend:
			if _, function := member.Value().(types.Func); !function {
				return nil, false
			}
			methods = append(methods, types.Entry{Label: member.Label, Type: member.Value()})
			row = member.Tail()
		case types.RowEmpty:
			return methods, len(methods) > 0
		default:
			return nil, false
		}
	}
}

// declaredSurface is the service's surface as every read of its label sees it.
// A service declaration has no type parameters, so a type variable written in
// a member, in a parameter, an Effect's R or its E, belongs to that member
// alone: the surface holds each one as a skolem (rigid variable) named for the
// service, and a use of the member instantiates it (design.md#services).
func (c *Checker) declaredSurface(label string, service serviceInfo) types.Type {
	var rigid func(types.Type) types.Type
	rigid = func(t types.Type) types.Type {
		if name, ok := variableOf(t); ok && !c.unionHoles[name] {
			return c.rigidVariable(label, t)
		}
		return c.rebuild(t, rigid)
	}
	return rigid(service.typ)
}

// serviceMethodType is the type of a first-class service method selection.
// Only the member is instantiated, so its own requirement row lands beside the
// label in the caller's R while the label's entry is the declared surface.
// effectRows turns a requirement Var into a real record row so declared R
// (empty, concrete, open tail, or bare variable) survives beside the service
// label without a kind mismatch (design.md#js-error).
func (c *Checker) serviceMethodType(label string, surface, member types.Type) types.Type {
	method := c.u.Instantiate(member)
	if function, ok := method.(types.Func); ok {
		resultType := function.Result()
		var errorRow types.Type = types.RowEmpty{}
		var serviceRow types.Type = types.RowEmpty{}
		if row, err, value, ok := c.effectRows(resultType); ok {
			serviceRow = row
			errorRow = err
			resultType = value
		}
		result := types.NamedFunction(function.Parameters(), function.ParameterNames(), types.EffectOf(types.Record(types.Member(label, surface, serviceRow)), errorRow, resultType))
		if precondition := function.Precondition(); precondition != nil {
			result = result.WithPrecondition(precondition.Params, precondition.Predicate)
		}
		return c.u.OpenPositiveEffects(result)
	}
	return c.u.OpenPositiveEffects(types.EffectOf(types.Record(types.Member(label, surface, types.RowEmpty{})), types.RowEmpty{}, method))
}

// instantiateServiceMember gives a member selected from a value of a service's
// surface its own fresh variables, as a selection of `label.member` does. The
// surface holds each member variable as a skolem named for the service, so a
// member with none is a field of an ordinary record and stays as it is.
func (c *Checker) instantiateServiceMember(member types.Type) types.Type {
	for name := range c.u.Skolems(member) {
		if strings.HasPrefix(name, "service/") {
			return c.u.Instantiate(member)
		}
	}
	return member
}

func serviceSurfaceType(methods []types.Entry) types.Type {
	var row types.Type = types.RowEmpty{}
	for i := len(methods) - 1; i >= 0; i-- {
		row = types.Member(methods[i].Label, methods[i].Type, row)
	}
	return types.Record(row)
}
func (c *Checker) declare(name string, span syntax.Span, module string) {
	if existing, ok := c.identities[name]; ok && !c.shadowableCore[existing] {
		c.report(span, name, "S7: duplicate declaration", nil, nil)
	}
	id := DeclarationID{Module: module, Name: name}
	c.identities[name] = id
}

func (c *Checker) declarationOrigin(declaration syntax.Decl) string {
	if c.isCoreDecl(declaration) {
		return coreModule
	}
	return c.file
}

func (c *Checker) validateType(t types.Type, span syntax.Span) {
	c.validateTypeIn(t, span, nil)
}

// validateTypeIn validates a declared type with the values in scope given, the value
// parameters of an alias when t is its target.
func (c *Checker) validateTypeIn(t types.Type, span syntax.Span, scope map[string]types.Type) {
	t = c.valueSlotRows(c.expandChecked(t, span, scope))
	if err := c.u.DefaultKinds(t); err != nil {
		c.reportUnify(span, "type", "S11: "+err.Error(), t, nil, err)
		return
	}
	c.validateTypeStructure(t, span)
}

func (c *Checker) validateTypeStructure(t types.Type, span syntax.Span) {
	c.validateTypeStructureWithArity(t, span, false)
}

func (c *Checker) validateImplementationType(t types.Type, span syntax.Span) {
	if err := c.u.DefaultKinds(t); err != nil {
		c.reportUnify(span, "type", "S11: "+err.Error(), t, nil, err)
		return
	}
	c.validateTypeStructureWithArity(t, span, true)
}

// builtinTypeNames are the type names the checker knows without a declaration.
var builtinTypeNames = []string{"int", "string", "bool", "float", "unit", "bytes", "never"}

func (c *Checker) validateTypeStructureWithArity(t types.Type, span syntax.Span, allowPartial bool) {
	switch x := t.(type) {
	case types.Apply:
		name := x.Con.Name
		id := constructorID(x.Con)
		params, known := x.Con.Params, x.Con.Module != ""
		if declared, found := c.typeParams[id]; found {
			params = declared
		}
		if id == constructorID(types.Effect) {
			params, known = types.Effect.Params, true
			if len(x.Args) > 0 {
				switch c.u.Head(x.Args[0]).(type) {
				case types.RecordType, types.Var:
				default:
					c.report(span, name, "S11: Effect requirements must be a record type", x.Args[0], nil)
				}
			}
		}
		if c.adtNames[id] {
			known = true
		}
		if slices.Contains(builtinTypeNames, name) {
			known = true
		}
		if x.Con.Module == types.ServiceLabelModule {
			c.report(span, name, c.notServiceMessage(name), nil, nil)
		} else if !known {
			c.report(span, name, c.unboundMessage(name, "S11: type "+name+" is undeclared", c.typeNamesInScope()), nil, nil)
		} else {
			if (!allowPartial && len(x.Args) != len(params)) || (allowPartial && len(x.Args) > len(params)) {
				c.report(span, name, "S11: type application has wrong arity", nil, nil)
			}
		}
		for _, arg := range x.Args {
			c.validateTypeStructureWithArity(arg, span, allowPartial)
		}
	case types.ApplyVar:
		for _, arg := range x.Args {
			c.validateTypeStructureWithArity(arg, span, allowPartial)
		}
	case types.Func:
		for _, part := range x.Parameters() {
			c.validateTypeStructureWithArity(part, span, allowPartial)
		}
		c.validateTypeStructureWithArity(x.Result(), span, allowPartial)
		if precondition := x.Precondition(); precondition != nil {
			c.validateIntPredicate(precondition.Predicate, span)
		}
	case types.Slotted:
		if _, _, nominal := types.NamedOuter(x); nominal {
			// A use of a named refined type validates its base here; the predicate
			// is checked once at the declaration, not again at every use.
			c.validateTypeStructureWithArity(x.Rest(), span, allowPartial)
			break
		}
		inline, inlineBase, _ := types.WhereOuter(x)
		c.validateTypeStructureWithArity(inlineBase, span, allowPartial)
		c.validatePredicateFieldAccess(inlineBase, inline.Binder, inline.Predicate, span)
	case types.RecordType, types.UnionType:
		for _, row := range typeChildren(x) {
			c.validateTypeStructureWithArity(row, span, allowPartial)
		}
	case types.RowExtend:
		entries, _ := flattenRecordType(x)
		seen := map[string]bool{}
		for _, entry := range entries {
			if seen[entry.Label] {
				c.report(span, entry.Label, "S12: duplicate row label", nil, nil)
			}
			seen[entry.Label] = true
			c.validateTypeStructureWithArity(entry.Type, span, allowPartial)
		}
	case types.RowCase:
		seen := map[string]bool{}
		for row := types.Type(x); ; {
			member, ok := row.(types.RowCase)
			if !ok {
				break
			}
			if seen[member.Label] {
				c.report(span, member.Label, "S12: duplicate union label", nil, nil)
			}
			seen[member.Label] = true
			c.validateTypeStructureWithArity(member.Value(), span, allowPartial)
			row = member.Tail()
		}
	}
}

func flattenRecordType(row types.RowExtend) ([]types.Entry, types.Type) {
	entries := []types.Entry{}
	var rest types.Type = row
	for {
		member, ok := rest.(types.RowExtend)
		if !ok {
			return entries, rest
		}
		entries = append(entries, types.Entry{Label: member.Label, Type: member.Value()})
		rest = member.Tail()
	}
}

// checkPredicate checks one named refined type's predicate with the binder
// bound to the base type. The predicate is the parser's expression, held in
// the AST and checked once here; it must have type bool, which also rules out
// an Effect atom in this slice. It returns the checked predicate expression,
// whose binder is a free name; the emitter's check function keeps it.
func (c *Checker) checkPredicate(base types.Type, binder string, predicate syntax.Expr, span syntax.Span) Expr {
	locals := map[string]localBinding{}
	c.bindLocal(locals, binder, base)
	checked := c.infer(predicate, locals, nil)
	if !types.Equal(c.u.Resolve(checked.Info().Type), types.Bool) {
		c.report(span, binder, "refinement predicate must be bool, got "+types.Print(c.u.Resolve(checked.Info().Type)), nil, nil)
	}
	return checked
}

// checkRefinedDecl checks a named refined type's predicate and keeps the checked
// form so the emitter can write the type's check function.
func (c *Checker) checkRefinedDecl(d *syntax.RefinedDecl) {
	info := c.refinements[d.Name]
	info.checked = c.checkPredicate(info.base, info.binder, info.predicate, d.Span)
	c.refinements[d.Name] = info
}

func (c *Checker) instantiateConstructor(con constructor) (types.Type, map[string]types.Type) {
	replacements := map[string]types.Type{}
	for _, p := range c.typeParams[con.parent] {
		if p.Row {
			replacements[rigidParamName(con.parent, p.Name)] = c.freshRow()
			continue
		}
		replacements[rigidParamName(con.parent, p.Name)] = c.freshType()
	}
	// One substituter for the type and its fields: the fields are the entries of
	// the type's record, so each is copied once.
	substitute := c.u.Substituter(replacements)
	typ := substitute(con.typ)
	fields := make(map[string]types.Type, len(con.fields))
	for name, field := range con.fields {
		fields[name] = substitute(field)
	}
	return typ, fields
}
func (c *Checker) rigid(t types.Type, owner DeclarationID, params []types.Param) types.Type {
	if v, ok := t.(types.Var); ok {
		for _, p := range params {
			if p.Name != "" && containsVarText(v.Name, "/"+p.Name) {
				return c.u.Skolem(rigidParamName(owner, p.Name), false, nil)
			}
		}
	}
	if v, ok := t.(types.RowVar); ok {
		for _, p := range params {
			if p.Name != "" && containsVarText(v.Name, "/"+p.Name) {
				// A row parameter carries its lacks-set through quantification:
				// the labels it must not hold are a fact about the declaration, not
				// about one use, so the rigid variable keeps them.
				return c.u.Skolem(rigidParamName(owner, p.Name), true, v.Lacks)
			}
		}
	}
	return c.rebuild(t, func(child types.Type) types.Type { return c.rigid(child, owner, params) })
}
func containsVarText(name, p string) bool { return len(name) >= len(p) && name[len(name)-len(p):] == p }

// inferParamKinds sets each declared type parameter's Row flag from its kind,
// which the declaration's body or its uses determine (design.md#protocols: a type
// parameter may be a row). A Quill `type` states a parameter's kind by how its
// constructors use it; a foreign type has no body, so its parameters' kinds come
// from the applications of its name in the file.
func (c *Checker) inferParamKinds(declarations []syntax.Decl) {
	var declared []*syntax.TypeDecl
	for _, d := range declarations {
		if td, ok := d.(*syntax.TypeDecl); ok {
			declared = append(declared, td)
		}
	}
	for changed := true; changed; {
		changed = false
		for _, td := range declared {
			params := c.typeParams[c.identities[td.Name]]
			rows := c.adtRowParams(td, params)
			for i := range params {
				if rows[params[i].Name] && !params[i].Row {
					params[i].Row = true
					changed = true
				}
			}
			c.typeParams[c.identities[td.Name]] = params
		}
	}
	foreignTypes := map[DeclarationID]bool{}
	for _, binding := range c.foreign {
		if binding.Kind == syntax.ForeignType {
			foreignTypes[c.identities[binding.Name]] = true
		}
	}
	if len(foreignTypes) == 0 {
		return
	}
	for _, d := range declarations {
		for _, t := range declarationTypes(d) {
			walkApplies(types.NormalizeRowVariables(t), func(app types.Apply) {
				id := constructorID(c.resolveConstructor(app.Con))
				if !foreignTypes[id] {
					return
				}
				params := c.typeParams[id]
				for i, arg := range app.Args {
					if i >= len(params) {
						break
					}
					if types.IsRow(arg) {
						params[i].Row = true
					}
				}
				c.typeParams[id] = params
			})
		}
	}
}

// adtRowParams names the parameters a Quill type's constructors use as rows: an
// Effect error slot or a record tail reads a bare name as a RowVar, so a RowVar
// bearing a parameter's name marks that parameter a row.
func (c *Checker) adtRowParams(d *syntax.TypeDecl, params []types.Param) map[string]bool {
	rows := map[string]bool{}
	for _, ctor := range d.Constructors {
		for _, field := range ctor.Fields {
			c.markRowParams(field.Type, params, rows)
		}
	}
	return rows
}

func (c *Checker) markRowParams(t types.Type, params []types.Param, rows map[string]bool) {
	if v, ok := t.(types.RowVar); ok {
		for _, p := range params {
			if p.Name != "" && containsVarText(v.Name, "/"+p.Name) {
				rows[p.Name] = true
			}
		}
		return
	}
	if app, ok := t.(types.Apply); ok {
		declared := c.typeParams[constructorID(c.resolveConstructor(app.Con))]
		for i, arg := range app.Args {
			if i < len(declared) && declared[i].Row {
				for _, param := range params {
					if isParameter(arg, param.Name) {
						rows[param.Name] = true
					}
				}
			}
		}
	}
	for _, child := range typeChildren(t) {
		c.markRowParams(child, params, rows)
	}
}

// walkApplies visits every Apply in t, including inside function and row types.
func walkApplies(t types.Type, visit func(types.Apply)) {
	for _, child := range typeChildren(t) {
		walkApplies(child, visit)
	}
	if x, ok := t.(types.Apply); ok {
		visit(x)
	}
}

// declarationTypes lists the types one declaration writes, for the foreign-type
// kind inference pass to scan.
func declarationTypes(d syntax.Decl) []types.Type {
	switch d := d.(type) {
	case *syntax.ValueDecl:
		if d.Type != nil {
			return []types.Type{d.Type}
		}
	case *syntax.RecDecl:
		if d.Type != nil {
			return []types.Type{d.Type}
		}
	case *syntax.MainDecl:
		return []types.Type{d.Type}
	case *syntax.TypeSig:
		return []types.Type{d.Type}
	case *syntax.ServiceDecl:
		return []types.Type{d.Type}
	case *syntax.AliasDecl:
		return []types.Type{d.Target}
	case *syntax.RefinedDecl:
		return []types.Type{d.Base}
	case *syntax.TypeDecl:
		var out []types.Type
		for _, ctor := range d.Constructors {
			for _, field := range ctor.Fields {
				out = append(out, field.Type)
			}
		}
		return out
	case *syntax.ForeignDecl:
		var out []types.Type
		for _, member := range d.Members {
			if member.Type != nil {
				out = append(out, member.Type)
			}
		}
		return out
	}
	return nil
}

// isBuiltinErrCall reports whether the callee resolves to the core err identity.
func (c *Checker) isBuiltinErrCall(fn syntax.Expr, local map[string]localBinding) bool {
	name, ok := fn.(*syntax.Name)
	if !ok {
		return false
	}
	if _, shadowed := local[name.Text]; shadowed {
		return false
	}
	return c.identities[name.Text] == coreErr
}

func (c *Checker) isBuiltinOKCall(fn syntax.Expr, local map[string]localBinding) bool {
	name, ok := fn.(*syntax.Name)
	if !ok {
		return false
	}
	if _, shadowed := local[name.Text]; shadowed {
		return false
	}
	return c.identities[name.Text] == coreOK
}

// isBuiltinExpectCall reports whether fn names the core expect. A local binding
// of the same name shadows it, as it does for ok and err.
func (c *Checker) isBuiltinExpectCall(fn syntax.Expr, local map[string]localBinding) bool {
	name, ok := fn.(*syntax.Name)
	if !ok {
		return false
	}
	if _, shadowed := local[name.Text]; shadowed {
		return false
	}
	return c.identities[name.Text] == coreExpect
}

// expectCall checks expect(c) (S25). The condition is a bool. The call's
// requirements are empty and its error row holds ExpectFailed, whose message is
// the condition's source text, so a failing test names the claim that broke.
func (c *Checker) expectCall(n *syntax.Call, local map[string]localBinding) Expr {
	if len(n.Arguments) != 1 {
		c.report(n.Span, "expect", "S25: expect takes one bool argument", nil, nil)
		return &Name{ExprInfo: ExprInfo{Span: n.Span, Type: c.freshType()}, Text: "expect"}
	}
	condition := n.Arguments[0]
	arg := c.infer(condition, local, nil)
	c.unify(condition.Info().Span, "expect", types.Bool, arg.Info().Type)
	info := func(t types.Type) ExprInfo { return ExprInfo{Span: n.Span, Type: t} }
	message := &Literal{ExprInfo: info(types.String), Value: "expect(" + c.sourceSlice(condition.Info().Span) + ") failed"}
	fn := &Name{ExprInfo: info(c.freshType()), Text: "expect", Declaration: coreExpect, Intrinsic: ExpectIntrinsic}
	failure := types.Case("ExpectFailed", types.Apply{Con: c.namedConstructor("ExpectFailed")}, c.freshRow())
	return &Call{ExprInfo: info(types.EffectOf(types.Record(c.freshRow()), failure, types.Unit)), Function: fn, Arguments: []Expr{arg, message}}
}

func intrinsicFor(id DeclarationID) Intrinsic {
	switch id {
	case coreOK:
		return OkIntrinsic
	case coreErr:
		return ErrIntrinsic
	case coreSync:
		return SyncIntrinsic
	case coreTrySync:
		return TrySyncIntrinsic
	case corePromise:
		return PromiseIntrinsic
	case coreTryPromise:
		return TryPromiseIntrinsic
	default:
		return NoIntrinsic
	}
}

// headName is the label a row case takes for its resolved type: its case label
// (types.CaseLabel), or a type variable's declared name (a signature's `f` in
// `(e | f)`). A type with neither, such as a record, a function or an inference
// variable with no written name, has the empty label, which no case label equals;
// err gives such a value a union (design.md#value-unions), not a label.
func headName(t types.Type) string {
	if label, ok := types.CaseLabel(t); ok {
		return label
	}
	if v, ok := t.(types.Var); ok {
		if separator := strings.LastIndexByte(v.Name, '/'); separator >= 0 {
			return v.Name[separator+1:]
		}
		return v.Name
	}
	return ""
}

// caseLabel names a row case for matching from its current value type. A variable
// case keeps its binding name while unresolved, then takes the type's name if
// unification resolves it to a constructor (design.md#one-row-variable-per-union).
func caseLabel(row types.RowCase) string {
	return headName(row.Value())
}

func findCase(row types.Type, label string) (types.Type, bool) {
	for {
		switch x := row.(type) {
		case types.RowCase:
			if caseLabel(x) == label {
				return x.Value(), true
			}
			row = x.Tail()
		case types.RowVar:
			return nil, false
		default:
			return nil, false
		}
	}
}

// validMatchScrutinee reports whether t is a matchable scrutinee type. The
// caller widens an inline refinement first (matchScrutineeType); this does not
// resolve again.
func (c *Checker) validMatchScrutinee(t types.Type) bool {
	if types.Equal(t, types.Bool) || primitiveMatchType(t) {
		return true
	}
	if _, isUnion := t.(types.UnionType); isUnion {
		return true
	}
	if _, isTuple := types.TupleElements(t); isTuple {
		return true
	}
	app, ok := t.(types.Apply)
	if !ok {
		return false
	}
	// An Array is matchable on its length rather than on a tag (S1), so it is a
	// scrutinee the exhaustiveness rule can decide.
	return c.adtNames[constructorID(app.Con)] || constructorID(app.Con) == CoreArrayDeclarationID
}

// matchScrutineeType is the type patterns and coverage see: the scrutinee read through
// its inline refinements and its qualifier variables, because a match arm meets a plain
// ADT, bool, or literal type (design.md#refinement-types). A qualifier variable is not
// solved until the end of the declaration, and its set never changes the shape under it.
// A named refinement stays: it is the type the arm meets.
func (c *Checker) matchScrutineeType(t types.Type) types.Type {
	t = c.u.Resolve(t)
	for {
		slotted, ok := t.(types.Slotted)
		if !ok {
			return t
		}
		if _, named := slotted.Outer().(types.Named); named {
			return t
		}
		t = slotted.Rest()
	}
}

func (c *Checker) makeUnion(names []string, cases []types.Type, tail types.Type) types.Type {
	row := tail
	for i := len(cases) - 1; i >= 0; i-- {
		row = types.Case(headName(cases[i]), cases[i], row)
	}
	for i := len(names) - 1; i >= 0; i-- {
		name := names[i]
		// A row label is the declared name (design.md#namespace-imports).
		row = types.Case(syntax.DeclaredName(name), types.Apply{Con: c.namedConstructor(name)}, row)
	}
	return row
}
func (c *Checker) inferLambda(lambda *syntax.Lambda, local map[string]localBinding, expected types.Type, parameterBounds map[int]decider.Interval) Expr {
	defer c.enterThunk()()
	if parameterBounds == nil {
		parameterBounds = c.lambdaBounds
	}
	if expected != nil {
		expected = c.u.Resolve(expected)
	}
	parameterTypes := make([]types.Type, len(lambda.Parameters))
	var bodyExpected types.Type
	if function, ok := c.u.Resolve(expected).(types.Func); ok && len(function.Parameters()) == len(lambda.Parameters) {
		copy(parameterTypes, function.Parameters())
		bodyExpected = function.Result()
	} else {
		for i, p := range lambda.Parameters {
			parameterTypes[i] = p.Type
		}
	}
	for i, p := range lambda.Parameters {
		if p.Unit {
			c.unify(p.Span, "lambda parameter", types.Unit, parameterTypes[i])
		}
	}
	child := copyEnv(local)
	priorBounds := c.bounds
	c.bounds = copyBounds(priorBounds)
	names := make([]string, len(lambda.Parameters))
	for i, p := range lambda.Parameters {
		c.bindLocal(child, p.Name, parameterTypes[i])
		binding := child[p.Name]
		if interval, ok := c.intervalForType(parameterTypes[i]); ok {
			c.bounds[decider.Key{ID: binding.id}] = interval
		}
		if interval, ok := parameterBounds[i]; ok {
			c.bounds[decider.Key{ID: binding.id}] = interval
		}
		names[i] = p.Name
	}
	c.recordLambdaParameters(lambda, child, names)
	c.tagParameterProofs(child, names)
	// The body is checked against the tagged result, so its proofs name the lambda's
	// bindings. The lambda's own type keeps the declared spelling (declaredResult).
	declaredResult := bodyExpected
	if bodyExpected != nil {
		bodyExpected = tagResultNames(bodyExpected, child, names)
	}
	// Hold the body to a declared result fact (design.md#result-facts): a `bool where
	// b -> b => P` result checks every tail path by implication, not by
	// unification.
	rf := c.resultFactOf(bodyExpected)
	if rf != nil {
		rf.name = c.currentBindingName
		rf.lambda = lambda
		_, rf.assumed = c.returnedByAssumption(lambda)
		if function, ok := c.u.Resolve(expected).(types.Func); ok {
			rf.params = function.ParameterNames()
		}
		bodyExpected = widenEffectResultRefinement(bodyExpected)
	}
	savedFact := c.resultFact
	savedTail := c.resultFactTail
	c.resultFact = rf
	c.resultFactTail = rf != nil
	// A function's own `requires` is a fact inside its body: the caller
	// guaranteed it, so the body may rely on it (design.md#preconditions).
	savedKnown := c.knownFacts
	c.knownFacts = append(append([]fact(nil), c.knownFacts...), c.refinedParameterFacts(names, parameterTypes, child)...)
	var requires types.PredicateExpr
	if function, ok := c.u.Resolve(expected).(types.Func); ok {
		if precondition := function.Precondition(); precondition != nil {
			requires = c.checkPredicateDemands(precondition.Predicate, precondition.Params, child, lambda.Info().Span)
			// The body may rely on the demand as a caller's discharge reads it: a protocol
			// fact whose implementation the parameter types select is its body here too.
			known, _ := c.expandProtocolFacts(precondition.Predicate, factScopeOf(precondition.Params, function.Parameters(), nil))
			assumed := fact{atom: c.predicateSyntax(known, precondition.Params, child)}
			c.knownFacts = append(append([]fact(nil), c.knownFacts...), assumed)
		}
		if rf != nil && c.proofResult(rf.expected) {
			c.checkPredicateDemands(rf.predicate, rf.params, child, lambda.Info().Span)
		}
		for _, parameterType := range parameterTypes {
			proof, proofBase, ok := types.WhereOuter(c.u.Resolve(parameterType))
			if ok && types.Equal(proofBase, types.Unit) {
				atom := c.predicateSyntax(proof.Predicate, function.ParameterNames(), child)
				c.knownFacts = append(c.knownFacts, fact{atom: atom})
			}
		}
	}
	savedLambdaBounds := c.lambdaBounds
	c.lambdaBounds = nil
	savedFactTail := c.factTail
	c.factTail = nil
	body := c.infer(lambda.Body, child, bodyExpected)
	c.factTail = savedFactTail
	c.lambdaBounds = savedLambdaBounds
	if rf != nil {
		switch lambda.Body.(type) {
		case *syntax.DoExpr, *syntax.IfExpr, *syntax.LetExpr, *syntax.MatchExpr:
			// enforced on each tail path during inference
		default:
			c.checkResultFactTail(lambda.Body, body.Info().Type, child)
		}
	}
	c.knownFacts = savedKnown
	c.resultFact = savedFact
	c.resultFactTail = savedTail
	c.bounds = priorBounds
	// A lambda body meets its declared result here (design.md#refined-types-are-nominal): a refined body
	// widens to a base result, and any other value meets a refined result
	// only through R.check. On either verdict the node's result is the
	// declared one, so the binding's own flow reports nothing twice.
	resultType := body.Info().Type
	if bodyExpected != nil {
		if _, unknown := c.u.Head(bodyExpected).(types.Var); !unknown {
			if rf == nil {
				c.flow(lambda.Body.Info().Span, "result", bodyExpected, body.Info().Type, lambda.Body)
			} else if _, _, _, isEffect := types.EffectParts(c.u.Resolve(declaredResult)); isEffect {
				c.flow(lambda.Body.Info().Span, "result", bodyExpected, body.Info().Type, lambda.Body)
			}
			resultType = c.u.Resolve(declaredResult)
		}
	}
	result := types.NamedFunction(parameterTypes, names, resultType)
	if expected != nil {
		function, ok := c.u.Resolve(expected).(types.Func)
		if ok && function.Precondition() != nil {
			demand := function.Precondition()
			result = result.WithPrecondition(demand.Params, demand.Predicate)
		}
	}
	return &Lambda{ExprInfo: ExprInfo{Span: lambda.Info().Span, Type: result}, Parameters: names, Body: body, Requires: requires}
}

func (c *Checker) isCoreProofName(name *syntax.Name, local map[string]localBinding) bool {
	if _, shadowed := local[name.Text]; shadowed {
		return false
	}
	return c.identities[name.Text] == coreProof
}

func (c *Checker) inferProof(name *syntax.Name, local map[string]localBinding, expected types.Type) Expr {
	info := func(t types.Type) ExprInfo { return ExprInfo{Span: name.Span, Type: t} }
	if expected != nil {
		proof, proofBase, ok := types.WhereOuter(c.u.Resolve(expected))
		if !ok || !types.Equal(proofBase, types.Unit) {
			c.report(name.Span, name.Text, "this proof must establish an expected Proof type", nil, nil)
			return &Literal{ExprInfo: info(types.Unit), Value: ""}
		}
		tail := c.factTail
		if tail == nil {
			tail = name
		}
		c.unfoldNote = ""
		if !c.inlineFactKnownAt(proof, proofBase, local, tail) {
			c.report(name.Span, name.Text, "this proof must establish "+types.PredicateString(proof.Predicate, nil)+c.ownerNote(proof.Predicate)+c.takeUnfoldNote(), nil, nil)
		}
		return &Literal{ExprInfo: info(types.Qualify(proofBase, proof)), Value: ""}
	}
	c.report(name.Span, name.Text, "this proof must establish an expected Proof type", nil, nil)
	return &Literal{ExprInfo: info(types.Unit), Value: ""}
}

func (c *Checker) inlineFactKnownAt(inline types.Where, inlineBase types.Type, local map[string]localBinding, tail syntax.Expr) bool {
	predicate, ok := inlineFactPred(inline, inlineBase)
	if !ok {
		return false
	}
	args := make(map[string]syntax.Expr, len(local))
	for name, binding := range local {
		node := &syntax.Name{Text: name}
		c.bindings[node] = binding.id
		args[name] = node
	}
	c.bindTaggedNames(predicate, args)
	fact := predicateToSyntax(predicate, args)
	return c.entails(fact, c.knownFactsAt(tail))
}

func (c *Checker) inferOKExpected(call *syntax.Call, local map[string]localBinding, expected types.Type) (Expr, bool) {
	_, _, expectedValue, isEffect := types.EffectParts(c.u.Resolve(expected))
	if !isEffect {
		return nil, false
	}
	functionValue := c.infer(call.Function, local, nil)
	function, ok := c.u.Resolve(functionValue.Info().Type).(types.Func)
	if !ok || len(function.Parameters()) != 1 {
		return nil, false
	}
	_, _, functionResultValue, resultIsEffect := types.EffectParts(c.u.Resolve(function.Result()))
	if !resultIsEffect {
		return nil, false
	}
	c.unify(call.Info().Span, "result", expectedValue, functionResultValue)
	argument := c.infer(call.Arguments[0], local, function.Parameters()[0])
	c.flow(call.Arguments[0].Info().Span, "call", function.Parameters()[0], argument.Info().Type, call.Arguments[0])
	return &Call{ExprInfo: ExprInfo{Span: call.Info().Span, Type: c.u.Resolve(function.Result())}, Function: functionValue, Arguments: []Expr{argument}}, true
}

// inferOverlayUpdate checks `{ ...base, ...overlay }` (design.md#record-update). The
// overlay's fields replace the base's, so the base must hold every one of them: the
// base is unified with the same row a literal update of those fields demands. The
// result is a let that binds the overlay once and an Update that reads each field from it.
func (c *Checker) inferOverlayUpdate(n *syntax.RecordExpr, base Expr, local map[string]localBinding, info func(types.Type) ExprInfo) Expr {
	overlay := c.infer(n.Overlay, local, nil)
	overlayType := c.u.Resolve(c.expandAliases(c.u.Resolve(overlay.Info().Type)))
	entries := coreRecordEntries(overlayType)
	if len(entries) == 0 {
		c.report(n.Overlay.Info().Span, "record update", "record update: the second spread must be a record with fields", nil, nil)
		return &Record{ExprInfo: info(c.freshType())}
	}
	slices.SortFunc(entries, func(a, b types.Entry) int { return strings.Compare(a.Label, b.Label) })
	labels := make([]string, len(entries))
	for i, entry := range entries {
		labels[i] = entry.Label
	}
	tail := c.freshRow()
	tail.Lacks = labels
	inputRow := types.Type(tail)
	for _, label := range labels {
		inputRow = types.Member(label, c.freshType(), inputRow)
	}
	c.unify(n.Span, "record update", base.Info().Type, types.Record(inputRow))
	name := fmt.Sprintf("$overlay%d", n.Span.Start.Offset)
	bound := &Name{ExprInfo: ExprInfo{Span: n.Overlay.Info().Span, Type: overlayType}, Text: name}
	fields := make([]RecordField, len(entries))
	output := types.Type(tail)
	for i, entry := range entries {
		fields[i] = RecordField{Label: entry.Label, Value: &Select{ExprInfo: ExprInfo{Span: n.Overlay.Info().Span, Type: entry.Type}, Value: bound, Field: entry.Label}}
		output = types.Member(entry.Label, entry.Type, output)
	}
	update := &Update{ExprInfo: info(types.Record(output)), Base: base, Fields: fields}
	return &Let{ExprInfo: update.ExprInfo, Bindings: []LetBinding{{Name: name, Value: overlay}}, Body: update}
}

// inferNamedUpdate checks `{ ...p, f: e }` and `{ ...p, ...q }` where p has a named
// record type T (design.md#record-update). T's one constructor builds the result: the
// base is read at one instantiation of T, the result is T at a second, fresh one, and
// a field that is not updated is read from the base, so it ties the two instantiations
// together at that field's type. It answers false when the base is not a named type,
// and the structural rules take over.
func (c *Checker) inferNamedUpdate(n *syntax.RecordExpr, base Expr, local map[string]localBinding, info func(types.Type) ExprInfo) (Expr, bool) {
	app, ok := c.u.Head(base.Info().Type).(types.Apply)
	if !ok {
		return nil, false
	}
	constructors := c.constructorsOf(constructorID(app.Con))
	if len(constructors) == 0 {
		return nil, false
	}
	failed := func() (Expr, bool) { return &Record{ExprInfo: info(c.freshType())}, true }
	if len(constructors) > 1 {
		c.report(n.Span, "record update", fmt.Sprintf("record update: %s has %d constructors, and only a type with one constructor has fields to update", types.Print(c.u.Resolve(base.Info().Type)), len(constructors)), nil, nil)
		return failed()
	}
	con := constructors[0]
	if c.refuseOpaque(n.Span, con) {
		return failed()
	}
	resultOf := func(t types.Type) types.Type {
		if f, ok := t.(types.Func); ok {
			return f.Result()
		}
		return t
	}
	oldType, oldFields := c.instantiateConstructor(con)
	newType, newFields := c.instantiateConstructor(con)
	c.unify(n.Span, "record update", resultOf(oldType), base.Info().Type)

	baseName := fmt.Sprintf("$base%d", n.Span.Start.Offset)
	bound := &Name{ExprInfo: ExprInfo{Span: n.Base.Info().Span, Type: base.Info().Type}, Text: baseName}
	values := map[string]Expr{}
	bindings := []LetBinding{{Name: baseName, Value: base}}
	known := func(label string, span syntax.Span) bool {
		if _, declared := newFields[label]; !declared {
			c.report(span, label, fmt.Sprintf("record update: %s has no field %s", types.Print(c.u.Resolve(base.Info().Type)), label), nil, nil)
			return false
		}
		return true
	}
	if n.Overlay != nil {
		overlay := c.infer(n.Overlay, local, nil)
		overlayType := c.u.Resolve(c.expandAliases(c.u.Resolve(overlay.Info().Type)))
		var entries []types.Entry
		if view, named := c.singleConstructorRecord(types.Record(types.RowEmpty{}), overlayType); named {
			entries = coreRecordEntries(view)
		} else {
			entries = coreRecordEntries(overlayType)
		}
		if len(entries) == 0 {
			c.report(n.Overlay.Info().Span, "record update", "record update: the second spread must be a record with fields", nil, nil)
			return failed()
		}
		overlayName := fmt.Sprintf("$overlay%d", n.Span.Start.Offset)
		overlayBound := &Name{ExprInfo: ExprInfo{Span: n.Overlay.Info().Span, Type: overlayType}, Text: overlayName}
		bindings = append(bindings, LetBinding{Name: overlayName, Value: overlay})
		for _, entry := range entries {
			if !known(entry.Label, n.Overlay.Info().Span) {
				continue
			}
			c.flow(n.Overlay.Info().Span, entry.Label, newFields[entry.Label], entry.Type, n.Overlay)
			values[entry.Label] = &Select{ExprInfo: ExprInfo{Span: n.Overlay.Info().Span, Type: entry.Type}, Value: overlayBound, Field: entry.Label}
		}
	}
	for _, field := range n.Fields {
		if _, twice := values[field.Name]; twice {
			c.report(field.Span, field.Name, "S12: duplicate record field", nil, nil)
			continue
		}
		if !known(field.Name, field.Span) {
			c.infer(field.Value, local, nil)
			continue
		}
		value := c.infer(field.Value, local, newFields[field.Name])
		c.flow(field.Span, field.Name, newFields[field.Name], value.Info().Type, field.Value)
		values[field.Name] = value
	}
	ordered := make([]RecordField, 0, len(con.order))
	for _, label := range con.order {
		value, updated := values[label]
		if !updated {
			c.unify(n.Span, label, newFields[label], oldFields[label])
			value = &Select{ExprInfo: ExprInfo{Span: n.Base.Info().Span, Type: oldFields[label]}, Value: bound, Field: label}
		}
		ordered = append(ordered, RecordField{Label: label, Value: value})
	}
	build := &Construct{ExprInfo: info(resultOf(newType)), Constructor: c.constructorName(con), Fields: ordered, Representation: con.repr}
	return &Let{ExprInfo: build.ExprInfo, Bindings: bindings, Body: build}, true
}

// constructorName is a constructor's declared name, which is its tag at run time,
// whichever name the file binds it under.
func (c *Checker) constructorName(con constructor) string {
	for name, candidate := range c.constructors {
		if candidate.parent == con.parent && candidate.ordinal == con.ordinal {
			return syntax.DeclaredName(name)
		}
	}
	return ""
}

func (c *Checker) inferLet(expression *syntax.LetExpr, local map[string]localBinding, expected types.Type) Expr {
	child := copyEnv(local)
	savedKnown := c.knownFacts
	bindings := make([]LetBinding, 0, len(expression.Bindings))
	seen := map[string]bool{}
	for _, binding := range expression.Bindings {
		if seen[binding.Name] {
			c.report(binding.Span, binding.Name, "duplicate local let binding", nil, nil)
		}
		seen[binding.Name] = true
		value := c.infer(binding.Value, child, nil)
		bindings = append(bindings, LetBinding{Name: binding.Name, Value: value})
		c.bindLocalValue(child, binding.Name, binding.Value, value.Info().Type)
		c.addProofResultFact(value.Info().Type, binding.Value, value)
		if c.addReturnedResultFact(value.Info().Type, binding.Value, binding.Name, child) {
			c.widenResultBinding(binding.Name, child)
		}
		c.addLetEquation(binding.Name, binding.Value, child[binding.Name], value.Info().Type)
	}
	body := c.infer(expression.Body, child, expected)
	if c.resultFact != nil && c.resultFactTail && !resultTailChecksItself(expression.Body) {
		c.checkResultFactTail(expression.Body, body.Info().Type, child)
	}
	c.knownFacts = savedKnown
	return &Let{ExprInfo: ExprInfo{Span: expression.Info().Span, Type: body.Info().Type}, Bindings: bindings, Body: body}
}

// addLetEquation makes `name == value` known in the let body when the value is
// pure: its type is not an Effect and equals itself (equalsItself), and every call in it is pure. The name keeps
// its binding identity, so the decider reads the equation as a definition of
// that binding (design.md#let-equations). An effectful value adds nothing.
func (c *Checker) addLetEquation(name string, source syntax.Expr, local localBinding, valueType types.Type) {
	// The name equals its value only where the value equals itself under the
	// emitted ==: not a float scalar, whose === is false for NaN.
	if !c.pureType(valueType) || isProofResult(valueType) || !c.equalsItself(valueType) {
		return
	}
	pure := true
	walkSyntaxUntil(source, func(node syntax.Expr) bool {
		if call, ok := node.(*syntax.Call); ok && !c.pureCall(call) {
			pure = false
		}
		return !pure
	})
	if !pure {
		return
	}
	ref := &syntax.Name{Text: name, Kind: syntax.LowerName}
	c.bindings[ref] = local.id
	equation := &syntax.Binary{Operator: syntax.Equal, Left: ref, Right: source, Identity: true}
	c.knownFacts = append(append([]fact(nil), c.knownFacts...), fact{atom: equation})
}

// pureType reports whether t, after every arrow, is not an Effect.
func (c *Checker) pureType(t types.Type) bool {
	for {
		function, ok := c.u.Resolve(t).(types.Func)
		if !ok {
			break
		}
		t = function.Result()
	}
	_, _, _, effectful := types.EffectParts(c.u.Resolve(t))
	return !effectful
}

// isProofResult reports whether t, after every arrow, is a Proof: unit refined
// by a predicate.
func isProofResult(t types.Type) bool {
	for {
		function, ok := t.(types.Func)
		if !ok {
			break
		}
		t = function.Result()
	}
	_, inlineBase, ok := types.WhereOuter(t)
	return ok && types.Equal(inlineBase, types.Unit)
}

func (c *Checker) inferIf(expression *syntax.IfExpr, local map[string]localBinding, expected types.Type) Expr {
	condition := c.infer(expression.Condition, local, nil)
	c.flow(expression.Condition.Info().Span, "if condition", types.Bool, condition.Info().Type, expression.Condition)
	priorFacts := c.branchFacts
	priorBounds := c.bounds
	priorKnown := c.knownFacts
	c.branchFacts = withBranchFact(priorFacts, expression.Condition, true)
	c.bounds = copyBounds(priorBounds)
	c.narrowBranch(expression.Condition, true)
	c.knownFacts = c.introduceImplication(expression.Condition, local, priorKnown)
	thenBranch := c.infer(expression.Then, local, expected)
	thenSide := c.siblingHere(expression.Then.Info().Span, expression.Then)
	// Compounds (do/if/let/match) check their own tails while inferred; reporting
	// again at the branch span duplicates the leaf diagnostic (and points at the
	// enclosing else/then rather than the failing return).
	if c.resultFact != nil && c.resultFactTail && !resultTailChecksItself(expression.Then) {
		c.checkResultFactTail(expression.Then, thenBranch.Info().Type, local)
	}
	c.branchFacts = withBranchFact(priorFacts, expression.Condition, false)
	c.bounds = copyBounds(priorBounds)
	c.narrowBranch(expression.Condition, false)
	c.knownFacts = priorKnown
	elseBranch := c.infer(expression.Else, local, expected)
	elseSide := c.siblingHere(expression.Else.Info().Span, expression.Else)
	if c.resultFact != nil && c.resultFactTail && !resultTailChecksItself(expression.Else) {
		c.checkResultFactTail(expression.Else, elseBranch.Info().Type, local)
	}
	c.bounds = priorBounds
	c.branchFacts = priorFacts
	c.knownFacts = priorKnown
	joined := c.joinBranches(expression.Span, "if branches", thenBranch.Info().Type, elseBranch.Info().Type, [2]sibling{thenSide, elseSide})
	joined = c.carryHost(joined, thenBranch, elseBranch)
	return &If{ExprInfo: ExprInfo{Span: expression.Span, Type: joined}, Condition: condition, Then: thenBranch, Else: elseBranch}
}

// inferRightOperand infers the right operand of a binary operator. `and` and
// `or` short-circuit, so the right operand runs only where the left is true (`and`)
// or false (`or`): it is checked under that fact, as an `if` branch is, and a call
// there meets its `requires` from the conjuncts to its left (design.md#narrowing).
func (c *Checker) inferRightOperand(n *syntax.Binary, local map[string]localBinding) Expr {
	if n.Operator != syntax.And && n.Operator != syntax.Or {
		return c.infer(n.Right, local, nil)
	}
	truth := n.Operator == syntax.And
	priorFacts, priorBounds := c.branchFacts, c.bounds
	c.branchFacts = withBranchFact(priorFacts, n.Left, truth)
	c.bounds = copyBounds(priorBounds)
	c.narrowBranch(n.Left, truth)
	right := c.infer(n.Right, local, nil)
	c.branchFacts, c.bounds = priorFacts, priorBounds
	return right
}

func resultTailChecksItself(expression syntax.Expr) bool {
	switch expression.(type) {
	case *syntax.IfExpr, *syntax.LetExpr, *syntax.MatchExpr, *syntax.DoExpr:
		return true
	default:
		return false
	}
}

func (c *Checker) infer(x syntax.Expr, local map[string]localBinding, expected types.Type) Expr {
	e := c.inferNode(x, local, expected)
	if call, ok := x.(*syntax.Call); ok && e != nil {
		// Record the inferred type before a requires-clause Effect<…, bool> is
		// read as bool: purity must still see the Effect (design.md#refinement-decider).
		c.callTypes[call] = e.Info().Type
		if c.readingPredicate {
			if _, _, value, effect := types.EffectParts(c.u.Head(e.Info().Type)); effect && c.u.Head(value) == types.Bool {
				e.Info().Type = types.Bool
			}
		}
		c.addDirectResultFact(call, e, local)
	}
	return e
}

func (c *Checker) inferNode(x syntax.Expr, local map[string]localBinding, expected types.Type) Expr {
	if expected != nil {
		expected = c.u.Head(expected)
	}
	if c.proofResult(expected) {
		if name, ok := x.(*syntax.Name); ok && c.isCoreProofName(name, local) {
			return c.inferProof(name, local, expected)
		}
	}
	info := func(t types.Type) ExprInfo { return ExprInfo{Span: x.Info().Span, Type: t} }
	switch n := x.(type) {
	case *syntax.Literal:
		if n.Kind == syntax.IntLit && !intLiteralInSafeRange(n.Value) {
			c.report(n.Info().Span, n.Value, "int literal out of safe range: "+n.Value, nil, nil)
		}
		return &Literal{ExprInfo: info(n.Type), Value: n.Value}
	case *syntax.Name:
		if n.Kind == syntax.UpperName {
			if con, ok := c.constructors[n.Text]; ok {
				if c.refuseOpaque(n.Span, con) {
					return &Name{ExprInfo: info(c.freshType()), Text: n.Text}
				}
				typ, _ := c.instantiateConstructor(con)
				return &Name{ExprInfo: info(typ), Text: syntax.DeclaredName(n.Text), Declaration: c.identities[n.Text], Representation: con.repr}
			}
		}
		if b, ok := local[n.Text]; ok {
			c.bindings[n] = b.id
			// Each use of a local opens the Effects it produces (design.md#effect-rows-open-at-each-use).
			return &Name{ExprInfo: info(c.u.OpenPositiveEffects(b.typ)), Text: n.Text}
		}
		c.requireEntryForm(n)
		declaration := c.identities[n.Text]
		if declaration == coreProof {
			c.report(n.Span, n.Text, "this proof must establish an expected Proof type", nil, nil)
			return &Literal{ExprInfo: info(types.Unit), Value: ""}
		}
		if declaration == coreErr {
			c.report(n.Span, n.Text, "err-as-a-value: err can only be called directly as err(error)", nil, nil)
			return &Name{ExprInfo: info(c.freshType()), Text: n.Text}
		}
		if declaration == coreExpect {
			c.report(n.Span, n.Text, "expect-as-a-value: expect can only be called directly as expect(condition)", nil, nil)
			return &Name{ExprInfo: info(c.freshType()), Text: n.Text}
		}
		if t, ok := c.env[n.Text]; ok {
			if scheme, exists := c.schemes[n.Text]; exists && !c.open[n.Text] && !c.monomorphic[n.Text] {
				instance := c.u.InstantiateQualified(scheme)
				instance.Predicates = withoutDistinct(instance.Predicates)
				c.activePredicates = append(c.activePredicates, instance.Predicates...)
				return &Name{ExprInfo: ExprInfo{Span: n.Span, Type: instance.Type, Predicates: instance.Predicates}, Text: n.Text, Declaration: declaration, Intrinsic: intrinsicFor(declaration)}
			}
			if _, isCon := c.constructors[n.Text]; !isCon {
				if c.monomorphic[n.Text] || c.open[n.Text] {
					// No quantifier: the variables are shared, the Effects it produces still open.
					t = c.u.OpenPositiveEffects(t)
				} else {
					t = c.u.Instantiate(t)
				}
			}
			return &Name{ExprInfo: info(t), Text: n.Text, Declaration: declaration, Intrinsic: intrinsicFor(declaration)}
		}
		if name, ok := c.inferFactName(n, info); ok {
			return name
		}
		if service, declared := c.services[n.Text]; declared {
			surface := c.declaredSurface(n.Text, service)
			read := types.EffectOf(types.Record(types.Member(n.Text, surface, types.RowEmpty{})), types.RowEmpty{}, surface)
			return &Name{ExprInfo: info(c.u.OpenPositiveEffects(read)), Text: n.Text, ServiceRead: n.Text}
		}
		c.report(n.Span, n.Text, c.unboundMessage(n.Text, "unbound name "+n.Text, c.valueNamesInScope(local)), nil, nil)
		return &Name{ExprInfo: info(c.freshType()), Text: n.Text}
	case *syntax.Lambda:
		return c.inferLambda(n, local, expected, nil)
	case *syntax.Call:
		if !c.readingPredicate {
			if body, isPredicate := c.expandPredicateValue(n, local); isPredicate {
				return c.inferExpandedPredicate(n, body, local, expected)
			}
		}
		if c.isAssumeCall(n, local) {
			return c.inferAssumeCall(n, local, info)
		}
		if expected != nil && c.isBuiltinOKCall(n.Function, local) && len(n.Arguments) == 1 {
			if result, ok := c.inferOKExpected(n, local, expected); ok {
				return result
			}
		}
		if c.isBuiltinExpectCall(n.Function, local) {
			return c.expectCall(n, local)
		}
		if c.isBuiltinErrCall(n.Function, local) && len(n.Arguments) == 1 {
			arg := c.infer(n.Arguments[0], local, nil)
			argType := c.u.Resolve(arg.Info().Type)
			// A union value raises the row it is a case of; any other value is one case.
			var failures types.Type
			if union, isUnion := argType.(types.UnionType); isUnion {
				failures = union.Row()
			} else if variable, isVar := argType.(types.Var); isVar && !c.u.IsRigid(variable) {
				// An argument of unknown type is a value of some case whose label is
				// not known yet: make it a union over an open row with no cases, so
				// the caller's tag lands in that row (design.md#value-unions).
				row := c.freshRow()
				union, _ := c.union(n.Span, "err", row)
				c.unify(n.Span, "err", variable, union)
				failures = row
			} else {
				// A declared type variable is a case under its written name; a value with
				// no run-time test (a record, a function) is refused by Distinct.
				label := unionLabel(argType)
				if v, isVar := argType.(types.Var); isVar {
					label = headName(v)
				}
				one, _ := c.union(n.Span, "err", types.Case(label, argType, c.freshRow()))
				failures = one.Row()
			}
			fn := &Name{ExprInfo: info(c.freshType()), Text: "err", Declaration: coreErr, Intrinsic: ErrIntrinsic}
			return &Call{ExprInfo: info(types.EffectOf(types.Record(c.freshRow()), failures, c.freshType())), Function: fn, Arguments: []Expr{arg}}
		}
		args := make([]Expr, len(n.Arguments))
		var fn Expr
		if lambda, isLambda := n.Function.(*syntax.Lambda); isLambda && len(lambda.Parameters) == len(n.Arguments) {
			// An applied lambda types each parameter by its argument, as `let` types
			// its binding, so the body is checked against the arguments' own types.
			result := expected
			if result == nil {
				result = c.freshType()
			}
			parameterTypes := make([]types.Type, len(n.Arguments))
			names := make([]string, len(n.Arguments))
			for i, argument := range n.Arguments {
				args[i] = c.infer(argument, local, nil)
				parameterTypes[i] = args[i].Info().Type
				names[i] = lambda.Parameters[i].Name
			}
			fn = c.inferLambda(lambda, local, types.NamedFunction(parameterTypes, names, result), nil)
		} else {
			fn = c.infer(n.Function, local, nil)
		}
		lambdaArgs := make([]*syntax.Lambda, len(n.Arguments))
		for i, arg := range n.Arguments {
			lambdaArgs[i], _ = arg.(*syntax.Lambda)
		}
		function, knownFunction := c.u.Head(fn.Info().Type).(types.Func)
		if !knownFunction {
			// The callee is not yet known to be a function: give it the shape of
			// this call so one path below checks the arity and every argument.
			shape := make([]types.Type, len(n.Arguments))
			for i := range shape {
				shape[i] = c.freshType()
			}
			function = types.Function(shape, c.freshType())
			c.unify(n.Info().Span, "call", fn.Info().Type, function)
		}
		parameters := function.Parameters()
		if len(parameters) != len(n.Arguments) {
			if len(n.Arguments) < len(parameters) {
				index := len(n.Arguments)
				names := function.ParameterNames()
				label := fmt.Sprintf("%d", index+1)
				if index < len(names) && names[index] != "" {
					label = names[index]
				}
				c.report(n.Info().Span, "call", "missing argument "+label, nil, nil)
			} else {
				c.report(n.Arguments[len(parameters)].Info().Span, "call", fmt.Sprintf("extra argument %d", len(parameters)+1), nil, nil)
			}
			for i, arg := range n.Arguments {
				args[i] = c.infer(arg, local, nil)
			}
			return &Call{ExprInfo: info(c.u.Resolve(function.Result())), Function: fn, Arguments: args}
		}
		entry := c.entryFormOf(n.Function, local)
		// Argument k stands for parameter k in every later parameter's type and in
		// the result (design.md#lemmas). One predicate per argument serves both.
		// An argument's predicate is read only once the argument is inferred:
		// pureTerm types a call it has not seen as a call outside any body, which
		// would resolve the argument's local names as globals. An argument still
		// uninferred when a later parameter needs it is a lambda, which has no
		// predicate of its own and stands for a fresh name.
		names := function.ParameterNames()
		predicates := make([]types.PredicateExpr, len(n.Arguments))
		predicateOf := func(i int) types.PredicateExpr {
			if predicates[i] == nil {
				if args[i] == nil {
					c.bindingSeq++
					predicates[i] = types.PredName{Name: c.sourceSlice(n.Arguments[i].Info().Span), ID: c.bindingSeq}
				} else {
					predicates[i] = c.argumentPredicate(n.Arguments[i], local)
				}
			}
			return predicates[i]
		}
		parameters = slices.Clone(parameters)
		substituteEarlier := func(i int) {
			if i == 0 || i >= len(parameters) {
				return
			}
			earlier := make([]types.PredicateExpr, i)
			for k := range earlier {
				earlier[k] = predicateOf(k)
			}
			parameters[i] = c.substituteArguments(parameters[i], names[:min(i, len(names))], earlier)
		}
		// Infer non-lambda arguments first. Their types can determine callback
		// parameter types, which lets field access in a lambda see its record.
		checkArgument := func(i int, arg syntax.Expr, av Expr, inferStart int) {
			args[i] = av
			// A call has enough context to say which parameter a literal's rejected
			// part was destined for.
			defer func() {
				parameter := fmt.Sprintf("argument %d", i+1)
				if names := function.ParameterNames(); i < len(names) && names[i] != "" {
					parameter = names[i]
				}
				for d := inferStart; d < len(c.diagnostics); d++ {
					if c.diagnostics[d].Part {
						c.diagnostics[d].Message += fmt.Sprintf(" (%s expects %s for %s)", c.callName(n.Function), types.PrintHoles(c.u.Resolve(parameters[i])), parameter)
						c.diagnostics[d].Part = false
					}
				}
			}()
			diagnosticStart := len(c.diagnostics)
			if !c.flow(arg.Info().Span, "call", parameters[i], av.Info().Type, arg) {
				// A call has enough context to say which parameter rejected this
				// argument. Keep flow's type rules, but replace its generic mismatch.
				calleeName := c.callName(n.Function)
				parameter := fmt.Sprintf("argument %d", i+1)
				if names := function.ParameterNames(); i < len(names) && names[i] != "" {
					parameter = names[i]
				}
				argument := c.sourceSlice(arg.Info().Span)
				if argument == "" {
					argument = "this value"
				}
				sentence := fmt.Sprintf("%s expects %s for %s, but %s has type %s", calleeName,
					types.PrintHoles(c.u.Resolve(parameters[i])), parameter, argument,
					types.PrintHoles(c.u.Resolve(av.Info().Type)))
				c.rewriteMismatch(diagnosticStart, arg.Info().Span, sentence)
			}
		}
		for i, arg := range n.Arguments {
			if lambdaArgs[i] != nil {
				continue
			}
			inferStart := len(c.diagnostics)
			substituteEarlier(i)
			if args[i] == nil {
				args[i] = c.infer(arg, local, parameters[i])
			}
			checkArgument(i, arg, args[i], inferStart)
		}
		for i, arg := range n.Arguments {
			if lambdaArgs[i] == nil {
				continue
			}
			var callbackBounds map[int]decider.Interval
			if i == 2 && c.isSeqFoldSyntax(n.Function) && len(n.Arguments) == 3 {
				if bounds, ok := c.closedRangeBounds(n.Arguments[0]); ok {
					if callback := lambdaArgs[i]; callback != nil && len(callback.Parameters) == 2 {
						callbackBounds = map[int]decider.Interval{1: bounds}
					}
				}
			}
			inferStart := len(c.diagnostics)
			substituteEarlier(i)
			expectedArg := parameters[i]
			c.pendingEntry = entry
			if i == 2 && c.isSeqFoldSyntax(n.Function) && len(n.Arguments) == 3 {
				previous := c.lambdaBounds
				c.lambdaBounds = callbackBounds
				args[i] = c.infer(arg, local, expectedArg)
				c.lambdaBounds = previous
			} else {
				args[i] = c.infer(arg, local, expectedArg)
			}
			c.pendingEntry = noEntry
			checkArgument(i, arg, args[i], inferStart)
		}
		if function.Precondition() != nil {
			// The demand is checked after the body, so it keeps the whole type now.
			c.deferDemand(demandSite{Span: n.Span, Callee: c.preconditionCalleeName(n.Function), Arguments: n.Arguments, Parameters: parameters, Constraints: fn.Info().Predicates},
				c.u.Resolve(function).(types.Func).Precondition(), local)
		} else if c.recursiveCall(n.Function, local) {
			c.deferDemand(demandSite{Span: n.Span, Callee: c.currentBindingName, Arguments: n.Arguments, Parameters: parameters, Constraints: fn.Info().Predicates},
				c.recursiveDemand, local)
		}
		// Arguments determine protocol outputs before a caller reads fields or
		// applies another operator to this result.
		c.improveKnownInstances(c.activePredicates)
		for i := range predicates {
			predicateOf(i)
		}
		checked := &Call{ExprInfo: info(c.substituteArguments(c.u.Resolve(function.Result()), names, predicates)), Function: fn, Arguments: args}
		c.recordRecursiveCall(n, checked)
		return checked
	case *syntax.Construct:
		name, ok := n.Constructor.(*syntax.Name)
		if !ok {
			c.report(n.Span, "construct", "constructor expected", nil, nil)
			return &Construct{ExprInfo: info(c.freshType())}
		}
		con, ok := c.constructors[name.Text]
		if !ok {
			c.report(n.Span, name.Text, c.unboundMessage(name.Text, "unknown constructor", nil), nil, nil)
			return &Construct{ExprInfo: info(c.freshType())}
		}
		if c.refuseOpaque(n.Span, con) {
			return &Construct{ExprInfo: info(c.freshType())}
		}
		fields := map[string]Expr{}
		result, ctorFields := c.instantiateConstructor(con)
		seenFields := map[string]bool{}
		for _, field := range n.Fields {
			if seenFields[field.Name] {
				c.report(field.Span, field.Name, "S12: duplicate constructor field", nil, nil)
			}
			seenFields[field.Name] = true
		}
		if f, ok := result.(types.Func); ok {
			payload := types.Type(types.RowEmpty{})
			if len(n.Fields) > 0 {
				entries := []types.Entry{}
				for _, pf := range n.Fields {
					entries = append(entries, types.Entry{Label: pf.Name, Type: ctorFields[pf.Name]})
				}
				payload = types.Row(entries...)
			}
			c.unify(n.Span, name.Text, f.Parameters()[0], types.Record(payload))
			result = f.Result()
		}
		for _, f := range n.Fields {
			// The field's type is the literal's expected type, as a call argument's
			// parameter type is (design.md#refined-types-are-nominal).
			ft := fieldType(ctorFields, f.Name)
			v := c.infer(f.Value, local, ft)
			fields[f.Name] = v
			if ft == nil {
				c.report(f.Span, f.Name, "unknown constructor field", nil, nil)
			} else {
				c.flow(f.Span, f.Name, ft, v.Info().Type, f.Value)
			}
		}
		ordered := make([]RecordField, 0, len(fields))
		for _, label := range con.order {
			if value, ok := fields[label]; ok {
				ordered = append(ordered, RecordField{Label: label, Value: value})
			}
		}
		return &Construct{ExprInfo: info(result), Constructor: syntax.DeclaredName(name.Text), Fields: ordered, Representation: con.repr}
	case *syntax.RecordExpr:
		inferFields := func() ([]RecordField, []types.Entry) {
			fields := make([]RecordField, 0, len(n.Fields))
			entries := make([]types.Entry, 0, len(n.Fields))
			seen := map[string]bool{}
			expectedFields := map[string]types.Type{}
			if n.Base == nil && expected != nil {
				for _, entry := range coreRecordEntries(c.u.Resolve(expected)) {
					expectedFields[entry.Label] = entry.Type
				}
			}
			for _, field := range n.Fields {
				if seen[field.Name] {
					c.report(field.Span, field.Name, "S12: duplicate record field", nil, nil)
				}
				seen[field.Name] = true
				// A field of a record literal checked against a record type is checked against that
				// field's type, so a member lambda proves the result facts its type states.
				value := c.infer(field.Value, local, expectedFields[field.Name])
				fields = append(fields, RecordField{Label: field.Name, Value: value})
				entries = append(entries, types.Entry{Label: field.Name, Type: c.flowPart(field.Span, field.Name, expectedFields[field.Name], value, field.Value)})
			}
			return fields, entries
		}
		if n.Base == nil {
			fields, entries := inferFields()
			return &Record{ExprInfo: info(types.Record(types.Row(entries...))), Fields: fields}
		}
		base := c.infer(n.Base, local, nil)
		if update, ok := c.inferNamedUpdate(n, base, local, info); ok {
			return update
		}
		if n.Overlay != nil {
			return c.inferOverlayUpdate(n, base, local, info)
		}
		labels := make([]string, 0, len(n.Fields))
		for _, field := range n.Fields {
			if !slices.Contains(labels, field.Name) {
				labels = append(labels, field.Name)
			}
		}
		slices.Sort(labels)
		tail := c.freshRow()
		tail.Lacks = labels
		inputRow := types.Type(tail)
		for _, label := range labels {
			inputRow = types.Member(label, c.freshType(), inputRow)
		}
		input := types.Type(types.Record(inputRow))
		c.unify(n.Span, "record update", base.Info().Type, input)
		fields, _ := inferFields()
		output := types.Type(tail)
		for _, label := range labels {
			for _, field := range fields {
				if field.Label == label {
					output = types.Member(label, field.Value.Info().Type, output)
					break
				}
			}
		}
		return &Update{ExprInfo: info(types.Record(output)), Base: base, Fields: fields}
	case *syntax.Select:
		if qualifier, ok := n.Value.(*syntax.Name); ok {
			if protocol, protocolID, found := c.qualifierProtocol(qualifier); found {
				for _, method := range protocol.declaration.Methods {
					if method.Name != n.Field {
						continue
					}
					replacements := map[string]types.Type{}
					arguments := make([]types.Type, len(protocol.declaration.Params))
					for i, parameter := range protocol.declaration.Params {
						target := c.freshType()
						replacements[parameter.Name] = target
						arguments[i] = target
					}
					predicates := []types.Predicate{{Module: protocolID.Module, Protocol: protocol.declaration.Name, Args: arguments}}
					predicates = append(predicates, protocol.constraints[method.Name]...)
					qualified := c.u.SubstituteQualified(types.Qualified{Type: method.Type, Predicates: predicates}, replacements)
					instance := c.u.InstantiateQualified(qualified)
					c.activePredicates = append(c.activePredicates, instance.Predicates...)
					return &Select{ExprInfo: ExprInfo{Span: n.Span, Type: instance.Type, Predicates: instance.Predicates}, Field: method.Name, Protocol: protocol.declaration.Name}
				}
				if fact, declared := protocolFactNamed(protocol, n.Field); declared {
					return c.inferProtocolFact(n, qualifier.Text, protocol, fact)
				}
				c.report(n.Span, n.Field, "protocol: unknown method "+qualifier.Text+"."+n.Field, nil, nil)
				return &Select{ExprInfo: info(c.freshType()), Field: n.Field, Protocol: qualifier.Text}
			}
			_, shadowed := local[qualifier.Text]
			if !shadowed {
				if service, found := c.services[qualifier.Text]; found {
					surface := c.declaredSurface(qualifier.Text, service)
					methods, _ := serviceSurface(surface)
					for _, method := range methods {
						if method.Label == n.Field {
							return &Select{ExprInfo: info(c.serviceMethodType(qualifier.Text, surface, method.Type)), Field: n.Field, ServiceLabel: qualifier.Text}
						}
					}
					c.report(n.Span, n.Field, "service: unknown method "+qualifier.Text+"."+n.Field, nil, nil)
					return &Select{ExprInfo: info(c.freshType()), Field: n.Field, ServiceLabel: qualifier.Text}
				}
			}
		}
		v := c.infer(n.Value, local, nil)
		return &Select{ExprInfo: info(c.readField(n.Span, n.Field, v.Info().Type)), Value: v, Field: n.Field}
	case *syntax.Unary:
		v := c.infer(n.Operand, local, nil)
		if n.Operator == syntax.Not {
			c.flow(n.Span, "not", types.Bool, v.Info().Type, n.Operand)
			return &Unary{ExprInfo: info(types.Bool), Operator: n.Operator, Operand: v}
		}
		// Unary minus resolves through Neg (design.md#operator-protocols). int and
		// float emit the plain operator; any other type needs a Neg
		// implementation, and a type with none is refused.
		out := c.refinementBase(v.Info().Type)
		var predicates []types.Predicate
		if !types.Equal(out, types.Int) && !types.Equal(out, types.Float) {
			predicate := types.Predicate{Module: CoreNegDeclarationID.Module, Protocol: CoreNegDeclarationID.Name, Args: []types.Type{out}}
			predicates = []types.Predicate{predicate}
			c.activePredicates = append(c.activePredicates, predicate)
		}
		return &Unary{ExprInfo: ExprInfo{Span: n.Span, Type: out, Predicates: predicates}, Operator: n.Operator, Operand: v}
	case *syntax.Binary:
		l := c.infer(n.Left, local, nil)
		r := c.inferRightOperand(n, local)
		var out types.Type = c.freshType()
		switch n.Operator {
		case syntax.Plus, syntax.Minus, syntax.Star, syntax.Slash, syntax.Percent:
			lt, rt := c.widenedOperands(l.Info().Type, r.Info().Type)
			left, right := c.u.Resolve(lt), c.u.Resolve(rt)
			var predicates []types.Predicate
			if types.Equal(left, right) && (types.Equal(left, types.Float) || (types.Equal(left, types.Int) && n.Operator != syntax.Slash && n.Operator != syntax.Percent)) {
				out = left
			} else {
				predicate := types.Predicate{Module: coreModule, Protocol: arithmeticProtocol(n.Operator).Name, Args: []types.Type{left, right, out}}
				reduced, failed := c.reducePredicate(predicate)
				if failed != nil {
					c.report(n.Span, "operator", "protocol: no implementation for "+c.operatorConstraintKey(*failed), nil, nil)
				}
				c.activePredicates = append(c.activePredicates, reduced...)
				predicates = []types.Predicate{predicate}
				out = c.u.Resolve(out)
				if failed == nil {
					c.deferOperatorDemand(n, predicate, local)
				}
			}
			return &Binary{ExprInfo: ExprInfo{Span: n.Span, Type: out, Predicates: predicates}, Operator: n.Operator, Left: l, Right: r}
		case syntax.Concat:
			// `++` resolves through Append (design.md#operator-protocols). string
			// and array emit the plain JavaScript operator; any other type needs
			// an Append implementation.
			lt, rt := c.widenedOperands(l.Info().Type, r.Info().Type)
			c.unify(n.Span, "operator", lt, rt)
			left := c.u.Resolve(lt)
			var predicates []types.Predicate
			if !isAppendPrimitive(left) {
				predicate := operatorPredicate(CoreAppendDeclarationID, left)
				predicates = []types.Predicate{predicate}
				c.activePredicates = append(c.activePredicates, predicate)
			}
			out = left
			return &Binary{ExprInfo: ExprInfo{Span: n.Span, Type: out, Predicates: predicates}, Operator: n.Operator, Left: l, Right: r}
		case syntax.Equal, syntax.NotEqual:
			lt, rt := c.widenedOperands(l.Info().Type, r.Info().Type)
			c.unify(n.Span, "operator", lt, rt)
			out = types.Bool
		case syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual:
			// Comparisons resolve through Ord (design.md#ord). A known primitive
			// emits the plain operator with no dictionary; any other type needs
			// an Ord implementation. gt and ge swap arguments at the use.
			// Use widened operands for unification (so Port < int still typechecks),
			// but resolve Ord on the operand as written, falling back to the base
			// only when no Ord implementation exists for the refined type.
			lt, rt := c.widenedOperands(l.Info().Type, r.Info().Type)
			c.unify(n.Span, "operator", lt, rt)
			out = types.Bool
			leftType := l.Info().Type
			ordType := c.ordResolutionType(leftType)
			var predicates []types.Predicate
			if !isOrdPrimitive(ordType) {
				predicate := types.Predicate{Module: CoreOrdDeclarationID.Module, Protocol: CoreOrdDeclarationID.Name, Args: []types.Type{ordType}}
				predicates = []types.Predicate{predicate}
				c.activePredicates = append(c.activePredicates, predicate)
			}
			return &Binary{ExprInfo: ExprInfo{Span: n.Span, Type: out, Predicates: predicates}, Operator: n.Operator, Left: l, Right: r}
		case syntax.And, syntax.Or:
			c.flow(n.Span, "operator", types.Bool, l.Info().Type, n.Left)
			c.flow(n.Span, "operator", types.Bool, r.Info().Type, n.Right)
			out = types.Bool
		default:
			c.report(n.Span, "operator", "unknown binary operator", nil, nil)
		}
		return &Binary{ExprInfo: info(out), Operator: n.Operator, Left: l, Right: r}
	case *syntax.RangeExpr:
		l := c.infer(n.Lo, local, nil)
		r := c.infer(n.Hi, local, nil)
		c.flow(n.Span, "range", types.Int, l.Info().Type, n.Lo)
		c.flow(n.Span, "range", types.Int, r.Info().Type, n.Hi)
		return &Range{ExprInfo: info(c.seqType(types.Int)), Lo: l, Hi: r}
	case *syntax.DoExpr:
		return c.inferDo(n, local, expected)
	case *syntax.ProvideExpr:
		return c.inferProvide(n, local, info)
	case *syntax.LetExpr:
		return c.inferLet(n, local, expected)
	case *syntax.IfExpr:
		return c.inferIf(n, local, expected)
	case *syntax.Array:
		// element is the fold of the elements so far, nil until the first one gives
		// it a type. An empty literal gets a fresh element type.
		var element types.Type
		// An expected union element type is check mode: each element injects
		// into it (design.md#union-joins), where siblings alone would refuse.
		expectedUnion, injecting := types.UnionType{}, false
		var wantElement types.Type
		if expected != nil {
			if want, ok := types.ArrayElement(c.u.Resolve(expected)); ok {
				wantElement = want
				expectedUnion, injecting = want.(types.UnionType)
			}
		}
		if injecting {
			// Check mode: the element type is the context's union, not a fold of
			// the elements.
			element = expectedUnion
		}
		values := make([]ArrayElement, 0, len(n.Elements))
		// elementSide is where the element type so far came from: the first element, which
		// stops being one expression once a join makes the type.
		var elementSide sibling
		var spreads []Expr
		for _, item := range n.Elements {
			var itemWant types.Type
			if !item.Spread {
				itemWant = wantElement
			}
			value := c.infer(item.Value, local, itemWant)
			values = append(values, ArrayElement{Value: value, Spread: item.Spread})
			if item.Spread {
				spreads = append(spreads, value)
			} else if injecting {
				c.inject(item.Value.Info().Span, "array element", expectedUnion, value.Info().Type)
			} else {
				// Elements are siblings with no direction between them: each
				// one joins the accumulated element type (design.md#refined-types-are-nominal).
				elementType := c.flowPart(item.Value.Info().Span, "array element", wantElement, value, item.Value)
				if element == nil {
					// The fold has no seed: the first element is the accumulated type.
					element = elementType
					elementSide = c.siblingHere(item.Value.Info().Span, item.Value)
				} else {
					element = c.joinBranches(item.Value.Info().Span, "array element", element, elementType, [2]sibling{elementSide, c.siblingHere(item.Value.Info().Span, item.Value)})
					elementSide = sibling{span: elementSide.span}
				}
			}
		}
		// A spread is an array of the whole fold, so it unifies after every element
		// has joined: no spread meets a fold that has no element yet.
		if element == nil {
			element = c.freshType()
		}
		for _, spread := range spreads {
			c.unify(spread.Info().Span, "array spread", types.ArrayOf(element), spread.Info().Type)
		}
		return &Array{ExprInfo: info(types.ArrayOf(element)), Elements: values}
	case *syntax.Tuple:
		elements := make([]Expr, len(n.Elements))
		elementTypes := make([]types.Type, len(n.Elements))
		var expectedElements []types.Type
		if expected != nil {
			expectedElements, _ = types.TupleElements(c.u.Resolve(expected))
		}
		for i, item := range n.Elements {
			var want types.Type
			if len(expectedElements) == len(n.Elements) {
				want = expectedElements[i]
			}
			value := c.infer(item, local, want)
			elements[i] = value
			elementTypes[i] = c.flowPart(item.Info().Span, "tuple element", want, value, item)
		}
		return &Tuple{ExprInfo: info(types.TupleOf(elementTypes...)), Elements: elements}
	case *syntax.MatchExpr:
		return c.inferMatch(n, local, expected)
	}
	c.report(x.Info().Span, "expression", "unsupported expression", nil, nil)
	return &Literal{ExprInfo: info(c.freshType())}
}

func (c *Checker) callName(function syntax.Expr) string {
	switch function := function.(type) {
	case *syntax.Name:
		return function.Text
	case *syntax.Select:
		return function.Field
	default:
		if text := c.sourceSlice(function.Info().Span); text != "" {
			return text
		}
		return "this function"
	}
}

type layerDefinition struct {
	name     string
	typ      types.Type
	value    Expr
	needs    map[string]types.Type
	provides []types.Entry
	errors   types.Type
}

type layerSpec struct {
	name  string
	typ   types.Type
	value Expr
	span  syntax.Span
}

type layerGraph struct {
	layers      []Layer
	definitions map[string]*layerDefinition
	providers   map[string]string
	errors      []types.Type
	missing     []string
	cycles      []string
}

func (c *Checker) inferProvide(n *syntax.ProvideExpr, local map[string]localBinding, info func(types.Type) ExprInfo) Expr {
	layersExpr := c.infer(n.Layers, local, nil)
	layerEntries, layerTail, layersAreRecord := c.recordShape(n.Layers.Info().Span, "provide layers", layersExpr.Info().Type)
	if layersAreRecord && !types.Equal(c.u.Resolve(layerTail), types.RowEmpty{}) {
		c.report(n.Layers.Info().Span, "provide", "S18: provide layer record must be closed", layerTail, types.RowEmpty{})
	}
	specs := make([]layerSpec, 0, len(layerEntries))
	for _, entry := range layerEntries {
		specs = append(specs, layerSpec{name: entry.Label, typ: c.u.Resolve(entry.Type), span: n.Layers.Info().Span})
	}
	graph := c.buildLayerGraph(specs, n.Layers.Info().Span)

	body := c.infer(n.Body, local, nil)
	bodyReq, bodyErr, bodyValue, bodyIsEffect := c.effectRows(body.Info().Type)
	if !bodyIsEffect {
		c.report(n.Body.Info().Span, "provide", "S18: provide: body must be an Effect", body.Info().Type, nil)
		return &Provide{ExprInfo: info(types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, c.freshType())), LayersExpr: layersExpr, Layers: graph.layers, Body: body}
	}
	allErrors := append(graph.errors, bodyErr)
	layerRequirements := []types.Type{}
	layerNeedTypes := map[string]types.Type{}
	layerNames := make([]string, 0, len(graph.definitions))
	for name := range graph.definitions {
		layerNames = append(layerNames, name)
	}
	sort.Strings(layerNames)
	for _, name := range layerNames {
		definition := graph.definitions[name]
		needs := make([]string, 0, len(definition.needs))
		for label := range definition.needs {
			needs = append(needs, label)
		}
		sort.Strings(needs)
		for _, label := range needs {
			need := definition.needs[label]
			if prior, exists := layerNeedTypes[label]; exists {
				c.unify(n.Layers.Info().Span, label, prior, need)
			} else {
				layerNeedTypes[label] = need
			}
			if _, supplied := graph.providers[label]; !supplied {
				layerRequirements = append(layerRequirements, types.Member(label, need, types.RowEmpty{}))
			}
		}
	}
	combined := types.Record(c.composeRows(n.Span, append(layerRequirements, bodyReq)))
	remaining := c.subtractProvided(n.Body.Info().Span, combined, graph.providers, graph.definitions)
	result := types.EffectOf(types.Record(remaining), c.composeRows(n.Span, allErrors), bodyValue)
	if !layersAreRecord {
		// recordShape emitted the source diagnostic; keep inference total.
		result = types.EffectOf(types.Record(types.RowEmpty{}), c.composeRows(n.Span, allErrors), bodyValue)
	}
	return &Provide{ExprInfo: info(result), LayersExpr: layersExpr, Layers: graph.layers, Body: body}
}

func (c *Checker) recordShape(span syntax.Span, name string, typ types.Type) ([]types.Entry, types.Type, bool) {
	typ = c.u.Resolve(typ)
	if _, variable := typ.(types.Var); variable {
		record := types.Record(c.freshRow())
		if !c.unify(span, name, typ, record) {
			return nil, nil, false
		}
		typ = c.u.Resolve(record)
	}
	record, ok := typ.(types.RecordType)
	if !ok {
		c.report(span, name, "S18: provide: expected a record type", typ, nil)
		return nil, nil, false
	}
	row := c.u.Resolve(record.Row())
	entries := []types.Entry{}
	for {
		member, ok := row.(types.RowExtend)
		if !ok {
			return entries, row, true
		}
		entries = append(entries, types.Entry{Label: member.Label, Type: member.Value(), Variance: member.Variance})
		row = c.u.Resolve(member.Tail())
	}
}

func serviceType(entries []types.Entry, label string) types.Type {
	for _, entry := range entries {
		if entry.Label == label {
			return entry.Type
		}
	}
	return nil
}

func orderLayers(names []string, definitions map[string]*layerDefinition, providers map[string]string) ([]string, []string) {
	remaining := map[string]bool{}
	for _, name := range names {
		remaining[name] = true
	}
	ordered := make([]string, 0, len(names))
	for len(remaining) > 0 {
		ready := []string{}
		for name := range remaining {
			definition := definitions[name]
			blocked := false
			if definition != nil {
				for service := range definition.needs {
					if provider := providers[service]; provider != "" && remaining[provider] {
						blocked = true
						break
					}
				}
			}
			if !blocked {
				ready = append(ready, name)
			}
		}
		if len(ready) == 0 {
			return ordered, layerCycleLabels(remaining, definitions, providers)
		}
		sort.Strings(ready)
		name := ready[0]
		ordered = append(ordered, name)
		delete(remaining, name)
	}
	return ordered, nil
}

func layerCycleLabels(remaining map[string]bool, definitions map[string]*layerDefinition, providers map[string]string) []string {
	names := make([]string, 0, len(remaining))
	for name := range remaining {
		names = append(names, name)
	}
	sort.Strings(names)
	state := map[string]uint8{}
	stack := []string{}
	pathLabels := []string{}
	cycles := map[string]bool{}
	var visit func(string)
	visit = func(name string) {
		state[name] = 1
		stack = append(stack, name)
		definition := definitions[name]
		services := make([]string, 0, len(definition.needs))
		for service := range definition.needs {
			provider := providers[service]
			if provider != "" && remaining[provider] {
				services = append(services, service)
			}
		}
		sort.Strings(services)
		for _, service := range services {
			provider := providers[service]
			if state[provider] == 0 {
				pathLabels = append(pathLabels, service)
				visit(provider)
				pathLabels = pathLabels[:len(pathLabels)-1]
				continue
			}
			if state[provider] != 1 {
				continue
			}
			cycleStart := 0
			for i, layer := range stack {
				if layer == provider {
					cycleStart = i
					break
				}
			}
			for i := cycleStart; i < len(pathLabels); i++ {
				cycles[pathLabels[i]] = true
			}
			cycles[service] = true
		}
		stack = stack[:len(stack)-1]
		state[name] = 2
	}
	for _, name := range names {
		if state[name] == 0 {
			visit(name)
		}
	}
	labels := make([]string, 0, len(cycles))
	for service := range cycles {
		labels = append(labels, service)
	}
	sort.Strings(labels)
	return labels
}

func (c *Checker) subtractProvided(span syntax.Span, requirements types.Type, providers map[string]string, definitions map[string]*layerDefinition) types.Type {
	entries := []types.Entry{}
	row := c.u.Resolve(requirements)
	if record, ok := row.(types.RecordType); ok {
		row = c.u.Resolve(record.Row())
	}
	for {
		member, ok := row.(types.RowExtend)
		if !ok {
			break
		}
		if provider, supplied := providers[member.Label]; supplied {
			provided := serviceType(definitions[provider].provides, member.Label)
			if provided != nil {
				c.unify(span, member.Label, member.Value(), provided)
			}
		} else {
			entries = append(entries, types.Entry{Label: member.Label, Type: member.Value(), Variance: member.Variance})
		}
		row = c.u.Resolve(member.Tail())
	}
	return rowWithTail(entries, row)
}

func rowWithTail(entries []types.Entry, tail types.Type) types.Type {
	for i := len(entries) - 1; i >= 0; i-- {
		entry := entries[i]
		member := types.Member(entry.Label, entry.Type, tail)
		member.Variance = entry.Variance
		tail = member
	}
	return tail
}

// markMutableCandidates identifies bindings that must stay monomorphic even
// when a declaration that uses them appears earlier in the file. Their final
// restriction is confirmed from the resolved inferred type after inference.
func (c *Checker) markMutableCandidates(file *syntax.File) {
	for changed := true; changed; {
		changed = false
		for _, declaration := range file.Declarations {
			var name string
			var typ types.Type
			var body syntax.Expr
			switch declaration := declaration.(type) {
			case *syntax.ValueDecl:
				name, typ, body = declaration.Name, declaration.Type, declaration.Body
			case *syntax.RecDecl:
				name, typ, body = declaration.Name, declaration.Type, declaration.Body
			default:
				continue
			}
			if !c.monomorphic[name] && (containsMutableType(c.expandAliases(typ)) || c.mutableCandidateExpr(body, c.monomorphic)) {
				c.monomorphic[name] = true
				changed = true
			}
		}
	}
}

func (c *Checker) mutableCandidateExpr(expression syntax.Expr, candidates map[string]bool) bool {
	switch expression := expression.(type) {
	case *syntax.Name:
		return candidates[expression.Text]
	case *syntax.Lambda:
		return c.mutableCandidateExpr(expression.Body, candidates)
	case *syntax.Call:
		if selectExpr, ok := expression.Function.(*syntax.Select); ok {
			if base, ok := selectExpr.Value.(*syntax.Name); ok && (c.identities[base.Text] == CoreMapDeclarationID || c.identities[base.Text] == CoreRefDeclarationID) && selectExpr.Field == "new" {
				return true
			}
		}
		return c.mutableCandidateExpr(expression.Function, candidates)
	case *syntax.Construct:
		for _, field := range expression.Fields {
			if c.mutableCandidateExpr(field.Value, candidates) {
				return true
			}
		}
	case *syntax.RecordExpr:
		if c.mutableCandidateExpr(expression.Base, candidates) {
			return true
		}
		if c.mutableCandidateExpr(expression.Overlay, candidates) {
			return true
		}
		for _, field := range expression.Fields {
			if c.mutableCandidateExpr(field.Value, candidates) {
				return true
			}
		}
	case *syntax.Select:
		return c.mutableCandidateExpr(expression.Value, candidates)
	case *syntax.MatchExpr:
		for _, arm := range expression.Arms {
			if c.mutableCandidateExpr(arm.Body, candidates) {
				return true
			}
		}
	case *syntax.DoExpr:
		if expression.Result != nil {
			return c.mutableCandidateExpr(expression.Result, candidates)
		}
		if len(expression.Steps) > 0 {
			return c.mutableCandidateExpr(expression.Steps[len(expression.Steps)-1].Value, candidates)
		}
	}
	return false
}

func copyEnv(src map[string]localBinding) map[string]localBinding {
	dst := map[string]localBinding{}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// bindLocal records one name a local scope introduces, with a fresh binding id,
// so a later shadowing binding of the same name gets a different id.
func (c *Checker) bindLocal(child map[string]localBinding, name string, typ types.Type) {
	c.bindingSeq++
	child[name] = localBinding{typ: typ, id: c.bindingSeq}
	c.bindingTypes[c.bindingSeq] = typ
}

func copyBounds(src map[decider.Key]decider.Interval) map[decider.Key]decider.Interval {
	dst := make(map[decider.Key]decider.Interval, len(src)+1)
	for id, bounds := range src {
		dst[id] = bounds
	}
	return dst
}

// narrowBranch adds interval facts from a pure integer predicate. A term is
// bounded when it has a decider key (a name, or a field selection of one) and the
// checker's types make it an int; a refined int is an int.
func (c *Checker) narrowBranch(predicate syntax.Expr, truth bool) {
	switch n := predicate.(type) {
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			c.narrowBranch(n.Operand, !truth)
		}
	case *syntax.Binary:
		if (n.Operator == syntax.And && truth) || (n.Operator == syntax.Or && !truth) {
			c.narrowBranch(n.Left, truth)
			c.narrowBranch(n.Right, truth)
			return
		}
		if (n.Operator == syntax.Or && truth) || (n.Operator == syntax.And && !truth) {
			return
		}
		term, literal, operator := n.Left, n.Right, n.Operator
		key, keyed := decider.KeyOf(term, c.bindings)
		if !keyed {
			term, literal, operator = n.Right, n.Left, reverseComparison(operator)
			key, keyed = decider.KeyOf(term, c.bindings)
		}
		if !keyed || c.termKind(term)&kindInt == 0 {
			return
		}
		value, constant := decider.ClosedValue(literal)
		if !constant {
			return
		}
		if !truth {
			operator = negateComparison(operator)
		}
		var bound decider.Interval
		switch operator {
		case syntax.Greater:
			bound = decider.Interval{Lo: value, LoOpen: true, Hi: math.Inf(1)}
		case syntax.GreaterEqual:
			bound = decider.Interval{Lo: value, Hi: math.Inf(1)}
		case syntax.Less:
			bound = decider.Interval{Lo: math.Inf(-1), Hi: value, HiOpen: true}
		case syntax.LessEqual:
			bound = decider.Interval{Lo: math.Inf(-1), Hi: value}
		case syntax.Equal:
			bound = decider.Interval{Lo: value, Hi: value}
		default:
			return
		}
		c.intersectBound(key, bound)
	}
}

func (c *Checker) intersectBound(id decider.Key, next decider.Interval) {
	if prior, ok := c.bounds[id]; ok {
		if next.Lo > prior.Lo || next.Lo == prior.Lo && next.LoOpen {
			prior.Lo, prior.LoOpen = next.Lo, next.LoOpen
		}
		if next.Hi < prior.Hi || next.Hi == prior.Hi && next.HiOpen && !prior.HiOpen {
			prior.Hi, prior.HiOpen, prior.HiExpr = next.Hi, next.HiOpen, next.HiExpr
		}
		next = prior
	}
	c.bounds[id] = next
}

func reverseComparison(operator syntax.Kind) syntax.Kind {
	switch operator {
	case syntax.Greater:
		return syntax.Less
	case syntax.GreaterEqual:
		return syntax.LessEqual
	case syntax.Less:
		return syntax.Greater
	case syntax.LessEqual:
		return syntax.GreaterEqual
	default:
		return operator
	}
}

func negateComparison(operator syntax.Kind) syntax.Kind {
	switch operator {
	case syntax.Greater:
		return syntax.LessEqual
	case syntax.GreaterEqual:
		return syntax.Less
	case syntax.Less:
		return syntax.GreaterEqual
	case syntax.LessEqual:
		return syntax.Greater
	case syntax.Equal:
		return syntax.NotEqual
	case syntax.NotEqual:
		return syntax.Equal
	default:
		return operator
	}
}

func (c *Checker) closedRangeBounds(expression syntax.Expr) (decider.Interval, bool) {
	rangeExpr, ok := expression.(*syntax.RangeExpr)
	if !ok {
		return decider.Interval{}, false
	}
	lo, lok := decider.ExpressionInterval(rangeExpr.Lo, c.bounds, c.bindings)
	if !lok || math.IsInf(lo.Lo, 0) {
		return decider.Interval{}, false
	}
	if _, closed := decider.ClosedValue(rangeExpr.Hi); !closed {
		return decider.Interval{Lo: lo.Lo, Hi: math.Inf(1), LoOpen: lo.LoOpen, HiOpen: true, HiExpr: rangeExpr.Hi}, true
	}
	hi, hik := decider.ExpressionInterval(rangeExpr.Hi, c.bounds, c.bindings)
	if !lok || !hik || math.IsInf(lo.Lo, 0) || math.IsInf(hi.Hi, 0) || lo.Lo >= hi.Hi {
		return decider.Interval{}, false
	}
	// Seq.fold uses a half-open range, so its largest index is strictly below hi.
	return decider.Interval{Lo: lo.Lo, Hi: hi.Hi, HiOpen: true}, true
}

func (c *Checker) isSeqFoldSyntax(expression syntax.Expr) bool {
	selection, ok := expression.(*syntax.Select)
	if !ok {
		return false
	}
	base, ok := selection.Value.(*syntax.Name)
	return ok && c.identities[base.Text] == CoreSeqDeclarationID && selection.Field == "fold"
}
func fieldType(fields map[string]types.Type, name string) types.Type { return fields[name] }
func (c *Checker) effectRows(t types.Type) (r, e, a types.Type, ok bool) {
	requirements, e, a, ok := types.EffectParts(c.u.Resolve(t))
	if !ok {
		return nil, nil, nil, false
	}
	if _, variable := requirements.(types.Var); variable {
		record := types.Record(c.freshRow())
		if err := c.u.Unify(requirements, record); err != nil {
			return nil, nil, nil, false
		}
		requirements = c.u.Resolve(record)
	}
	record, ok := requirements.(types.RecordType)
	if !ok {
		return nil, nil, nil, false
	}
	return record.Row(), e, a, true
}

func (c *Checker) composeRows(span syntax.Span, rows []types.Type) types.Type {
	// Compose the rows into one fresh row without growing a rigid row variable in
	// place (design.md#e-scoped-labels): the members are read and prepended, and the
	// variables standing behind them are unified afterwards, so a row that names a
	// signature variable is referenced, not extended. Growing it in place would
	// make a declared result such as `(e | f)` re-wrap the already-extended `e`.
	var members []types.Entry
	var tails []types.RowVar
	union := false
	for _, row := range rows {
		// Synthetic closed rows (layer dependencies and handler residuals) need
		// the same extension that ordinary effect instances receive.
		row = c.u.OpenEffectRow(c.u.Resolve(row))
		var walk func(types.Type)
		walk = func(r types.Type) {
			switch x := r.(type) {
			case types.RowEmpty:
			case types.RowVar:
				tails = append(tails, x)
			case types.RowExtend:
				members = append(members, types.Entry{Label: x.Label, Type: x.Value(), Variance: x.Variance})
				walk(x.Tail())
			case types.RowCase:
				union = true
				members = append(members, types.Entry{Label: x.Label, Type: x.Value(), Variance: x.Variance})
				walk(x.Tail())
			}
		}
		walk(row)
	}
	if len(members) > 1 {
		// Both row kinds merge members sharing a label: their types unify and
		// one member stands for the label. For R this is the set rule
		// (design.md#r-lacks-set). For E this is row unification (Leijen 2005,
		// "Extensible records with scoped labels"; design.md#e-scoped-labels):
		// composing do-block rows unifies the open rows, so sequencing two
		// steps that raise the same tag leaves one member, and one handler
		// arm handles every raise site. A label repeats only when a row is
		// explicitly extended with a label it already holds.
		slices.SortStableFunc(members, func(a, b types.Entry) int { return strings.Compare(a.Label, b.Label) })
		merged := members[:0]
		for _, member := range members {
			if len(merged) > 0 && merged[len(merged)-1].Label == member.Label {
				if merged[len(merged)-1].Variance != member.Variance {
					c.report(span, "effect composition", "row label "+member.Label+" has different variance declarations", nil, nil)
				}
				c.unify(span, "effect composition", merged[len(merged)-1].Type, member.Type)
				continue
			}
			merged = append(merged, member)
		}
		members = merged
	}
	tail := c.freshRow()
	if !union {
		// A record row's tail lacks every label already present, so no label repeats
		// (design.md#r-lacks-set).
		var lacks []string
		for _, t := range tails {
			lacks = append(lacks, t.Lacks...)
		}
		for _, m := range members {
			lacks = append(lacks, m.Label)
		}
		slices.Sort(lacks)
		lacks = slices.Compact(lacks)
		tail.Lacks = lacks
	}
	result := types.Type(tail)
	for i := len(members) - 1; i >= 0; i-- {
		member := members[i]
		if union {
			cell := types.Case(member.Label, member.Type, result)
			cell.Variance = member.Variance
			result = cell
		} else {
			cell := types.Member(member.Label, member.Type, result)
			cell.Variance = member.Variance
			result = cell
		}
	}
	for _, t := range tails {
		c.unify(span, "effect composition", tail, t)
	}
	return result
}

func (c *Checker) inferMatch(n *syntax.MatchExpr, local map[string]localBinding, expected types.Type) Expr {
	scrut := c.infer(n.Value, local, nil)
	st := c.u.Resolve(scrut.Info().Type)
	r, e, a, isEffect := c.effectRows(st)
	if !isEffect {
		a = st
		e = types.RowEmpty{}
		r = types.RowEmpty{}
	}
	var result types.Type
	// resultSide is where the match result so far came from: the guarded effect for an
	// Effect match, else the first arm, which stops being one expression once a join
	// makes the type.
	var resultSide sibling
	var errRows, reqRows []types.Type
	seen := map[string]bool{}
	arms := make([]Arm, 0, len(n.Arms))
	// addBody finishes one arm: it unifies the arm's body with the bodies before
	// it and grows the match's result type. Every kind of match finishes an arm
	// here, so the rule for combining two bodies is written once. An Effect
	// match seeds that result with the guarded effect's success type so each
	// handler arm must agree with it.
	addBody := func(arm syntax.Arm, body Expr, side sibling) {
		if isEffect {
			br, be, ba, ok := c.effectRows(body.Info().Type)
			if !ok {
				c.report(arm.Span, arm.Pattern.Name, "Effect match arms must return Effect", nil, body.Info().Type)
				return
			}
			if result == nil {
				result = a
				resultSide = sibling{span: scrut.Info().Span}
			}
			result = c.joinBranches(arm.Span, "match result", result, ba, [2]sibling{resultSide, {span: arm.Span}})
			errRows = append(errRows, be)
			reqRows = append(reqRows, br)
			return
		}
		if result == nil {
			result = body.Info().Type
			resultSide = side
			return
		}
		result = c.joinBranches(arm.Span, "match result", result, body.Info().Type, [2]sibling{resultSide, side})
		resultSide = sibling{span: resultSide.span}
	}
	patternsValid := true
	boolMatch := !isEffect && types.Equal(c.matchScrutineeType(a), types.Bool)
	var literalsAbove []*syntax.Literal
	covered := map[string]bool{}
	for _, arm := range n.Arms {
		child := copyEnv(local)
		checked := Arm{Pattern: arm.Pattern}
		priorKnown := c.knownFacts
		if isEffect {
			handled, catchesAll, valid := c.bindEffectMatchPattern(arm, e, seen, child)
			patternsValid = valid && patternsValid
			for _, name := range handled {
				if seen[name] {
					c.report(arm.Pattern.Span, name, "duplicate match case", nil, nil)
				}
				seen[name] = true
			}
			if catchesAll {
				seen["*"] = true
			}
		} else {
			scrutinee := a
			if arm.Pattern.Kind == syntax.VariablePattern {
				scrutinee = c.residualUnion(arm.Pattern.Span, a, covered)
			}
			valid := c.bindMatchPattern(arm.Pattern, scrutinee, child, map[string]bool{})
			patternsValid = valid && patternsValid
			if arm.Guard == nil {
				c.coverCases(arm.Pattern, covered)
			}
		}
		var body Expr
		priorBranches := c.branchFacts
		priorBounds := c.bounds
		if !isEffect {
			c.knowArmScrutinee(n.Value, arm, child, boolMatch, literalsAbove)
			if arm.Guard == nil {
				literalsAbove = append(literalsAbove, patternLiterals(arm.Pattern)...)
			}
		}
		if arm.Guard != nil {
			guard := c.infer(arm.Guard, child, types.Bool)
			c.unifyRule(arm.GuardSpan, "match guard", "S5", types.Bool, guard.Info().Type)
			if !c.pureTermCalls(arm.Guard) {
				c.report(arm.GuardSpan, "match guard", "S5: a match guard must be pure", nil, nil)
			} else {
				c.knownFacts = append(c.knownFacts, fact{atom: arm.Guard})
			}
			checked.Guard = guard
		}
		body = c.infer(arm.Body, child, expected)
		side := c.siblingHere(arm.Span, arm.Body)
		c.branchFacts = priorBranches
		c.bounds = priorBounds
		if c.resultFact != nil && c.resultFactTail && !resultTailChecksItself(arm.Body) {
			c.checkResultFactTail(arm.Body, body.Info().Type, child)
		}
		addBody(arm, body, side)
		checked.Body = body
		arms = append(arms, checked)
		c.knownFacts = priorKnown
	}
	for i := range arms {
		written := arms[i].Pattern
		representations := c.elementRepresentations(&written)
		arms[i].Pattern = written
		// The checked arm names each constructor as declared, so its tag is the same
		// however the file qualified it (design.md#namespace-imports).
		if declared, qualified := syntax.DeclaredPattern(written); qualified {
			arms[i].Pattern = declared
		}
		arms[i].ElementRepresentation = RemapRepresentations(&written, &arms[i].Pattern, representations)
	}
	if !isEffect {
		c.closeMatchedUnion(a, n.Arms)
		resolvedScrutinee := c.matchScrutineeType(a)
		if !c.validMatchScrutinee(resolvedScrutinee) {
			c.report(n.Span, "match", "S3: scrutinee must be a closed ADT, bool, int, float, string, Array, tuple, or value union", nil, resolvedScrutinee)
		}
		if patternsValid {
			c.checkMatchCoverage(n.Span, resolvedScrutinee, n.Arms)
		}
	}
	if isEffect {
		residual := filterRow(e, seen)
		if seen["*"] {
			residual = types.RowEmpty{}
		}
		// Unhandled tags stay errors. Requirements are the scrutinee's plus every arm's.
		result = types.EffectOf(types.Record(c.composeRows(n.Span, append(reqRows, r))), c.composeRows(n.Span, append(errRows, residual)), result)
	}
	if result == nil {
		result = c.freshType()
	}
	bodies := make([]Expr, len(arms))
	for i := range arms {
		bodies[i] = arms[i].Body
	}
	result = c.carryHost(result, bodies...)
	return &Match{ExprInfo: ExprInfo{Span: n.Span, Type: result}, Value: scrut, Arms: arms}
}

// knowArmScrutinee makes known, for the arm being checked, what its position in
// the match says about the scrutinee (design.md#narrowing). A literal arm knows
// scrutinee == literal. A wildcard or variable arm knows scrutinee != literal for
// each unguarded literal arm above it (literalsAbove). A guard does not change
// this: the guard's own fact is added by the caller, and a guarded arm adds
// nothing to literalsAbove because it may fall through.
//
// A bool scrutinee narrows as the branch of an `if` on it, so a bound such as
// `c >= 0` also reaches a range fold in the arm, and a true arm on a check binding
// makes the binding's result fact known, as `if v` does. Any other scrutinee
// narrows only if the decider can key it (matchScrutineeTerm); otherwise no arm
// learns anything.
func (c *Checker) knowArmScrutinee(value syntax.Expr, arm syntax.Arm, child map[string]localBinding, boolMatch bool, literalsAbove []*syntax.Literal) {
	own := patternLiterals(arm.Pattern)
	catchAll := arm.Pattern.Kind == syntax.WildcardPattern || arm.Pattern.Kind == syntax.VariablePattern
	if boolMatch {
		if truth, known := boolTruth(own, catchAll, literalsAbove); known {
			c.branchFacts = withBranchFact(c.branchFacts, value, truth)
			c.bounds = copyBounds(c.bounds)
			c.narrowBranch(value, truth)
			if truth {
				c.knownFacts = c.introduceImplication(value, child, c.knownFacts)
			}
		}
	}
	term := c.matchScrutineeTerm(value)
	if term == nil {
		return
	}
	known := slices.Clone(c.knownFacts)
	if patternFact, ok := c.matchPatternFact(term, arm.Pattern, child); ok {
		known = append(known, fact{atom: patternFact})
	}
	if catchAll && !boolMatch {
		for _, literal := range literalsAbove {
			known = append(known, fact{atom: &syntax.Binary{Operator: syntax.NotEqual, Left: term, Right: literal, Identity: literal.Kind != syntax.FloatLit}})
		}
	}
	c.knownFacts = known
}

// boolTruth is the truth of a bool scrutinee inside an arm: a lone literal arm
// knows its own value, and a catch-all arm knows the opposite of the one value the
// unguarded literals above it share. Both values above leave the arm unreachable.
func boolTruth(own []*syntax.Literal, catchAll bool, above []*syntax.Literal) (truth, known bool) {
	if len(own) == 1 {
		return own[0].Kind == syntax.True, true
	}
	if !catchAll || len(above) == 0 {
		return false, false
	}
	for _, literal := range above {
		if literal.Kind != above[0].Kind {
			return false, false
		}
	}
	return above[0].Kind == syntax.False, true
}

// patternLiterals lists the literal values a pattern matches on its own: a
// literal, `true`/`false`, or an or-pattern made only of those. Any other pattern
// gives none.
func patternLiterals(pattern syntax.Pattern) []*syntax.Literal {
	switch pattern.Kind {
	case syntax.LiteralPattern:
		return []*syntax.Literal{pattern.Value}
	case syntax.ConstructorPattern:
		switch pattern.Name {
		case "true":
			return []*syntax.Literal{{Kind: syntax.True, Value: "true"}}
		case "false":
			return []*syntax.Literal{{Kind: syntax.False, Value: "false"}}
		}
	case syntax.OrPattern:
		var all []*syntax.Literal
		for _, alternative := range pattern.Alternatives {
			literals := patternLiterals(alternative)
			if len(literals) == 0 {
				return nil
			}
			all = append(all, literals...)
		}
		return all
	}
	return nil
}

// matchScrutineeTerm returns the match value only when the decider can name it
// as a stable term. A call must be pure because the emitted program may evaluate
// it again when checking the branch fact.
func (c *Checker) matchScrutineeTerm(expression syntax.Expr) syntax.Expr {
	switch n := expression.(type) {
	case *syntax.Name:
		return n
	case *syntax.Select:
		if c.matchScrutineeTerm(n.Value) != nil {
			return n
		}
	case *syntax.Call:
		if !c.pureCall(n) {
			return nil
		}
		for _, argument := range n.Arguments {
			if c.matchScrutineeTerm(argument) == nil && !matchLiteralTerm(argument) {
				return nil
			}
		}
		return c.constructorTerms(n)
	case *syntax.Construct:
		return n
	}
	return nil
}

func matchLiteralTerm(expression syntax.Expr) bool {
	_, ok := expression.(*syntax.Literal)
	return ok
}

// matchPatternTerm rewrites a constructor pattern to its constructor call.
func (c *Checker) matchPatternTerm(pattern syntax.Pattern, child map[string]localBinding) (syntax.Expr, bool) {
	switch pattern.Kind {
	case syntax.ConstructorPattern:
		if pattern.Name == "true" || pattern.Name == "false" {
			kind := syntax.True
			if pattern.Name == "false" {
				kind = syntax.False
			}
			return &syntax.Literal{Kind: kind, Value: pattern.Name}, true
		}
		boundFields := map[string]syntax.Expr{}
		for _, field := range pattern.Fields {
			if term, bound := c.patternBindingTerm(field.Binding, child); bound {
				boundFields[field.Name] = term
			}
		}
		con, ok := c.constructors[pattern.Name]
		if !ok {
			return nil, false
		}
		arguments := make([]syntax.Expr, len(con.order))
		for i, field := range con.order {
			term, found := boundFields[field]
			if !found {
				// A field the pattern leaves out or ignores still has a value. A fresh
				// name stands for it, so the arm fact names the whole constructor.
				term = c.unnamedFieldTerm(con, field)
			}
			arguments[i] = term
		}
		fields := make([]syntax.PayloadField, len(con.order))
		for i, name := range con.order {
			fields[i] = syntax.PayloadField{Name: name, Value: arguments[i]}
		}
		return &syntax.Construct{Constructor: &syntax.Name{Text: pattern.Name, Kind: syntax.UpperName}, Fields: fields}, true
	default:
		return nil, false
	}
}

// unnamedFieldTerm is a fresh name for a constructor field a pattern does not
// bind. Each call makes a distinct binding, so two ignored fields are never read
// as the same value. An int field keeps its type, so the decider can still use it.
func (c *Checker) unnamedFieldTerm(con constructor, field string) syntax.Expr {
	var typ types.Type = c.freshType()
	if declared, ok := con.fields[field]; ok && types.Equal(declared, types.Int) {
		typ = types.Int
	}
	c.bindingSeq++
	c.bindingTypes[c.bindingSeq] = typ
	node := &syntax.Name{Text: "_" + field, Kind: syntax.LowerName}
	c.bindings[node] = c.bindingSeq
	return node
}

// patternBindingTerm names a pattern field's binding. A field with no binding
// in scope, such as a wildcard, has no term here; matchPatternTerm gives it a
// fresh name.
func (c *Checker) patternBindingTerm(binding syntax.Binding, child map[string]localBinding) (syntax.Expr, bool) {
	local, ok := child[binding.Name]
	if !ok {
		return nil, false
	}
	node := &syntax.Name{Text: binding.Name, Kind: syntax.LowerName}
	c.bindings[node] = local.id
	return node, true
}

func (c *Checker) matchPatternFact(scrutinee syntax.Expr, pattern syntax.Pattern, child map[string]localBinding) (syntax.Expr, bool) {
	switch pattern.Kind {
	case syntax.WildcardPattern:
		return matchFactTrue(), true
	case syntax.VariablePattern:
		if pattern.Binding == nil {
			return nil, false
		}
		term, ok := c.patternBindingTerm(*pattern.Binding, child)
		if !ok {
			return nil, false
		}
		return matchFactEqual(scrutinee, term, true), true
	case syntax.LiteralPattern:
		term := pattern.Value
		return matchFactEqual(scrutinee, term, term.Kind != syntax.FloatLit), true
	case syntax.OrPattern:
		if len(pattern.Alternatives) == 0 {
			return nil, false
		}
		var alternatives []syntax.Expr
		for _, alternative := range pattern.Alternatives {
			fact, ok := c.matchPatternFact(scrutinee, alternative, child)
			if !ok {
				return nil, false
			}
			alternatives = append(alternatives, fact)
		}
		fact := alternatives[0]
		for _, alternative := range alternatives[1:] {
			fact = &syntax.Binary{Operator: syntax.Or, Left: fact, Right: alternative}
		}
		return fact, true
	case syntax.ArrayPattern:
		return c.arrayPatternFact(scrutinee, pattern, child)
	case syntax.ConstructorPattern:
		term, ok := c.matchPatternTerm(pattern, child)
		if !ok {
			return nil, false
		}
		facts := []syntax.Expr{matchFactEqual(scrutinee, term, true)}
		for _, field := range pattern.Fields {
			fieldTerm := c.constructorSelection(scrutinee, pattern.Name, field.Name)
			if field.Pattern == nil {
				binding, found := c.patternBindingTerm(field.Binding, child)
				if !found {
					return nil, false
				}
				facts = append(facts, matchFactEqual(fieldTerm, binding, true))
				continue
			}
			fact, found := c.matchPatternFact(fieldTerm, *field.Pattern, child)
			if !found {
				return nil, false
			}
			facts = append(facts, fact)
		}
		return matchFactAnd(facts), true
	default:
		return nil, false
	}
}

// arrayPatternFact states what an array pattern fixes about its scrutinee: the
// length (`[a, b]` is 2, `[a, ...rest]` is 1 plus the length of rest, `[a, ..._]`
// is at least 1) and, when every part has a term, the elements themselves
// (`xs == [a, ...rest]`). A wildcard part has no term, so only the length remains.
func (c *Checker) arrayPatternFact(scrutinee syntax.Expr, pattern syntax.Pattern, child map[string]localBinding) (syntax.Expr, bool) {
	fixed, hasRest := pattern.Shape()
	length := func(of syntax.Expr) syntax.Expr {
		return &syntax.Call{Function: &syntax.Select{Value: &syntax.Name{Text: types.Array.Name}, Field: "length"}, Arguments: []syntax.Expr{of}}
	}
	count := &syntax.Literal{Kind: syntax.IntLit, Value: strconv.Itoa(fixed)}
	var facts []syntax.Expr
	index := 0
	var lengthFact syntax.Expr
	if !hasRest {
		lengthFact = &syntax.Binary{Operator: syntax.Equal, Left: length(scrutinee), Right: count, Identity: true}
	}
	for _, element := range pattern.Elements {
		switch element.Kind {
		case syntax.RestPattern:
			if element.Binding == nil {
				lengthFact = &syntax.Binary{Operator: syntax.LessEqual, Left: count, Right: length(scrutinee)}
				continue
			}
			rest, bound := c.patternBindingTerm(*element.Binding, child)
			if !bound {
				return nil, false
			}
			lengthFact = &syntax.Binary{Operator: syntax.Equal, Left: length(scrutinee), Right: &syntax.Binary{Operator: syntax.Plus, Left: count, Right: length(rest)}, Identity: true}
		default:
			elementTerm := &syntax.Select{Value: scrutinee, Field: strconv.Itoa(index)}
			get := &syntax.Call{
				Function:  &syntax.Select{Value: &syntax.Name{Text: types.Array.Name, Kind: syntax.UpperName}, Field: "get"},
				Arguments: []syntax.Expr{scrutinee, &syntax.Literal{Kind: syntax.IntLit, Value: strconv.Itoa(index)}},
			}
			present := &syntax.Construct{
				Constructor: &syntax.Name{Text: "Some", Kind: syntax.UpperName},
				Fields:      []syntax.PayloadField{{Name: "value", Value: elementTerm}},
			}
			facts = append(facts, matchFactEqual(get, present, true))
			fact, ok := c.matchPatternFact(elementTerm, element, child)
			if !ok {
				return nil, false
			}
			facts = append(facts, fact)
			index++
		}
	}
	if lengthFact == nil {
		return nil, false
	}
	facts = append([]syntax.Expr{lengthFact}, facts...)
	return matchFactAnd(facts), true
}

func matchFactTrue() syntax.Expr {
	return &syntax.Literal{Kind: syntax.True, Value: "true"}
}

func matchFactEqual(left, right syntax.Expr, identity bool) syntax.Expr {
	return &syntax.Binary{Operator: syntax.Equal, Left: left, Right: right, Identity: identity}
}

func matchFactAnd(facts []syntax.Expr) syntax.Expr {
	if len(facts) == 0 {
		return matchFactTrue()
	}
	fact := facts[0]
	for _, next := range facts[1:] {
		fact = &syntax.Binary{Operator: syntax.And, Left: fact, Right: next}
	}
	return fact
}

// anyArrayPattern reports whether any arm is an array pattern, which is what
// makes a scrutinee of unknown type an Array rather than an ADT.
func anyArrayPattern(arms []syntax.Arm) bool {
	for _, arm := range arms {
		if arm.Pattern.Kind == syntax.ArrayPattern {
			return true
		}
	}
	return false
}

// checkArrayArm checks one arm of a match on an Array and binds the names its
// pattern introduces, and reports whether the pattern is one this rule can reason
// about.
func (c *Checker) checkArrayArm(arm syntax.Arm, scrutinee types.Type, child map[string]localBinding, checked *Arm) bool {
	if arm.Pattern.Kind != syntax.ArrayPattern {
		c.report(arm.Span, types.Array.Name, "S5: an Array is matched by its length, so every arm must be an array pattern", nil, c.u.Resolve(scrutinee))
		return false
	}
	c.bindArrayPattern(arm.Pattern, scrutinee, child, map[string]bool{})
	return true
}

// bindArrayPattern checks an array pattern against the type it must inhabit and
// binds what it names. The type is read once: the element type for every element
// pattern, and an array of it for a rest binding, which is a copy of the
// elements from the rest's own index on. A type that is not an array yet and not
// known to be another shape takes the array shape, because that is what the
// pattern says about the value it matches.
//
// bound holds the names this one pattern has already bound, so a name bound twice
// is reported where the second binding stands.
func (c *Checker) bindArrayPattern(pattern syntax.Pattern, array types.Type, child map[string]localBinding, bound map[string]bool) {
	resolved := c.u.Resolve(array)
	element, isArray := types.ArrayElement(resolved)
	if !isArray {
		fresh := c.freshType()
		if _, unknown := resolved.(types.Var); unknown && c.unify(pattern.Span, "array pattern", array, types.ArrayOf(fresh)) {
			element, isArray = fresh, true
		}
	}
	if !isArray {
		c.report(pattern.Span, types.Array.Name, "S5: an array pattern needs an Array", nil, resolved)
		element = c.freshType()
	}
	for _, item := range pattern.Elements {
		switch item.Kind {
		case syntax.VariablePattern:
			c.bindName(bound, child, item.Binding, element)
		case syntax.RestPattern:
			if item.Binding != nil {
				c.bindName(bound, child, item.Binding, types.ArrayOf(element))
			}
		default:
			c.bindElement(item, element, child, bound)
		}
	}
}

// bindName binds one name a pattern introduces, and reports it when the same
// pattern has already bound it. One name stands for one value, so a pattern that
// binds it twice states two values under one name, which nothing downstream can
// read: the emitted module would declare the name twice.
func (c *Checker) bindName(bound map[string]bool, child map[string]localBinding, binding *syntax.Binding, typ types.Type) {
	if bound[binding.Name] {
		c.report(binding.Span, binding.Name, "S12: a pattern binds the name "+binding.Name+" twice", nil, nil)
		return
	}
	bound[binding.Name] = true
	c.bindLocal(child, binding.Name, typ)
}

// bindElement checks one element pattern against the element type it matches and
// binds the names it introduces. A constructor element is checked as an arm's own
// constructor pattern is, one type down: the constructor's own type must be the
// element type, and each field it names binds that field's type.
func (c *Checker) bindElement(pattern syntax.Pattern, element types.Type, child map[string]localBinding, bound map[string]bool) {
	if pattern.Kind == syntax.ArrayPattern {
		c.bindArrayPattern(pattern, element, child, bound)
		return
	}
	if pattern.Name == "true" || pattern.Name == "false" {
		c.unify(pattern.Span, pattern.Name, element, types.Bool)
		return
	}
	con, known := c.constructors[pattern.Name]
	if !known {
		c.report(pattern.Span, pattern.Name, "S5: pattern is not an inhabitant of the scrutinee type", nil, element)
		return
	}
	if c.refuseOpaque(pattern.Span, con) {
		return
	}
	patternType, fields := c.instantiateConstructor(con)
	if f, ok := patternType.(types.Func); ok {
		patternType = f.Result()
	}
	c.unifyRule(pattern.Span, pattern.Name, "S5", element, patternType)
	c.bindFields(pattern, fields, child, bound)
}

// bindFields binds the fields a constructor pattern names. A field the
// constructor does not have is an error rather than a new binding, so a pattern
// cannot invent a name the value does not carry.
func (c *Checker) bindFields(pattern syntax.Pattern, fields map[string]types.Type, child map[string]localBinding, bound map[string]bool) {
	labels := map[string]bool{}
	for _, f := range pattern.Fields {
		if labels[f.Name] {
			c.report(f.Span, f.Name, "S12: duplicate pattern label", nil, nil)
		}
		labels[f.Name] = true
		if ft := fields[f.Name]; ft != nil {
			c.bindName(bound, child, &f.Binding, c.u.Resolve(ft))
		} else {
			c.report(f.Span, f.Name, "S5: pattern names no field of this constructor", nil, nil)
		}
	}
}

// elementRepresentations records the target representation of every constructor
// node in a pattern. The map uses pattern-node pointers because the emitter needs
// the exact nested node when it writes a tag test. The same walk records on each
// typed pattern the run-time tests of its case (syntax.Pattern.Tests).
func (c *Checker) elementRepresentations(pattern *syntax.Pattern) map[*syntax.Pattern]types.Representation {
	var found map[*syntax.Pattern]types.Representation
	var visit func(*syntax.Pattern)
	visit = func(node *syntax.Pattern) {
		switch node.Kind {
		case syntax.ConstructorPattern:
			if node.Name != "true" && node.Name != "false" {
				if constructor, known := c.constructors[node.Name]; known {
					if found == nil {
						found = map[*syntax.Pattern]types.Representation{}
					}
					found[node] = constructor.repr
				}
			}
			for i := range node.Fields {
				if node.Fields[i].Pattern != nil {
					visit(node.Fields[i].Pattern)
				}
			}
		case syntax.TypedPattern:
			// The emitter cannot resolve an alias or a declared type, so the tests of
			// the case the pattern takes travel with it. A pattern with none was
			// reported by takeCase.
			node.Tests, _ = c.u.CaseTests(c.boundUnions(c.expandAliases(node.Type)))
		case syntax.ArrayPattern, syntax.TuplePattern:
			for i := range node.Elements {
				visit(&node.Elements[i])
			}
		case syntax.OrPattern:
			for i := range node.Alternatives {
				visit(&node.Alternatives[i])
			}
		}
	}
	visit(pattern)
	return found
}

func filterRow(row types.Type, handled map[string]bool) types.Type {
	entries := []types.Entry{}
	removed := map[string]bool{}
	var tail types.Type = types.RowEmpty{}
	for {
		switch x := row.(type) {
		case types.RowCase:
			label := caseLabel(x)
			if handled[label] && !removed[label] {
				removed[label] = true
			} else {
				entries = append(entries, types.Entry{Label: label, Type: x.Value()})
			}
			row = x.Tail()
		case types.RowVar:
			tail = x
			row = types.RowEmpty{}
		case types.RowEmpty:
			row = nil
		default:
			row = nil
		}
		if row == nil {
			break
		}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		tail = types.Case(entries[i].Label, entries[i].Type, tail)
	}
	return tail
}

func (c *Checker) closeEffects(span syntax.Span, name string, t types.Type) {
	if err := c.u.CloseEffectRows(t); err != nil {
		c.reportUnify(span, name, err.Error(), t, nil, err)
	}
}

func (c *Checker) simplifyEffects(span syntax.Span, name string, t types.Type, constraints []types.Predicate) {
	if err := c.u.SimplifyEffectRows(t, constraints); err != nil {
		c.reportUnify(span, name, err.Error(), t, nil, err)
	}
}

// memberFunctionType is the declared type of `value.member` when value has a
// record type that declares member as a function, such as `Array.length` on a
// foreign record or a field of a record parameter. It is nil otherwise.
func (c *Checker) memberFunctionType(member *syntax.Select) types.Type {
	qualifier, ok := member.Value.(*syntax.Name)
	if !ok {
		return nil
	}
	var holder types.Type
	if id := c.bindings[qualifier]; id != 0 {
		holder = c.bindingTypes[id]
	} else {
		holder = c.env[qualifier.Text]
	}
	if holder == nil {
		return nil
	}
	record, ok := c.u.Resolve(holder).(types.RecordType)
	if !ok {
		return nil
	}
	for row := record.Row(); ; {
		extend, ok := row.(types.RowExtend)
		if !ok {
			return nil
		}
		if extend.Label == member.Field {
			return c.u.Instantiate(extend.Value())
		}
		row = extend.Tail()
	}
}

// carryHost keeps the Host mark of any branch on the type that joins the branches:
// unification ignores the mark, so the join has the type of whichever branch came
// first (design.md#foreign-host-type).
func (c *Checker) carryHost(joined types.Type, branches ...Expr) types.Type {
	for _, branch := range branches {
		if t := c.u.Resolve(branch.Info().Type); types.ContainsHost(t) {
			joined = types.CarryHost(c.u.Resolve(joined), t)
		}
	}
	return joined
}

// withBranchFact returns the facts of a branch after the condition `expression` is known
// to have the given truth value. Where the condition is `a and b` that holds, or `a or b`
// that fails, or a `not`, each part is a fact of its own, because the decider takes a
// compound as one opaque atom (design.md#narrowing).
func withBranchFact(prior []branchFact, expression syntax.Expr, value bool) []branchFact {
	facts := append(slices.Clone(prior), branchFact{expression: expression, value: value})
	switch n := expression.(type) {
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			return withBranchFact(facts, n.Operand, !value)
		}
	case *syntax.Binary:
		if (n.Operator == syntax.And && value) || (n.Operator == syntax.Or && !value) {
			return withBranchFact(withBranchFact(facts, n.Left, value), n.Right, value)
		}
	}
	return facts
}

// rigidVariable is the skolem a declared variable of service label stands for.
func (c *Checker) rigidVariable(label string, v types.Type) types.Type {
	switch v := v.(type) {
	case types.Var:
		return c.u.Skolem("service/"+label+"/"+v.Name, false, nil)
	case types.RowVar:
		return c.u.Skolem("service/"+label+"/"+v.Name, true, v.Lacks)
	}
	return v
}

func variableOf(t types.Type) (string, bool) {
	switch v := t.(type) {
	case types.Var:
		return v.Name, true
	case types.RowVar:
		return v.Name, true
	}
	return "", false
}

// writtenServiceSurface names a service of a type variable-bearing surface that
// the Effect requirement row in t writes out, rather than as the label alone.
// Such a surface is not the declared one, because a member's variables have no
// written binder (design.md#services).
func (c *Checker) writtenServiceSurface(t types.Type) string {
	found := ""
	var walk func(types.Type)
	walk = func(t types.Type) {
		if r, _, _, ok := types.EffectParts(c.u.Resolve(t)); ok && found == "" {
			if record, ok := r.(types.RecordType); ok {
				var entries []types.Entry
				for row := c.u.Resolve(record.Row()); ; {
					extend, ok := row.(types.RowExtend)
					if !ok {
						break
					}
					entries = append(entries, types.Entry{Label: extend.Label, Type: extend.Value()})
					row = c.u.Resolve(extend.Tail())
				}
				for _, entry := range entries {
					service, declared := c.services[entry.Label]
					if declared && hasVariables(service.typ) && !types.Equal(c.u.Resolve(entry.Type), c.u.Resolve(c.declaredSurface(entry.Label, service))) {
						found = entry.Label
					}
				}
			}
		}
		for _, child := range typeChildren(t) {
			walk(child)
		}
	}
	walk(t)
	return found
}

func hasVariables(t types.Type) bool {
	if _, ok := variableOf(t); ok {
		return true
	}
	for _, child := range typeChildren(t) {
		if hasVariables(child) {
			return true
		}
	}
	return false
}
