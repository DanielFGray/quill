package gen

import "slices"

// This file makes the programs of oracle O3: a valid program with one edit that
// breaks one rule, which the checker must therefore reject. An operator applies only
// where the generator's own judgement shows the edit breaks the rule, and Mutate keeps
// a mutant only when that judgement holds. For a typing rule the judgement is this
// package's Validate rejecting the mutant. For a lemma operator (mutate_lemma.go) it is
// the reference evaluator finding a counterexample to the lemma. A mutant the checker
// accepts is then a finding about the checker, not about the mutation.

// Operator is one kind of edit and the rule it breaks.
type Operator struct {
	Name string
	// Rule is the rule the edit breaks, in the words of the language's rules.
	Rule string
	edit func(sites []site, p *Program, src *Source) *Expr
	// breaks is the operator's judgement of its edit.
	breaks Judgement
}

// Judgement says whether the mutated program p, edited at site, is shown to break the
// operator's rule, and names the lemma the edit made false when the rule is about lemmas.
type Judgement func(p *Program, site *Expr) (lemma string, broken bool)

// illTyped is the judgement of a typing rule: this package's Validate rejects the program.
func illTyped(p *Program, _ *Expr) (string, bool) { return "", p.Validate() != nil }

// Operators lists every operator in report order.
var Operators = []Operator{
	{Name: "wrong-type", Rule: "a value of another type where the position fixes the type", edit: wrongType, breaks: illTyped},
	{Name: "wrong-lambda-body", Rule: "a lambda's body has the result type its function type states", edit: wrongLambdaBody, breaks: illTyped},
	{Name: "wrong-param-use", Rule: "a use of a lambda parameter has the type of the parameter", edit: wrongParamUse, breaks: illTyped},
	{Name: "drop-arm", Rule: "a match is exhaustive, and an Effect match leaves the tags it does not handle in its row (design.md#exhaustiveness)", edit: dropArm, breaks: illTyped},
	{Name: "missing-field", Rule: "a field read names a field of the record type", edit: missingField, breaks: illTyped},
	{Name: "arity", Rule: "a call, or an application of a function value, passes one argument for each parameter, and a lambda takes the parameters its type lists", edit: arity, breaks: illTyped},
	{Name: "dead-handler", Rule: "S5: a handler arm is for a tag the guarded effect can raise", edit: deadHandler, breaks: illTyped},
	{Name: "escaping-error", Rule: "an effect fails only with the tags of the declared error row", edit: escapingError, breaks: illTyped},
	{Name: "narrow-row", Rule: "a declared error row lists every tag its body raises", edit: narrowRow, breaks: illTyped},
	{Name: "missing-requirement", Rule: "a declared requirement row names every service its body uses", edit: missingRequirement, breaks: illTyped},
	{Name: "unbound-name", Rule: "a name is used only inside its scope", edit: unboundName, breaks: illTyped},
	{Name: "false-claim", Rule: "a lemma's claim holds for every argument its requires admits (design.md#lemmas)", edit: falseClaim, breaks: refutedBy},
	{Name: "drop-requires", Rule: "a lemma's claim holds for every argument its requires admits (design.md#lemmas)", edit: dropRequires, breaks: refutedBy},
	{Name: "weaken-guard", Rule: "a call meets the demands of a guarded function from the facts in scope; a strict comparison in a narrowing condition gives a strict fact (design.md#narrowing)", edit: weakenGuard, breaks: illTyped},
	{Name: "widen-offset", Rule: "a call meets the demands of a guarded function from the facts in scope; an offset in a narrowing condition is the one that gives the demand (design.md#narrowing)", edit: widenOffset, breaks: illTyped},
	{Name: "drop-conjunct", Rule: "a call meets the demands of a guarded function from the facts in scope; each conjunct of a narrowing condition is a fact the demand may need (design.md#narrowing)", edit: dropConjunct, breaks: illTyped},
	{Name: "drop-narrowing", Rule: "a call meets the demands of a guarded function from the facts in scope; outside its narrowing if it has only the facts of the enclosing scope (design.md#narrowing)", edit: dropNarrowing, breaks: illTyped},
	{Name: "strengthen-requires", Rule: "a call meets every demand of a guarded function's requires clause by the facts in scope (design.md#refinement-decider)", edit: strengthenRequires, breaks: illTyped},
}

// Status says what Mutate did.
type Status int

const (
	// Made means the operator's judgement shows the mutant breaks the operator's rule.
	Made Status = iota
	// NoSite means the program has no place the operator applies.
	NoSite
	// Discarded means the edit was made and the judgement did not show it breaks the rule,
	// so the operator's claim is unproved.
	Discarded
)

// Mutant is a program edited by one operator.
type Mutant struct {
	Operator Operator
	Program  *Program
	// Site is the node the edit made or changed; it is a node of Program.
	Site *Expr
	// At names the edit, so that MutateAt can make it again in a smaller program.
	At Target
	// Lemma is the lemma the judgement named, empty when the broken rule is not about a lemma.
	Lemma string
}

// Mutate applies op to a copy of p at a site chosen by src.
func Mutate(p *Program, op Operator, src *Source) (*Mutant, Status) {
	return mutate(p, op, src, nil)
}

// mutate is Mutate, or MutateAt when at is set.
func mutate(p *Program, op Operator, src *Source, at *Target) (*Mutant, Status) {
	clone := p.Clone()
	tieOpenNames(clone)
	src.made, src.replay = nil, nil
	if at != nil {
		node := resolve(clone, at.Path)
		if node == nil {
			return nil, NoSite
		}
		src.replay = &chosenTarget{Target: *at, node: node}
	}
	site := op.edit(collectSites(clone), clone, src)
	if site == nil {
		return nil, NoSite
	}
	lemma, broken := op.breaks(clone, site)
	if !broken {
		return nil, Discarded
	}
	made := Target{}
	if at != nil {
		made = *at
	} else {
		made = src.made.Target
		path, found := pathOf(clone, site)
		if !found {
			return nil, NoSite
		}
		made.Path = path
	}
	return &Mutant{Operator: op, Program: clone, Site: site, At: made, Lemma: lemma}, Made
}

// flow says where an error raised at a node goes. A declared error row is the only
// place the language fixes the tags an effect may fail with: a scrutinee's row is
// inferred, so a tag that leaves a match is ill-typed only against the row that
// finally receives it.
type flow struct {
	// escapes: an error raised here travels through tail positions to a declaration.
	escapes bool
	// allowed is that declaration's error row.
	allowed []string
	// caught lists the tags a handler on the way to the declaration handles, and
	// caughtAll says one of those handlers has a rest arm.
	caught    []string
	caughtAll bool
}

// leaks lists the tags that, raised at a node with this flow, reach the declaration
// outside its row.
func (f flow) leaks(tags []string) []string {
	if !f.escapes || f.caughtAll {
		return nil
	}
	return minusTags(minusTags(tags, f.allowed), f.caught)
}

// site is a place in a program where an operator may edit.
type site struct {
	slot **Expr
	flow
	// scope lists the local names bound at this position.
	scope []string
}

func (s site) node() *Expr { return *s.slot }

// fixed reports whether the language fixes the type at this position, so that a
// value of another type there makes the program ill-typed.
func (s site) fixed() bool { return !s.node().Want.Chosen }

// collectSites lists every node of p with the context its position gives. The
// bodies of service layers are not sites: they are pure values.
func collectSites(p *Program) []site {
	w := &siteWalker{}
	for _, f := range p.Funcs {
		names := make([]string, len(f.Params))
		for i, param := range f.Params {
			names[i] = param.Name
		}
		w.visit(&f.Body, declared(f.Result), names)
	}
	var entries []string
	for _, e := range p.Entries {
		w.visit(&e.Body, declared(e.Type), nil)
		entries = append(entries, e.Name)
	}
	for i := range p.Main {
		w.visit(&p.Main[i], flow{escapes: true}, entries)
	}
	return w.sites
}

// declared is the flow into the body of a declaration of type t.
func declared(t Type) flow {
	if t.Kind != KEff {
		return flow{}
	}
	return flow{escapes: true, allowed: t.Errs}
}

type siteWalker struct{ sites []site }

// visit records *slot and the nodes under it. fl says where an error raised at *slot
// goes; each case below says which kids inherit it. Whether the language fixes a
// position's type is not computed here: it is the Chosen flag the generator left on
// the node's obligation.
func (w *siteWalker) visit(slot **Expr, fl flow, scope []string) {
	e := *slot
	w.sites = append(w.sites, site{slot, fl, scope})
	switch e.Tag {
	case NIf, NMatchBool:
		w.visit(&e.Kids[0], flow{}, scope)
		w.visit(&e.Kids[1], fl, scope)
		w.visit(&e.Kids[2], fl, scope)
	case NMatch:
		w.visit(&e.Kids[0], flow{}, scope)
		for i := range e.Arms {
			w.visit(&e.Arms[i].Body, fl, with(scope, e.Arms[i].Vars...))
		}
	case NLet:
		w.visit(&e.Kids[0], flow{}, scope)
		w.visit(&e.Kids[1], fl, with(scope, e.Bind))
	case NLam:
		// The body is a value of its own, not a tail of the declaration. An error it
		// raises is not tracked as an escape: the checker takes the row a function-typed
		// parameter writes as a lower bound (see the findings README), so a body that
		// raises more is not an ill-typed mutant it rejects.
		w.visit(&e.Kids[0], flow{}, with(scope, e.Names...))
	case NDo:
		for i := range e.Steps {
			w.visit(&e.Steps[i].Expr, fl, scope)
			if e.Steps[i].Bind != "" {
				scope = with(scope, e.Steps[i].Bind)
			}
		}
	case NCatch:
		// The arms stop the tags they handle on their way out of the guarded effect;
		// the others and the arm bodies' own errors go on to the declaration.
		guarded := fl
		for _, a := range e.Arms {
			guarded.caught = append(slices.Clone(guarded.caught), a.Tags...)
			guarded.caughtAll = guarded.caughtAll || a.isRest()
		}
		w.visit(&e.Kids[0], guarded, scope)
		for i := range e.Arms {
			w.visit(&e.Arms[i].Body, fl, with(scope, e.Arms[i].Vars...))
		}
	default:
		for i := range e.Kids {
			w.visit(&e.Kids[i], flow{}, scope)
		}
	}
}

func with(scope []string, names ...string) []string {
	return append(append([]string(nil), scope...), names...)
}

// choose picks one of the nodes by src; nil when there are none.
func choose(src *Source, nodes []site) *site {
	chosen, ok := selectPick(src, nodes, site.node)
	if !ok {
		return nil
	}
	return &chosen
}

func where(sites []site, keep func(site) bool) []site {
	var out []site
	for _, s := range sites {
		if keep(s) {
			out = append(out, s)
		}
	}
	return out
}

// wrongType replaces a value by a literal of another type, at a position the
// language fixes. The replacement keeps the position's obligation in Want.
func wrongType(sites []site, p *Program, src *Source) *Expr {
	return replaceWithOtherType(sites, src, func(site) bool { return true })
}

// wrongLambdaBody replaces the body of a lambda by a value of another type, where the
// lambda's function type fixes the result.
func wrongLambdaBody(sites []site, p *Program, src *Source) *Expr {
	bodies := map[*Expr]bool{}
	for _, s := range sites {
		if s.node().Tag == NLam {
			bodies[s.node().Kids[0]] = true
		}
	}
	return replaceWithOtherType(sites, src, func(s site) bool { return bodies[s.node()] })
}

// wrongParamUse replaces a use of a lambda's parameter by a value of another type,
// where the position fixes the type.
func wrongParamUse(sites []site, p *Program, src *Source) *Expr {
	params := map[string]bool{}
	for _, s := range sites {
		if s.node().Tag == NLam {
			for _, name := range s.node().Names {
				params[name] = true
			}
		}
	}
	return replaceWithOtherType(sites, src, func(s site) bool { return s.node().Tag == NVar && params[s.node().Name] })
}

// replaceWithOtherType replaces a node that keep accepts by a literal of another
// type, at a position the language fixes. The replacement keeps the position's
// obligation in Want.
func replaceWithOtherType(sites []site, src *Source, keep func(site) bool) *Expr {
	s := choose(src, where(sites, func(s site) bool {
		k := s.node().Want.Kind
		return s.fixed() && k != KEff && k != KUnit && keep(s)
	}))
	if s == nil {
		return nil
	}
	want := s.node().Want
	var others []Type
	for _, t := range []Type{IntT(), BoolT(), StrT()} {
		if !Equal(t, want) {
			others = append(others, t)
		}
	}
	t := others[src.Pick(len(others))]
	tag := map[Kind]Tag{KInt: NIntLit, KBool: NBoolLit, KStr: NStrLit}[t.Kind]
	wrong := mk(tag, t)
	wrong.Want = want
	*s.slot = wrong
	return wrong
}

// dropArm removes one arm of a match over a data type, or one arm of an Effect match
// when the tag it leaves unhandled then reaches a declared row that lacks it.
func dropArm(sites []site, p *Program, src *Source) *Expr {
	type pick struct {
		site site
		arm  int
	}
	var picks []pick
	for _, s := range sites {
		m := s.node()
		if len(m.Arms) < 2 {
			continue
		}
		switch m.Tag {
		case NMatch:
			for i := range m.Arms {
				picks = append(picks, pick{s, i})
			}
		case NCatch:
			for i := range m.Arms {
				if len(s.leaks(unhandledWithout(p, m, i))) > 0 {
					picks = append(picks, pick{s, i})
				}
			}
		}
	}
	if len(picks) == 0 {
		return nil
	}
	chosen, ok := selectPick(src, picks, func(p pick) *Expr { return p.site.node() })
	if !ok {
		return nil
	}
	m := chosen.site.node()
	m.Arms = slices.Delete(slices.Clone(m.Arms), chosen.arm, chosen.arm+1)
	return m
}

// unhandledWithout lists the tags the guarded effect of the catch c raises that no
// arm handles once arm i is gone.
func unhandledWithout(p *Program, c *Expr, i int) []string {
	left := p.rowOf(c.Kids[0]).Errs
	for j, a := range c.Arms {
		if j == i {
			continue
		}
		if a.isRest() {
			return nil
		}
		left = minusTags(left, a.Tags)
	}
	return left
}

// missingField reads a field the record type does not have.
func missingField(sites []site, p *Program, src *Source) *Expr {
	s := choose(src, where(sites, func(s site) bool { return s.node().Tag == NField }))
	if s == nil {
		return nil
	}
	s.node().Name = "zz"
	return s.node()
}

// arity gives a call, or an application of a function value, one argument too few, or
// one too many when it has only one. It gives a lambda a parameter its function type
// does not list: the new parameter is unused, so the edit breaks the arity rule and no
// other.
func arity(sites []site, p *Program, src *Source) *Expr {
	s := choose(src, where(sites, func(s site) bool {
		switch s.node().Tag {
		case NCall, NOut, NSvc, NApply, NLam:
			return true
		}
		return false
	}))
	if s == nil {
		return nil
	}
	call := s.node()
	if call.Tag == NLam {
		call.Names = append(call.Names[:len(call.Names):len(call.Names)], "zz")
		return call
	}
	// An application keeps its function value first; the arguments follow it.
	first := 0
	if call.Tag == NApply {
		first = 1
	}
	if len(call.Kids) > first+1 {
		call.Kids = call.Kids[:len(call.Kids)-1]
	} else {
		call.Kids = append(call.Kids[:len(call.Kids):len(call.Kids)], mk(NIntLit, IntT()))
	}
	return call
}

// deadHandler gives a catch a handler no run reaches, which S5 rejects. Either the
// guarded effect becomes ok(x), which raises nothing, or the catch gains an arm for
// a declared tag the guarded effect cannot raise. The guarded node keeps the type the
// handler's position asks for, so only the S5 rule is broken.
func deadHandler(sites []site, p *Program, src *Source) *Expr {
	type pick struct {
		site site
		tag  string // "" for the variant that guards ok(x)
	}
	var picks []pick
	for _, s := range sites {
		c := s.node()
		if c.Tag != NCatch {
			continue
		}
		if inhabitant(p, *c.Kids[0].Type.Elem) != nil {
			picks = append(picks, pick{s, ""})
			if inhabitant(p, c.Want) != nil {
				for _, tag := range minusTags(p.Tags, p.rowOf(c.Kids[0]).Errs) {
					picks = append(picks, pick{s, tag})
				}
			}
		}
	}
	if len(picks) == 0 {
		return nil
	}
	chosen, ok := selectPick(src, picks, func(p pick) *Expr { return p.site.node() })
	if !ok {
		return nil
	}
	c := chosen.site.node()
	if chosen.tag == "" {
		guarded := c.Kids[0]
		dead := mk(NOk, guarded.Type, inhabitant(p, *guarded.Type.Elem))
		dead.Want = guarded.Want
		c.Kids[0] = dead
		return c
	}
	arm := tagArm([]string{chosen.tag}, "dead", inhabitant(p, c.Want))
	arm.Body.Want = c.Want
	at := len(c.Arms)
	if c.Arms[at-1].isRest() {
		at--
	}
	c.Arms = slices.Insert(slices.Clone(c.Arms), at, arm)
	return c
}

// escapingError replaces an effect by one that fails with a tag the declared row
// lacks and no handler on the way stops.
func escapingError(sites []site, p *Program, src *Source) *Expr {
	type pick struct {
		site site
		tag  string
	}
	var picks []pick
	for _, s := range sites {
		if s.node().Want.Kind != KEff {
			continue
		}
		for _, tag := range s.leaks(p.Tags) {
			picks = append(picks, pick{s, tag})
		}
	}
	if len(picks) == 0 {
		return nil
	}
	chosen, ok := selectPick(src, picks, func(p pick) *Expr { return p.site.node() })
	if !ok {
		return nil
	}
	want := chosen.site.node().Want
	message := mk(NStrLit, StrT())
	fail := mk(NFail, want, message).named(chosen.tag)
	*chosen.site.slot = fail
	return fail
}

// narrowRow takes from a declared error row a tag that the body raises.
func narrowRow(sites []site, p *Program, src *Source) *Expr {
	return narrowDeclared(p, src, func(used row) []string { return used.Errs }, func(t Type, tag string) Type {
		t.Errs = minusTags(t.Errs, []string{tag})
		return t
	})
}

// missingRequirement takes from a declared requirement row a service that the body
// uses.
func missingRequirement(sites []site, p *Program, src *Source) *Expr {
	return narrowDeclared(p, src, func(used row) []string { return used.Reqs }, func(t Type, name string) Type {
		t.Reqs = minusTags(t.Reqs, []string{name})
		return t
	})
}

// narrowDeclared removes one name from the row a declaration states, where the body
// uses the name. The body's nodes that had the declared type take the narrowed type,
// so the edit breaks the row rule and no other.
func narrowDeclared(p *Program, src *Source, names func(row) []string, narrow func(Type, string) Type) *Expr {
	type pick struct {
		result *Type
		body   *Expr
		name   string
	}
	var picks []pick
	add := func(result *Type, body *Expr) {
		if result.Kind != KEff {
			return
		}
		for _, name := range names(p.rowOf(body)) {
			picks = append(picks, pick{result, body, name})
		}
	}
	for _, f := range p.Funcs {
		add(&f.Result, f.Body)
	}
	for _, e := range p.Entries {
		add(&e.Type, e.Body)
	}
	if len(picks) == 0 {
		return nil
	}
	chosen, ok := selectPick(src, picks, func(p pick) *Expr { return p.body })
	if !ok {
		return nil
	}
	was := *chosen.result
	*chosen.result = narrow(was, chosen.name)
	chosen.body.retype(was, *chosen.result)
	return chosen.body
}

// unboundName replaces a node by a local name that is bound elsewhere in the
// program but not at this position.
func unboundName(sites []site, p *Program, src *Source) *Expr {
	bound := boundNames(p)
	reserved := topLevelNames(p)
	type pick struct {
		site site
		name string
	}
	var picks []pick
	for _, s := range sites {
		for _, name := range bound {
			if !reserved[name] && !contains(s.scope, name) {
				picks = append(picks, pick{s, name})
			}
		}
	}
	if len(picks) == 0 {
		return nil
	}
	chosen, ok := selectPick(src, picks, func(p pick) *Expr { return p.site.node() })
	if !ok {
		return nil
	}
	want := chosen.site.node().Want
	use := mk(NVar, want).named(chosen.name)
	*chosen.site.slot = use
	return use
}

// boundNames lists every local name a binder in p introduces, once each.
func boundNames(p *Program) []string {
	seen := map[string]bool{}
	var names []string
	add := func(name string) {
		if name != "" && !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	for _, f := range p.Funcs {
		for _, param := range f.Params {
			add(param.Name)
		}
	}
	for _, s := range p.Services {
		for _, m := range s.Members {
			for _, param := range m.Params {
				add(param.Name)
			}
		}
	}
	for _, root := range p.Roots() {
		root.Walk(func(e *Expr) {
			if e.Tag == NLet {
				add(e.Bind)
			}
			if e.Tag == NLam {
				for _, name := range e.Names {
					add(name)
				}
			}
			for _, a := range e.Arms {
				for _, v := range a.Vars {
					add(v)
				}
			}
			for _, s := range e.Steps {
				add(s.Bind)
			}
		})
	}
	return names
}

// topLevelNames holds the names visible everywhere: a use of one is in scope.
func topLevelNames(p *Program) map[string]bool {
	names := map[string]bool{"out": true}
	for _, tag := range p.Tags {
		names[tag] = true
	}
	for _, s := range p.Services {
		names[s.Name] = true
		names[defaultLayer(s)] = true
		names[providedLayer(s)] = true
	}
	for _, d := range p.Datas {
		names[d.Name] = true
		for _, c := range d.Ctors {
			names[c.Name] = true
		}
	}
	for _, f := range p.Funcs {
		names[f.Name] = true
	}
	for _, e := range p.Entries {
		names[e.Name] = true
	}
	return names
}

func contains(names []string, name string) bool {
	for _, n := range names {
		if n == name {
			return true
		}
	}
	return false
}

// tieOpenNames marks as chosen every node whose type the language ties to a use of a
// name with an open success type. A name bound to err(...), by `<-` or through a let,
// has the type its uses give it, so a use agrees with any type, and so does every
// position the language makes agree with that use: the branches of one if or match,
// the operands of one operator, a handler and the effect it guards. Other positions
// stay as the generator left them.
func tieOpenNames(p *Program) {
	open := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for _, root := range p.Roots() {
			root.Walk(func(e *Expr) {
				for _, s := range e.Steps {
					if s.Bind != "" && !open[s.Bind] && !fixesSuccessType(s.Expr) {
						open[s.Bind], changed = true, true
					}
				}
				if e.Tag == NLet && !open[e.Bind] && opensType(e.Kids[0], open) {
					open[e.Bind], changed = true, true
				}
			})
		}
	}
	if len(open) == 0 {
		return
	}
	for _, root := range p.Roots() {
		root.Walk(func(e *Expr) {
			members := agreeing(e)
			for _, m := range members {
				if opensType(m, open) {
					for _, tied := range members {
						tied.Walk(func(x *Expr) { x.Want = chosen(x.Want) })
					}
					return
				}
			}
		})
	}
}

// agreeing lists the operands of e whose types the language requires to agree.
func agreeing(e *Expr) []*Expr {
	switch e.Tag {
	case NIf, NMatchBool:
		return e.Kids[1:]
	case NBin:
		return e.Kids
	case NMatch:
		return armBodies(e)
	case NCatch:
		return append([]*Expr{e.Kids[0]}, armBodies(e)...)
	}
	return nil
}

func armBodies(e *Expr) []*Expr {
	bodies := make([]*Expr, len(e.Arms))
	for i, a := range e.Arms {
		bodies[i] = a.Body
	}
	return bodies
}

// opensType reports whether the type of e is, or contains, the type of an open name.
func opensType(e *Expr, open map[string]bool) bool {
	switch e.Tag {
	case NVar:
		return open[e.Name]
	case NLet:
		return opensType(e.Kids[1], open)
	case NDo:
		return opensType(e.Steps[len(e.Steps)-1].Expr, open)
	case NIf, NMatchBool:
		return opensType(e.Kids[1], open) || opensType(e.Kids[2], open)
	case NCatch, NRec, NCtor, NField, NOk:
		for _, k := range e.Kids {
			if opensType(k, open) {
				return true
			}
		}
		fallthrough
	case NMatch:
		for _, a := range e.Arms {
			if opensType(a.Body, open) {
				return true
			}
		}
	}
	return false
}

// fixesSuccessType reports whether the success type of the effect e follows from e
// itself. err(...) alone does not; a conditional, match or handler does when some
// part does, because the parts must agree.
func fixesSuccessType(e *Expr) bool {
	switch e.Tag {
	case NFail:
		return false
	case NIf, NMatchBool:
		return fixesSuccessType(e.Kids[1]) || fixesSuccessType(e.Kids[2])
	case NLet:
		return fixesSuccessType(e.Kids[1])
	case NCatch:
		if fixesSuccessType(e.Kids[0]) {
			return true
		}
		fallthrough
	case NMatch:
		for _, a := range e.Arms {
			if fixesSuccessType(a.Body) {
				return true
			}
		}
		return false
	case NDo:
		return fixesSuccessType(e.Steps[len(e.Steps)-1].Expr)
	}
	return true
}
