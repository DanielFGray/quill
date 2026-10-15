package types

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// A Unifier solves for the metavariables in a set of types: it binds them,
// refuses a binding that would make a type contain itself, and puts every
// binding back when a unification fails. One Unifier belongs to one job.
//
// The level of a variable lives here rather than in the Var values the unifier
// walks. Lowering a level has to reach every use of that variable at once, and
// rewriting levels inside the types would mean walking every binding again for
// every binding, which is the quadratic cost that levels exist to remove.
//
// A variable is its name. Two Vars with one name are one variable, so a name the
// unifier hands out is never one that has been used already, and the level of a
// name is fixed by the first mention of it.
type Unifier struct {
	vars  map[string]*variable
	trail []func()
	// transactions counts the open Transact calls. While it is above zero the
	// trail belongs to the outermost one, so UnifyTypes must not clear it.
	transactions int
	pos          []string
	// outer and outerRight are the pair Unify was given, so an error raised deep
	// inside can still name the pair the reader wrote rather than the place the
	// failure showed up.
	outer, outerRight Type
	// seen is the nodes one walk has already been inside. A type is not always a
	// tree: let-polymorphism instantiates one type at several sites and a row's
	// tail is reachable from every position it appears in, so the same node is
	// often in two places at once. It is emptied for every Unify call, because a
	// pair that unified under one set of bindings says nothing about another.
	seen  map[pairKey]bool
	level int
	kinds kindSolver
	// supply counts the fresh names handed out. It never rewinds, so a name is
	// never handed out twice even when a failed unification put one back.
	supply int
}

// A variable is one metavariable being solved for. row says whether it stands
// for a row, so one name cannot mean both a type and a row. bound is what it was
// bound to, or nil. lacks is the labels a row variable is known not to hold: it
// is sorted, and a variable with no labels to lack carries nil.
type variable struct {
	name  string
	row   bool
	level int
	bound Type
	lacks []string
}

// typ is the variable as a type value, carrying its level as it stands now.
func (v *variable) typ() Type {
	if v.row {
		return RowVar{Name: v.name, Level: v.level, Lacks: v.lacks}
	}
	return Var{Name: v.name, Level: v.level}
}

// New makes an unifier whose fresh variables start at level 0.
func New() *Unifier {
	u := &Unifier{
		vars: map[string]*variable{},
		seen: map[pairKey]bool{},
	}
	u.kinds = newKindSolver(u.record, u.mismatch)
	return u
}

// AtLevel allocates fresh variables one level deeper while f runs and restores
// the scope on return. Bindings may reach older variables; the occurs check
// lowers younger variables before they can escape through an older binding.
func (u *Unifier) AtLevel(f func() error) error {
	u.level++
	defer func() { u.level-- }()
	return f()
}

// Resolve replaces every variable this unifier has bound with what it was bound
// to. An unbound variable comes back carrying its level as it stands now, because
// lowering a level changes what the variable may be bound to later.
//
// Resolve never fails. A row it cannot read comes back as it was handed over,
// because a function that can fail has to be checked for it by every caller, and
// the unifier is the one component that can say what to do with such a row.
func (u *Unifier) Resolve(t Type) Type {
	m := typeMapper{nodes: map[any]Type{}}
	m.variable = func(v Type) Type { return u.resolve(v, m.mapType) }
	return m.mapType(t)
}

// Instantiate replaces every variable in t with a fresh one, which is what makes
// one let binding usable at two types. A variable that the unifier has bound is
// resolved first, so what is replaced is only what is still free.
//
// Fresh variables belong to the use's current level, not the declaration's level.
func (u *Unifier) Instantiate(t Type) Type {
	t = u.Resolve(t)
	fresh := map[string]Type{}
	m := typeMapper{nodes: map[any]Type{}}
	m.variable = func(v Type) Type {
		name, row, _, lacks, _ := variableName(v)
		return u.freshCopy(name, row, lacks, fresh)
	}
	m.effect = u.extendEffect
	return m.mapType(t)
}

// Substitute replaces variables by identity in a type graph while preserving
// shared subterms. Replacement values are not recursively rewritten.
func Substitute(t Type, replacements map[string]Type) Type {
	m := typeMapper{nodes: map[any]Type{}}
	m.variable = func(v Type) Type {
		name, _, _, _, ok := variableName(v)
		if ok {
			if replacement, found := replacements[name]; found {
				return replacement
			}
		}
		return v
	}
	return m.mapType(t)
}

// SubstituteQualified applies one substitution to the value and every
// predicate, preserving the relationship between their shared variables.
func SubstituteQualified(scheme Qualified, replacements map[string]Type) Qualified {
	out := Qualified{Type: Substitute(scheme.Type, replacements), Predicates: make([]Predicate, len(scheme.Predicates))}
	for i, predicate := range scheme.Predicates {
		args := make([]Type, len(predicate.Args))
		for j, argument := range predicate.Args {
			args[j] = Substitute(argument, replacements)
		}
		out.Predicates[i] = Predicate{Module: predicate.Module, Protocol: predicate.Protocol, Args: args}
	}
	return out
}

// InstantiateQualified freshens a qualified scheme with one shared mapping, so
// variables that occur in both predicates and the value type remain linked.
func (u *Unifier) InstantiateQualified(scheme Qualified) Qualified {
	fresh := map[string]Type{}
	m := typeMapper{nodes: map[any]Type{}}
	m.variable = func(v Type) Type {
		name, row, _, lacks, _ := variableName(v)
		return u.freshCopy(name, row, lacks, fresh)
	}
	m.effect = u.extendEffect
	out := Qualified{Type: m.mapType(u.Resolve(scheme.Type)), Predicates: make([]Predicate, len(scheme.Predicates))}
	for i, predicate := range scheme.Predicates {
		args := make([]Type, len(predicate.Args))
		for j, argument := range predicate.Args {
			args[j] = m.mapType(u.Resolve(argument))
		}
		out.Predicates[i] = Predicate{Module: predicate.Module, Protocol: predicate.Protocol, Args: args}
	}
	return out
}

// lookup returns the state of the variable called name, making it if the unifier
// has not seen it. It reports false when the name is already in use for the other
// kind, because one name stands for one thing and a variable cannot be a type and
// a row at once.
//
// A variable made from a value brings that value's level and, for a row, the
// labels it lacks: the constraint is part of the variable, so a caller that hands
// over a constrained row variable has asked for that constraint to hold.
func (u *Unifier) lookup(name string, row bool, level int, lacks []string) (*variable, bool) {
	if v, ok := u.vars[name]; ok {
		if row && v.row {
			u.addLacks(name, lacks)
		}
		return v, v.row == row
	}
	v := &variable{name: name, row: row, level: level, lacks: unionLabels(nil, lacks)}
	u.forget(name)
	u.vars[name] = v
	return v, true
}

// fresh makes a variable of a kind the unifier has not used yet, at the current
// level. The counter never rewinds, so a name is never handed out twice even when
// a failed unification put a variable it made back on the trail.
func (u *Unifier) fresh(row bool, lacks []string) *variable {
	prefix := "a"
	if row {
		prefix = "r"
	}
	for {
		u.supply++
		name := prefix + strconv.Itoa(u.supply)
		if _, taken := u.vars[name]; taken {
			continue
		}
		v := &variable{name: name, row: row, level: u.level, lacks: lacks}
		u.forget(name)
		u.vars[name] = v
		return v
	}
}

// record adds an undo step to the trail. This is what makes a failure
// recoverable: the trail is an undo log, so a unification that fails halfway
// leaves nothing behind, and copying the whole substitution to throw the copy
// away would cost as much as the work already done.
func (u *Unifier) record(undo func()) {
	u.trail = append(u.trail, undo)
}

// forget arranges for a name to leave the unifier when the trail is unwound. A
// variable that a failed unification invented is not knowledge about the program
// and must not outlive it.
func (u *Unifier) forget(name string) {
	u.record(func() { delete(u.vars, name) })
}

// Transact runs step as one unit. If step returns an error, every binding and
// variable it made, through any number of Unify calls, is undone and the error
// is returned. If step succeeds, its bindings stay, and an enclosing Transact can
// still undo them. A nested Transact undoes only its own part.
func (u *Unifier) Transact(step func() error) error {
	mark := len(u.trail)
	u.transactions++
	err := step()
	u.transactions--
	if err != nil {
		u.rewind(mark)
	}
	if u.transactions == 0 {
		u.trail = nil
	}
	return err
}

// rewind undoes every change made since the trail was this long.
func (u *Unifier) rewind(mark int) {
	for i := len(u.trail) - 1; i >= mark; i-- {
		u.trail[i]()
	}
	u.trail = u.trail[:mark]
}

// lower brings a variable down to a level and remembers the level it had. The
// levels inside the variable's own binding are read again by adjust, so lowering
// is one step rather than a walk of everything below it.
func (u *Unifier) lower(v *variable, level int) {
	was := v.level
	u.record(func() { v.level = was })
	v.level = level
}

// pointAt binds a variable straight at a type, with no checks. Only resolve uses
// it, to shorten a chain: the end of the chain passed the checks already, and
// every variable on the way to it is at least as deep as the one being
// shortened.
func (u *Unifier) pointAt(v *variable, t Type) {
	was := v.bound
	u.record(func() { v.bound = was })
	v.bound = t
}

// deref follows variable bindings without rebuilding their structural contents.
// Unification must retain node identity to visit shared subterms only once.
func (u *Unifier) deref(t Type) Type {
	for {
		name, row, level, lacks, ok := variableName(t)
		if !ok {
			return t
		}
		v, kindOK := u.lookup(name, row, level, lacks)
		if !kindOK {
			return t
		}
		if v.bound == nil {
			return v.typ()
		}
		t = v.bound
	}
}

// resolve returns what a variable stands for. It follows the chain of bindings
// to the end and points every variable it passed through straight at that end,
// which is what makes a chain of a thousand variables cost one step rather than
// a thousand.
func (u *Unifier) resolve(t Type, mapBound func(Type) Type) Type {
	name, row, level, lacks, isVar := variableName(t)
	if !isVar {
		return t
	}
	v, kindOK := u.lookup(name, row, level, lacks)
	if !kindOK || v.bound == nil {
		return v.typ()
	}

	var walked []*variable
	last := v
	for {
		nextName, nextRow, nextLevel, nextLacks, isVar := variableName(last.bound)
		if !isVar {
			// The chain ends in a type, and that type is the answer.
			target := mapBound(last.bound)
			for _, w := range walked {
				u.pointAt(w, target)
			}
			return target
		}
		next, kindOK := u.lookup(nextName, nextRow, nextLevel, nextLacks)
		if !kindOK || next.bound == nil {
			target := next.typ()
			for _, w := range walked {
				u.pointAt(w, target)
			}
			return target
		}
		walked = append(walked, last)
		last = next
	}
}

// typeMapper rebuilds a graph while replacing its variables. Both substitution
// and instantiation must preserve sharing. The copy enters the memo before its
// children, so even a representable cycle remains readable rather than recursing.
type typeMapper struct {
	nodes    map[any]Type
	variable func(Type) Type
	effect   func(Apply) Apply
	inline   func(Inline, []string) Inline
	// bound is the parameter names of the function types around the node being
	// mapped, sorted and without repeats. A name a function declares is its own
	// parameter inside that function, not a name of an enclosing scope.
	bound []string
}

// scopedKey is a node's memo key within one set of bound names: one node may be
// reached under different bindings, and each reach maps it separately.
type scopedKey struct {
	node  any
	bound string
}

// MapInlines rewrites every inline refinement in t with f, leaving the shape of t
// as it is. f receives the parameter names of the function types that enclose the
// refinement. A checker uses it to substitute names inside the predicates of a Proof.
func MapInlines(t Type, f func(in Inline, bound []string) Inline) Type {
	m := typeMapper{nodes: map[any]Type{}, inline: f}
	m.variable = func(v Type) Type { return v }
	return m.mapType(t)
}

// enterScope adds names to the bound set and returns the function that restores it.
func (m *typeMapper) enterScope(names []string) func() {
	saved := m.bound
	bound := append(append([]string(nil), saved...), names...)
	slices.Sort(bound)
	m.bound = slices.Compact(bound)
	return func() { m.bound = saved }
}

func (m *typeMapper) mapType(t Type) Type {
	key := nodeKey(t)
	if key != nil {
		key = scopedKey{node: key, bound: strings.Join(m.bound, ",")}
	}
	if done, ok := m.nodes[key]; key != nil && ok {
		return done
	}
	var source, parts []Type
	var result Type
	switch node := t.(type) {
	case Var, RowVar:
		return m.variable(t)
	case Apply:
		source = node.Args
		node.Args = make([]Type, len(source))
		parts, result = node.Args, node
	case ApplyVar:
		head := m.variable(node.Head)
		if app, ok := head.(Apply); ok {
			args := make([]Type, len(app.Args)+len(node.Args))
			copy(args, app.Args)
			result := Apply{Con: app.Con, Args: args}
			if key != nil {
				m.nodes[key] = result
			}
			for i, arg := range node.Args {
				args[len(app.Args)+i] = m.mapType(arg)
			}
			return result
		}
		if variable, ok := head.(Var); ok {
			node.Head = variable
		}
		source = node.Args
		node.Args = make([]Type, len(source))
		parts, result = node.Args, node
	case Func:
		defer m.enterScope(node.ParameterNames())()
		source = node.parts
		node.parts = make([]Type, len(source))
		parts, result = node.parts, node
	case RecordType:
		source = node.parts
		node.parts = make([]Type, len(source))
		parts, result = node.parts, node
	case RowExtend:
		source = node.parts
		node.parts = make([]Type, len(source))
		parts, result = node.parts, node
	case RowCase:
		source = node.parts
		node.parts = make([]Type, len(source))
		parts, result = node.parts, node
	case Refined:
		return Refined{Name: node.Name, Base: m.mapType(node.Base), Module: node.Module}
	case Inline:
		if m.inline != nil {
			node = m.inline(node, m.bound)
		}
		return Inline{Base: m.mapType(node.Base), Binder: node.Binder, Predicate: node.Predicate}
	default:
		return t
	}
	if key != nil {
		m.nodes[key] = result
	}
	for i, child := range source {
		parts[i] = m.mapType(child)
	}
	if app, ok := result.(Apply); ok && m.effect != nil {
		result = m.effect(app)
		if key != nil {
			m.nodes[key] = result
		}
	}
	return result
}

// freshCopy is one variable of an instantiation, made once per name so that both
// uses of a variable come back as the same fresh variable.
func (u *Unifier) freshCopy(name string, row bool, lacks []string, fresh map[string]Type) Type {
	if f, ok := fresh[name]; ok {
		return f
	}
	v := u.fresh(row, lacks)
	fresh[name] = v.typ()
	return fresh[name]
}

// variableName says what a type is when it is a variable: its name, whether it
// stands for a row, its level, and the labels it lacks. It reads them out of the
// value rather than out of the unifier's state, because a type can arrive from
// outside before the unifier has seen it.
func variableName(t Type) (name string, row bool, level int, lacks []string, ok bool) {
	switch t := t.(type) {
	case Var:
		return t.Name, false, t.Level, nil, true
	case RowVar:
		return t.Name, true, t.Level, t.Lacks, true
	}
	return "", false, 0, nil, false
}

// A rowNotation says which of the two row forms a row is written in. The head
// cell of a row says it for the whole row, so the two forms cannot be mixed in
// one row.
type rowNotation uint8

const (
	recordNotation rowNotation = iota
	unionNotation
)

// A rowView is a row read as its members in label order plus whatever stands for
// the rest of it.
type rowView struct {
	entries  []Entry
	rest     Type
	notation rowNotation
}

// splitRow reads a row as members in label order and the rest of it, and it is
// the unifier's normaliser. It makes three calls about the states the
// representation can hold but a row must not:
//
//   - a closed row in tail position is spliced in, because { a: A | { b: B } }
//     and { a: A, b: B } are one row and refusing the first would push the same
//     decision onto every other component;
//   - repeated record labels are refused; union labels are scoped and retain
//     their first-occurrence order;
//   - a chain that changes from record notation to union notation partway is
//     refused, because the head cell says how the whole row prints and a chain
//     with two answers has none.
func splitRow(t Type) (rowView, error) {
	view := rowView{rest: RowEmpty{}}

	switch head := t.(type) {
	case RowEmpty:
		return view, nil
	case RowVar:
		view.rest = head
		return view, nil
	case RowExtend:
		view.entries = append(view.entries, Entry{Label: head.Label, Type: head.Value(), Variance: head.Variance})
		view.rest = head.Tail()
		view.notation = recordNotation
	case RowCase:
		view.entries = append(view.entries, Entry{Label: head.Label, Type: head.Value(), Variance: head.Variance})
		view.rest = head.Tail()
		view.notation = unionNotation
	default:
		return rowView{}, fmt.Errorf("%s is not a row", Print(t))
	}

	// The rest of the row is read the same way and its members join this one's,
	// so a row nested in tail position is not a second row but a longer one.
	for {
		switch tail := view.rest.(type) {
		case RowEmpty:
			view.rest = RowEmpty{}
			return view.done()
		case RowVar:
			return view.done()
		case RowExtend:
			if view.notation != recordNotation {
				return rowView{}, errMixedNotation()
			}
			view.entries = append(view.entries, Entry{Label: tail.Label, Type: tail.Value(), Variance: tail.Variance})
			view.rest = tail.Tail()
		case RowCase:
			if view.notation != unionNotation {
				return rowView{}, errMixedNotation()
			}
			view.entries = append(view.entries, Entry{Label: tail.Label, Type: tail.Value(), Variance: tail.Variance})
			view.rest = tail.Tail()
		default:
			return rowView{}, fmt.Errorf("%s is not a row", Print(view.rest))
		}
	}
}

// done sorts labels stably, so scoped occurrences remain in spine order.
// Records retain the unique-label discipline.
func (v rowView) done() (rowView, error) {
	slices.SortStableFunc(v.entries, byLabel)
	for i := 1; i < len(v.entries); i++ {
		if v.notation == recordNotation && v.entries[i].Label == v.entries[i-1].Label {
			return rowView{}, fmt.Errorf("row label %s appears twice, and a row is a set", v.entries[i].Label)
		}
	}
	return v, nil
}

// joinRow builds a row from members and the rest of it, in the notation the head
// cell of the row already chose.
func joinRow(notation rowNotation, entries []Entry, rest Type) Type {
	row := rest
	if row == nil {
		row = RowEmpty{}
	}
	for i := len(entries) - 1; i >= 0; i-- {
		if notation == unionNotation {
			cell := Case(entries[i].Label, entries[i].Type, row)
			cell.Variance = entries[i].Variance
			row = cell
			continue
		}
		cell := Member(entries[i].Label, entries[i].Type, row)
		cell.Variance = entries[i].Variance
		row = cell
	}
	return row
}

// errMixedNotation reports a row that would print two ways. It is built here,
// where the row is being read, because this is the only place that knows which
// of the two notations the row started in.
func errMixedNotation() error {
	return fmt.Errorf("a row cannot be written as a record in front of a union of cases")
}

// unionLabels joins two sorted label sets into one sorted set, so a set of labels
// has one form however it was built.
func unionLabels(a, b []string) []string {
	if len(a) == 0 && len(b) == 0 {
		return nil
	}
	joined := slices.Concat(a, b)
	slices.Sort(joined)
	return slices.Compact(joined)
}

// labelsOf is the set of labels a set of row members carries.
func labelsOf(entries []Entry) []string {
	labels := make([]string, len(entries))
	for i, e := range entries {
		labels[i] = e.Label
	}
	slices.Sort(labels)
	return labels
}

// extendEffect follows Koka Type/Operations.hs extend: closed effects become
// extensible at each use. Record fields and ADT unions are unchanged.
func (u *Unifier) extendEffect(t Apply) Apply {
	r, e, a, ok := EffectParts(t)
	if !ok {
		return t
	}
	record, ok := r.(RecordType)
	if !ok {
		return t
	}
	return EffectOf(Record(u.OpenEffectRow(record.Row())), u.OpenEffectRow(e), a).(Apply)
}

// OpenEffectRow extends a closed effect row, preserving its label discipline.
func (u *Unifier) OpenEffectRow(row Type) Type {
	view, err := splitRow(row)
	if err != nil {
		return row
	}
	if _, closed := view.rest.(RowEmpty); !closed {
		return row
	}
	var lacks []string
	if view.notation == recordNotation {
		lacks = labelsOf(view.entries)
	}
	return joinRow(view.notation, view.entries, u.fresh(true, lacks).typ())
}

// SimplifyEffectRows closes unconstrained Effect row tails at generalisation.
// Closing is sound only when that row variable is not constrained elsewhere in
// the type: a second reachable occurrence (another Effect, a record field, a
// nested surface, and so on) means later Instantiate must see the same row, not
// an unrelated closed-then-reopened copy. Rows reachable from function inputs
// stay open for the same reason — the caller still instantiates them.
func (u *Unifier) SimplifyEffectRows(t Type) error {
	t = u.Resolve(t)
	protected := map[string]bool{}
	walkType(t, func(node Type) {
		if f, ok := node.(Func); ok {
			for _, parameter := range f.Parameters() {
				walkType(parameter, func(input Type) {
					if v, ok := input.(RowVar); ok {
						protected[v.Name] = true
					}
				})
			}
		}
	})
	for name, n := range rowVarOccurrences(t) {
		if n > 1 {
			protected[name] = true
		}
	}
	return u.closeEffectTails(t, protected)
}

// rowVarOccurrences distinguishes one occurrence from sharing. Revisit a shared
// parent once so its row variables retain that relation, but cap each node at
// two visits to keep traversal linear in the graph rather than its expansion.
func rowVarOccurrences(t Type) map[string]int {
	counts := map[string]int{}
	visits := map[any]uint8{}
	var walk func(Type)
	walk = func(t Type) {
		if v, ok := t.(RowVar); ok {
			if counts[v.Name] < 2 {
				counts[v.Name]++
			}
			return
		}
		key := nodeKey(t)
		if key != nil {
			if visits[key] == 2 {
				return
			}
			visits[key]++
		}
		for _, child := range typeChildren(t) {
			walk(child)
		}
	}
	walk(t)
	return counts
}

// CloseEffectRows closes all remaining tails at an effect boundary.
func (u *Unifier) CloseEffectRows(t Type) error {
	return u.closeEffectTails(u.Resolve(t), nil)
}

func (u *Unifier) closeEffectTails(t Type, protected map[string]bool) error {
	var failure error
	walkType(t, func(node Type) {
		r, e, _, ok := EffectParts(node)
		if !ok || failure != nil {
			return
		}
		record, ok := r.(RecordType)
		if !ok {
			return
		}
		for _, row := range []Type{record.Row(), e} {
			_, tail := collectRow(row)
			if v, ok := tail.(RowVar); ok && !protected[v.Name] {
				if err := u.Unify(v, RowEmpty{}); err != nil {
					failure = err
					return
				}
			}
		}
	})
	return failure
}

// walkType visits each node once, including graph sharing and cycles.
func walkType(t Type, visit func(Type)) {
	seen := map[any]bool{}
	var walk func(Type)
	walk = func(t Type) {
		key := nodeKey(t)
		if key != nil && seen[key] {
			return
		}
		if key != nil {
			seen[key] = true
		}
		visit(t)
		for _, child := range typeChildren(t) {
			walk(child)
		}
	}
	walk(t)
}

// typeChildren lists the types directly inside a node. Every walk over a type
// uses it, so a new node kind is added in one place.
func typeChildren(t Type) []Type {
	switch node := t.(type) {
	case Apply:
		return node.Args
	case ApplyVar:
		return append([]Type{node.Head}, node.Args...)
	case Func:
		return node.parts
	case RecordType:
		return node.parts
	case RowExtend:
		return node.parts
	case RowCase:
		return node.parts
	case Refined:
		return []Type{node.Base}
	case Inline:
		return []Type{node.Base}
	}
	return nil
}

// NormalizeRowVariables returns t with every type variable that stands for a row
// rewritten as a row variable. A name used as a row is a row everywhere
// (design.md#protocols). The parser reads a declared constructor's argument as a
// plain variable before its kind is known, so the same name can reach the
// checker once as Var (in `Fiber<e, a>` or `Deferred<e, a>`) and once as RowVar
// (in Effect's E slot), or only as Var in a constructor argument whose parameter
// is already known to be a row. This pass makes those spellings one variable, so
// Instantiation freshes a row. It preserves node sharing, and returns t unchanged
// when no row name is present.
func NormalizeRowVariables(t Type) Type {
	rows := map[string]RowVar{}
	walkType(t, func(n Type) {
		switch n := n.(type) {
		case RowVar:
			rows[n.Name] = n
		case Apply:
			for i, arg := range n.Args {
				if i >= len(n.Con.Params) || !n.Con.Params[i].Row {
					continue
				}
				switch a := arg.(type) {
				case RowVar:
					rows[a.Name] = a
				case Var:
					if _, found := rows[a.Name]; !found {
						rows[a.Name] = RowVar{Name: a.Name, Level: a.Level}
					}
				}
			}
		}
	})
	if len(rows) == 0 {
		return t
	}
	m := typeMapper{nodes: map[any]Type{}}
	m.variable = func(v Type) Type {
		if variable, ok := v.(Var); ok {
			if row, found := rows[variable.Name]; found {
				return RowVar{Name: variable.Name, Level: variable.Level, Lacks: row.Lacks}
			}
		}
		return v
	}
	return m.mapType(t)
}
