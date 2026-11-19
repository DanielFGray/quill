package checker

import (
	"slices"
	"strconv"
	"strings"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

// Unfolding (design.md#lemmas, items 1 to 3). While the checker proves a fact inside a
// lemma, it may replace a call to a pure top-level function of the same module by that
// function's body. The body is read as an equation `call == value` and the existing
// decider takes the equation as a fact, so congruence and constructor equality apply to
// it unchanged. This is not a second prover: the code here only evaluates a body far
// enough to state the equation, and asks the decider each question it cannot answer
// itself (which `if` branch holds, which constructor a `match` scrutinee is).
//
// The method is Proof by Logical Evaluation (Vazou, Polikarpova, Jhala and Peyton Jones,
// "Refinement Reflection: Complete Verification with SMT", POPL 2018 and "Liquid Haskell
// Proof by Logical Evaluation", https://arxiv.org/abs/1711.03842): unfold the calls the
// goal and the facts mention, only as far as the facts decide each branch, then hand the
// equations to the decider. A branch the facts do not decide adds no equation. The run
// stops after unfoldRounds rounds or unfoldSteps unfolded calls, and a proof that reaches
// one of them fails with a diagnostic that names the cap.
//
// A call that cannot be unfolded stays an atom: a function value (a parameter, a record
// field, a lambda), a foreign, imported, core or protocol function, a lemma, a callee
// whose `requires` is not known at the call, and a call that came out of a function
// value. The last case matters for soundness: the totality check does not follow function
// values (design.md#lemmas item 5), so no equation may link `apply(h, x)` to `h(x)`.
const (
	unfoldRounds = 4
	unfoldSteps  = 128
)

// entails reports whether demand follows from the facts in hand. Inside a lemma, a
// demand that the facts do not give directly is tried again with unfolded calls.
func (c *Checker) entails(demand syntax.Expr, facts []syntax.Expr) bool {
	if c.entailsPlain(demand, facts) {
		return true
	}
	if !c.inLemma() {
		return false
	}
	return c.unfoldEntails(demand, facts)
}

// inLemma reports whether the binding being checked proves a statement, which is where unfolding
// runs: a lemma (a function with one parameter list whose result is a Proof), or a binding that
// is itself a Proof, such as `p : Proof<count(3) == 3>`.
func (c *Checker) inLemma() bool {
	declared, ok := c.valueType(c.state.currentBindingName)
	if !ok {
		return false
	}
	if _, isLemma := c.functionProofPredicate(declared); isLemma {
		return true
	}
	_, inlineBase, isInline := types.WhereOuter(c.u.Resolve(declared))
	return isInline && types.Equal(inlineBase, types.Unit)
}

// takeUnfoldNote returns and clears the sentence a failed proof adds to its diagnostic: the cap the last
// unfolding run reached, and each call it could not unfold. It is empty when the last
// run reached no cap and met no call worth naming. The caller clears it before the run.
func (c *Checker) takeUnfoldNote() string {
	note := c.unfoldNote
	c.unfoldNote = ""
	return note
}

// unfoldable is a function whose body may be unfolded: a pure function of the module being
// checked, written as a lambda, with no protocol constraint.
type unfoldable struct {
	lambda *syntax.Lambda
}

// unfoldableFunction finds the body that a call to name unfolds to, or says why there is
// none. The reason is empty when the call is no concern of unfolding (a constructor, a
// core function).
func (c *Checker) unfoldableFunction(call *syntax.Call) (unfoldable, string) {
	name, isName := call.Function.(*syntax.Name)
	// A call through a function value is an atom, and nothing is lost by leaving it one.
	if !isName || c.bindings[name] != 0 {
		return unfoldable{}, ""
	}
	if _, isConstructor := c.constructorNamed(name.Text); isConstructor {
		return unfoldable{}, ""
	}
	id, known := c.scope.lookup(name.Text)
	if !known || id.Module == coreModule || id.Module == "" {
		return unfoldable{}, ""
	}
	if id.Module != c.file {
		return unfoldable{}, "its body is in another module"
	}
	declaration, found := c.unfoldDeclarations()[name.Text]
	if !found {
		return unfoldable{}, "it has no body here"
	}
	lambda, isLambda := declaration.body.(*syntax.Lambda)
	if !isLambda || len(lambda.Parameters) != len(call.Arguments) {
		return unfoldable{}, "it is not a function of this many arguments"
	}
	if declaration.constrained {
		return unfoldable{}, "it is generic over a protocol"
	}
	declared, typed := c.valueType(name.Text)
	if !typed || c.state.open[name.Text] {
		return unfoldable{}, "its type is not final here"
	}
	if _, isLemma := c.functionProofPredicate(declared); isLemma {
		return unfoldable{}, "it is a lemma"
	}
	if !c.pureType(declared) {
		return unfoldable{}, "it is not pure"
	}
	return unfoldable{lambda: lambda}, ""
}

type unfoldDeclaration struct {
	body        syntax.Expr
	constrained bool
}

// unfoldDeclarations is the body of each top-level value of this module, by name. Closed
// evaluation (closed_eval.go) reads it too, for this module and each module it imports.
func (c *Checker) unfoldDeclarations() map[string]unfoldDeclaration {
	if c.unfoldBodies == nil {
		c.unfoldBodies = map[string]unfoldDeclaration{}
		for _, declaration := range c.currentDeclarations {
			switch d := declaration.(type) {
			case *syntax.ValueDecl:
				c.unfoldBodies[d.Name] = unfoldDeclaration{body: d.Body, constrained: len(d.Constraints) > 0}
			case *syntax.RecDecl:
				c.unfoldBodies[d.Name] = unfoldDeclaration{body: d.Body, constrained: len(d.Constraints) > 0}
			}
		}
	}
	return c.unfoldBodies
}

// unfoldRun is one attempt to prove a demand with unfolded calls.
type unfoldRun struct {
	c      *Checker
	demand syntax.Expr
	// facts holds the facts in hand, then each equation and consequence the run adds.
	facts []syntax.Expr
	// assume holds the facts that hold only while one operand or branch is read: the left
	// operand of `and` while its right operand is read (item 3).
	assume []syntax.Expr
	// unfolded maps the key of each call unfolded so far to its value.
	unfolded map[string]syntax.Expr
	// failed maps the key of a call that could not be unfolded to the number of facts the
	// run held then, so the call is tried again only when a fact has been added.
	failed map[string]failedUnfold
	steps  int
	// capped names the cap the run reached, or is empty.
	capped string
	// hints holds, by callee, the reason a call could not be unfolded.
	hints map[string]string
	// unfoldedText holds the text of each call the run unfolded, which hints leave out.
	unfoldedText map[string]bool
	// added holds the key of each fact the run added, so a fact is added once.
	added map[string]struct{}
}

type failedUnfold struct {
	facts, assumed int
	reason         string
}

// unfoldEntails proves demand from facts with unfolded calls. It never reports a
// diagnostic itself: it leaves a note for the proof that fails.
func (c *Checker) unfoldEntails(demand syntax.Expr, facts []syntax.Expr) bool {
	c.unfoldNote = ""
	u := &unfoldRun{
		c:            c,
		demand:       c.constructorTerms(demand),
		facts:        slices.Clone(facts),
		unfolded:     map[string]syntax.Expr{},
		added:        map[string]struct{}{},
		failed:       map[string]failedUnfold{},
		hints:        map[string]string{},
		unfoldedText: map[string]bool{},
	}
	if len(u.candidates()) == 0 {
		return false
	}
	progress := false
	for round := 0; round < unfoldRounds && u.capped == ""; round++ {
		progress = u.round()
		if u.proved() {
			return true
		}
		if !progress {
			break
		}
	}
	if progress && u.capped == "" {
		u.capped = "rounds"
	}
	c.unfoldNote = u.note()
	return false
}

// proved reports whether the facts give the demand. A demand `A and B` is read left to
// right: B is proved with A held as a fact. A demand `A or B` holds when B follows from
// the denial of A, or A from the denial of B (item 3). The equations an unfolding stated
// under such an assumption are implications, and the assumption is what lets the decider
// use them.
func (u *unfoldRun) proved() bool {
	return u.proves(u.demand)
}

func (u *unfoldRun) proves(demand syntax.Expr) bool {
	if u.c.entailsPlain(demand, u.currentFacts()) {
		return true
	}
	branch, ok := demand.(*syntax.Binary)
	if !ok {
		return false
	}
	switch branch.Operator {
	case syntax.And:
		return u.proves(branch.Left) && u.assuming(branch.Left, func() bool { return u.proves(branch.Right) })
	case syntax.Or:
		return u.assuming(u.denial(branch.Left), func() bool { return u.proves(branch.Right) }) ||
			u.assuming(u.denial(branch.Right), func() bool { return u.proves(branch.Left) })
	}
	return false
}

// assuming runs check with fact held, then drops it.
func (u *unfoldRun) assuming(fact syntax.Expr, check func() bool) bool {
	mark := len(u.assume)
	u.assume = append(u.assume, fact)
	defer func() { u.assume = u.assume[:mark] }()
	return check()
}

func (u *unfoldRun) currentFacts() []syntax.Expr {
	if len(u.assume) == 0 {
		return u.facts
	}
	return append(slices.Clone(u.facts), u.assume...)
}

// holds asks the decider whether the facts, with the assumptions of the operand being
// read, give x. It does not unfold: the run decides each question from what it holds.
func (u *unfoldRun) holds(x syntax.Expr) bool {
	return u.c.entailsPlain(x, u.currentFacts())
}

// round unfolds every call the demand and the facts mention once, in the order a reader
// meets them with inner calls first. It reports whether it added anything.
func (u *unfoldRun) round() bool {
	before := len(u.facts)
	demandChanged := false
	for _, candidate := range u.candidates() {
		if u.capped != "" {
			break
		}
		u.unfoldKnown(candidate)
	}
	// A call atom that is a fact states its body; a call that is the demand is proved
	// through its body.
	for _, fact := range slices.Clone(u.facts) {
		for _, conjunct := range syntaxConjuncts(fact) {
			if u.capped == "" {
				u.stateBody(conjunct)
			}
		}
	}
	if u.capped == "" {
		if expanded, ok := u.expandDemand(u.demand); ok {
			u.demand = expanded
			demandChanged = true
		}
	}
	return demandChanged || len(u.facts) != before
}

type unfoldCandidate struct {
	call    *syntax.Call
	assumed []syntax.Expr
}

// candidates lists the calls in the demand and the facts that are not unfolded yet and
// could be, each with the facts that hold where it is read.
func (u *unfoldRun) candidates() []unfoldCandidate {
	var found []unfoldCandidate
	seen := map[string]bool{}
	var walk func(x syntax.Expr, assumed []syntax.Expr)
	walk = func(x syntax.Expr, assumed []syntax.Expr) {
		switch n := x.(type) {
		case nil:
			return
		case *syntax.Binary:
			switch n.Operator {
			case syntax.And:
				walk(n.Left, assumed)
				walk(n.Right, append(slices.Clone(assumed), n.Left))
				return
			case syntax.Or:
				walk(n.Left, assumed)
				walk(n.Right, append(slices.Clone(assumed), &syntax.Unary{Operator: syntax.Not, Operand: n.Left}))
				return
			}
		case *syntax.Lambda:
			return
		}
		for _, child := range syntaxChildren(x) {
			walk(child, assumed)
		}
		call, isCall := x.(*syntax.Call)
		if !isCall {
			return
		}
		key := u.c.exprKey(call)
		if seen[key] {
			return
		}
		seen[key] = true
		if _, done := u.unfolded[key]; done {
			return
		}
		target, reason := u.c.unfoldableFunction(call)
		if target.lambda == nil {
			u.hint(call, reason)
			return
		}
		found = append(found, unfoldCandidate{call: call, assumed: assumed})
	}
	walk(u.demand, nil)
	for _, fact := range u.facts {
		walk(fact, nil)
	}
	return found
}

func (u *unfoldRun) isUnfoldable(call *syntax.Call) bool {
	target, reason := u.c.unfoldableFunction(call)
	return target.lambda != nil && reason == ""
}

// unfoldKnown unfolds one candidate and records its equation.
func (u *unfoldRun) unfoldKnown(candidate unfoldCandidate) {
	mark := len(u.assume)
	u.assume = append(u.assume, candidate.assumed...)
	defer func() { u.assume = u.assume[:mark] }()
	key := u.c.exprKey(candidate.call)
	if _, done := u.unfolded[key]; done {
		return
	}
	u.unfold(candidate.call)
}

// unfold replaces a call by its body with the arguments substituted, when the callee's
// `requires` holds for the arguments and every branch the body takes is decided. The
// value is kept, and so is the equation, so a later question about the same call costs
// nothing.
func (u *unfoldRun) unfold(call *syntax.Call) (syntax.Expr, bool) {
	key := u.c.exprKey(call)
	if value, done := u.unfolded[key]; done {
		u.unfoldedText[u.callText(call)] = true
		return value, true
	}
	if len(u.assume) > 0 {
		// A value that holds without the assumptions holds everywhere, so try that first.
		saved := u.assume
		u.assume = nil
		value, ok := u.unfold(call)
		u.assume = saved
		if ok {
			return value, true
		}
	}
	if failure, tried := u.failed[key]; tried && failure.facts == len(u.facts) && failure.assumed == len(u.assume) {
		return nil, false
	}
	target, reason := u.c.unfoldableFunction(call)
	if target.lambda == nil {
		u.hint(call, reason)
		return nil, false
	}
	if why := u.requiresFails(call); why != "" {
		u.fail(key, call, "its requires "+why+" is not known here")
		return nil, false
	}
	env := make(map[string]syntax.Expr, len(target.lambda.Parameters))
	for i, parameter := range target.lambda.Parameters {
		env[parameter.Name] = call.Arguments[i]
	}
	value, stuck := u.eval(target.lambda.Body, env)
	if stuck != "" {
		u.fail(key, call, stuck)
		return nil, false
	}
	if u.steps >= unfoldSteps {
		u.capped = "steps"
		return nil, false
	}
	u.steps++
	u.unfoldedText[u.callText(call)] = true
	value = u.c.constructorTerms(value)
	guard := u.guard()
	// A value read while an operand is assumed holds only under that assumption, so it is not
	// kept for other places, and its equation is an implication.
	if len(guard) == 0 {
		u.unfolded[key] = value
	}
	if equation, ok := u.equation(call, value); ok {
		for i := len(guard) - 1; i >= 0; i-- {
			equation = &syntax.Binary{Operator: syntax.Or, Left: u.denial(guard[i]), Right: equation}
		}
		u.add(equation)
	}
	return value, true
}

func (u *unfoldRun) fail(key string, call *syntax.Call, reason string) {
	u.failed[key] = failedUnfold{facts: len(u.facts), assumed: len(u.assume), reason: reason}
	u.hint(call, reason)
}

// requiresFails returns the first conjunct of the callee's `requires` that the facts do
// not give at the call, as text, or "" when they all do (item 2).
func (u *unfoldRun) requiresFails(call *syntax.Call) string {
	name := call.Function.(*syntax.Name)
	typ, _ := u.c.valueType(name.Text)
	declared, ok := u.c.u.Resolve(typ).(types.Func)
	if !ok || declared.Precondition() == nil {
		return ""
	}
	precondition := declared.Precondition()
	args := make(map[string]syntax.Expr, len(precondition.Params))
	for i, parameter := range precondition.Params {
		if i < len(call.Arguments) {
			args[parameter] = call.Arguments[i]
		}
	}
	for _, conjunct := range predicateConjuncts(precondition.Predicate) {
		demand := predicateToSyntax(conjunct, args)
		if !u.holds(u.c.constructorTerms(demand)) && decider.DecidePredicateEnv(demand, u.c.state.bounds, u.c.bindings) != decider.True {
			return types.PredicateString(conjunct, nil)
		}
	}
	return ""
}

// equation states `call == value` when value is a term the decider may equate with the
// call: not a float (the emitted == is false for NaN). A bool body is a term too: the
// closure equates `f(a)` with `a > 3`, and a call known true also states its body (stateBody).
func (u *unfoldRun) equation(call *syntax.Call, value syntax.Expr) (syntax.Expr, bool) {
	if u.c.termKind(call)&kindNoFloat == 0 {
		return nil, false
	}
	return &syntax.Binary{Operator: syntax.Equal, Left: call, Right: value, Identity: true}, true
}

// stateBody adds the body of a fact that is a call, or the denial of a call. A call known
// true states what its body says; the equation `call == body` alone does not, because the
// decider reads an equality as congruence and not as a statement about each conjunct.
func (u *unfoldRun) stateBody(fact syntax.Expr) bool {
	negated := false
	atom := fact
	if not, ok := fact.(*syntax.Unary); ok && not.Operator == syntax.Not {
		negated, atom = true, not.Operand
	}
	call, ok := atom.(*syntax.Call)
	if !ok || !u.isUnfoldable(call) {
		return false
	}
	value, ok := u.unfold(call)
	if !ok {
		return false
	}
	if negated {
		value = &syntax.Unary{Operator: syntax.Not, Operand: value}
	}
	return u.add(value)
}

// expandDemand replaces a demand that is a call, or a call under `and`, `or` and `not`,
// by its body, so the decider proves the body.
func (u *unfoldRun) expandDemand(demand syntax.Expr) (syntax.Expr, bool) {
	switch n := demand.(type) {
	case *syntax.Call:
		if !u.isUnfoldable(n) {
			return demand, false
		}
		if value, ok := u.unfold(n); ok {
			return value, true
		}
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			if operand, ok := u.expandDemand(n.Operand); ok {
				return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: operand}, true
			}
		}
	case *syntax.Binary:
		if n.Operator == syntax.Equal {
			// `call == true` states what `call` states, and `call == false` its denial.
			if operand, value, ok := decider.BoolComparison(n, u.c.bindings); ok {
				if !value {
					operand = &syntax.Unary{Operator: syntax.Not, Operand: operand}
				}
				return u.expandDemand(operand)
			}
		}
		if n.Operator == syntax.And || n.Operator == syntax.Or {
			left, changedLeft := u.expandDemand(n.Left)
			mark := len(u.assume)
			if n.Operator == syntax.And {
				u.assume = append(u.assume, n.Left)
			} else {
				u.assume = append(u.assume, &syntax.Unary{Operator: syntax.Not, Operand: n.Left})
			}
			right, changedRight := u.expandDemand(n.Right)
			u.assume = u.assume[:mark]
			if changedLeft || changedRight {
				return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: left, Right: right, Identity: n.Identity}, true
			}
		}
	}
	return demand, false
}

// hint remembers why a call stayed folded, for the diagnostic of a proof that fails.
func (u *unfoldRun) hint(call *syntax.Call, reason string) {
	if reason == "" {
		return
	}
	text := u.callText(call)
	if _, seen := u.hints[text]; !seen {
		u.hints[text] = reason
	}
}

// callText names a call in a hint: its source text, or its callee.
func (u *unfoldRun) callText(call *syntax.Call) string {
	if text := u.c.sourceSlice(call.Span); text != "" {
		return text
	}
	if name, ok := call.Function.(*syntax.Name); ok {
		return name.Text
	}
	return "a call"
}

// note renders the cap reached and the calls that stayed folded. A call the run
// unfolded in some place is not listed, even when an earlier attempt, made before
// a fact or an assumption was known, failed: the proof then fails elsewhere.
func (u *unfoldRun) note() string {
	var lines []string
	switch u.capped {
	case "rounds":
		lines = append(lines, "unfolding stopped at its cap of "+strconv.Itoa(unfoldRounds)+" rounds")
	case "steps":
		lines = append(lines, "unfolding stopped at its cap of "+strconv.Itoa(unfoldSteps)+" steps")
	}
	texts := make([]string, 0, len(u.hints))
	for text := range u.hints {
		if !u.unfoldedText[text] {
			texts = append(texts, text)
		}
	}
	slices.Sort(texts)
	for _, text := range texts {
		lines = append(lines, "cannot unfold "+text+": "+u.hints[text])
	}
	if len(lines) == 0 {
		return ""
	}
	return "\n" + strings.Join(lines, "\n")
}

// --- evaluation of a body ---

type decision uint8

const (
	undecided decision = iota
	yes
	no
)

// eval reads a body with the callee's parameters, lets and pattern variables replaced by
// the expressions in env. It returns the value, or the reason it stopped: a branch the
// facts do not decide, a match on a value that is not a known constructor, or a form it
// does not read. A call in the value stays a call; only a call in a place that decides a
// branch is unfolded (see force).
func (u *unfoldRun) eval(x syntax.Expr, env map[string]syntax.Expr) (syntax.Expr, string) {
	switch n := x.(type) {
	case *syntax.Name:
		if value, bound := env[n.Text]; bound && n.Module == "" {
			return value, ""
		}
		return n, ""
	case *syntax.Literal:
		return n, ""
	case *syntax.Unary:
		operand, stuck := u.eval(n.Operand, env)
		if stuck != "" {
			return nil, stuck
		}
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: operand}, ""
	case *syntax.Binary:
		left, stuck := u.eval(n.Left, env)
		if stuck != "" {
			return nil, stuck
		}
		mark := len(u.assume)
		switch n.Operator {
		case syntax.And:
			u.assume = append(u.assume, left)
		case syntax.Or:
			u.assume = append(u.assume, &syntax.Unary{Operator: syntax.Not, Operand: left})
		}
		right, stuck := u.eval(n.Right, env)
		u.assume = u.assume[:mark]
		if stuck != "" {
			return nil, stuck
		}
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: left, Right: right, Identity: n.Identity}, ""
	case *syntax.Call:
		return u.evalCall(n, env)
	case *syntax.Select:
		base, stuck := u.eval(n.Value, env)
		if stuck != "" {
			return nil, stuck
		}
		if field := literalRecordField(u.c.constructorTerms(base), n.Field); field != nil {
			return field, ""
		}
		return &syntax.Select{ExprInfo: n.ExprInfo, Value: base, Field: n.Field, Constructor: n.Constructor, Constraint: n.Constraint}, ""
	case *syntax.Construct:
		fields, stuck := u.evalFields(n.Fields, env)
		if stuck != "" {
			return nil, stuck
		}
		return &syntax.Construct{ExprInfo: n.ExprInfo, Constructor: n.Constructor, Fields: fields}, ""
	case *syntax.RecordExpr:
		fields, stuck := u.evalFields(n.Fields, env)
		if stuck != "" {
			return nil, stuck
		}
		record := &syntax.RecordExpr{ExprInfo: n.ExprInfo, Fields: fields}
		for _, part := range []struct {
			from syntax.Expr
			to   *syntax.Expr
		}{{n.Base, &record.Base}, {n.Overlay, &record.Overlay}} {
			if part.from == nil {
				continue
			}
			value, stuck := u.eval(part.from, env)
			if stuck != "" {
				return nil, stuck
			}
			*part.to = value
		}
		return record, ""
	case *syntax.Array:
		elements := make([]syntax.ArrayElement, len(n.Elements))
		for i, element := range n.Elements {
			value, stuck := u.eval(element.Value, env)
			if stuck != "" {
				return nil, stuck
			}
			elements[i] = syntax.ArrayElement{Value: value, Spread: element.Spread}
		}
		return &syntax.Array{ExprInfo: n.ExprInfo, Elements: elements}, ""
	case *syntax.Tuple:
		elements := make([]syntax.Expr, len(n.Elements))
		for i, element := range n.Elements {
			value, stuck := u.eval(element, env)
			if stuck != "" {
				return nil, stuck
			}
			elements[i] = value
		}
		return &syntax.Tuple{ExprInfo: n.ExprInfo, Elements: elements}, ""
	case *syntax.LetExpr:
		inner := cloneEnv(env)
		for _, binding := range n.Bindings {
			value, stuck := u.eval(binding.Value, inner)
			if stuck != "" {
				return nil, stuck
			}
			inner[binding.Name] = value
		}
		return u.eval(n.Body, inner)
	case *syntax.IfExpr:
		switch u.condition(n.Condition, env) {
		case yes:
			return u.eval(n.Then, env)
		case no:
			return u.eval(n.Else, env)
		}
		return nil, "a condition is not decided here"
	case *syntax.MatchExpr:
		return u.evalMatch(n, env)
	case *syntax.Lambda:
		// A lambda is a value the body builds. Substituting into it would need its own
		// scope, so a lambda that names anything the body binds is not read.
		if mentionsAny(n, env) {
			return nil, "the body builds a function from its own variables"
		}
		return n, ""
	}
	return nil, "the body has a form unfolding does not read"
}

func (u *unfoldRun) evalFields(fields []syntax.PayloadField, env map[string]syntax.Expr) ([]syntax.PayloadField, string) {
	out := make([]syntax.PayloadField, len(fields))
	for i, field := range fields {
		value, stuck := u.eval(field.Value, env)
		if stuck != "" {
			return nil, stuck
		}
		out[i] = syntax.PayloadField{Span: field.Span, Name: field.Name, Value: value}
	}
	return out, ""
}

// evalCall rebuilds a call. A body that calls one of its own variables calls a function
// value, and unfolding refuses it: the totality check does not follow function values
// (design.md#lemmas item 5), so an equation from `apply(h, x)` to `h(x)` would let a
// helper that recurses through `apply` prove `h(x) == h(x) + 1`. A call that names a
// top-level function, a constructor or a member of a module (`Array.length`) is kept.
func (u *unfoldRun) evalCall(n *syntax.Call, env map[string]syntax.Expr) (syntax.Expr, string) {
	if root := calleeRoot(n.Function); root == nil || env[root.Text] != nil && root.Module == "" {
		return nil, "the body calls a function value"
	}
	args := make([]syntax.Expr, len(n.Arguments))
	for i, argument := range n.Arguments {
		value, stuck := u.eval(argument, env)
		if stuck != "" {
			return nil, stuck
		}
		args[i] = value
	}
	call := u.c.copyCallType(n, &syntax.Call{ExprInfo: n.ExprInfo, Function: n.Function, Arguments: args})
	return call, ""
}

// calleeRoot is the name a callee starts from: `f` for `f`, `Array` for `Array.length`.
// It is nil for any other callee, such as a lambda or the result of a call.
func calleeRoot(function syntax.Expr) *syntax.Name {
	for {
		switch n := function.(type) {
		case *syntax.Name:
			return n
		case *syntax.Select:
			function = n.Value
		default:
			return nil
		}
	}
}

// force unfolds a call where the value decides a branch: the condition of an `if`, the
// scrutinee of a `match`. A call that cannot be unfolded is returned unchanged.
func (u *unfoldRun) force(x syntax.Expr) syntax.Expr {
	for range unfoldSteps {
		call, isCall := x.(*syntax.Call)
		if !isCall || !u.isUnfoldable(call) {
			return x
		}
		value, ok := u.unfold(call)
		if !ok {
			return x
		}
		x = value
	}
	return x
}

// forceDeep forces each call inside x that a decision reads, innermost first.
func (u *unfoldRun) forceDeep(x syntax.Expr) syntax.Expr {
	switch n := x.(type) {
	case *syntax.Call:
		args := make([]syntax.Expr, len(n.Arguments))
		changed := false
		for i, argument := range n.Arguments {
			args[i] = u.forceDeep(argument)
			changed = changed || args[i] != argument
		}
		call := n
		if changed {
			call = u.c.copyCallType(n, &syntax.Call{ExprInfo: n.ExprInfo, Function: n.Function, Arguments: args})
		}
		return u.force(call)
	case *syntax.Binary:
		left, right := u.forceDeep(n.Left), u.forceDeep(n.Right)
		if left == n.Left && right == n.Right {
			return x
		}
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: left, Right: right, Identity: n.Identity}
	case *syntax.Unary:
		operand := u.forceDeep(n.Operand)
		if operand == n.Operand {
			return x
		}
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: operand}
	}
	return x
}

// condition decides the truth of a condition. `and` and `or` read left to right: the right
// operand is read with the left operand held as a fact, or with its denial for `or`
// (item 3).
func (u *unfoldRun) condition(x syntax.Expr, env map[string]syntax.Expr) decision {
	switch n := x.(type) {
	case *syntax.Binary:
		if n.Operator == syntax.And || n.Operator == syntax.Or {
			left := u.condition(n.Left, env)
			if n.Operator == syntax.And && left == no {
				return no
			}
			if n.Operator == syntax.Or && left == yes {
				return yes
			}
			leftValue, stuck := u.eval(n.Left, env)
			if stuck != "" {
				return undecided
			}
			mark := len(u.assume)
			if n.Operator == syntax.And {
				u.assume = append(u.assume, leftValue)
			} else {
				u.assume = append(u.assume, &syntax.Unary{Operator: syntax.Not, Operand: leftValue})
			}
			right := u.condition(n.Right, env)
			u.assume = u.assume[:mark]
			switch {
			case n.Operator == syntax.And && left == yes:
				return right
			case n.Operator == syntax.Or && left == no:
				return right
			case n.Operator == syntax.And && right == no:
				return no
			case n.Operator == syntax.Or && right == yes:
				return yes
			}
			return undecided
		}
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			switch u.condition(n.Operand, env) {
			case yes:
				return no
			case no:
				return yes
			}
			return undecided
		}
	}
	value, stuck := u.eval(x, env)
	if stuck != "" {
		return undecided
	}
	return u.decideValue(value)
}

// decideValue asks the decider whether a condition holds or its denial does.
func (u *unfoldRun) decideValue(value syntax.Expr) decision {
	value = u.forceDeep(u.c.constructorTerms(value))
	switch {
	case u.holds(value):
		return yes
	case u.holds(&syntax.Unary{Operator: syntax.Not, Operand: value}):
		return no
	}
	return undecided
}

// evalMatch takes the first arm whose pattern the scrutinee is known to match.
func (u *unfoldRun) evalMatch(n *syntax.MatchExpr, env map[string]syntax.Expr) (syntax.Expr, string) {
	scrutinee, stuck := u.eval(n.Value, env)
	if stuck != "" {
		return nil, stuck
	}
	scrutinee = u.force(u.c.constructorTerms(scrutinee))
	for _, arm := range n.Arms {
		inner := cloneEnv(env)
		switch u.matchPattern(arm.Pattern, scrutinee, inner) {
		case no:
			continue
		case undecided:
			return nil, "a match scrutinee is not a known constructor"
		}
		if arm.Guard != nil {
			switch u.condition(arm.Guard, inner) {
			case no:
				continue
			case undecided:
				return nil, "a match guard is not decided here"
			}
		}
		return u.eval(arm.Body, inner)
	}
	return nil, "no arm matches"
}

// matchPattern decides whether value matches pattern, and binds the variables it names.
func (u *unfoldRun) matchPattern(pattern syntax.Pattern, value syntax.Expr, env map[string]syntax.Expr) decision {
	bind := func(binding *syntax.Binding) {
		if binding != nil && binding.Name != "" && binding.Name != "_" {
			env[binding.Name] = value
		}
	}
	switch pattern.Kind {
	case syntax.WildcardPattern:
		return yes
	case syntax.VariablePattern:
		bind(pattern.Binding)
		return yes
	case syntax.LiteralPattern:
		if pattern.Value == nil || pattern.Value.Kind == syntax.FloatLit {
			return undecided
		}
		return u.decideValue(&syntax.Binary{Operator: syntax.Equal, Left: value, Right: pattern.Value, Identity: true})
	case syntax.OrPattern:
		outcome := no
		for _, alternative := range pattern.Alternatives {
			inner := cloneEnv(env)
			switch u.matchPattern(alternative, value, inner) {
			case yes:
				for name, bound := range inner {
					env[name] = bound
				}
				return yes
			case undecided:
				outcome = undecided
			}
		}
		return outcome
	case syntax.ConstructorPattern:
		if pattern.Name == "true" || pattern.Name == "false" {
			truth := u.decideValue(value)
			if truth == undecided {
				return undecided
			}
			if (truth == yes) == (pattern.Name == "true") {
				return yes
			}
			return no
		}
		construct := u.constructorOf(value, pattern.Name)
		if construct == nil {
			return undecided
		}
		if constructorName(construct) != pattern.Name {
			return no
		}
		outcome := yes
		for _, field := range pattern.Fields {
			fieldValue, found := constructorField(construct, field.Name)
			if !found {
				return undecided
			}
			if field.Pattern == nil {
				if field.Binding.Name != "" && field.Binding.Name != "_" {
					env[field.Binding.Name] = fieldValue
				}
				continue
			}
			switch u.matchPattern(*field.Pattern, u.force(fieldValue), env) {
			case no:
				return no
			case undecided:
				outcome = undecided
			}
		}
		return outcome
	}
	return undecided
}

// constructorOf names the constructor value is, as a term whose fields are the value's own.
// A written constructor is itself. Otherwise the decider is asked, for each constructor of
// the pattern's type, whether the facts give `value == C { f: value.f }`, and the answer
// counts only when exactly one constructor is given: no fact, or facts that give several
// (they are false), leave the match undecided. The fields are selections of value, which
// the decider links to the fields of the constructor it knows.
func (u *unfoldRun) constructorOf(value syntax.Expr, name string) *syntax.Construct {
	if construct, ok := value.(*syntax.Construct); ok {
		return construct
	}
	pattern, ok := u.c.constructorNamed(name)
	if !ok {
		return nil
	}
	// The decider compares constructors by spelling, so each sibling is probed under
	// every name the file binds it under. A fact can name it only by one of those.
	var given *syntax.Construct
	for _, id := range u.c.siblings(pattern.parent) {
		con := *u.c.objects[id].constructor
		for _, sibling := range u.c.scope.spellings(id) {
			fields := make([]syntax.PayloadField, len(con.order))
			for i, field := range con.order {
				fields[i] = syntax.PayloadField{Name: field, Value: u.c.constructorSelection(value, sibling, field)}
			}
			probe := &syntax.Construct{Constructor: &syntax.Name{Text: sibling, Kind: syntax.UpperName}, Fields: fields}
			if !u.holds(matchFactEqual(value, probe, true)) {
				continue
			}
			if given != nil {
				return nil
			}
			given = probe
		}
	}
	return given
}

func constructorName(construct *syntax.Construct) string {
	if name, ok := construct.Constructor.(*syntax.Name); ok {
		return name.Text
	}
	return ""
}

func constructorField(construct *syntax.Construct, name string) (syntax.Expr, bool) {
	for _, field := range construct.Fields {
		if field.Name == name {
			return field.Value, true
		}
	}
	return nil, false
}

// mentionsAny reports whether x names anything bound in env.
func mentionsAny(x syntax.Expr, env map[string]syntax.Expr) bool {
	return walkSyntaxUntil(x, func(node syntax.Expr) bool {
		name, ok := node.(*syntax.Name)
		if !ok {
			return false
		}
		_, bound := env[name.Text]
		return bound
	})
}

func cloneEnv(env map[string]syntax.Expr) map[string]syntax.Expr {
	out := make(map[string]syntax.Expr, len(env)+2)
	for name, value := range env {
		out[name] = value
	}
	return out
}

// guard lists the conjuncts of the assumptions in force. An equation that holds only under
// them is stated as `not g1 or not g2 or equation`, which the decider reads by cases.
func (u *unfoldRun) guard() []syntax.Expr {
	var guard []syntax.Expr
	for _, assumption := range u.assume {
		guard = append(guard, syntaxConjuncts(assumption)...)
	}
	return guard
}

// add keeps a new fact and reports whether the run did not hold it already.
func (u *unfoldRun) add(fact syntax.Expr) bool {
	key := u.c.exprKey(fact)
	if _, held := u.added[key]; held {
		return false
	}
	u.added[key] = struct{}{}
	u.facts = append(u.facts, fact)
	return true
}

// denial is `not x` in the form the decider reads in the case where the denial of an
// assumption holds: a comparison over ints becomes the opposite comparison, an equation
// becomes a disequation, and a double denial is removed. The case split meets these
// facts as written, so they are stated in closed form here.
func (u *unfoldRun) denial(x syntax.Expr) syntax.Expr {
	switch n := x.(type) {
	case *syntax.Unary:
		if n.Operator == syntax.Not {
			return n.Operand
		}
	case *syntax.Binary:
		opposite := map[syntax.Kind]syntax.Kind{
			syntax.Less: syntax.GreaterEqual, syntax.LessEqual: syntax.Greater,
			syntax.Greater: syntax.LessEqual, syntax.GreaterEqual: syntax.Less,
			syntax.Equal: syntax.NotEqual, syntax.NotEqual: syntax.Equal,
		}[n.Operator]
		ordering := n.Operator != syntax.Equal && n.Operator != syntax.NotEqual
		if opposite != 0 && (!ordering || u.isInt(n.Left) && u.isInt(n.Right)) {
			return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: opposite, Left: n.Left, Right: n.Right, Identity: n.Identity}
		}
	}
	return &syntax.Unary{Operator: syntax.Not, Operand: x}
}

// isInt reports whether the checker's types make x an int.
func (u *unfoldRun) isInt(x syntax.Expr) bool {
	switch n := x.(type) {
	case *syntax.Literal:
		return n.Kind == syntax.IntLit
	case *syntax.Binary:
		return (n.Operator == syntax.Plus || n.Operator == syntax.Minus || n.Operator == syntax.Star) && u.isInt(n.Left) && u.isInt(n.Right)
	case *syntax.Unary:
		return n.Operator == syntax.Minus && u.isInt(n.Operand)
	}
	return u.c.termKind(x)&kindInt != 0
}
