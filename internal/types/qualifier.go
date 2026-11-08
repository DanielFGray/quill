package types

import (
	"slices"
	"strings"
)

// This file is the edge store of the qualifier solver (doc/research/subtype-inference.md,
// sections 3.2 and 3.3). An edge `lo ⊑ hi` says the qualifier at one position is below the
// qualifier at another: every refinement `hi` has, `lo` has. Edges live on the unifier's
// trail, so a Transact that aborts removes the edges, the pending flows and the watches it
// made. qualifier_solve.go holds the search and σ.

// QVar is a qualifier variable: the unknown set of refinements at one position. Zero is
// no variable. A Slotted holds at most one QVar among its members, so a position the
// solver touches reads as a set of constants plus one unknown (section 3.1). The unifier
// never binds a QVar; the solver chooses its set.
type QVar int

func (QVar) isQualifier() {}

// FreshQVar makes a qualifier variable. The counter never rewinds, as supply does not.
func (u *Unifier) FreshQVar() QVar {
	u.qvars++
	return QVar(u.qvars)
}

// QEnd is one end of an edge: the constant refinements (Named or Where members) a position
// holds, and the qualifier variable that stands for the rest of its set, if any. The
// empty QEnd is ⊤, the plain base.
type QEnd struct {
	Members []Qualifier
	Var     QVar
}

// EndOf reads the slot of a position. A type with no Slotted node around it has no
// refinement and reads as ⊤.
func EndOf(t Type) QEnd {
	slotted, ok := t.(Slotted)
	if !ok {
		return QEnd{}
	}
	var end QEnd
	for i := 0; i < slotted.Len(); i++ {
		switch member := slotted.At(i).(type) {
		case QVar:
			if end.Var != 0 {
				panic("types: a slot holds two qualifier variables")
			}
			end.Var = member
		default:
			end.Members = append(end.Members, member)
		}
	}
	return end
}

// has reports whether the constants of the end include r.
func (e QEnd) has(r Qualifier) bool {
	return slices.ContainsFunc(e.Members, func(m Qualifier) bool { return equalQualifier(m, r) })
}

// qedge is a stored edge with its site record. site is data the solver keeps and hands to
// the guard callback; it is opaque here (the checker puts the span, the value expression
// and the facts known there in it). guardable is false for an edge made under an
// invariant position: it comes from the flow of a whole container, so its site holds no
// value expression for one element and the decider is never asked (section 3.2). Flow
// also makes every edge below the top of its walk unguardable: a site holds one value
// expression, the whole value, and a guard proves a refinement of that expression only.
// So a guardable edge is the top edge of its flow.
type qedge struct {
	lo, hi    QEnd
	site      any
	guardable bool
}

// AddEdge stores `lo ⊑ hi` with its site record. An edge that always holds is not stored:
// one whose upper end is ⊤, and one between constants where the lower end has everything
// the upper end has (section 3.2).
func (u *Unifier) AddEdge(lo, hi QEnd, site any, guardable bool) {
	if hi.Var == 0 && !slices.ContainsFunc(hi.Members, func(r Qualifier) bool { return !lo.has(r) }) {
		return
	}
	n := len(u.qedges)
	u.qedges = append(u.qedges, qedge{lo: lo, hi: hi, site: site, guardable: guardable})
	u.record(func() { u.qedges = u.qedges[:min(n, len(u.qedges))] })
}

// Flow records that a value of type actual meets a position of type expected: it walks
// the two types together and adds, at each pair of positions, the edges of the variance of
// that position (section 3.2). Covariant: actual ⊑ expected. Contravariant: expected ⊑
// actual. Invariant: both, unguarded. It does not unify the shapes; the caller has.
//
// A pair with a shape that is still an unknown waits as a pending flow and expands when
// the unifier binds that unknown (section 7, the shared-variable case): the position's
// slot is the slot of the type the unknown takes, which is not known yet.
func (u *Unifier) Flow(actual, expected Type, site any) {
	u.flow(actual, expected, 1, site, true, map[flowKey]bool{})
}

type flowKey struct {
	actual, expected nodeIdentity
	polarity         int
}

// pendingFlow is a pair of positions that waits for an unknown shape. done is set when the
// pair has expanded, on the trail.
type pendingFlow struct {
	actual, expected Type
	polarity         int
	site             any
	top              bool
	done             bool
}

func (u *Unifier) flow(actual, expected Type, polarity int, site any, top bool, seen map[flowKey]bool) {
	actual, expected = u.Head(actual), u.Head(expected)
	if a, ok := identity(actual); ok {
		if b, ok := identity(expected); ok {
			key := flowKey{a, b, polarity}
			if seen[key] {
				return
			}
			seen[key] = true
		}
	}
	actualShape, expectedShape := u.shapeOf(actual), u.shapeOf(expected)
	if u.waitOn(actual, expected, actualShape, expectedShape, polarity, site, top) {
		return
	}
	lo, hi := EndOf(actual), EndOf(expected)
	switch polarity {
	case 1:
		u.AddEdge(lo, hi, site, top)
	case -1:
		u.AddEdge(hi, lo, site, top)
	default:
		u.AddEdge(lo, hi, site, false)
		u.AddEdge(hi, lo, site, false)
	}
	switch a := actualShape.(type) {
	case Func:
		b, ok := expectedShape.(Func)
		if !ok || len(a.parts) != len(b.parts) {
			return
		}
		last := len(a.parts) - 1
		for i := range a.parts {
			if i < last {
				u.flow(a.parts[i], b.parts[i], -polarity, site, false, seen)
			} else {
				u.flow(a.parts[i], b.parts[i], polarity, site, false, seen)
			}
		}
	case Apply:
		b, ok := expectedShape.(Apply)
		if !ok || a.Con.Module != b.Con.Module || a.Con.Name != b.Con.Name || len(a.Args) != len(b.Args) {
			return
		}
		for i := range a.Args {
			variance := Invariant
			if i < len(a.Con.Params) {
				variance = a.Con.Params[i].Variance
			}
			u.flow(a.Args[i], b.Args[i], polarityUnder(polarity, variance), site, false, seen)
		}
	case RecordType:
		if b, ok := expectedShape.(RecordType); ok {
			u.flowRows(a.Row(), b.Row(), polarity, site, seen)
		}
	}
}

// flowRows pairs the entries of two record rows by label. A field of a closed record is
// covariant, and an entry of an open row is invariant (section 9): an open row's tail can
// still take the entry, so a value written through it must keep its qualifier. An entry
// one row lacks is a shape mismatch, which the caller's unify reports.
func (u *Unifier) flowRows(actual, expected Type, polarity int, site any, seen map[flowKey]bool) {
	entries := map[string]RowExtend{}
	closed := true
	walk := func(row Type, visit func(RowExtend)) {
		for row = u.Head(row); ; {
			entry, ok := row.(RowExtend)
			if !ok {
				if _, empty := row.(RowEmpty); !empty {
					closed = false
				}
				return
			}
			visit(entry)
			row = u.Head(entry.Tail())
		}
	}
	walk(actual, func(entry RowExtend) { entries[entry.Label] = entry })
	var pairs [][2]Type
	walk(expected, func(entry RowExtend) {
		if other, found := entries[entry.Label]; found {
			pairs = append(pairs, [2]Type{other.Value(), entry.Value()})
		}
	})
	if !closed {
		polarity = 0
	}
	for _, pair := range pairs {
		u.flow(pair[0], pair[1], polarity, site, false, seen)
	}
}

// shapeOf is the type under a position's slot, with its bindings followed.
func (u *Unifier) shapeOf(t Type) Type {
	if slotted, ok := t.(Slotted); ok {
		return u.Head(slotted.Shape())
	}
	return t
}

// waitOn registers the pair as pending when either side is a bare unknown or a slotted
// unknown, and says whether it did.
func (u *Unifier) waitOn(actual, expected, actualShape, expectedShape Type, polarity int, site any, top bool) bool {
	var names []string
	for _, shape := range []Type{actualShape, expectedShape} {
		if v, ok := shape.(Var); ok && !slices.Contains(names, v.Name) {
			names = append(names, v.Name)
		}
	}
	if len(names) == 0 {
		return false
	}
	id := len(u.qpending)
	u.qpending = append(u.qpending, pendingFlow{actual: actual, expected: expected, polarity: polarity, site: site, top: top})
	u.record(func() { u.qpending = u.qpending[:id] })
	if u.qwatch == nil {
		u.qwatch = map[string][]int{}
	}
	for _, name := range names {
		u.qwatch[name] = append(u.qwatch[name], id)
		u.record(func() { u.qwatch[name] = u.qwatch[name][:len(u.qwatch[name])-1] })
	}
	return true
}

// expandPending runs again each pending flow that waited on the unknown name, now that
// the unifier has bound it. A pair whose other side is still unknown waits again.
func (u *Unifier) expandPending(name string) {
	for _, id := range slices.Clone(u.qwatch[name]) {
		if u.qpending[id].done {
			continue
		}
		u.qpending[id].done = true
		u.record(func() { u.qpending[id].done = false })
		p := u.qpending[id]
		u.flow(p.actual, p.expected, p.polarity, p.site, p.top, map[flowKey]bool{})
	}
}

// Unqualified is t with its bindings followed and every slot removed: the bare shape
// (section 3.1). A join unifies the shapes of its siblings this way, and the slots of its
// result are the edges' business (section 3.2).
func (u *Unifier) Unqualified(t Type) Type {
	m := &typeMapper{nodes: map[scopedKey]Type{}, strip: true}
	m.variable = func(v Type) Type { return u.resolve(v, m.mapType) }
	return m.mapType(t)
}

// Slot gives the shape a slot of one fresh qualifier variable. A shape that already has a
// slot is not given a second.
func (u *Unifier) Slot(shape Type) Type {
	return Qualify(shape, u.FreshQVar())
}

// InstallSolution makes σ the answer for every qualifier variable made so far: a variable
// the solution has no set for holds no value and reads as ⊤. Resolve and Head replace
// each variable by its set from then on, and the edges that fixed it are dropped.
func (u *Unifier) InstallSolution(solution *QSolution) {
	if u.qsol == nil {
		u.qsol = map[QVar][]Qualifier{}
	}
	for q := QVar(u.qsolved + 1); int(q) <= u.qvars; q++ {
		if solution != nil {
			u.qsol[q] = canonicalSet(solution.Set(q))
		} else {
			u.qsol[q] = nil
		}
	}
	u.qsolved = u.qvars
	u.qedges = nil
	u.qpending, u.qwatch = nil, nil
}

// substituteSolution replaces each qualifier variable among members by its set, reporting
// whether any was replaced. A variable with no set stays.
func substituteSolution(members []Qualifier, solution map[QVar][]Qualifier) ([]Qualifier, bool) {
	changed := false
	var out []Qualifier
	for i, member := range members {
		q, isVar := member.(QVar)
		set, solved := solution[q]
		if !isVar || !solved {
			if changed {
				out = append(out, member)
			}
			continue
		}
		if !changed {
			changed = true
			out = slices.Clone(members[:i])
		}
		for _, r := range set {
			if !slices.ContainsFunc(out, func(m Qualifier) bool { return equalQualifier(m, r) }) {
				out = append(out, r)
			}
		}
	}
	if !changed {
		return members, false
	}
	return out, true
}

// headQualifiers is Head's step for a slot that holds a solved qualifier variable.
func (u *Unifier) headQualifiers(t Type) Type {
	slotted, ok := t.(Slotted)
	if !ok || u.qsol == nil {
		return t
	}
	members, solved := substituteSolution(slotted.members, u.qsol)
	if !solved {
		return t
	}
	return Qualify(slotted.base, members...)
}

func isQVar(q Qualifier) bool {
	_, ok := q.(QVar)
	return ok
}

// Join is the join of two siblings (section 3.2). Their shapes unify with every slot left
// out. When neither sibling holds a slot, the join is that shape and edges is false.
// Otherwise the result is the shape with a fresh qualifier variable at every position
// where either sibling holds one, and edges is true: the caller adds the edge from each
// sibling to the result with Flow. A variable the shapes' unification bound, at a
// position a sibling refines, is given the result's slots too, each with a fresh
// variable: what it was unified with came from the other sibling with its refinements
// left out, and its sources are whatever later flows into it.
func (u *Unifier) Join(a, b Type) (result Type, edges bool, err error) {
	j := joiner{u: u}
	plain := !u.HoldsSlot(a) && !u.HoldsSlot(b)
	if err := u.unifyShapes(a, b, &j.bound); err != nil {
		return nil, false, err
	}
	if plain {
		return u.Resolve(a), false, nil
	}
	result = j.join(a, b)
	if !j.slotted {
		return u.Resolve(a), false, nil
	}
	if resolved := u.Resolve(a); Equal(resolved, u.Resolve(b)) {
		return resolved, false, nil
	}
	return result, true, nil
}

// UnifyShapes unifies a and b with every slot left out: the shapes a flow's edges then
// relate (section 3.1).
func (u *Unifier) UnifyShapes(a, b Type) error { return u.unifyShapes(a, b, nil) }

// unifyShapes is UnifyShapes, appending each variable it binds to bound when bound is not
// nil. A type with no slot anywhere is its own shape and is not copied.
func (u *Unifier) unifyShapes(a, b Type, bound *[]*variable) error {
	if u.HoldsSlot(a) || u.HoldsSlot(b) {
		a, b = u.Unqualified(a), u.Unqualified(b)
	}
	outer := u.bindLog
	u.bindLog = bound
	defer func() { u.bindLog = outer }()
	return u.Unify(a, b)
}

// joiner walks two siblings whose shapes agree and builds their join's type.
type joiner struct {
	u       *Unifier
	bound   []*variable
	slotted bool
}

func (j *joiner) join(a, b Type) Type {
	outer := j.slotted
	j.slotted = false
	result := j.node(a, b)
	if j.slotted {
		j.adopt(a, result)
		j.adopt(b, result)
	}
	j.slotted = j.slotted || outer
	return result
}

func (j *joiner) node(a, b Type) Type {
	u := j.u
	a, b = u.Head(a), u.Head(b)
	left, aSlot := a.(Slotted)
	right, bSlot := b.(Slotted)
	if aSlot {
		a = u.Head(left.Shape())
	}
	if bSlot {
		b = u.Head(right.Shape())
	}
	shape := a
	switch x := a.(type) {
	case Func:
		if y, ok := b.(Func); ok && len(x.parts) == len(y.parts) {
			parts := make([]Type, len(x.parts))
			for i := range parts {
				parts[i] = j.join(x.parts[i], y.parts[i])
			}
			x.parts = parts
			shape = x
		}
	case Apply:
		if y, ok := b.(Apply); ok && len(x.Args) == len(y.Args) {
			args := make([]Type, len(x.Args))
			for i := range args {
				args[i] = j.join(x.Args[i], y.Args[i])
			}
			shape = Apply{Con: x.Con, Args: args}
		}
	case RecordType:
		if y, ok := b.(RecordType); ok {
			shape = Record(j.rows(x.Row(), y.Row()))
		}
	}
	if aSlot || bSlot {
		j.slotted = true
		return Qualify(shape, u.FreshQVar())
	}
	return shape
}

// rows joins the entries the two rows share by label. An entry only one row has keeps
// its own type: the shapes agree, so a label one side lacks is in its open tail.
func (j *joiner) rows(a, b Type) Type {
	outer := j.slotted
	j.slotted = false
	result := j.entries(a, b)
	if j.slotted {
		j.adopt(a, result)
		j.adopt(b, result)
	}
	j.slotted = j.slotted || outer
	return result
}

func (j *joiner) entries(a, b Type) Type {
	u := j.u
	entry, ok := u.Head(a).(RowExtend)
	if !ok {
		return u.Head(a)
	}
	value := entry.Value()
	for row := u.Head(b); ; {
		other, ok := row.(RowExtend)
		if !ok {
			break
		}
		if other.Label == entry.Label {
			value = j.join(value, other.Value())
			break
		}
		row = u.Head(other.Tail())
	}
	entry.parts = []Type{value, j.rows(entry.Tail(), b)}
	return entry
}

// adopt rebinds a variable the shapes' unification bound, found at raw through its chain
// of bindings, to the join's result with a fresh qualifier variable in every slot. A
// position that is no such variable is left as it was.
func (j *joiner) adopt(raw, result Type) {
	u := j.u
	for {
		name, row, level, lacks, ok := variableName(raw)
		if !ok {
			return
		}
		v, kindOK := u.lookup(name, row, level, lacks)
		if !kindOK || v.bound == nil {
			return
		}
		if slices.Contains(j.bound, v) {
			old := v.bound
			v.bound = u.refreshSlots(result)
			u.record(func() { v.bound = old })
			return
		}
		raw = v.bound
	}
}

// HasQualifierVar reports whether t holds a qualifier variable the solver has not yet
// chosen a set for.
func (u *Unifier) HasQualifierVar(t Type) bool {
	if u.qvars == u.qsolved {
		return false
	}
	found := false
	walkType(u.Resolve(t), func(node Type) {
		if slotted, ok := node.(Slotted); ok {
			for i := 0; i < slotted.Len(); i++ {
				if isQVar(slotted.At(i)) {
					found = true
				}
			}
		}
	})
	return found
}

// ConstantEdgeSince reports whether an edge added since mark (a length from QualifierEdges) is
// between two constants: the flow that made it fails by itself, with no variable to
// change that. AddEdge keeps only an edge that does not hold, so any such edge is one.
func (u *Unifier) ConstantEdgeSince(mark int) bool {
	for _, edge := range u.qedges[mark:] {
		if edge.lo.Var == 0 && edge.hi.Var == 0 {
			return true
		}
	}
	return false
}

// QualifierEdges is the number of edges stored: a mark for ConstantEdgeSince.
func (u *Unifier) QualifierEdges() int { return len(u.qedges) }

// LiveQualifiers reports whether some qualifier variable awaits its set.
func (u *Unifier) LiveQualifiers() bool { return u.qvars > u.qsolved }

// canonicalSet orders the members of a solved set: named refinements first, by module and
// name, then inline ones by their printed predicate. The solver chooses a set, and a set
// has no order of its own (section 3.1), so every spelling of it reads the same: a
// protocol instance keyed on the outermost refinement picks the same one whatever order
// the edges arrived in (section 5).
func canonicalSet(set []Qualifier) []Qualifier {
	if len(set) < 2 {
		return set
	}
	key := func(q Qualifier) string {
		switch m := q.(type) {
		case Named:
			return "0" + m.Module + "\x00" + m.Name
		case Where:
			return "1" + Print(Qualify(Unit, m))
		}
		return "2"
	}
	sorted := slices.Clone(set)
	slices.SortStableFunc(sorted, func(a, b Qualifier) int { return strings.Compare(key(a), key(b)) })
	return sorted
}

// refreshSlots copies a joined type with a new qualifier variable in every slot.
func (u *Unifier) refreshSlots(t Type) Type {
	switch x := t.(type) {
	case Slotted:
		return Qualify(u.refreshSlots(x.Shape()), u.FreshQVar())
	case Func:
		parts := make([]Type, len(x.parts))
		for i, p := range x.parts {
			parts[i] = u.refreshSlots(p)
		}
		x.parts = parts
		return x
	case Apply:
		args := make([]Type, len(x.Args))
		for i, p := range x.Args {
			args[i] = u.refreshSlots(p)
		}
		return Apply{Con: x.Con, Args: args}
	case RecordType:
		return Record(u.refreshSlots(x.Row()))
	case RowExtend:
		x.parts = []Type{u.refreshSlots(x.Value()), u.refreshSlots(x.Tail())}
		return x
	}
	return t
}

// HoldsSlot reports whether a refinement or a qualifier variable stands anywhere in t. A
// type that holds none is its own shape, so a caller can skip removing slots from it.
func (u *Unifier) HoldsSlot(t Type) bool {
	t = u.deref(t)
	if _, ok := t.(Slotted); ok {
		return true
	}
	for _, child := range typeChildren(t) {
		if u.HoldsSlot(child) {
			return true
		}
	}
	return false
}
