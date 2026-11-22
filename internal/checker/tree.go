package checker

import (
	"fmt"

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
	// From is the label of the built record that supplies Label: Label itself, or for a
	// capital key of a provide, the module its layer gives (design.md#provide-a-module).
	// A need leaves it empty.
	From string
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
	// SuppliesOwnLabel says the test reads its own module's label through a value over
	// it, and supplies the label from the build it runs (Entry.SuppliesOwnLabel).
	SuppliesOwnLabel bool
}

// Entry is one binding a runner runs by name, and what its run reads besides the
// binding itself (design.md#run-entry).
type Entry struct {
	Name string
	// Requirements are the labels the run reads: the binding's R, the build's R when the
	// run builds the module, and the labels the module's default captures in place of
	// the module's own label when the run supplies it.
	Requirements []string
	// SuppliesOwnLabel says the binding reads its own module's label through a value
	// over it, such as a pub function that calls the module's own members. The run
	// builds the module, so it supplies the label from that build, and the label
	// leaves Requirements (design.md#module-members).
	SuppliesOwnLabel bool
}

// ImportRef records one P19b for the emitter.
type ImportRef struct {
	Path  string // resolved module path (File.Name of the target)
	Names []string
}

type Program struct {
	ModulePath string
	// Modules names module labels as this file does when a tool prints its types.
	Modules types.ModuleNames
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
	// BuildSteps are the module's `name <- effect` declarations in source order. Each
	// binding's Type is its Effect, and the name has that Effect's value. The module's
	// own main and each of its tests run every step before their body, a test on a
	// fresh build (design.md#build-steps, design.md#memoized-defaults).
	BuildSteps []Binding
	// Build is the Effect of running every build step in order: the steps' R and E
	// composed, with no value. It is nil when the module has no `<-` step.
	Build types.Type
	// LayerMembers are the exported members, sorted, that the module's default layer
	// gives, keyed by the module, each with its type in this module (design.md#module-label).
	// It is empty when the module is not a resource module or has no default.
	LayerMembers []types.Entry
	// Entries are the bindings a runner runs by name: main first, then each other value
	// of the module that is an Effect and needs no dictionary, in binding order
	// (design.md#run-entry).
	Entries []Entry
	// LayerCaptures are the labels, sorted, that the default layer reads once for its
	// members to close over (design.md#build-captures).
	LayerCaptures []string
	// Built names the module's values that each build makes: its build steps and the
	// members that read them. It is empty when the module has no `<-` step.
	Built []string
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
	// Note is the suffix Message ends with: the paths of two modules that print under
	// one name (design.md#r-is-written-as-a-union), and where each case of a joined
	// union came from (design.md#union-joins).
	Note string
	// Modules names the module labels of Left and Right as the checked file does.
	Modules types.ModuleNames
	// Part marks a diagnostic about one part of a literal, which a call that
	// received the literal names the parameter for.
	Part bool
}

func (d Diagnostic) Error() string {
	msg := d.Message
	if d.Mismatch == nil && (d.Left != nil || d.Right != nil) {
		msg += ": " + d.Modules.Print(d.Left) + " and " + d.Modules.Print(d.Right)
	}
	return fmt.Sprintf("%s:%d:%d: %s", d.File, d.Span.Start.Line, d.Span.Start.Column, msg)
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
