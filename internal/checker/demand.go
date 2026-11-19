package checker

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

// valueText names the value a diagnostic is about: the expression's source
// text when it is a name or a literal, else "this value". The check argument is
// the same text, or "n" when the value has no text to reuse.
func (c *Checker) valueText(value syntax.Expr) (naming, check string) {
	if value != nil {
		switch v := value.(type) {
		case *syntax.Name:
			return v.Text, v.Text
		case *syntax.Literal:
			if text := c.sourceSlice(v.Info().Span); text != "" {
				return text, text
			}
			return v.Value, v.Value
		}
		// A term (arithmetic, a member read, a call: what a predicate can hold) short
		// enough to read inside a sentence is named by its own text, so the advice is a
		// call the reader can paste. A branch or a block reads better as "this value".
		if _, term := syntax.PredicateFromExpr(value); term {
			if text := c.sourceSlice(value.Info().Span); text != "" && len(text) <= maxNamedValueText && !strings.ContainsRune(text, '\n') {
				return text, text
			}
		}
	}
	return "this value", "n"
}

// maxNamedValueText is the longest expression a diagnostic quotes in place of "this value".
const maxNamedValueText = 40

// declaredAt names where a predicate is declared when that is another module. A
// demand that fails at a call reports at the call, so this is how the reader
// finds the requires that asked for it. A predicate of this module, a predicate
// of an embedded source, or one the checker built, names nothing.
func (c *Checker) declaredAt(pred types.PredicateExpr) string {
	start := pred.Source().Start
	if start.File == "" || normalizePath(start.File) == c.file || syntax.BuiltinFile(start.File) {
		return ""
	}
	return fmt.Sprintf(" (declared at %s:%d:%d)", start.File, start.Line, start.Column)
}

// sourceSlice reads one span back out of the file being checked. Spans outside
// the source read as empty, so a diagnostic never slices out of range. A span
// read from another module (an imported signature's predicate) has offsets into
// that module's source, so it reads as empty here too.
func (c *Checker) sourceSlice(span syntax.Span) string {
	if normalizePath(span.Start.File) != c.file {
		return ""
	}
	start, end := span.Start.Offset, span.End.Offset
	if start < 0 || end < start || end > len(c.source) {
		return ""
	}
	return c.source[start:end]
}

// registerRefinement records a refined type this module declares. The text is read
// from this module's source here, because a span read later by an importer indexes
// the declaring module's source, not its own.
func (c *Checker) registerRefinement(name string, info refinementInfo) {
	info.module = c.file
	info.text = c.sourceSlice(info.predicate.Info().Span)
	c.define(name).refinement = new(info)
	c.declaredRefinements[FactKey{c.file, name}] = info
}

// predicateText prints a named refined type's predicate as its declaring module wrote
// it. The type may be one this module never imports by name, reached through a field
// of an imported type, so it is found by module and name.
func (c *Checker) predicateText(r types.Named) string {
	return c.declaredRefinements[FactKey{r.Module, r.Name}].text
}

// refinementMessage names the refined type, its predicate and the check escape:
// `70000 is int, and Port needs p >= 0 and p < 65536. Check it:
// Port.check(70000) returns Option<Port>.`
func (c *Checker) refinementMessage(r types.Named, actual types.Type, value syntax.Expr) string {
	naming, check := c.valueText(value)
	predicate := c.predicateText(r)
	refused := ""
	if info, ok := c.declaredRefinements[FactKey{r.Module, r.Name}]; ok && value != nil {
		if call := c.refusedCall(substituteName(info.predicate, info.binder, value)); call != "" {
			refused = " " + call + " is false."
		}
	}
	return naming + " is " + types.Print(actual) + ", and " + r.Name + " needs " + predicate + "." + refused + " Check it: " + r.Name + ".check(" + check + ") returns Option<" + r.Name + ">."
}

// demandSite is where a `requires` demand applies: the span a diagnostic points at, the
// callee's name, the arguments the demand's parameter names stand for, and what selects
// a protocol fact's implementation (the callee's parameter types and constraints). A call
// and a binary operator both describe themselves this way, so one path discharges both.
type demandSite struct {
	Span        syntax.Span
	Callee      string
	Arguments   []syntax.Expr
	Parameters  []types.Type
	Constraints []types.Predicate
	// Note is appended to a diagnostic of this demand: why the demand stays here.
	Note string
}

// dischargePrecondition checks a function's `requires` demand at a call site
// (design.md#preconditions). It expands the protocol facts the selected implementations
// define, substitutes the site's arguments for the precondition's parameter names and
// asks the decider and the implication steps, using the binding identities the checker
// recorded rather than name text.
func (c *Checker) dischargePrecondition(site demandSite, precondition *types.Precondition, local map[string]localBinding) {
	open := c.expandDemand(site, precondition)
	for _, problem := range open.problems {
		c.report(site.Span, "call", site.Callee+": "+problem, nil, nil)
	}
	demandPredicate, conjuncts, unproven, args := open.expanded, open.conjuncts, open.unproven, open.args
	if len(unproven) == 0 {
		return
	}
	// Only the unproven conjuncts reach the checks below, so the atom the
	// bound-untested and near-fact checks read is the one that failed.
	unprovenDemand := conjoinPredicates(unproven)
	predicate := predicateToSyntax(unprovenDemand, args)
	replace := make(map[string]string, len(precondition.Params))
	for i, name := range precondition.Params {
		if i < len(site.Arguments) {
			replace[name] = c.argumentText(site.Arguments[i])
		}
	}
	demand := types.PredicateString(unprovenDemand, replace)
	partial := len(unproven) < len(conjuncts)
	// With nothing proven, the demand is printed as the callee states it, so an alias
	// keeps its name.
	subject := site.Callee + " requires " + types.PredicateString(demandPredicate, replace)
	if partial {
		// The whole demand stays in the text so the reader sees what the callee asks
		// for; the clause names the conjuncts that are not proven.
		subject = site.Callee + " requires " + types.PredicateString(demandPredicate, replace) +
			", of which " + demand + " " + notKnownVerb(len(unproven)) + " not known here"
	}
	subject += c.declaredAt(precondition.Predicate)
	if ok := c.boundButUntested(predicate, local); ok != "" {
		c.report(site.Span, "call", subject+". "+ok+" is true only if it holds, but nothing here tests "+ok+". Use if "+ok+" then ...", nil, nil)
		return
	}
	if near, found := c.nearFact(predicate); found {
		c.report(site.Span, "call", subject+". "+c.nearFactMessage(near, predicate), nil, nil)
		return
	}
	if partial {
		c.report(site.Span, "call", subject+site.Note, nil, nil)
		return
	}
	c.report(site.Span, "call", subject+", which is not known here"+site.Note, nil, nil)
}

// expandedDemand is a demand with its protocol facts expanded under the site's selected
// implementations: the conjuncts of the expansion, those the facts in hand do not prove,
// the site's arguments by parameter name, and the problems the expansion found. A demand
// that expands to `true` has no conjuncts.
type expandedDemand struct {
	expanded            types.PredicateExpr
	conjuncts, unproven []types.PredicateExpr
	holds               []bool // holds[i]: conjuncts[i] is proven
	args                map[string]syntax.Expr
	problems            []string
}

func (c *Checker) expandDemand(site demandSite, precondition *types.Precondition) expandedDemand {
	d := expandedDemand{args: make(map[string]syntax.Expr, len(precondition.Params))}
	for i, name := range precondition.Params {
		if i < len(site.Arguments) {
			d.args[name] = site.Arguments[i]
		}
	}
	d.expanded, d.problems = c.expandProtocolFacts(precondition.Predicate, factScopeOf(precondition.Params, site.Parameters, site.Constraints))
	if d.expanded = simplifyTrue(d.expanded); d.expanded == nil {
		return d
	}
	d.conjuncts = c.demandConjuncts(d.expanded, map[FactKey]bool{})
	for _, conjunct := range d.conjuncts {
		holds := c.demandHolds(predicateToSyntax(conjunct, d.args))
		d.holds = append(d.holds, holds)
		if !holds {
			d.unproven = append(d.unproven, conjunct)
		}
	}
	return d
}

// demandHolds reports whether one conjunct of a requires demand is already
// proven at the call: the facts in hand entail it, or the decider decides it.
func (c *Checker) demandHolds(conjunct syntax.Expr) bool {
	conjunct = c.foldClosedCalls(c.assumeAsValue(conjunct))
	if c.entails(conjunct, c.factsFor(conjunct)) {
		return true
	}
	return decider.DecidePredicateEnv(conjunct, c.state.bounds, c.bindings) == decider.True
}

// predicateConjuncts splits a demand at its top-level `and`s, so each conjunct
// is proven or reported on its own. A demand with no `and` is its own only conjunct.
func predicateConjuncts(pred types.PredicateExpr) []types.PredicateExpr {
	if b, ok := pred.(types.PredBinary); ok && b.Op == "and" {
		return append(predicateConjuncts(b.Left), predicateConjuncts(b.Right)...)
	}
	return []types.PredicateExpr{pred}
}

// demandConjuncts is predicateConjuncts that also splits through a predicate alias whose
// body is a conjunction, so a call that meets one part of `alias go(p) = A(p) and B(p)` is
// told which part it lacks. An alias whose body is one conjunct stays whole, keeping its
// name in the diagnostic. seen stops a recursive alias at the revisit.
func (c *Checker) demandConjuncts(pred types.PredicateExpr, seen map[FactKey]bool) []types.PredicateExpr {
	var out []types.PredicateExpr
	for _, conjunct := range predicateConjuncts(pred) {
		if body, key, ok := c.conjunctionAliasBody(conjunct); ok && !seen[key] {
			seen[key] = true
			out = append(out, c.demandConjuncts(body, seen)...)
			delete(seen, key)
			continue
		}
		out = append(out, conjunct)
	}
	return out
}

// conjunctionAliasBody reads pred as a call of a predicate alias whose body has more than
// one conjunct, and gives that body with the call's arguments in place of the parameters.
func (c *Checker) conjunctionAliasBody(pred types.PredicateExpr) (types.PredicateExpr, FactKey, bool) {
	call, ok := pred.(types.PredCall)
	if !ok {
		return nil, FactKey{}, false
	}
	name, ok := call.Function.(types.PredName)
	if !ok {
		return nil, FactKey{}, false
	}
	info, ok := c.aliasFor(name.Name, name.Module)
	if !ok || !info.fitsPredicates(call.Arguments) || len(predicateConjuncts(info.body)) < 2 {
		return nil, FactKey{}, false
	}
	replacements := make(map[string]types.PredicateExpr, len(info.params))
	for i, param := range info.params {
		replacements[param] = call.Arguments[i]
	}
	return substitutePredicate(info.body, replacements), FactKey{name.Module, name.Name}, true
}

// syntaxConjuncts splits a fact at its top-level `and`s, left to right. A fact
// with no `and` is its own only conjunct; each caller handles `not` and `or` itself.
func syntaxConjuncts(fact syntax.Expr) []syntax.Expr {
	if conjunction, ok := fact.(*syntax.Binary); ok && conjunction.Operator == syntax.And {
		return append(syntaxConjuncts(conjunction.Left), syntaxConjuncts(conjunction.Right)...)
	}
	return []syntax.Expr{fact}
}

// conjoinPredicates joins conjuncts back into one `and` demand, left to right.
// A single conjunct is returned as it is, so a one-atom demand keeps its text.
func conjoinPredicates(parts []types.PredicateExpr) types.PredicateExpr {
	joined := parts[0]
	for _, part := range parts[1:] {
		joined = types.PredBinary{Op: "and", Left: joined, Right: part}
	}
	return joined
}

// notKnownVerb agrees "is" or "are" with the count of unproven conjuncts.
func notKnownVerb(count int) string {
	if count == 1 {
		return "is"
	}
	return "are"
}

// nearFact finds a known result fact that names the same predicate as the demand
// but for different arguments: the fact in hand a check's result declares, for
// values the demand does not name (design.md#implication). It returns the fact and whether one
// exists. A direct check atom is not a near fact: its mismatch is the ordinary
// "not known here" (a shadowed argument is not the same binding, not a different
// value).
func (c *Checker) nearFact(demand syntax.Expr) (fact, bool) {
	call, ok := demand.(*syntax.Call)
	if !ok {
		return fact{}, false
	}
	name, ok := call.Function.(*syntax.Name)
	if !ok {
		return fact{}, false
	}
	for _, f := range c.state.knownFacts {
		if f.factPred == nil {
			continue
		}
		fcall, ok := f.atom.(*syntax.Call)
		if !ok {
			continue
		}
		fname, ok := fcall.Function.(*syntax.Name)
		if !ok || fname.Text != name.Text || len(fcall.Arguments) != len(call.Arguments) {
			continue
		}
		for i := range call.Arguments {
			if !decider.SameExpr(call.Arguments[i], fcall.Arguments[i], c.bindings) {
				return f, true
			}
		}
	}
	return fact{}, false
}

// nearFactMessage renders the variant-2 diagnostic body: the check in hand, the
// result fact it implies, and the parameter it differs from the demand on
// (design.md#implication).
func (c *Checker) nearFactMessage(near fact, demand syntax.Expr) string {
	call := demand.(*syntax.Call)
	name := call.Function.(*syntax.Name)
	differing := c.differingParameter(name.Text, near.atom, demand)
	factText := types.PredicateString(near.factPred, near.argTexts)
	return "Known here: " + near.checkText + ", which implies " + factText + ". The " + differing + "s differ."
}

// differingParameter names the predicate parameter a known fact and the demand
// differ on, by the alias's declared parameter names when the demand names one.
func (c *Checker) differingParameter(aliasName string, factAtom, demand syntax.Expr) string {
	fcall := factAtom.(*syntax.Call)
	dcall := demand.(*syntax.Call)
	for i := range dcall.Arguments {
		if !decider.SameExpr(dcall.Arguments[i], fcall.Arguments[i], c.bindings) {
			if info, ok := c.predicateAliasNamed(aliasName); ok && i < len(info.params) {
				return info.params[i]
			}
			return "argument"
		}
	}
	return "argument"
}

// entailsPlain reports whether demand follows from the facts in hand by implication
// (design.md#implication): the same atom compared by binding identity, an alias name compared
// before its expansion and expanded after, `A and B` gives A, and A gives
// `A or B`. The decider decides the propositional part over syntax atoms; alias
// expansion is the checker's.
func (c *Checker) entailsPlain(demand syntax.Expr, facts []syntax.Expr) bool {
	demand = c.constructorTerms(demand)
	convertedFacts := make([]syntax.Expr, len(facts))
	for i, fact := range facts {
		convertedFacts[i] = c.constructorTerms(fact)
	}
	facts = convertedFacts
	if c.decide(demand, facts) {
		return true
	}
	expandedDemand := c.expandPredicateAlias(demand)
	expandedFacts := make([]syntax.Expr, len(facts))
	for i, f := range facts {
		expandedFacts[i] = c.expandPredicateAlias(f)
	}
	return c.decide(expandedDemand, expandedFacts)
}

// deferredDemand is a call's `requires` obligation with the facts that held at
// the call. The facts are copies: the scopes that built them are gone by the time
// the demand is discharged.
type deferredDemand struct {
	site         demandSite
	precondition *types.Precondition
	local        map[string]localBinding
	known        []fact
	branch       []branchFact
	bounds       map[decider.Key]decider.Interval
	binding      string
}

// deferDemand queues a call site's `requires` obligation for dischargeDemands.
func (c *Checker) deferDemand(site demandSite, precondition *types.Precondition, local map[string]localBinding) {
	c.demands = append(c.demands, deferredDemand{
		site: site, precondition: precondition, local: maps.Clone(local),
		known: slices.Clone(c.state.knownFacts), branch: slices.Clone(c.state.branchFacts),
		bounds: copyBounds(c.state.bounds), binding: c.state.currentBindingName,
	})
}

// dischargeDemands checks the queued obligations under the facts each call had,
// once the enclosing binding's types are solved.
func (c *Checker) dischargeDemands() {
	queued := c.demands
	c.demands = nil
	known, branch, bounds, binding := c.state.knownFacts, c.state.branchFacts, c.state.bounds, c.state.currentBindingName
	for _, d := range queued {
		c.state.knownFacts, c.state.branchFacts, c.state.bounds, c.state.currentBindingName = d.known, d.branch, d.bounds, d.binding
		c.dischargePrecondition(d.site, d.precondition, d.local)
	}
	c.state.knownFacts, c.state.branchFacts, c.state.bounds, c.state.currentBindingName = known, branch, bounds, binding
}

// knownFactsAt lists the facts known at the current point as atoms: the check
// atoms and result facts from `if ok`, the pure facts from `if e`, and a check
// the tail expression ran (design.md#fact-lifetime, design.md#result-facts).
func (c *Checker) knownFactsAt(tail syntax.Expr) []syntax.Expr {
	facts := make([]syntax.Expr, 0, len(c.state.knownFacts)+len(c.state.branchFacts)+1)
	for _, f := range c.state.knownFacts {
		facts = append(facts, f.atom)
	}
	for _, b := range c.state.branchFacts {
		if b.value {
			facts = append(facts, b.expression)
		} else {
			facts = append(facts, &syntax.Unary{Operator: syntax.Not, Operand: b.expression})
		}
	}
	if tail != nil {
		if _, isCheck := c.checkAtom(tail); isCheck {
			facts = append(facts, tail)
		}
	}
	return facts
}

// boundButUntested returns the name of a boolean binding in scope whose fact is
// the demand, when the demand is not already known: `ok <- c` bound ok, but no
// `if ok` tested it (design.md#narrowing).
func (c *Checker) boundButUntested(demand syntax.Expr, local map[string]localBinding) string {
	for name, binding := range local {
		for _, f := range binding.facts {
			if decider.SameExpr(demand, f.atom, c.bindings) {
				return name
			}
		}
	}
	return ""
}

// introduceImplication makes the facts a boolean condition implies known, when
// the condition is a name whose binding carries them. `if ok` on `ok <- c` makes
// c, and any result fact c's type declares, known in the then-branch (design.md#narrowing).
func (c *Checker) introduceImplication(condition syntax.Expr, local map[string]localBinding, prior []fact) []fact {
	name, ok := condition.(*syntax.Name)
	if !ok {
		return prior
	}
	binding, bound := local[name.Text]
	if !bound || len(binding.facts) == 0 {
		return prior
	}
	return append(append([]fact(nil), prior...), binding.facts...)
}
