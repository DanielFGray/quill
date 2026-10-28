package gen

// This file makes the programs of oracle O3: a valid program with one edit that
// breaks one typing rule, which the checker must therefore reject. An operator
// applies only where the tree proves the edit ill-typed, and Mutate keeps a mutant
// only when this package's own Validate rejects it. A mutant the checker accepts is
// then a finding about the checker, not about the mutation.

// Operator is one kind of edit and the rule it breaks.
type Operator struct {
	Name string
	// Rule is the typing rule the edit breaks, in the words of the language's rules.
	Rule string
	edit func(sites []site, p *Program, src *Source) *Expr
}

// Operators lists every operator in report order.
var Operators = []Operator{
	{"wrong-type", "a value of another type where the position fixes the type", wrongType},
	{"drop-arm", "a match must be exhaustive (design.md#exhaustiveness)", dropArm},
	{"missing-field", "a field read names a field of the record type", missingField},
	{"arity", "a call passes one argument for each parameter", arity},
	{"dead-handler", "S5: a handler arm is for a tag the guarded effect can raise", deadHandler},
	{"escaping-error", "an effect that fails with Boom where the declared error row is never", escapingError},
	{"unbound-name", "a name is used only inside its scope", unboundName},
}

// Status says what Mutate did.
type Status int

const (
	// Made means the mutant is ill-typed by Validate's own judgement.
	Made Status = iota
	// NoSite means the program has no place the operator applies.
	NoSite
	// Discarded means the edit was made and Validate accepted the result, so the
	// operator's claim that it is ill-typed is unproved.
	Discarded
)

// Mutant is a program edited by one operator.
type Mutant struct {
	Operator Operator
	Program  *Program
	// Site is the node the edit made or changed; it is a node of Program.
	Site *Expr
}

// Mutate applies op to a copy of p at a site chosen by src.
func Mutate(p *Program, op Operator, src *Source) (*Mutant, Status) {
	clone := p.Clone()
	tieOpenNames(clone)
	site := op.edit(collectSites(clone), clone, src)
	if site == nil {
		return nil, NoSite
	}
	if clone.Validate() == nil {
		return nil, Discarded
	}
	return &Mutant{Operator: op, Program: clone, Site: site}, Made
}

// site is a place in a program where an operator may edit.
type site struct {
	slot **Expr
	// escapes: an error raised here reaches an effect declared to fail with none.
	escapes bool
	// scope lists the local names bound at this position.
	scope []string
}

func (s site) node() *Expr { return *s.slot }

// fixed reports whether the language fixes the type at this position, so that a
// value of another type there makes the program ill-typed.
func (s site) fixed() bool { return !s.node().Want.Chosen }

// collectSites lists every node of p with the context its position gives.
func collectSites(p *Program) []site {
	w := &siteWalker{}
	for _, f := range p.Funcs {
		names := make([]string, len(f.Params))
		for i, param := range f.Params {
			names[i] = param.Name
		}
		w.visit(&f.Body, neverFails(f.Result), names)
	}
	var entries []string
	for _, e := range p.Entries {
		w.visit(&e.Body, neverFails(e.Type), nil)
		entries = append(entries, e.Name)
	}
	for i := range p.Main {
		w.visit(&p.Main[i], true, entries)
	}
	return w.sites
}

func neverFails(t Type) bool { return t.Kind == KEff && t.Err == "" }

type siteWalker struct{ sites []site }

// visit records *slot and the nodes under it. escapes says whether an error raised at
// *slot reaches a declared error row of none; each case below says which kids inherit
// it. Whether the language fixes a position's type is not computed here: it is the
// Chosen flag the generator left on the node's obligation.
func (w *siteWalker) visit(slot **Expr, escapes bool, scope []string) {
	e := *slot
	w.sites = append(w.sites, site{slot, escapes, scope})
	switch e.Tag {
	case NIf, NMatchBool:
		w.visit(&e.Kids[0], false, scope)
		w.visit(&e.Kids[1], escapes, scope)
		w.visit(&e.Kids[2], escapes, scope)
	case NMatch:
		w.visit(&e.Kids[0], false, scope)
		for i := range e.Arms {
			w.visit(&e.Arms[i].Body, escapes, with(scope, e.Arms[i].Vars...))
		}
	case NLet:
		w.visit(&e.Kids[0], false, scope)
		w.visit(&e.Kids[1], escapes, with(scope, e.Bind))
	case NDo:
		for i := range e.Steps {
			w.visit(&e.Steps[i].Expr, escapes, scope)
			if e.Steps[i].Bind != "" {
				scope = with(scope, e.Steps[i].Bind)
			}
		}
	case NCatch:
		// The handler stops an error from the guarded effect, so only the handler's
		// own errors escape.
		w.visit(&e.Kids[0], false, scope)
		w.visit(&e.Kids[1], escapes, with(scope, e.Bind))
	default:
		for i := range e.Kids {
			w.visit(&e.Kids[i], false, scope)
		}
	}
}

func with(scope []string, names ...string) []string {
	return append(append([]string(nil), scope...), names...)
}

// choose picks one of the nodes by src; nil when there are none.
func choose(src *Source, nodes []site) *site {
	if len(nodes) == 0 {
		return nil
	}
	return &nodes[src.Pick(len(nodes))]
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
	s := choose(src, where(sites, func(s site) bool {
		k := s.node().Want.Kind
		return s.fixed() && k != KEff && k != KUnit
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

// dropArm removes one arm of a match over a data type.
func dropArm(sites []site, p *Program, src *Source) *Expr {
	s := choose(src, where(sites, func(s site) bool {
		return s.node().Tag == NMatch && len(s.node().Arms) > 1
	}))
	if s == nil {
		return nil
	}
	m := s.node()
	i := src.Pick(len(m.Arms))
	m.Arms = append(append([]Arm(nil), m.Arms[:i]...), m.Arms[i+1:]...)
	return m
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

// arity gives a call one argument too few, or one too many when it has only one.
func arity(sites []site, p *Program, src *Source) *Expr {
	s := choose(src, where(sites, func(s site) bool {
		return s.node().Tag == NCall || s.node().Tag == NOut
	}))
	if s == nil {
		return nil
	}
	call := s.node()
	if len(call.Kids) > 1 {
		call.Kids = call.Kids[:len(call.Kids)-1]
	} else {
		call.Kids = append(call.Kids[:len(call.Kids):len(call.Kids)], mk(NIntLit, IntT()))
	}
	return call
}

// deadHandler guards ok(x), which cannot raise, with a handler for Boom. The guarded
// node keeps the type the handler's position asks for, so only the S5 rule is broken.
func deadHandler(sites []site, p *Program, src *Source) *Expr {
	s := choose(src, where(sites, func(s site) bool {
		c := s.node()
		return c.Tag == NCatch && inhabitant(p, *c.Kids[0].Type.Elem) != nil
	}))
	if s == nil {
		return nil
	}
	c := s.node()
	guarded := c.Kids[0]
	dead := mk(NOk, guarded.Type, inhabitant(p, *guarded.Type.Elem))
	dead.Want = guarded.Want
	c.Kids[0] = dead
	return c
}

// escapingError replaces an effect that must not fail by one that fails with Boom.
func escapingError(sites []site, p *Program, src *Source) *Expr {
	s := choose(src, where(sites, func(s site) bool {
		return s.escapes && neverFails(s.node().Want)
	}))
	if s == nil {
		return nil
	}
	want := s.node().Want
	message := mk(NStrLit, StrT())
	fail := mk(NFail, EffT(ErrTag, *want.Elem), message).named(ErrTag)
	fail.Want = want
	*s.slot = fail
	return fail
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
	chosen := picks[src.Pick(len(picks))]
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
	for _, root := range p.Roots() {
		root.Walk(func(e *Expr) {
			add(e.Bind)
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
	names := map[string]bool{"out": true, ErrTag: true}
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
	case NBin, NCatch:
		return e.Kids
	case NMatch:
		var bodies []*Expr
		for _, a := range e.Arms {
			bodies = append(bodies, a.Body)
		}
		return bodies
	}
	return nil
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
		return fixesSuccessType(e.Kids[0]) || fixesSuccessType(e.Kids[1])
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
