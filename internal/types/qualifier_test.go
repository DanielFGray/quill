package types

import (
	"errors"
	"testing"
)

var (
	atomR0 Qualifier = Named{Name: "R0", Module: "m"}
	atomR1 Qualifier = Named{Name: "R1", Module: "m"}
	atomP  Qualifier = Where{Binder: "b", Predicate: PredBool{Value: true}}
)

// top is ⊤, the plain base; atoms is a constant end; at is a variable end.
var top = QEnd{}

func atoms(members ...Qualifier) QEnd { return QEnd{Members: members} }
func at(q QVar, members ...Qualifier) QEnd {
	return QEnd{Members: members, Var: q}
}

func sameSet(set []Qualifier, want ...Qualifier) bool {
	if len(set) != len(want) {
		return false
	}
	for _, w := range want {
		found := false
		for _, m := range set {
			found = found || equalQualifier(m, w)
		}
		if !found {
			return false
		}
	}
	return true
}

func solved(t *testing.T, u *Unifier, guard GuardFunc) *QSolution {
	t.Helper()
	solution, refusal := u.SolveQualifiers(guard)
	if refusal != nil {
		t.Fatalf("refused %v along %d edges", refusal.Refinement, len(refusal.Path))
	}
	return solution
}

func pathSites(refusal *QRefusal) []any {
	var sites []any
	for _, e := range refusal.Path {
		sites = append(sites, e.Site)
	}
	return sites
}

func fresh(u *Unifier, n int) []QVar {
	out := make([]QVar, n)
	for i := range out {
		out[i] = u.FreshQVar()
	}
	return out
}

// D1 (section 4): the join of the two lambdas needs no refinement and is accepted, with
// the result ⊤; a use that needs P is refused, and the path runs from the literal.
func TestSolverD1JoinThenAUseNeedingTheAtom(t *testing.T) {
	u := New()
	v := fresh(u, 6)
	qa, qb, ra, rb, jp, jr := v[0], v[1], v[2], v[3], v[4], v[5]
	u.AddEdge(at(qa), at(ra), "x-body", true)
	u.AddEdge(atoms(atomP), at(rb), "v16", true)
	u.AddEdge(at(jp), at(qa), "param-a", true)
	u.AddEdge(at(jp), at(qb), "param-b", true)
	u.AddEdge(at(ra), at(jr), "result-a", true)
	u.AddEdge(at(rb), at(jr), "result-b", true)
	u.AddEdge(top, at(jp), "true", true)
	solution := solved(t, u, nil)
	for name, q := range map[string]QVar{"jp": jp, "qa": qa, "qb": qb, "ra": ra, "jr": jr} {
		if got := solution.Set(q); len(got) != 0 {
			t.Fatalf("σ(%s) = %v, want ⊤", name, got)
		}
	}
	if got := solution.Set(rb); !sameSet(got, atomP) {
		t.Fatalf("σ(rb) = %v, want {P}", got)
	}
	u.AddEdge(at(qa), atoms(atomP), "needP", true)
	_, refusal := u.SolveQualifiers(nil)
	if refusal == nil || !equalQualifier(refusal.Refinement, atomP) {
		t.Fatalf("a use needing P over the literal true was not refused for P: %v", refusal)
	}
	if got := pathSites(refusal); len(got) != 3 || got[0] != "true" || got[1] != "param-a" || got[2] != "needP" {
		t.Fatalf("path = %v, want the literal, the parameter edge, the demand", got)
	}
	if len(refusal.Source.Members) != 0 {
		t.Fatalf("source = %v, want ⊤", refusal.Source)
	}
}

// D3: a ⊤ branch and an R0 branch join to ⊤ with no demand, and no union is needed.
func TestSolverD3JoinOfBaseAndRefinedBranches(t *testing.T) {
	u := New()
	v := fresh(u, 6)
	r1, r2, jr, jp, q1, q2 := v[0], v[1], v[2], v[3], v[4], v[5]
	u.AddEdge(top, at(r1), "1", true)
	u.AddEdge(atoms(atomR0), at(r2), "p1", true)
	u.AddEdge(at(r1), at(jr), "join-1", true)
	u.AddEdge(at(r2), at(jr), "join-2", true)
	u.AddEdge(at(jp), at(q1), "param-1", true)
	u.AddEdge(at(jp), at(q2), "param-2", true)
	u.AddEdge(top, at(jp), "call", true)
	solution := solved(t, u, nil)
	if got := solution.Set(r2); !sameSet(got, atomR0) {
		t.Fatalf("σ(r2) = %v, want {R0}", got)
	}
	for name, q := range map[string]QVar{"r1": r1, "jr": jr, "jp": jp, "q1": q1, "q2": q2} {
		if got := solution.Set(q); len(got) != 0 {
			t.Fatalf("σ(%s) = %v, want ⊤", name, got)
		}
	}
}

// D4: keep's edges, copied for a1 and a2. a1 needs R0 from keep's result; the literal in
// keep meets R0 by a guard at its site. A guard that fails refuses a1 and names the site.
// a2's copy shares nothing with a1's.
func TestSolverD4TwoUsesOfOneFunction(t *testing.T) {
	keep := func(u *Unifier) (qx, qj QVar) {
		v := fresh(u, 2)
		u.AddEdge(at(v[0]), at(v[1]), "join-x", true)
		u.AddEdge(top, at(v[1]), "literal", true)
		return v[0], v[1]
	}
	a1 := func(guard GuardFunc) (*QSolution, *QRefusal, [2]QVar) {
		u := New()
		qx, qj := keep(u)
		u.AddEdge(atoms(atomR0), at(qx), "arg p1", true)
		u.AddEdge(at(qj), atoms(atomR0), "result", true)
		s, r := u.SolveQualifiers(guard)
		return s, r, [2]QVar{qx, qj}
	}
	provesLiteral := func(site any, r Qualifier) bool { return site == "literal" && equalQualifier(r, atomR0) }
	solution, refusal, vars := a1(provesLiteral)
	if refusal != nil {
		t.Fatalf("a1 refused although the literal's guard holds: %v", pathSites(refusal))
	}
	for _, q := range vars {
		if got := solution.Set(q); !sameSet(got, atomR0) {
			t.Fatalf("σ = %v, want {R0}", got)
		}
	}
	_, refusal, _ = a1(func(any, Qualifier) bool { return false })
	if refusal == nil {
		t.Fatal("a1 accepted with a failing guard")
	}
	if got := pathSites(refusal); len(got) != 2 || got[0] != "literal" || got[1] != "result" {
		t.Fatalf("path = %v, want the literal inside keep, then the demand", got)
	}
	// a2: the copy takes ⊤ and gives ⊤, with no demand.
	u := New()
	qx, qj := keep(u)
	u.AddEdge(top, at(qx), "arg z", true)
	solution = solved(t, u, nil)
	if len(solution.Set(qx)) != 0 || len(solution.Set(qj)) != 0 {
		t.Fatalf("a2 σ = %v, %v, want ⊤", solution.Set(qx), solution.Set(qj))
	}
}

// Two atoms below one q: a q holds the intersection of its sources, and a q that must
// meet both atoms needs each from every source or a guard.
func TestSolverTwoAtomsBelowOneVariable(t *testing.T) {
	u := New()
	q := u.FreshQVar()
	u.AddEdge(atoms(atomR0, atomR1), at(q), "both", true)
	u.AddEdge(atoms(atomR0), at(q), "one", true)
	if got := solved(t, u, nil).Set(q); !sameSet(got, atomR0) {
		t.Fatalf("σ = %v, want the intersection {R0}", got)
	}
	// Different atoms: nothing in common.
	u = New()
	q = u.FreshQVar()
	u.AddEdge(atoms(atomR0), at(q), "a", true)
	u.AddEdge(atoms(atomR1), at(q), "b", true)
	if got := solved(t, u, nil).Set(q); len(got) != 0 {
		t.Fatalf("σ = %v, want ⊤", got)
	}
	// Demands of both atoms. A source with only R0 is refused for R1, and a guard for
	// R1 accepts it. The solution holds both.
	demand := func(u *Unifier, q QVar) {
		u.AddEdge(at(q), atoms(atomR0), "needs R0", true)
		u.AddEdge(at(q), atoms(atomR1), "needs R1", true)
	}
	u = New()
	q = u.FreshQVar()
	u.AddEdge(atoms(atomR0), at(q), "source", true)
	demand(u, q)
	_, refusal := u.SolveQualifiers(nil)
	if refusal == nil || !equalQualifier(refusal.Refinement, atomR1) {
		t.Fatalf("refusal = %v, want R1", refusal)
	}
	solution := solved(t, u, func(site any, r Qualifier) bool { return site == "source" && equalQualifier(r, atomR1) })
	if got := solution.Set(q); !sameSet(got, atomR0, atomR1) {
		t.Fatalf("σ = %v, want {R0,R1}", got)
	}
}

// A guard in the middle of a path stops the search for the refinement it proves: the
// source behind it needs no refinement, and the variable behind it stays ⊤. The guard is
// asked once for each (edge, refinement), and only for edges the search reaches.
func TestSolverGuardInTheMiddleOfAPath(t *testing.T) {
	u := New()
	v := fresh(u, 3)
	q1, q2, unreached := v[0], v[1], v[2]
	u.AddEdge(top, at(q1), "source", true)
	u.AddEdge(at(q1), at(q2), "middle", true)
	u.AddEdge(at(q2), atoms(atomR0), "demand", true)
	u.AddEdge(top, at(unreached), "elsewhere", true)
	asked := map[any]int{}
	solution := solved(t, u, func(site any, r Qualifier) bool {
		asked[site]++
		return site == "middle"
	})
	if got := solution.Set(q2); !sameSet(got, atomR0) {
		t.Fatalf("σ(q2) = %v, want {R0}", got)
	}
	if got := solution.Set(q1); len(got) != 0 {
		t.Fatalf("σ(q1) = %v, want ⊤: the guard proves R0 after q1", got)
	}
	if asked["middle"] != 1 || asked["demand"] != 1 || asked["source"] != 0 || asked["elsewhere"] != 0 {
		t.Fatalf("guard calls = %v, want the demand and the middle once, nothing else", asked)
	}
	// Without the guard the same path is refused, from the source.
	_, refusal := u.SolveQualifiers(nil)
	if refusal == nil {
		t.Fatal("the unguarded path was accepted")
	}
	if got := pathSites(refusal); len(got) != 3 || got[0] != "source" {
		t.Fatalf("path = %v", got)
	}
}

// An edge made under an invariant position is never guarded: the guard is not asked, and
// a source that lacks the refinement is refused.
func TestSolverInvariantEdgeHasNoGuard(t *testing.T) {
	u := New()
	q := u.FreshQVar()
	u.AddEdge(top, at(q), "element", false)
	u.AddEdge(at(q), atoms(atomR0), "demand", false)
	_, refusal := u.SolveQualifiers(func(any, Qualifier) bool { t.Fatal("the guard was asked for an unguardable edge"); return true })
	if refusal == nil {
		t.Fatal("an unguarded demand over a ⊤ source was accepted")
	}
}

// Mutual edges form one component: both variables get one set, and a source of either
// reaches the demand of the other.
func TestSolverStronglyConnectedVariablesShareOneSet(t *testing.T) {
	u := New()
	v := fresh(u, 2)
	a, b := v[0], v[1]
	u.AddEdge(at(a), at(b), "ab", false)
	u.AddEdge(at(b), at(a), "ba", false)
	u.AddEdge(atoms(atomR0), at(a), "src", true)
	u.AddEdge(at(b), atoms(atomR0), "demand", true)
	solution := solved(t, u, nil)
	if !sameSet(solution.Set(a), atomR0) || !sameSet(solution.Set(b), atomR0) {
		t.Fatalf("σ = %v, %v, want {R0} for both", solution.Set(a), solution.Set(b))
	}
	u.AddEdge(top, at(b), "plain", true)
	if _, refusal := u.SolveQualifiers(nil); refusal == nil {
		t.Fatal("a ⊤ source reaching the demand through the cycle was accepted")
	}
}

// A constructor argument that is invariant: Cell<R0> against Cell<int> is refused, since
// the R0 side would have to accept every ⊤ element. A function parameter is
// contravariant: R0 -> int is not an int -> int.
func TestSolverInvariantConstructorArgumentAndFunctionParameter(t *testing.T) {
	cell := Con{Module: "m", Name: "Cell", Params: []Param{{Name: "a", Variance: Invariant}}}
	of := func(element Type) Type { return Apply{Con: cell, Args: []Type{element}} }
	refined := Qualify(Int, atomR0)
	u := New()
	u.Flow(of(refined), of(Int), "arg")
	_, refusal := u.SolveQualifiers(func(any, Qualifier) bool { t.Fatal("asked to guard an element"); return true })
	if refusal == nil || !equalQualifier(refusal.Refinement, atomR0) {
		t.Fatalf("Cell<R0> into Cell<int> was not refused for R0: %v", refusal)
	}
	u = New()
	u.Flow(of(Int), of(Int), "arg")
	solved(t, u, nil)
	u = New()
	u.Flow(Function([]Type{refined}, Int), Function([]Type{Int}, Int), "arg")
	if _, refusal := u.SolveQualifiers(nil); refusal == nil {
		t.Fatal("R0 -> int was accepted where int -> int is expected")
	}
}

// A field of a closed record is covariant: {x: R0} widens into {x: int} with no demand,
// and {x: int} into {x: R0} is a demand. An entry of an open row is invariant, so the
// widening is refused there.
func TestSolverRecordFieldVariance(t *testing.T) {
	refined := Qualify(Int, atomR0)
	closed := func(field Type) Type { return Record(Member("x", field, RowEmpty{})) }
	u := New()
	u.Flow(closed(refined), closed(Int), "arg")
	solved(t, u, nil)
	if len(u.qedges) != 0 {
		t.Fatalf("%d edges for a widening field, want none", len(u.qedges))
	}
	u = New()
	u.Flow(closed(Int), closed(refined), "arg")
	_, refusal := u.SolveQualifiers(nil)
	if refusal == nil || !equalQualifier(refusal.Refinement, atomR0) {
		t.Fatalf("{x: int} into {x: R0} was not a demand for R0: %v", refusal)
	}
	// The site holds the whole record, not the field, so the decider has no value to prove
	// the field's predicate over: a part of a value is never guarded.
	u = New()
	u.Flow(closed(Int), closed(refined), "arg")
	if _, refusal := u.SolveQualifiers(func(any, Qualifier) bool { t.Fatal("asked to guard a field"); return true }); refusal == nil {
		t.Fatal("a guard met a demand on a field of a whole-value site")
	}
	open := func(field Type) Type { return Record(Member("x", field, Var{Name: "rest"})) }
	u = New()
	u.Flow(open(refined), open(Int), "arg")
	_, refusal = u.SolveQualifiers(func(any, Qualifier) bool { t.Fatal("asked to guard an open row entry"); return true })
	if refusal == nil {
		t.Fatal("{x: R0 | r} was accepted where {x: int | r} is expected")
	}
}

// An end with constants and a variable: `(q ∪ {P}) ⊑ y` has P already, so a demand of P
// on y needs nothing from q; a demand of R0 reaches q.
func TestSolverEndWithConstantsAndAVariable(t *testing.T) {
	u := New()
	v := fresh(u, 2)
	q, y := v[0], v[1]
	u.AddEdge(top, at(q), "source", true)
	u.AddEdge(at(q, atomP), at(y), "mixed", true)
	u.AddEdge(at(y), atoms(atomP), "needs P", true)
	solution := solved(t, u, nil)
	if got := solution.Set(y); !sameSet(got, atomP) {
		t.Fatalf("σ(y) = %v, want {P}", got)
	}
	if got := solution.Set(q); len(got) != 0 {
		t.Fatalf("σ(q) = %v, want ⊤", got)
	}
	u.AddEdge(at(y), atoms(atomR0), "needs R0", true)
	_, refusal := u.SolveQualifiers(nil)
	if refusal == nil || !equalQualifier(refusal.Refinement, atomR0) {
		t.Fatalf("refusal = %v, want R0", refusal)
	}
	if got := pathSites(refusal); len(got) != 3 || got[0] != "source" || got[1] != "mixed" || got[2] != "needs R0" {
		t.Fatalf("path = %v", got)
	}
}

// A component no source reaches holds no value: it takes only the refinements it must
// meet, and accepts them; with no demand either it is ⊤.
func TestSolverComponentNoSourceReaches(t *testing.T) {
	u := New()
	v := fresh(u, 4)
	a, b, c, d := v[0], v[1], v[2], v[3]
	u.AddEdge(at(a), at(b), "ab", false)
	u.AddEdge(at(b), at(a), "ba", false)
	u.AddEdge(at(b), atoms(atomR0), "demand", true)
	u.AddEdge(at(c), at(d), "cd", true)
	solution := solved(t, u, nil)
	if !sameSet(solution.Set(a), atomR0) || !sameSet(solution.Set(b), atomR0) {
		t.Fatalf("σ = %v, %v, want {R0}", solution.Set(a), solution.Set(b))
	}
	if len(solution.Set(c)) != 0 || len(solution.Set(d)) != 0 {
		t.Fatalf("σ = %v, %v, want ⊤", solution.Set(c), solution.Set(d))
	}
}

// An edge added in a transaction that aborts is gone, and so is a pending flow.
func TestAbortedTransactionLeavesNoEdge(t *testing.T) {
	u := New()
	q := u.FreshQVar()
	err := u.Transact(func() error {
		u.AddEdge(top, at(q), "source", true)
		u.AddEdge(at(q), atoms(atomR0), "demand", true)
		return errors.New("abort")
	})
	if err == nil {
		t.Fatal("the transaction did not abort")
	}
	if len(u.qedges) != 0 {
		t.Fatalf("%d edges survived the abort", len(u.qedges))
	}
	solved(t, u, nil)
	// A committed transaction keeps its edges, and an enclosing abort removes them.
	_ = u.Transact(func() error {
		if err := u.Transact(func() error { u.AddEdge(top, at(q), "inner", true); return nil }); err != nil {
			return err
		}
		return errors.New("abort")
	})
	if len(u.qedges) != 0 {
		t.Fatal("an enclosing abort kept an inner edge")
	}
}

// A flow between shapes not yet known waits, and expands when the unknown is bound. The
// expansion and the wait both go when a transaction aborts.
func TestPendingFlowExpandsWhenTheShapeBinds(t *testing.T) {
	u := New()
	unknown := Var{Name: "v"}
	q := u.FreshQVar()
	u.Flow(Function([]Type{Int}, unknown), Function([]Type{Int}, Qualify(Int, atomR0)), "call")
	if len(u.qedges) != 0 {
		t.Fatalf("%d edges before the shape is known, want none", len(u.qedges))
	}
	err := u.Transact(func() error {
		if err := u.Unify(unknown, Qualify(Int, q)); err != nil {
			return err
		}
		return errors.New("abort")
	})
	if err == nil || len(u.qedges) != 0 {
		t.Fatalf("an aborted bind left %d edges", len(u.qedges))
	}
	if err := u.Unify(unknown, Qualify(Int, q)); err != nil {
		t.Fatal(err)
	}
	if len(u.qedges) != 1 {
		t.Fatalf("%d edges after the bind, want the result edge", len(u.qedges))
	}
	if got := solved(t, u, nil).Set(q); !sameSet(got, atomR0) {
		t.Fatalf("σ = %v, want {R0}", got)
	}
	u.AddEdge(top, at(q), "plain", true)
	if _, refusal := u.SolveQualifiers(nil); refusal == nil {
		t.Fatal("a plain source into a position that must be R0 was accepted")
	}
}

// A pending flow made inside a transaction that aborts is gone: binding the unknown
// afterwards adds no edge.
func TestAbortedTransactionLeavesNoPendingFlow(t *testing.T) {
	u := New()
	unknown := Var{Name: "v"}
	_ = u.Transact(func() error {
		u.Flow(Function([]Type{Int}, unknown), Function([]Type{Int}, Qualify(Int, atomR0)), "call")
		return errors.New("abort")
	})
	if len(u.qpending) != 0 {
		t.Fatalf("%d pending flows survived the abort", len(u.qpending))
	}
	if err := u.Unify(unknown, Qualify(Int, u.FreshQVar())); err != nil {
		t.Fatal(err)
	}
	if len(u.qedges) != 0 {
		t.Fatalf("%d edges from an aborted pending flow", len(u.qedges))
	}
}

// A constructor argument declared covariant widens: Array<R0> into Array<int> stores no
// edge and is accepted, and Array<int> into Array<R0> is a demand for R0.
func TestSolverCovariantConstructorArgumentWidens(t *testing.T) {
	refined := Qualify(Int, atomR0)
	u := New()
	u.Flow(ArrayOf(refined), ArrayOf(Int), "arg")
	solved(t, u, nil)
	if len(u.qedges) != 0 {
		t.Fatalf("%d edges for a widening element, want none", len(u.qedges))
	}
	u = New()
	u.Flow(ArrayOf(Int), ArrayOf(refined), "arg")
	if _, refusal := u.SolveQualifiers(nil); refusal == nil || !equalQualifier(refusal.Refinement, atomR0) {
		t.Fatalf("Array<int> into Array<R0> was not a demand for R0: %v", refusal)
	}
}

// A solved set reads in one order whatever order the edges met its members, so a protocol
// instance keyed on the outermost refinement picks the same one (section 5).
func TestInstallSolutionOrdersSetCanonically(t *testing.T) {
	for _, order := range [][]Qualifier{{atomR0, atomR1}, {atomR1, atomR0}} {
		u := New()
		q := u.FreshQVar()
		u.InstallSolution(&QSolution{sets: map[QVar][]Qualifier{q: order}})
		got := u.Resolve(Qualify(Int, q))
		want := Qualify(Int, atomR0, atomR1)
		if !Equal(got, want) {
			t.Fatalf("set %v resolved to %s, want %s", order, Print(got), Print(want))
		}
	}
}

// A join of a refined sibling and a plain one has a qualifier variable where the siblings
// differ and none where they do not.
func TestJoinPutsAVariableWhereASiblingRefines(t *testing.T) {
	u := New()
	refined := Qualify(Int, atomR0)
	a := Function([]Type{Int}, refined)
	b := Function([]Type{Int}, Int)
	result, edges, err := u.Join(a, b)
	if err != nil || !edges {
		t.Fatalf("a refined result position was not slotted (err %v)", err)
	}
	f, ok := result.(Func)
	if !ok {
		t.Fatalf("join of two functions is %T", result)
	}
	if _, parameterSlotted := f.Parameters()[0].(Slotted); parameterSlotted {
		t.Fatal("a parameter neither sibling refines was slotted")
	}
	if EndOf(f.Result()).Var == 0 {
		t.Fatal("the refined result position has no qualifier variable")
	}
	if _, edges, _ := u.Join(b, b); edges {
		t.Fatal("two plain siblings were slotted")
	}
}

// A variable that a join binds takes a slot of its own where the sibling holds one, so
// what flows into it later is a source of that slot and not of the sibling's; where the
// sibling holds none, it stays plain.
func TestJoinGivesABoundVariableASlotWhereASiblingHasOne(t *testing.T) {
	u := New()
	x := Var{Name: "x", Level: 1}
	if _, edges, err := u.Join(x, Qualify(Int, atomR0)); err != nil || !edges {
		t.Fatalf("a refined sibling did not slot the join (err %v)", err)
	}
	if EndOf(u.Head(x)).Var == 0 {
		t.Fatalf("x bound to %s with no slot", Print(u.Resolve(x)))
	}
	y := Var{Name: "y", Level: 1}
	if _, edges, err := u.Join(y, Int); err != nil || edges {
		t.Fatalf("plain siblings were slotted (err %v)", err)
	}
	if _, slotted := u.Head(y).(Slotted); slotted {
		t.Fatal("a variable with a plain sibling was slotted")
	}
}

// Unify reads a slot that holds a qualifier variable as the shape under it, and refuses
// it against a refinement: an equality cannot say which way the refinement flows, so a
// flow relates the two by edges instead (UnifyShapes, then Flow).
func TestUnifyReadsQualifierSlotAsShape(t *testing.T) {
	u := New()
	slot := Qualify(Int, u.FreshQVar())
	if err := u.Unify(slot, Int); err != nil {
		t.Fatalf("slot against its shape: %v", err)
	}
	refined := Qualify(Int, atomR0)
	if err := u.Unify(slot, refined); err == nil {
		t.Fatal("a slot unified with a refinement")
	}
	if err := u.UnifyShapes(slot, refined); err != nil {
		t.Fatalf("the shapes of a slot and a refinement: %v", err)
	}
}
