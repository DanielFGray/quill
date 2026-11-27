package types

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Unify makes two types the same type, binding the variables in them.
//
// A unification that fails leaves nothing behind. The unifier remembers what it
// changed and undoes it, so a mismatch anywhere in a pair of types never leaves
// half of that pair's answers standing: the failure of the R argument of Effect
// takes back what the A and E arguments established. That is what makes one
// unification of two whole Effects a single question with one answer, which is
// the reason the row unifier has to work on two rows and a type at once.
func (u *Unifier) Unify(left, right Type) error {
	return u.UnifyTypes([]Type{left}, []Type{right})
}

// UnifyTypes unifies a type tuple in one transaction. Each position may have
// its own kind; protocol arguments need not be value types. A failed position
// restores every earlier binding in the tuple.
func (u *Unifier) UnifyTypes(left, right []Type) error {
	if len(left) != len(right) {
		return fmt.Errorf("type tuple arity mismatch")
	}
	// A failure rewinds to this call's own entry mark. Only a call outside every
	// Transact owns the trail and clears it.
	if u.transactions == 0 {
		u.trail = nil
		defer func() { u.trail = nil }()
	}
	mark := len(u.trail)
	u.seen = map[pairKey]bool{}
	registered := map[any]uint8{}
	for i := range left {
		u.outer, u.outerRight = left[i], right[i]
		if err := u.register(left[i], registered); err != nil {
			u.rewind(mark)
			return err
		}
		if err := u.register(right[i], registered); err != nil {
			u.rewind(mark)
			return err
		}
	}
	for i := range left {
		u.outer, u.outerRight = left[i], right[i]
		leftKind, err := u.typeKind(left[i])
		if err == nil {
			var rightKind *kindTerm
			rightKind, err = u.typeKind(right[i])
			if err == nil {
				err = u.kinds.unify(leftKind, rightKind)
			}
		}
		if err == nil {
			err = u.unify(left[i], right[i])
		}
		if err != nil {
			u.rewind(mark)
			if m, ok := err.(*MismatchError); ok {
				return &MismatchError{Left: left[i], Right: right[i], Path: m.Path, Reason: m.Reason, constraint: m.constraint, modules: m.modules}
			}
			return err
		}
	}
	return nil
}

// register reserves every input variable before row rewriting allocates fresh
// tails. An E tail must not capture a name still hidden inside the R argument.
// Node states distinguish completed sharing from a structural cycle at this
// public boundary; the internal walks can then trust that the input is a DAG.
func (u *Unifier) register(t Type, nodes map[any]uint8) error {
	if name, row, level, lacks, ok := variableName(t); ok {
		v, kindOK := u.lookup(name, row, level, lacks)
		if !kindOK {
			found, expected := "*", "Row"
			if row {
				found, expected = "Row", "*"
			}
			return u.mismatch("kind mismatch: found " + found + ", expected " + expected + " for variable " + name)
		}
		if row && v.bound != nil {
			return u.constrain(v.bound, v.lacks)
		}
		return nil
	}
	key := nodeKey(t)
	if key != nil {
		switch nodes[key] {
		case 1:
			return u.mismatch("type contains itself")
		case 2:
			return nil
		}
		nodes[key] = 1
		defer func() { nodes[key] = 2 }()
	}
	var parts []Type
	switch node := t.(type) {
	case Apply:
		parts = node.Args
	case ApplyVar:
		parts = node.Args
	case Func:
		parts = node.parts
	case RecordType:
		parts = node.parts
	case UnionType:
		parts = node.parts
	case RowExtend:
		parts = node.parts
	case RowCase:
		parts = node.parts
	case Slotted:
		parts = []Type{node.Shape()}
	case Primitive, RowEmpty:
		return nil
	default:
		return u.mismatch("missing type")
	}
	_, namedApp := t.(Apply)
	_, variableApp := t.(ApplyVar)
	expectedParts := 2
	if _, ok := t.(RecordType); ok {
		expectedParts = 1
	}
	if _, ok := t.(UnionType); ok {
		expectedParts = 1
	}
	if _, ok := t.(Func); ok {
		expectedParts = 2
	}
	if _, ok := t.(Slotted); ok {
		expectedParts = 1
	}
	if !namedApp && !variableApp && len(parts) < expectedParts {
		return u.mismatch("a type is missing a part it needs")
	}
	for _, part := range parts {
		if err := u.register(part, nodes); err != nil {
			return err
		}
	}
	return nil
}

// A MismatchError reports that two types do not unify.
//
// Left and Right are the two types the caller handed to Unify, because a message
// opens with the pair the reader wrote rather than the pair where the failure
// showed up. Path names the positions inside those types where it showed up, and
// Reason says what was wrong there.
//
// Reason is empty when the two printed types already show the difference, such as
// two different built-in types. Error then omits the colon.
type MismatchError struct {
	Left, Right Type
	Path        []string
	Reason      string
	// constraint is the id of the Distinct constraint whose failure this is, and
	// nil for any other failure (cases.go).
	constraint *int
	// modules names the module labels of the pair as the checked file does.
	modules ModuleNames
}

func (e *MismatchError) Error() string {
	return e.modules.Print(e.Left) + " and " + e.modules.Print(e.Right) + " do not unify" + e.Detail()
}

// Detail is the position and reason suffix of the message: ", at <path>" for each
// position the failure showed up in, then ": <reason>" when there is a reason.
// A caller that writes its own sentence appends Detail to it.
func (e *MismatchError) Detail() string {
	var b strings.Builder
	for _, at := range e.Path {
		b.WriteString(", at ")
		b.WriteString(at)
	}
	if e.Reason != "" {
		b.WriteString(": ")
		b.WriteString(e.Reason)
	}
	return b.String()
}

// unify is the work behind Unify: no rollback and no outer pair, so it can be
// called from anywhere inside a unification.
//
// A type is not always a tree. Let-polymorphism instantiates one type at several
// sites, and a row's tail is reachable from every position it appears in, so the
// same node is often in two places at once. Unifying a pair that names such a node
// therefore reaches the same pair again, and again, once per path to it: a type
// whose every node names the one below it twice has two to the power of its depth
// paths, and a walk without a memory of where it has been never finishes. The
// pairs already unified are therefore remembered, and a pair met a second time is
// answered from that memory. Keying on the pair rather than on one side is what
// makes the answer right: the same node against two different types is two
// different questions.
func (u *Unifier) unify(left, right Type) error {
	left, right = u.headQualifiers(left), u.headQualifiers(right)
	if app, ok := left.(ApplyVar); ok {
		if bound, ok := u.deref(app.Head).(Apply); ok {
			return u.unify(Apply{Con: bound.Con, Args: append(slices.Clone(bound.Args), app.Args...)}, right)
		}
		return u.unifyApplyVar(app, right)
	}
	if app, ok := right.(ApplyVar); ok {
		if bound, ok := u.deref(app.Head).(Apply); ok {
			return u.unify(left, Apply{Con: bound.Con, Args: append(slices.Clone(bound.Args), app.Args...)})
		}
		return u.unifyApplyVar(app, left)
	}
	switch v := left.(type) {
	case Var:
		return u.unifyVar(v, right)
	case RowVar:
		return u.unifyRowVar(v, right)
	}
	switch v := right.(type) {
	case Var:
		return u.unifyVar(v, left)
	case RowVar:
		return u.unifyRowVar(v, left)
	}
	// A slot that holds an unsolved qualifier variable is not part of the shape: the solver
	// chooses it, so unification reads the type under it (section 3.1).
	if slotted, ok := left.(Slotted); ok && isQVar(slotted.Outer()) {
		return u.unify(slotted.Rest(), right)
	}
	if slotted, ok := right.(Slotted); ok && isQVar(slotted.Outer()) {
		return u.unify(left, slotted.Rest())
	}
	if union, ok := left.(UnionType); ok {
		if other, ok := right.(UnionType); ok {
			return u.unifyRows(union.Row(), other.Row())
		}
		return u.unifyCase(right, union)
	}
	if union, ok := right.(UnionType); ok {
		return u.unifyCase(left, union)
	}
	if app, ok := left.(Apply); ok {
		if other, ok := right.(Apply); ok {
			return u.unifyApply(app, other)
		}
	}
	// A refined type is nominal (design.md#refined-types-are-nominal): it unifies only with itself, the same
	// name, and never with its base. Widening to the base is the checker's flow
	// rule, not unification.
	if refined, _, ok := NamedOuter(left); ok {
		if other, _, ok := NamedOuter(right); ok && other == refined {
			return nil
		}
		return u.mismatch(refined.Name + " is a refined type and does not unify with " + u.Modules.Print(right))
	}
	if _, _, ok := NamedOuter(right); ok {
		return u.kindMismatch(left, right)
	}
	// An inline refinement is structural and checked by implication, never
	// unified (design.md#refined-types-are-nominal): the checker's flow rule
	// handles it, so the unifier only recognises two structurally equal
	// inline refinements and refuses any other pairing.
	if _, _, ok := WhereOuter(left); ok {
		_, _, isInline := WhereOuter(right)
		if isInline && Equal(left, right) {
			return nil
		}
		return u.mismatch("an inline refinement does not unify with " + u.Modules.Print(right))
	}
	if _, _, ok := WhereOuter(right); ok {
		return u.mismatch("an inline refinement does not unify with " + u.Modules.Print(left))
	}
	if u.seenPair(left, right) {
		return nil
	}
	return u.unifyNodes(left, right)
}

// unifyApplyVar solves only trailing constructor parameters. This is the
// first-order rule from Jones, "A system of constructor classes" (1995):
// matching f<a> with C<x,y> binds f to C<x> and then compares a with y.
func (u *Unifier) unifyApplyVar(left ApplyVar, right Type) error {
	if variable, ok := right.(Var); ok {
		return u.unifyVar(variable, left)
	}
	if app, ok := right.(Apply); ok {
		if len(app.Args) < len(left.Args) {
			return u.mismatch(u.Modules.Print(app) + " has fewer arguments than " + u.Modules.Print(left))
		}
		fixed := len(app.Args) - len(left.Args)
		if err := u.kinds.unify(u.kinds.variable(left.Head.Name), constructorKind(app.Con, fixed)); err != nil {
			return err
		}
		if err := u.checkPartial(app, fixed); err != nil {
			return err
		}
		prefix := Apply{Con: app.Con, Args: slices.Clone(app.Args[:fixed])}
		if err := u.unify(left.Head, prefix); err != nil {
			return err
		}
		for i := range left.Args {
			if err := u.unify(left.Args[i], app.Args[fixed+i]); err != nil {
				return err
			}
		}
		return nil
	}
	if other, ok := right.(ApplyVar); ok && len(left.Args) == len(other.Args) {
		leftKind, err := u.typeKind(left.Head)
		if err != nil {
			return err
		}
		rightKind, err := u.typeKind(other.Head)
		if err != nil {
			return err
		}
		if err := u.kinds.unify(leftKind, rightKind); err != nil {
			return err
		}
		if err := u.unify(left.Head, other.Head); err != nil {
			return err
		}
		for i := range left.Args {
			if err := u.unify(left.Args[i], other.Args[i]); err != nil {
				return err
			}
		}
		return nil
	}
	if _, ok := right.(ApplyVar); ok {
		// Same head kind, different argument counts: the printed types show it.
		return u.mismatch("")
	}
	return u.kindMismatch(left, right)
}

func (u *Unifier) checkPartial(app Apply, count int) error {
	if count > len(app.Con.Params) {
		return u.mismatch(u.Modules.Print(app) + " has more arguments than " + app.Con.Name + " takes")
	}
	for i := 0; i < count; i++ {
		got, err := u.typeKind(app.Args[i])
		if err != nil {
			return err
		}
		want := starKind()
		if app.Con.Params[i].Row {
			want = rowKind()
		}
		if err := u.kinds.unify(got, want); err != nil {
			return err
		}
	}
	return nil
}

func (u *Unifier) seenPair(left, right Type) bool {
	key := pairKey{left: nodeKey(left), right: nodeKey(right)}
	if key.left != nil && key.right != nil {
		if u.seen[key] {
			return true
		}
		u.seen[key] = true
	}
	return false
}

// unifyNodes is unify without the memory of what has been unified. The keys are
// remembered for the length of one Unify call, because a pair that unified under
// one set of bindings says nothing about another.
func (u *Unifier) unifyNodes(left, right Type) error {
	switch left := left.(type) {
	case RecordType:
		other, ok := right.(RecordType)
		if !ok {
			return u.kindMismatch(left, right)
		}
		return u.unifyRows(left.Row(), other.Row())
	case Apply:
		o, ok := right.(Apply)
		if !ok {
			return u.kindMismatch(left, right)
		}
		return u.unifyApply(left, o)
	case Func:
		o, ok := right.(Func)
		if !ok {
			return u.kindMismatch(left, right)
		}
		leftParameters, rightParameters := left.Parameters(), o.Parameters()
		if len(leftParameters) != len(rightParameters) {
			// The printed function types show the different parameter lists.
			return u.mismatch("")
		}
		for i, parameter := range leftParameters {
			if err := u.unify(parameter, rightParameters[i]); err != nil {
				return err
			}
		}
		if err := u.unify(left.Result(), o.Result()); err != nil {
			return err
		}
		return u.comparePreconditions(left, o)
	case Primitive:
		o, ok := right.(Primitive)
		if !ok {
			return u.kindMismatch(left, right)
		}
		if left != o {
			// The printed built-in types already show the difference.
			return u.mismatch("")
		}
		return nil
	case RowEmpty:
		if _, ok := right.(RowEmpty); ok {
			return nil
		}
	}
	// Everything else is a row, and a row only unifies with a row.
	return u.unifyRows(left, right)
}

// A pairKey names a pair of type nodes by the identity of each side. A nil on
// either side means that side cannot be shared, so the pair is never remembered.
type pairKey struct {
	left, right any
}

// A deferredPrecondition is a pair of function types whose preconditions could not be
// compared when the types unified, because a protocol fact in one of them selects no
// implementation until more types are known.
type deferredPrecondition struct {
	left, right Func
	site        any
}

// A PreconditionMismatch is a deferred comparison that failed. Site is the Unifier's Site
// when the two function types unified.
type PreconditionMismatch struct {
	Site any
	Err  *MismatchError
}

// comparePreconditions compares the `requires` demands of two function types that
// unified. When either demand still holds a fact that selects no implementation, the
// answer can change as inference goes on, so the pair waits for SettlePreconditions.
func (u *Unifier) comparePreconditions(left, right Func) error {
	reason, open := u.preconditionDifference(left, right)
	if open {
		n := len(u.deferred)
		u.deferred = append(u.deferred, deferredPrecondition{left: left, right: right, site: u.Site})
		u.record(func() { u.deferred = u.deferred[:n] })
		return nil
	}
	if reason != "" {
		return u.mismatch(reason)
	}
	return nil
}

// SettlePreconditions compares the deferred pairs once the enclosing types are solved
// (design.md#precondition-discharge). A fact that still selects nothing compares as an
// atom: equal only to the same fact on the same arguments.
func (u *Unifier) SettlePreconditions() []PreconditionMismatch {
	deferred := u.deferred
	u.deferred = nil
	var failed []PreconditionMismatch
	for _, d := range deferred {
		if reason, _ := u.preconditionDifference(d.left, d.right); reason != "" {
			failed = append(failed, PreconditionMismatch{Site: d.site, Err: &MismatchError{Left: d.left, Right: d.right, Reason: reason, modules: u.Modules}})
		}
	}
	return failed
}

// preconditionDifference says how the demands of two function types differ, and is empty
// when they are the same demand. A function with a precondition and one without differ:
// the precondition is part of the type, so treating them as one would drop a demand an
// alias must inherit (design.md#preconditions). Each protocol fact expands under the
// parameter types known now; open reports that a fact stayed unexpanded.
func (u *Unifier) preconditionDifference(left, right Func) (reason string, open bool) {
	a, openLeft := u.expandPrecondition(left)
	b, openRight := u.expandPrecondition(right)
	open = openLeft || openRight
	switch {
	case a == nil && b == nil:
		return "", open
	case a == nil || b == nil:
		return "one function has a requires clause and the other does not", open
	case !equalPrecondition(a, b):
		return "requires clauses differ", open
	}
	return "", open
}

// expandPrecondition is a function type's demand with its protocol facts expanded under
// the types now known.
func (u *Unifier) expandPrecondition(f Func) (*Precondition, bool) {
	if f.precondition == nil || u.expandFacts == nil {
		return f.precondition, false
	}
	return u.expandFacts(f.precondition, f.Parameters())
}

// unifyVar binds a type variable to what it is being unified with.
//
// A variable that is already bound is not bound again: it stands for what it was
// bound to, so the unification happens between that type and the other side. This
// is what lets one variable stand for a whole application with a row inside it
// and lets a later unification force that row.
func (u *Unifier) unifyVar(left Var, right Type) error {
	if IsRow(right) {
		return u.mismatch("a row cannot stand for a type")
	}
	_, kindOK := u.lookup(left.Name, false, left.Level, nil)
	if !kindOK {
		return u.mismatch(left.Name + " is a row variable and cannot stand for a type")
	}
	if v, ok := right.(Var); ok && v.Name == left.Name {
		return nil
	}
	l, r := u.deref(left), u.deref(right)
	lv, leftFree := l.(Var)
	rv, rightFree := r.(Var)
	if leftFree && rightFree && lv.Name == rv.Name {
		return nil
	}
	if !leftFree {
		if rightFree {
			return u.bind(u.vars[rv.Name], left)
		}
		return u.unify(l, r)
	}
	// Bind the flexible side: a skolem is never the target while the other
	// side is a variable that can move.
	if rightFree && (u.vars[lv.Name].rigid || lv.Level < rv.Level && !u.vars[rv.Name].rigid) {
		return u.bind(u.vars[rv.Name], left)
	}
	return u.bind(u.vars[lv.Name], right)
}

// unifyRowVar binds a row variable to what it is being unified with. A variable
// that is already bound stands for what it was bound to, so the unification
// happens between that row and the other side.
func (u *Unifier) unifyRowVar(left RowVar, right Type) error {
	o, isRowVar := right.(RowVar)
	if !isRowVar && !IsRow(right) {
		return u.mismatch("a type cannot stand for a row")
	}
	target, kindOK := u.lookup(left.Name, true, left.Level, left.Lacks)
	if !kindOK {
		return u.mismatch(left.Name + " is a type variable and cannot stand for a row")
	}
	if target.bound != nil {
		if err := u.constrain(target.bound, target.lacks); err != nil {
			return err
		}
		return u.unify(target.bound, right)
	}
	if isRowVar {
		bound := u.deref(o)
		if rv, ok := bound.(RowVar); ok {
			return u.bindRowVarToVar(left, rv)
		}
		right = bound
	}
	return u.bind(target, right)
}

// unifyApply unifies the arguments of two applications of the same constructor.
func (u *Unifier) unifyApply(left, right Apply) error {
	if !sameCon(left.Con, right.Con) {
		if reason, mixed := u.effectForLayer(left, right); mixed {
			return u.mismatch(reason)
		}
		if left.Con.Name == right.Con.Name {
			// Two declarations with one name, such as the same type from two modules.
			// The printed types look alike, so the reason says why they differ.
			return u.mismatch("two different types are both named " + left.Con.Name)
		}
		return u.mismatch("")
	}
	if len(left.Args) != len(right.Args) {
		return u.mismatch("")
	}
	if err := u.checkApply(left); err != nil {
		return err
	}
	if err := u.checkApply(right); err != nil {
		return err
	}
	if u.seenPair(left, right) {
		return nil
	}
	for i := range left.Args {
		if err := u.unifyAt(positionName(left.Con, i), left.Args[i], right.Args[i]); err != nil {
			return err
		}
	}
	return nil
}

// checkApply enforces the arity and row kinds declared by the constructor.
// Checking only pairs would let a malformed application enter through a variable.
func (u *Unifier) checkApply(t Apply) error {
	if len(t.Args) > len(t.Con.Params) {
		return u.mismatch(t.Con.Name + " expects at most " + strconv.Itoa(len(t.Con.Params)) + " arguments, found " + strconv.Itoa(len(t.Args)))
	}
	for i, arg := range t.Args {
		got, err := u.typeKind(arg)
		if err != nil {
			return err
		}
		want := starKind()
		if t.Con.Params[i].Row {
			want = rowKind()
		}
		u.at(positionName(t.Con, i))
		err = u.kinds.unify(got, want)
		u.off()
		if err != nil {
			return err
		}
	}
	return nil
}

// unifyAt records the constructor position or row label that fails.
func (u *Unifier) unifyAt(name string, left, right Type) error {
	u.at(name)
	err := u.unify(left, right)
	u.off()
	return err
}

// unifyRows unifies two rows.
//
// A row is a set of labelled members plus whatever stands for the rest of it, so
// the members that share a label are unified one by one and the members that one
// side has alone are the business of the tails. This is where a requirements row
// meets an effect row, and it is the operation a provide is.
func (u *Unifier) unifyRows(left, right Type) error {
	left, right = u.Resolve(left), u.Resolve(right)

	// Two row variables are the one case that does not need reading: the younger
	// moves to the older and both rows are that row.
	if l, ok := left.(RowVar); ok {
		if r, isRowVar := right.(RowVar); isRowVar {
			return u.bindRowVarToVar(l, r)
		}
	}

	a, err := splitRow(left)
	if err != nil {
		return u.mismatch(err.Error())
	}
	b, err := splitRow(right)
	if err != nil {
		return u.mismatch(err.Error())
	}
	if len(a.entries) > 0 && len(b.entries) > 0 && a.notation != b.notation {
		return u.mismatch("one row is a record and the other is a union of cases")
	}
	if err := u.constrain(a.rest, rowLacks(a)); err != nil {
		return err
	}
	if err := u.constrain(b.rest, rowLacks(b)); err != nil {
		return err
	}

	onlyLeft, onlyRight, err := u.mergeEntries(a, b)
	if err != nil {
		return err
	}

	// Each side's tail must supply the members the other side has alone, and a
	// tail that is not a row variable cannot grow. Every label with nowhere to go
	// is named at once: a user who provided the wrong row is told all of them,
	// not only the first one the walk reached.
	leftRest, leftGrows := a.rest.(RowVar)
	rightRest, rightGrows := b.rest.(RowVar)
	if (len(onlyRight) > 0 && !leftGrows) || (len(onlyLeft) > 0 && !rightGrows) {
		return u.mismatch(u.strayedLabels(onlyLeft, onlyRight))
	}

	// One row variable standing for the rest of both rows. A label one row holds and
	// the other does not would have to come out of that one variable, which stands
	// behind both rows, so the row that already holds the label would then hold it
	// twice. A row cannot hold a label twice, so two rows that share their open part
	// are the same row only when they hold the same members.
	if leftGrows && rightGrows && leftRest.Name == rightRest.Name {
		repeated := labelsOf(slices.Concat(onlyLeft, onlyRight))
		if len(repeated) == 0 {
			return nil
		}
		return u.mismatch(
			"row labels " + strings.Join(repeated, ", ") +
				" are held by one row and would have to be held by the row behind both, which would hold them twice")
	}

	// After both tails have grown, the tails themselves are compared, so two that
	// turned out to be the same variable are bound to each other here.
	leftTail, err := u.grow(a.rest, onlyRight, b.notation)
	if err != nil {
		return u.growFailure(err)
	}
	rightTail, err := u.grow(b.rest, onlyLeft, a.notation)
	if err != nil {
		return u.growFailure(err)
	}
	return u.unify(leftTail, rightTail)
}

// mergeEntries unifies the members the two rows share and reports the members
// only one of them has. Both sides arrive in label order, so one walk finds
// every shared label and both sets of leftovers.
func (u *Unifier) mergeEntries(a, b rowView) (onlyLeft, onlyRight []Entry, err error) {
	i, j := 0, 0
	for i < len(a.entries) && j < len(b.entries) {
		x, y := a.entries[i], b.entries[j]
		switch strings.Compare(x.Label, y.Label) {
		case -1:
			onlyLeft = append(onlyLeft, x)
			i++
		case 1:
			onlyRight = append(onlyRight, y)
			j++
		default:
			if x.Variance != y.Variance {
				return nil, nil, u.mismatch("row label " + x.Label + " has different variance declarations")
			}
			if err := u.unifyAt(x.Label, x.Type, y.Type); err != nil {
				return nil, nil, err
			}
			i++
			j++
		}
	}
	return append(onlyLeft, a.entries[i:]...), append(onlyRight, b.entries[j:]...), nil
}

// growFailure is the unification failure for an error from grow. A mismatch
// already names its types and, when a Distinct constraint refused the growth,
// that constraint, so the checker can report the constraint once; any other
// error becomes a mismatch here.
func (u *Unifier) growFailure(err error) error {
	if m, ok := err.(*MismatchError); ok {
		return m
	}
	return u.mismatch(err.Error())
}

// grow makes a row variable stand for the given members and for whatever is left
// over. It returns the variable that stands for the rest, not the row it now is,
// because that variable is what the other tail must then be compared with.
func (u *Unifier) grow(rest Type, entries []Entry, notation rowNotation) (Type, error) {
	if len(entries) == 0 {
		return rest, nil
	}
	rv := rest.(RowVar)
	target, kindOK := u.lookup(rv.Name, true, rv.Level, rv.Lacks)
	if !kindOK {
		return nil, fmt.Errorf("%s is a type variable and cannot stand for a row", rv.Name)
	}

	// Record tails lack the labels just inserted; scoped error tails may repeat.
	lacks := target.lacks
	if notation == recordNotation {
		lacks = unionLabels(lacks, labelsOf(entries))
	}
	fresh := u.fresh(true, lacks)
	if err := u.bindRow(target, joinRow(notation, entries, fresh.typ())); err != nil {
		return nil, err
	}
	return fresh.typ(), nil
}

// bind points a variable at a type.
//
// Preserve a variable indirection on the right. Its level is the pruning boundary
// for an older binding; expanding it here would force every younger binding to
// revisit the entire older type. Resolve compresses chains when their result is
// needed.
func (u *Unifier) bind(target *variable, right Type) error {
	if target.rigid {
		return u.rigidMismatch(target)
	}
	if target.row {
		return u.bindRow(target, right)
	}
	if err := u.adjust(target, right); err != nil {
		return err
	}
	if u.bindLog != nil {
		*u.bindLog = append(*u.bindLog, target)
	}
	u.record(func() { target.bound = nil })
	target.bound = right
	return u.wake(target.name)
}

// bindRow binds a row variable to a row.
//
// The row must not hold a label the variable lacks, because such a label is
// already in the row somewhere else and the row would then hold it twice. The
// labels the variable lacks pass onto whatever stands for the rest of the row,
// so a later unification cannot put one of them there either.
func (u *Unifier) bindRow(target *variable, row Type) error {
	if target.rigid {
		return u.rigidMismatch(target)
	}
	if err := u.adjust(target, row); err != nil {
		return err
	}
	// The row is read after resolving, because a label can arrive through a tail
	// that was bound since the caller last saw it, and a label the variable lacks
	// must be caught wherever it turns up.
	row = u.Resolve(row)
	view, err := splitRow(row)
	if err != nil {
		return u.mismatch(err.Error())
	}
	for _, entry := range view.entries {
		if slices.Contains(target.lacks, entry.Label) {
			return u.mismatch(
				"row variable " + target.name + " cannot hold " + entry.Label + ", which the row already has elsewhere")
		}
	}
	if err := u.constrain(view.rest, unionLabels(target.lacks, rowLacks(view))); err != nil {
		return err
	}
	if u.bindLog != nil {
		*u.bindLog = append(*u.bindLog, target)
	}
	u.record(func() { target.bound = nil })
	target.bound = row
	return u.wake(target.name)
}

// bindRowVarToVar binds one row variable to another: the younger to the older, so
// the row made in the deeper scope is the one that moves. The older takes the
// union of the two lacks sets, because the row that stands for both must lack
// every label either of them lacks.
func (u *Unifier) bindRowVarToVar(left, right RowVar) error {
	if left.Name == right.Name {
		return nil
	}
	young, youngOK := u.lookup(left.Name, true, left.Level, left.Lacks)
	old, oldOK := u.lookup(right.Name, true, right.Level, right.Lacks)
	if !youngOK || !oldOK {
		return u.mismatch("a row variable and a type variable cannot stand for each other")
	}
	if young.level < old.level {
		young, old = old, young
	}
	if young.rigid && !old.rigid {
		// The flexible variable is the one bound. It must be at least as deep as
		// the skolem, or the skolem escapes through it.
		if old.level < young.level {
			return u.escapeMismatch(young, old)
		}
		young, old = old, young
	}
	if young.rigid {
		return u.rigidMismatch(young)
	}

	wasLevel, wasLacks := young.level, old.lacks
	u.record(func() {
		young.level = wasLevel
		young.bound = nil
		old.lacks = wasLacks
	})
	old.lacks = unionLabels(old.lacks, young.lacks)
	young.level = old.level
	young.bound = old.typ()
	return u.wake(young.name)
}

// addLacks retains every constraint declared for a variable, including aliases.
// constrain checks those labels against an already bound row.
func (u *Unifier) addLacks(name string, labels []string) {
	if len(labels) == 0 {
		return
	}
	v, ok := u.vars[name]
	if !ok || !v.row {
		return
	}
	was := v.lacks
	next := unionLabels(was, labels)
	if slices.Equal(was, next) {
		return
	}
	u.record(func() { v.lacks = was })
	v.lacks = next
}

// constrain checks labels against an already known tail or records them on an
// open tail. Every prefix imposes this constraint, not only explicit RowVar.Lacks.
func (u *Unifier) constrain(t Type, labels []string) error {
	if t == nil || len(labels) == 0 {
		return nil
	}
	t = u.deref(t)
	if _, ok := t.(RowEmpty); ok {
		return nil
	}
	if v, ok := t.(RowVar); ok {
		u.addLacks(v.Name, labels)
		return nil
	}
	view, err := splitRow(t)
	if err != nil {
		return u.mismatch(err.Error())
	}
	for _, entry := range view.entries {
		if slices.Contains(labels, entry.Label) {
			return u.mismatch("row label " + entry.Label + " cannot appear in this row")
		}
	}
	return u.constrain(view.rest, unionLabels(labels, labelsOf(view.entries)))
}

// adjust walks the right-hand side of a binding once. It fails when the variable
// being bound occurs in it, and it lowers every variable it reaches to the level
// of the binding, so a type made deeper cannot end up standing for a variable
// from an outer scope.
//
// A variable whose level is already below the binding's level is left alone and is
// not walked into. Everything reachable from such a variable is at or below its
// own level, so the variable being bound cannot be in there, and that test is what
// keeps the walk off the parts of a type that cannot matter.
//
// This is the level-based occurs check. A reader who replaces it with a walk that
// visits every variable will not get a wrong answer, and will get an answer that
// costs as much again for every binding, which on a deep type is the difference
// between finishing and not finishing.
func (u *Unifier) adjust(target *variable, t Type) error {
	return u.adjustSeen(target, t, map[any]bool{})
}

// adjustSeen is adjust with the variables it has already been through, so a type
// that mentions one variable twice is walked once.
//
// The nodes it has been inside are remembered too, for the reason unify remembers
// them: a node that appears at several positions is one node, and walking into it
// once per position is what turns a deep type into an unfinishable one. Every
// variable under a node is reached on the first visit, so a later visit has
// nothing left to do.
func (u *Unifier) adjustSeen(target *variable, t Type, seen map[any]bool) error {
	key := nodeKey(t)
	if key != nil {
		if seen[key] {
			return nil
		}
		seen[key] = true
	}
	switch t := t.(type) {
	case Var:
		return u.adjustVar(target, t, seen)
	case RowVar:
		return u.adjustVar(target, t, seen)
	case RecordType:
		return u.adjustSeen(target, t.Row(), seen)
	case UnionType:
		return u.adjustSeen(target, t.Row(), seen)
	case RowExtend:
		return u.adjustRow(target, t, seen)
	case RowCase:
		return u.adjustRow(target, t, seen)
	case Apply:
		if err := u.checkApply(t); err != nil {
			return err
		}
		for _, arg := range t.Args {
			if err := u.adjustSeen(target, arg, seen); err != nil {
				return err
			}
		}
		return nil
	case ApplyVar:
		if err := u.adjustVar(target, t.Head, seen); err != nil {
			return err
		}
		for _, arg := range t.Args {
			if err := u.adjustSeen(target, arg, seen); err != nil {
				return err
			}
		}
		return nil
	case Func:
		for _, part := range t.parts {
			if err := u.adjustSeen(target, part, seen); err != nil {
				return err
			}
		}
		return nil
	}
	return nil
}

// adjustRow walks a row member's type and the rest of the row.
func (u *Unifier) adjustRow(target *variable, row Type, seen map[any]bool) error {
	view, err := splitRow(row)
	if err != nil {
		return u.mismatch(err.Error())
	}
	if err := u.constrain(view.rest, rowLacks(view)); err != nil {
		return err
	}
	if err := u.adjustSeen(target, view.rest, seen); err != nil {
		return err
	}
	for _, entry := range view.entries {
		if err := u.adjustSeen(target, entry.Type, seen); err != nil {
			return err
		}
	}
	return nil
}

// adjustVar is adjust at one variable.
func (u *Unifier) adjustVar(target *variable, t Type, seen map[any]bool) error {
	name, row, level, lacks, _ := variableName(t)
	v, kindOK := u.lookup(name, row, level, lacks)
	if !kindOK {
		return u.mismatch("variable " + name + " is used as both a type and a row")
	}
	if v == target {
		// The variable being bound is inside the type it would be bound to, so
		// the binding would be a type inside itself. The type is named whole,
		// because "would be infinite" with nothing else is not a message a
		// reader can act on.
		kind := "a type"
		if v.row {
			kind = "a row"
		}
		return u.mismatch(
			u.Modules.Print(target.typ()) + " occurs in its binding, which would make " + kind + " contain itself")
	}
	if v.rigid && v.level > target.level {
		return u.escapeMismatch(v, target)
	}
	if v.level < target.level {
		return nil
	}
	if seen[v] {
		return nil
	}
	seen[v] = true
	if v.level > target.level {
		u.lower(v, target.level)
	}
	if v.bound == nil {
		return nil
	}
	return u.adjustSeen(target, v.bound, seen)
}

// mismatch builds the error for two types that do not unify. It is the one place
// the unifier builds a message, so every message has the same shape, every one of
// them names the types it is about, and none of them is an error string from
// further down that has lost the position it was found at.
func (u *Unifier) mismatch(reason string) error {
	return u.mismatchAt(slices.Clone(u.pos), reason)
}

// mismatchAt is the error for the pair Unify was given, failed at path.
func (u *Unifier) mismatchAt(path []string, reason string) *MismatchError {
	return &MismatchError{Left: u.outer, Right: u.outerRight, Path: path, Reason: reason, modules: u.Modules}
}

// kindMismatch is the reason for two types of different kinds, such as a named
// type and a built-in type. The printed types do not say which kind each one is,
// so the reason names both.
func (u *Unifier) kindMismatch(left, right Type) error {
	return u.mismatch(u.Modules.Print(left) + " is " + kindName(left) + " and " + u.Modules.Print(right) + " is " + kindName(right))
}

// kindName says what a type is, in the words a Quill source file uses.
func kindName(t Type) string {
	switch t := t.(type) {
	case Primitive:
		return "a built-in type"
	case Apply:
		if sameCon(t.Con, Tuple2) || sameCon(t.Con, Tuple3) {
			return "a tuple"
		}
		return "a named type"
	case ApplyVar:
		return "a type variable applied to arguments"
	case Func:
		return "a function"
	case RecordType:
		return "a record"
	case UnionType:
		return "a union"
	case Slotted:
		if _, named := t.Outer().(Named); named {
			return "a refined type"
		}
		return "an inline refinement"
	case Var:
		return "a type variable"
	case RowVar, RowExtend, RowCase, RowEmpty:
		return "a row"
	}
	return "a type"
}

// at records a position the unifier has entered, so a failure there can say
// where it was.
func (u *Unifier) at(name string) {
	u.pos = append(u.pos, name)
}

// off leaves the position entered last.
func (u *Unifier) off() {
	u.pos = u.pos[:len(u.pos)-1]
}

// strayedLabels says that labels are in one row and not the other, which is what
// a user sees when they provide the wrong thing. The message names every such
// label, because naming only the first leaves the reader to run the compiler
// again to find the rest.
func (u *Unifier) strayedLabels(expected, found []Entry) string {
	left, right := strings.Join(u.printedLabels(expected), ", "), strings.Join(u.printedLabels(found), ", ")
	if left == "" {
		left = "none"
	}
	if right == "" {
		right = "none"
	}
	return "row labels differ: expected " + left + "; found " + right
}

// printedLabels is each label as a message names it: a module label under its
// module's name, not its path (design.md#r-is-written-as-a-union).
func (u *Unifier) printedLabels(entries []Entry) []string {
	labels := labelsOf(entries)
	for i, label := range labels {
		if name, isModule := u.Modules.Module(label); isModule {
			labels[i] = name
		}
	}
	return labels
}

// positionName names argument i of a constructor for an error message: the name
// the constructor gives that argument, or its position when it gives none. A
// constructor that says what its arguments are called is what lets a message say
// E instead of type, which is the whole difference between a message a user can
// act on and one they cannot.
func positionName(con Con, i int) string {
	if i < len(con.Params) && con.Params[i].Name != "" {
		return con.Params[i].Name
	}
	return "argument " + strconv.Itoa(i+1)
}

// rigidMismatch is the error for a binding of a skolem. The variable stands for
// whatever type the caller chooses, so the definition that declares it cannot
// fix it to one.
func (u *Unifier) rigidMismatch(v *variable) error {
	return u.mismatch(u.Modules.Print(v.typ()) + " is declared in the signature and stands for any type the caller chooses")
}

// escapeMismatch is the error for binding an older flexible variable to a type
// that holds a younger skolem: the skolem would outlive the definition that
// declares it.
func (u *Unifier) escapeMismatch(skolem, older *variable) error {
	return u.mismatch(u.Modules.Print(skolem.typ()) + " is declared by an inner definition and cannot escape into " + u.Modules.Print(older.typ()))
}

// unifyCase unifies a plain type with a union: the union's row closes to the one
// case the type is (design.md#union-joins). A flexible tail closes to the empty
// row; a rigid tail refuses, because the caller chose it.
// Whether the case may be in the union at all is the checker's Distinct predicate.
func (u *Unifier) unifyCase(t Type, union UnionType) error {
	label, ok := CaseLabel(t)
	if !ok {
		return u.mismatch(u.Modules.Print(t) + " has no tag at run time, so it cannot be a case of " + u.Modules.Print(union))
	}
	return u.unifyRows(union.Row(), Case(label, t, RowEmpty{}))
}

// rowLacks is the labels a row's members hold, which its tail must lack. A case
// row has none: E keeps scoped labels (design.md#e-scoped-labels), and whether a
// union's cases can be told apart is the checker's Distinct predicate
// (design.md#value-unions), not a constraint on the row.
func rowLacks(view rowView) []string {
	if view.notation == unionNotation {
		return nil
	}
	return labelsOf(view.entries)
}

// effectForLayer is the reason for an Effect where a Layer is expected, or the other
// way round (design.md#layer-type). A namespace alone reads the provided module, an
// Effect whose R is that one module, open at its use, so the reason then names the
// module's layer.
func (u *Unifier) effectForLayer(left, right Apply) (string, bool) {
	effect := left
	if sameCon(left.Con, Layer) {
		effect = right
	} else if !sameCon(right.Con, Layer) {
		return "", false
	}
	r, _, _, isEffect := EffectParts(effect)
	if !isEffect {
		return "", false
	}
	if record, ok := u.Resolve(r).(RecordType); ok {
		if read, ok := u.Resolve(record.Row()).(RowExtend); ok && endsRow(u.Resolve(read.Tail())) {
			if name, module := u.Modules.Module(read.Label); module {
				return "an Effect is not a Layer: " + name + " alone reads the provided module; write " + name + ".layer for its default layer", true
			}
		}
	}
	return "an Effect is not a Layer: build a layer with succeed or effect from quill/layer", true
}

// endsRow reports whether a resolved row tail holds no label: empty, or a variable.
func endsRow(tail Type) bool {
	switch tail.(type) {
	case RowEmpty, RowVar:
		return true
	}
	return false
}
