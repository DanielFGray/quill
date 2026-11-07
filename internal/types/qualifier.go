package types

import "slices"

// This file is the edge store of the qualifier solver (doc/research/subtype-inference.md,
// sections 3.2 and 3.3). An edge `lo ⊑ hi` says the qualifier at one position is below the
// qualifier at another: every refinement `hi` has, `lo` has. Edges live on the unifier's
// trail, so a Transact that aborts removes the edges, the pending flows and the watches it
// made. qualifier_solve.go holds the search and σ. No checker site calls either file yet.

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
// value expression for one element and the decider is never asked (section 3.2).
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
	u.qedges = append(u.qedges, qedge{lo: lo, hi: hi, site: site, guardable: guardable})
	u.record(func() { u.qedges = u.qedges[:len(u.qedges)-1] })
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
	u.flow(actual, expected, 1, site, map[flowKey]bool{})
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
	done             bool
}

func (u *Unifier) flow(actual, expected Type, polarity int, site any, seen map[flowKey]bool) {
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
	if u.waitOn(actual, expected, actualShape, expectedShape, polarity, site) {
		return
	}
	lo, hi := EndOf(actual), EndOf(expected)
	switch polarity {
	case 1:
		u.AddEdge(lo, hi, site, true)
	case -1:
		u.AddEdge(hi, lo, site, true)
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
				u.flow(a.parts[i], b.parts[i], -polarity, site, seen)
			} else {
				u.flow(a.parts[i], b.parts[i], polarity, site, seen)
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
			u.flow(a.Args[i], b.Args[i], polarityUnder(polarity, variance), site, seen)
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
		u.flow(pair[0], pair[1], polarity, site, seen)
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
func (u *Unifier) waitOn(actual, expected, actualShape, expectedShape Type, polarity int, site any) bool {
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
	u.qpending = append(u.qpending, pendingFlow{actual: actual, expected: expected, polarity: polarity, site: site})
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
		u.flow(p.actual, p.expected, p.polarity, p.site, map[flowKey]bool{})
	}
}
