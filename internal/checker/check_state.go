package checker

import (
	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

// checkState is where the check of one module stands while it runs
// (design.md#checker-scope): the group being inferred, the unions not yet bound,
// and the context of the expression being inferred. The scope and the objects say
// what the module's names mean; this says how far the check has got.
type checkState struct {
	// open holds the group members still being inferred; uses share their type.
	open map[string]bool
	// pendingUnions is the value unions of this file not yet bound, by the name of
	// their placeholder, so a union that names an alias of another builds it first.
	pendingUnions map[string]syntax.Union
	// unionHoles names the placeholder of every union this file writes. A hole is
	// bound to the author's union, so a service surface leaves it alone.
	unionHoles map[string]bool
	// selfKeys is where the module writes Self as a record key in a value. A module with
	// no member has no label, so each is refused once members are known (grammar.md S15).
	selfKeys []syntax.Span
	// overLabel names the values over the module's own label (moduleMembers.overLabel),
	// found before any body is typed. typingOverLabel holds while one of them is typed,
	// so a use of the module's own public member reads the label there.
	overLabel       map[string]bool
	typingOverLabel bool
	// typingTest holds while a test body is typed. A test reads its own module as an
	// importer does, and only a test writes Self.layer (grammar.md S38).
	typingTest bool
	// joinOrigins is where each case of a join came from, by the join's open tail
	// variable and case label.
	joinOrigins map[string]map[string]syntax.Span

	// knownFacts is the set of check atoms known at the current point
	// (design.md#fact-lifetime): a check tested true by `if ok`. A `requires`
	// naming one of them is discharged by implication.
	knownFacts  []fact
	branchFacts []branchFact
	bounds      map[decider.Key]decider.Interval
	factTail    syntax.Expr
	// resultFact is set while a function body is held to its declared result fact.
	resultFact *resultFactCheck
	// resultFactTail says the current expression is a tail path of the function
	// whose result fact is being enforced.
	resultFactTail bool
	// currentBindingName is the name of the binding whose body is being inferred,
	// so a result-fact diagnostic names the function it belongs to.
	currentBindingName string
	// recursiveDemand is the precondition the binding being inferred will gain, while its
	// body is checked: a recursive call queues its demand against it.
	recursiveDemand *types.Precondition
	// entry is the kind of entry-form thunk the lambda being inferred sits in, and
	// pendingEntry the kind the next lambda inferred will take (entry.go).
	entry, pendingEntry hostEntry
	// readingPredicate is set while a signature predicate is checked as an
	// expression: a call whose result is Effect<R, E, bool> is a fact atom there,
	// and reads as the bool it reports (design.md#predicate-demands).
	readingPredicate bool
	activePredicates []types.Predicate
	// provides holds each provide of the module until refuseUnreadKeys judges its keys.
	provides []provideUse
	// members is which top-level values of the module belong to its service, inferred
	// before any body (design.md#module-members).
	members moduleMembers
	// slotCheck is set while validateType expands a declared type (design.md#value-parameters).
	slotCheck     *valueSlotCheck
	solvingFields bool
}
