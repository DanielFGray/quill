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
	return slices.ContainsFunc(e.Members, func(m Qualifier) bool { return SameQualifier(m, r) })
}

// QEdge is an edge `Lo ⊑ Hi` with its site record. Site is data the solver keeps and
// hands to the guard; it is opaque here (the checker puts the span, the value expression
// and the facts known there in it). At names the positions from the top of the flow down
// to the edge: record labels and constructor parameters, as a unifier mismatch names
// them.
//
// Guardable says the site's value expression is the value that moves along the edge, so
// the decider may prove a refinement of it (section 3.3). Only the top edge of a flow is
// guardable: a site holds one value expression, the whole value, and an edge at a part of
// it has no expression for that part. An edge made under an invariant position is never
// guardable either: it comes from the flow of a whole container (section 3.2).
type QEdge struct {
	Lo, Hi    QEnd
	Site      any
	At        []string
	Guardable bool
}

// AddEdge adds `lo ⊑ hi` at the top of a flow. An edge that always holds is dropped: one
// whose upper end is ⊤, and one between constants where the lower end has everything the
// upper end has. An edge between two constants that does not hold is never stored: no
// choice of the solver changes it, so the checker decides it at once (ConstantEdges). The
// rest are stored for the solver (section 3.2).
func (u *Unifier) AddEdge(lo, hi QEnd, site any, guardable bool) {
	u.addEdge(QEdge{Lo: lo, Hi: hi, Site: site, Guardable: guardable})
}

func (u *Unifier) addEdge(edge QEdge) {
	lo, hi := edge.Lo, edge.Hi
	if hi.Var == 0 && !slices.ContainsFunc(hi.Members, func(r Qualifier) bool { return !lo.has(r) }) {
		return
	}
	edge.At = slices.Clone(edge.At)
	store := &u.qedges
	if lo.Var == 0 && hi.Var == 0 {
		store = &u.qconstant
	}
	n := len(*store)
	*store = append(*store, edge)
	u.record(func() { *store = (*store)[:min(n, len(*store))] })
}

// Demands lists the refinements the upper end has and the lower end lacks: what must hold
// of the value for the edge to hold.
func (e QEdge) Demands() []Qualifier {
	var demands []Qualifier
	for _, r := range e.Hi.Members {
		if !e.Lo.has(r) {
			demands = append(demands, r)
		}
	}
	return demands
}

// ConstantEdges takes the edges between two constants that do not hold, added since the
// last call. Each is decided at its own site: the checker asks the decider across a
// guardable one, and refuses the flow that made any other (section 3.3).
func (u *Unifier) ConstantEdges() []QEdge {
	edges := u.qconstant
	u.qconstant = nil
	return edges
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
	w := flowWalk{site: site, seen: map[flowKey]bool{}}
	w.flow(u, actual, expected, 1, true, nil)
}

// flowWalk is one walk of Flow: the site every edge it adds keeps, and the pairs it has
// met, so a type that reaches one node by two paths is walked once.
type flowWalk struct {
	site any
	seen map[flowKey]bool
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
	at               []string
	top              bool
	done             bool
}

// flow adds the edges of one pair of positions and walks their parts. at names the
// positions above this one.
func (w *flowWalk) flow(u *Unifier, actual, expected Type, polarity int, top bool, at []string) {
	actual, expected = u.Head(actual), u.Head(expected)
	if a, ok := identity(actual); ok {
		if b, ok := identity(expected); ok {
			key := flowKey{a, b, polarity}
			if w.seen[key] {
				return
			}
			w.seen[key] = true
		}
	}
	actualShape, expectedShape := u.shapeOf(actual), u.shapeOf(expected)
	if u.waitOn(pendingFlow{actual: actual, expected: expected, polarity: polarity, site: w.site, at: slices.Clone(at), top: top}, actualShape, expectedShape) {
		return
	}
	lo, hi := EndOf(actual), EndOf(expected)
	switch polarity {
	case 1:
		u.addEdge(QEdge{Lo: lo, Hi: hi, Site: w.site, At: at, Guardable: top})
	case -1:
		u.addEdge(QEdge{Lo: hi, Hi: lo, Site: w.site, At: at, Guardable: top})
	default:
		u.addEdge(QEdge{Lo: lo, Hi: hi, Site: w.site, At: at})
		u.addEdge(QEdge{Lo: hi, Hi: lo, Site: w.site, At: at})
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
				w.flow(u, a.parts[i], b.parts[i], -polarity, false, at)
			} else {
				w.flow(u, a.parts[i], b.parts[i], polarity, false, at)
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
			w.flow(u, a.Args[i], b.Args[i], polarityUnder(polarity, variance), false, append(at, positionName(a.Con, i)))
		}
	case RecordType:
		if b, ok := expectedShape.(RecordType); ok {
			w.rows(u, a.Row(), b.Row(), polarity, at)
		}
	}
}

// flowRows pairs the entries of two record rows by label. A field of a closed record is
// covariant, and an entry of an open row is invariant (section 9): an open row's tail can
// still take the entry, so a value written through it must keep its qualifier. An entry
// one row lacks is a shape mismatch, which the caller's unify reports.
func (w *flowWalk) rows(u *Unifier, actual, expected Type, polarity int, at []string) {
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
	var pairs []RowExtend
	walk(expected, func(entry RowExtend) {
		if _, found := entries[entry.Label]; found {
			pairs = append(pairs, entry)
		}
	})
	if !closed {
		polarity = 0
	}
	for _, entry := range pairs {
		w.flow(u, entries[entry.Label].Value(), entry.Value(), polarity, false, append(at, entry.Label))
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
func (u *Unifier) waitOn(p pendingFlow, actualShape, expectedShape Type) bool {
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
	u.qpending = append(u.qpending, p)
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
		w := flowWalk{site: p.site, seen: map[flowKey]bool{}}
		w.flow(u, p.actual, p.expected, p.polarity, p.top, p.at)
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
			if !slices.ContainsFunc(out, func(m Qualifier) bool { return SameQualifier(m, r) }) {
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
	// A requirement row names each service by the one surface it declares, so two
	// Effects meet at their requirements exactly: no refinement of a surface is
	// widened by the join (design.md#union-joins).
	if err := u.unifyRequirements(a, b); err != nil {
		return nil, false, err
	}
	plain := !u.HoldsSlot(a) && !u.HoldsSlot(b)
	if err := u.unifyShapes(a, b, &j.bound); err != nil {
		return nil, false, err
	}
	defer j.settle()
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

// unifyRequirements unifies the requirement rows of two Effects, or of two Layers,
// with their slots kept. It does nothing unless a and b have one such constructor.
func (u *Unifier) unifyRequirements(a, b Type) error {
	ra, _, _, okA := RowParts(u.Head(a))
	rb, _, _, okB := RowParts(u.Head(b))
	if !okA || !okB || !sameCon(u.Head(a).(Apply).Con, u.Head(b).(Apply).Con) {
		return nil
	}
	return u.Unify(ra, rb)
}

// Subtype makes actual a subtype of expected (sections 3.1 and 3.2): their shapes unify
// with every slot left out, and Flow adds the edges between their slots at site. A
// variable the shapes' unification bound, at a position the other side holds a slot in,
// is given that side's slots, each with a fresh qualifier variable: it was unified with
// the other side's shape, and the edges Flow then adds relate it to that side's
// refinements. So an unknown that meets a refined type takes edges, not the refinement
// of the first type it meets (section 9).
func (u *Unifier) Subtype(actual, expected Type, site any) error {
	j := joiner{u: u}
	if err := u.unifyShapes(expected, actual, &j.bound); err != nil {
		return err
	}
	if len(j.bound) > 0 {
		j.pair(actual, expected)
	}
	j.settle()
	if u.HoldsSlot(actual) || u.HoldsSlot(expected) {
		u.Flow(actual, expected, site)
	}
	return nil
}

// unifyShapes unifies the shapes of a and b, with their slots left out, appending each
// variable it binds to bound when bound is not nil. A type with no slot is its own shape.
func (u *Unifier) unifyShapes(a, b Type, bound *[]*variable) error {
	if u.HoldsSlot(a) || u.HoldsSlot(b) {
		a, b = u.Unqualified(a), u.Unqualified(b)
	}
	outer := u.bindLog
	u.bindLog = bound
	defer func() { u.bindLog = outer }()
	return u.Unify(a, b)
}

// joiner walks two siblings whose shapes agree and builds their join's type. It also walks
// the two sides of a subtype step (pair). bound holds the variables the step's
// unification bound; their pending flows wait until each has its slots (settle).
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
				if _, _, _, rows := RowParts(x); i == 0 && rows {
					args[i] = u.Resolve(x.Args[i])
					continue
				}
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

// pair gives each variable the subtype step bound, on either side, the slots of the other
// side at the same position. It walks the parts first, so a variable bound to a whole
// type takes that type's slots after its parts have taken theirs.
func (j *joiner) pair(a, b Type) {
	u := j.u
	switch x := u.shapeOf(u.Head(a)).(type) {
	case Func:
		if y, ok := u.shapeOf(u.Head(b)).(Func); ok && len(x.parts) == len(y.parts) {
			for i := range x.parts {
				j.pair(x.parts[i], y.parts[i])
			}
		}
	case Apply:
		if y, ok := u.shapeOf(u.Head(b)).(Apply); ok && len(x.Args) == len(y.Args) {
			for i := range x.Args {
				j.pair(x.Args[i], y.Args[i])
			}
		}
	case RecordType:
		if y, ok := u.shapeOf(u.Head(b)).(RecordType); ok {
			j.pairRows(x.Row(), y.Row())
		}
	}
	if u.HoldsSlot(b) {
		j.adopt(a, u.Resolve(b))
	}
	if u.HoldsSlot(a) {
		j.adopt(b, u.Resolve(a))
	}
}

// pairRows pairs the entries of two rows by label, and the rows themselves, whose tails a
// variable may stand for.
func (j *joiner) pairRows(a, b Type) {
	u := j.u
	for row := u.Head(a); ; {
		entry, ok := row.(RowExtend)
		if !ok {
			break
		}
		for other := u.Head(b); ; {
			match, ok := other.(RowExtend)
			if !ok {
				break
			}
			if match.Label == entry.Label {
				j.pair(entry.Value(), match.Value())
				break
			}
			other = u.Head(match.Tail())
		}
		row = u.Head(entry.Tail())
	}
	if u.HoldsSlot(b) {
		j.adopt(a, u.Resolve(b))
	}
	if u.HoldsSlot(a) {
		j.adopt(b, u.Resolve(a))
	}
}

// settle expands the pending flows of every variable the step bound, now that each has
// its slots.
func (j *joiner) settle() {
	for _, v := range j.bound {
		j.u.expandPending(v.name)
	}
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
