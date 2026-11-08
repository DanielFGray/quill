package types

import "slices"

// GuardFunc decides whether refinement r holds of the value that moves along edge, which
// lacks it at its lower end. The decider stays in the checker, and reads the edge's site
// and Guardable (section 3.3).
type GuardFunc func(edge QEdge, refinement Qualifier) bool

// QRefusal is a demand no guard meets: Refinement reaches Hi's demand from Source, a
// constant that lacks it, along Path. Path holds the unguarded edges in order from the
// source; the last one is the demand.
type QRefusal struct {
	Refinement Qualifier
	Source     QEnd
	Path       []QEdge
}

// QSolution holds σ(q) for every qualifier variable some edge mentions.
type QSolution struct {
	sets map[QVar][]Qualifier
}

// Set is σ(q): the refinements q holds, in the order the solver met them. Empty is ⊤.
func (s *QSolution) Set(q QVar) []Qualifier { return s.sets[q] }

// SolveQualifiers checks every demand and chooses σ (section 3.4). Each refinement is a
// separate two-point problem, so it runs once per refinement some edge mentions. It
// returns the first refusal, in edge order, or the solution. guard may be nil, which
// guards nothing. A guard is asked only for an edge the search reaches, and once for each
// (edge, refinement) in one call.
func (u *Unifier) SolveQualifiers(guard GuardFunc) (*QSolution, *QRefusal) {
	s := &solveRun{edges: u.qedges, guard: guard, cache: map[guardKey]bool{}}
	solution := &QSolution{sets: map[QVar][]Qualifier{}}
	for _, edge := range s.edges {
		for _, end := range []QEnd{edge.Lo, edge.Hi} {
			if end.Var != 0 {
				solution.sets[end.Var] = nil
			}
			for _, member := range end.Members {
				if !slices.ContainsFunc(s.refinements, func(r Qualifier) bool { return SameQualifier(r, member) }) {
					s.refinements = append(s.refinements, member)
				}
			}
		}
	}
	for ri, r := range s.refinements {
		held, refusal := s.run(ri)
		if refusal != nil {
			return nil, refusal
		}
		for q := range solution.sets {
			if held[q] {
				solution.sets[q] = append(solution.sets[q], r)
			}
		}
	}
	return solution, nil
}

type guardKey struct {
	edge       int
	refinement int
}

type solveRun struct {
	edges       []QEdge
	guard       GuardFunc
	cache       map[guardKey]bool
	refinements []Qualifier
}

// endKind is what one end of an edge is for one refinement.
type endKind uint8

const (
	endNone   endKind = iota // the upper end is ⊤ at r: no constraint
	endVar                   // a variable stands for r's membership
	endHas                   // a constant that has r
	endLacks                 // a constant that lacks r
	endDemand                // an upper end that has r: a demand
)

type edgeAt struct {
	from, to       endKind
	fromVar, toVar QVar
}

// guarded reports whether the edge proves r for the value that moves along it.
func (s *solveRun) guarded(i, ri int) bool {
	edge := s.edges[i]
	if s.guard == nil {
		return false
	}
	key := guardKey{i, ri}
	held, done := s.cache[key]
	if !done {
		held = s.guard(edge, s.refinements[ri])
		s.cache[key] = held
	}
	return held
}

// run is the acceptance search and the σ rules for one refinement. It returns the
// variables whose set holds r.
func (s *solveRun) run(ri int) (map[QVar]bool, *QRefusal) {
	r := s.refinements[ri]
	at := make([]edgeAt, len(s.edges))
	into := map[QVar][]int{}
	out := map[QVar][]int{}
	for i, edge := range s.edges {
		a := &at[i]
		switch {
		case edge.Lo.has(r):
			a.from = endHas
		case edge.Lo.Var != 0:
			a.from, a.fromVar = endVar, edge.Lo.Var
			out[edge.Lo.Var] = append(out[edge.Lo.Var], i)
		default:
			a.from = endLacks
		}
		switch {
		case edge.Hi.has(r):
			a.to = endDemand
		case edge.Hi.Var != 0:
			a.to, a.toVar = endVar, edge.Hi.Var
			into[edge.Hi.Var] = append(into[edge.Hi.Var], i)
		default:
			a.to = endNone
		}
	}
	// Acceptance: search backwards from every demand, across edges not guarded for r.
	// next[v] is the edge by which the search left v towards its demand.
	needs := map[QVar]bool{}
	next := map[QVar]int{}
	var queue []QVar
	refuse := func(source int) *QRefusal {
		path := []int{source}
		for at[path[len(path)-1]].to == endVar {
			path = append(path, next[at[path[len(path)-1]].toVar])
		}
		refusal := &QRefusal{Refinement: r, Source: s.edges[source].Lo}
		for _, i := range path {
			refusal.Path = append(refusal.Path, s.edges[i])
		}
		return refusal
	}
	// cross handles an edge the search reached: it ends in a refusal, a source that
	// is fine, or one more variable to search from.
	cross := func(i int) *QRefusal {
		switch a := at[i]; a.from {
		case endHas:
		case endLacks:
			if !s.guarded(i, ri) {
				return refuse(i)
			}
		case endVar:
			if !needs[a.fromVar] && !s.guarded(i, ri) {
				needs[a.fromVar] = true
				next[a.fromVar] = i
				queue = append(queue, a.fromVar)
			}
		}
		return nil
	}
	for i := range at {
		if at[i].to == endDemand {
			if refusal := cross(i); refusal != nil {
				return nil, refusal
			}
		}
	}
	for len(queue) > 0 {
		v := queue[0]
		queue = queue[1:]
		for _, i := range into[v] {
			if refusal := cross(i); refusal != nil {
				return nil, refusal
			}
		}
	}
	// σ: r is in q when a demand is reachable from q (needs), or when some source reaches
	// q and every source that does has r.
	reached := map[QVar]bool{}
	lacking := map[QVar]bool{}
	var work []QVar
	touch := func(v QVar, lacks bool) {
		if !reached[v] || (lacks && !lacking[v]) {
			reached[v] = true
			lacking[v] = lacking[v] || lacks
			work = append(work, v)
		}
	}
	for _, a := range at {
		if a.to == endVar && (a.from == endHas || a.from == endLacks) {
			touch(a.toVar, a.from == endLacks)
		}
	}
	for len(work) > 0 {
		v := work[len(work)-1]
		work = work[:len(work)-1]
		for _, i := range out[v] {
			if at[i].to == endVar {
				touch(at[i].toVar, lacking[v])
			}
		}
	}
	held := map[QVar]bool{}
	for v := range needs {
		held[v] = true
	}
	for v := range reached {
		if !lacking[v] {
			held[v] = true
		}
	}
	return held, nil
}
