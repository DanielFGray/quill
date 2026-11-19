package checker

import (
	"fmt"
	"slices"
	"strings"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

// This file is where the checker meets the qualifier solver (doc/research/subtype-inference.md,
// section 3). A join of siblings makes a result with a qualifier variable at each position
// a sibling refines, and adds an edge from each sibling (section 3.2). A flow of a value
// whose type holds such a variable adds the edges of that flow in the same way. The solver
// runs at the end of each declaration (section 3.6) and chooses every variable's set.

// flowSite is what the solver keeps with an edge. The checker needs two things from it
// later: the value expression and the facts known at the site, to ask the decider whether
// a refinement holds (the guard of section 3.3), and the span and the role, to print the
// path of a refusal (section 3.7). The facts are copies: the scopes that built them are
// gone by the time the declaration is solved.
type flowSite struct {
	span     syntax.Span
	role     string
	value    syntax.Expr // nil when the flow carries no single expression
	actual   types.Type
	expected types.Type
	facts    siteFacts
	// stated is set when the value is a returned value of an assumed binding, compared with
	// its declared type: that comparison may take a declared refinement as stated.
	stated *statedAt
}

// siteFacts is what the decider knew at one point: the facts, the branch facts, the bounds
// and the binding being typed, the fields dischargeDemands restores for a queued demand.
type siteFacts struct {
	known   []fact
	branch  []branchFact
	bounds  map[decider.Key]decider.Interval
	binding string
}

// factsHere copies the facts known at this point.
func (c *Checker) factsHere() siteFacts {
	return siteFacts{
		known:   slices.Clone(c.state.knownFacts),
		branch:  slices.Clone(c.state.branchFacts),
		bounds:  copyBounds(c.state.bounds),
		binding: c.state.currentBindingName,
	}
}

// sibling is one side of a join: the span it came from, the expression it is (nil when it
// is the join of earlier siblings), and the facts known where it was typed. A branch is
// typed under its own condition, so a guard on the edge from it reads those facts and
// not the ones after the join (section 3.3).
type sibling struct {
	span  syntax.Span
	value syntax.Expr
	facts siteFacts
}

// siblingHere is a sibling typed at this point.
func (c *Checker) siblingHere(span syntax.Span, value syntax.Expr) sibling {
	side := sibling{span: span, value: value}
	if value != nil {
		side.facts = c.factsHere()
	}
	return side
}

// newFlowSite records a site. It copies the facts only when there is a value for the
// decider to prove something about.
func (c *Checker) newFlowSite(span syntax.Span, role string, value syntax.Expr, actual, expected types.Type) *flowSite {
	side := c.siblingHere(span, value)
	site := &flowSite{span: span, role: role, value: value, actual: actual, expected: expected, facts: side.facts}
	if a := c.assumption; a != nil && a.comparing > 0 {
		site.stated = &statedAt{assumption: a, compared: a.compared, members: a.members}
	}
	return site
}

// joinBranches is the join of two siblings: the branches of an `if`, the arms of a
// match, or two elements of an array literal (design.md#union-joins). The siblings'
// shapes unify with their slots left out. When they do, the join is a fresh result with
// a qualifier variable at each position a sibling refines, and an edge from each sibling
// to it; the solver gives the variable its set (section 3.2). Two siblings whose shapes do
// not unify become a union, each case remembering the span it came from so a later
// refusal names it. Two Effects join their success types and compose their requirements
// and errors. sides says where each sibling came from: the expression it is (nil for the
// join of earlier siblings) and the facts known where it was typed, under which the
// decider proves a refinement of that expression.
func (c *Checker) joinBranches(span syntax.Span, name string, a, b types.Type, sides [2]sibling) types.Type {
	a, b = c.u.Head(a), c.u.Head(b)
	c.u.Site = unifySite{span: span, name: name}
	result, edges, err := c.u.Join(a, b)
	c.u.Site = nil
	if err == nil {
		if edges {
			for i, t := range [2]types.Type{a, b} {
				side := sides[i]
				c.u.Flow(t, result, &flowSite{span: side.span, role: name, value: side.value, actual: t, expected: result, facts: side.facts})
			}
		}
		return result
	}
	_, aVar := a.(types.Var)
	_, bVar := b.(types.Var)
	_, _, aRefined := types.NamedOuter(a)
	_, _, bRefined := types.NamedOuter(b)
	if !aVar && !bVar && !aRefined && !bRefined {
		if joined, ok := c.joinEffects(span, name, a, b, sides); ok {
			return joined
		}
		if joined, ok := c.joinAsUnion(span, name, a, b, [2]syntax.Span{sides[0].span, sides[1].span}); ok {
			return joined
		}
	}
	shapeA := c.u.Unqualified(a)
	c.unify(span, name, shapeA, c.u.Unqualified(b))
	return c.u.Resolve(shapeA)
}

// holds is the one rule by which a refinement r holds of a value whose type lacks it, as
// the value moves along edge (section 3.3). Across the top edge of a flow, the decider
// proves r of the value expression under the facts known at the site. Across any edge of
// a returned value's flow into an assumed binding's declared type, an inline refinement
// the declaration states is taken as stated, unless the value carries an inline of its
// own (design.md#assume). The constant edges of a flow and the solver's edges both ask
// here.
func (c *Checker) holds(edge types.QEdge, r types.Qualifier) bool {
	s, ok := edge.Site.(*flowSite)
	if !ok {
		return false
	}
	if edge.Guardable && s.value != nil && c.provedAt(s, r) {
		return true
	}
	_, stating := r.(types.Named)
	if slices.ContainsFunc(edge.Lo.Members, func(m types.Qualifier) bool {
		switch m.(type) {
		case types.Where:
			return true
		case types.Named:
			return stating
		}
		return false
	}) {
		return false
	}
	return c.takeAsStated(s.stated, edge.At, r)
}

// provedAt asks the decider whether refinement r holds of the site's value, under the
// facts known at the site.
func (c *Checker) provedAt(s *flowSite, r types.Qualifier) bool {
	known, branch, bounds, binding := c.state.knownFacts, c.state.branchFacts, c.state.bounds, c.state.currentBindingName
	c.state.knownFacts, c.state.branchFacts, c.state.bounds, c.state.currentBindingName = s.facts.known, s.facts.branch, s.facts.bounds, s.facts.binding
	defer func() {
		c.state.knownFacts, c.state.branchFacts, c.state.bounds, c.state.currentBindingName = known, branch, bounds, binding
	}()
	switch refinement := r.(type) {
	case types.Named:
		return c.refinementHolds(refinement, s.value)
	case types.Where:
		return c.inlineImplied(refinement, nil, s.value)
	}
	return false
}

// decideConstantEdges decides each edge between two constants made since the last call,
// at its own site (section 3.3): it holds when every refinement its upper end has and its
// lower end lacks holds across it. It reports each edge that does not, and says whether
// every edge of site held. An edge of an earlier site arrives here when a pending flow
// expanded since.
func (c *Checker) decideConstantEdges(site *flowSite) bool {
	held := true
	for _, edge := range c.u.ConstantEdges() {
		for _, r := range edge.Demands() {
			if !c.holds(edge, r) {
				c.reportRefusal(&types.QRefusal{Refinement: r, Source: edge.Lo, Path: []types.QEdge{edge}})
				held = held && edge.Site != site
				break
			}
		}
	}
	return held
}

// solveQualifiers decides the constant edges still waiting, then chooses the set of every
// qualifier variable the declaration just inferred, and reports the first demand no
// guard meets with the path that reaches it. Every shown type is ground from here on
// (section 3.7).
func (c *Checker) solveQualifiers() {
	c.decideConstantEdges(nil)
	if !c.u.LiveQualifiers() {
		return
	}
	solution, refusal := c.u.SolveQualifiers(c.holds)
	if refusal != nil {
		c.reportRefusal(refusal)
	}
	c.u.InstallSolution(solution)
}

// reportRefusal prints a refused demand: the message of the flow that made it, then, when
// the demand was reached through more than one edge, the path of edges from the value
// that lacks the refinement to the demand (section 3.7).
func (c *Checker) reportRefusal(refusal *types.QRefusal) {
	demand, ok := refusal.Path[len(refusal.Path)-1].Site.(*flowSite)
	if !ok {
		return
	}
	// The demand sits at the top of its flow when its edge is guardable: an edge below the
	// top never is (types.QEdge).
	last := refusal.Path[len(refusal.Path)-1]
	top := last.Guardable
	if !top && len(refusal.Path) == 1 {
		// A part of the value lacks the refinement in its own type, and no proof can reach a
		// part: the two types do not fit, so it is a mismatch at that part, which a caller
		// can put in its own sentence (rewriteMismatch).
		c.reportPartMismatch(demand, last.At, refusal.Refinement)
		return
	}
	var message string
	switch r := refusal.Refinement.(type) {
	case types.Named:
		if top {
			message = c.refinementMessage(r, c.u.Resolve(demand.actual), demand.value)
		} else {
			message = r.Name + " needs " + c.predicateText(r) + " at a part of " + c.typeHolding(r.Name, demand) + ", and a value without it reaches that part."
		}
	default:
		message = "this value must imply " + types.Print(c.u.Resolve(demand.expected))
	}
	if len(refusal.Path) > 1 {
		steps := []string{c.describeEnd(refusal.Source)}
		for _, edge := range refusal.Path {
			if s, ok := edge.Site.(*flowSite); ok {
				steps = append(steps, fmt.Sprintf("%s at %d:%d", s.role, s.span.Start.Line, s.span.Start.Column))
			}
		}
		message += " The path: " + strings.Join(steps, " → ") + "."
	}
	c.report(demand.span, demand.role, message, nil, nil)
}

// reportPartMismatch reports a flow refused at a part of its value, at the positions at,
// for refinement r, as the unifier reports two types that do not fit.
func (c *Checker) reportPartMismatch(site *flowSite, at []string, r types.Qualifier) {
	var reason string
	switch r := r.(type) {
	case types.Named:
		reason = r.Name + " needs " + c.predicateText(r) + ", and a value without it reaches this part"
	case types.Where:
		reason = "a value that does not imply " + types.PredicateString(r.Predicate, nil) + " reaches this part"
	}
	err := &types.MismatchError{Left: c.u.Resolve(site.expected), Right: c.u.Resolve(site.actual), Path: at, Reason: reason}
	c.reportUnify(site.span, site.role, err.Error(), site.expected, site.actual, err)
}

// describeEnd names the constants a path starts from.
func (c *Checker) describeEnd(end types.QEnd) string {
	if len(end.Members) == 0 {
		return "a value with no refinement"
	}
	names := make([]string, len(end.Members))
	for i, member := range end.Members {
		switch m := member.(type) {
		case types.Named:
			names[i] = m.Name
		default:
			names[i] = "an inline refinement"
		}
	}
	return "a value of " + strings.Join(names, " and ")
}

// typeHolding prints whichever type of a site names the refinement, so a message about a
// part of a value shows the part's refinement and not the base the solver left.
func (c *Checker) typeHolding(name string, site *flowSite) string {
	for _, t := range []types.Type{site.actual, site.expected} {
		if printed := types.Print(c.u.Resolve(t)); strings.Contains(printed, name) {
			return printed
		}
	}
	return types.Print(c.u.Resolve(site.expected))
}
