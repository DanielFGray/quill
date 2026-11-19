// Package checker infers expression types and checks static program rules.
package checker

import (
	"fmt"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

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
