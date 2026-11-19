package checker

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

// Totality of lemmas (design.md#lemmas, item 5). A lemma is a top-level function whose
// result is Proof<P>. The checker proves that every lemma, and every top-level
// function a lemma reaches, is pure and terminates. Functions that no lemma reaches
// are not looked at.
//
// A lemma reaches a function when the function is called in the lemma's body, its
// `requires` or its Proof predicate, or is reached in the same way from a function
// the lemma reaches. An application of a function value (a parameter, a lambda, a
// field, a service member) is not followed. A protocol method is not followed
// either: its implementation is chosen by a dictionary the checker does not read
// here.
//
// A function is pure when its result type, after every arrow, is not an Effect, and
// its body calls no service member, no foreign function, and nothing that returns an
// Effect. A core function is a kernel of the language: it is pure unless its type
// says it is an Effect, and its body is not read.
//
// A recursive group terminates when it has one measure that every recursive call in
// the group descends under. The measure is one parameter position and one of two
// kinds, tried in this order at each position:
//
//   - structural: the argument is a variable that a match on the caller's parameter at
//     that position bound inside a constructor pattern;
//   - falling int: the parameter is an int, the argument is the parameter minus a
//     positive int literal, and the decider proves `argument >= 0` at the call.
//
// While the group is checked, a fact that states the result of a function in the group
// is dropped from the facts at each call. Otherwise a lemma could use its own claim to
// prove that it terminates.

// totalityState is the per-checker state of the totality check. A checker keeps it
// after its module is checked, because a later module that imports one of its
// functions asks it about that function.
type totalityState struct {
	// registry holds every module of one check by path. A single-file check leaves it nil.
	registry map[string]*Checker
	// groups lists the recursion groups of the module's top-level values, and groupOf
	// maps a name to its group's index plus one.
	groups  [][]string
	groupOf map[string]int
	// sites holds the facts at each call from a function to a member of its own group.
	sites map[*Call]callSite
	// bodies holds the module's own checked top-level bindings.
	bodies map[string]Binding
	// functions and terminates memoise the answers about this module's functions.
	functions  map[string]*functionFacts
	terminates map[int][]*totalityProblem
	// reported keeps a problem from being reported twice when two lemmas reach it.
	reported map[*totalityProblem]bool
}

// callSite is what the decider needs to prove a fact at a recursive call: the call's
// arguments as written, and the facts that held there.
type callSite struct {
	arguments []syntax.Expr
	known     []fact
	branch    []branchFact
	bounds    map[decider.Key]decider.Interval
}

// totalityProblem is one reason a function is not total. The message completes the
// sentence "lemma L reaches F, which ...". The span lies in the function's own module.
type totalityProblem struct {
	module   string
	function string
	span     syntax.Span
	message  string
}

// functionFacts is what one function's body says about purity and reach.
type functionFacts struct {
	impure  []*totalityProblem
	callees []functionRef
	// unfollowed counts the applications of a function value in the body. The check
	// does not follow one, so what it calls is read for neither purity nor termination.
	unfollowed int
}

type functionRef struct{ module, name string }

func (s *totalityState) recordGroups(order [][]string) {
	s.groups = order
	s.groupOf = map[string]int{}
	for i, group := range order {
		for _, name := range group {
			s.groupOf[name] = i + 1
		}
	}
}

// recordRecursiveCall keeps the facts at a call to a member of the caller's own recursion
// group. The facts are copies, because the scopes that built them are gone when the
// totality check runs. Any other call costs nothing.
func (c *Checker) recordRecursiveCall(call *syntax.Call, checked *Call) {
	name, ok := call.Function.(*syntax.Name)
	if !ok || c.bindings[name] != 0 {
		return
	}
	group := c.totality.groupOf[name.Text]
	if group == 0 || group != c.totality.groupOf[c.state.currentBindingName] {
		return
	}
	if c.totality.sites == nil {
		c.totality.sites = map[*Call]callSite{}
	}
	c.totality.sites[checked] = callSite{
		arguments: call.Arguments,
		known:     slices.Clone(c.state.knownFacts),
		branch:    slices.Clone(c.state.branchFacts),
		bounds:    copyBounds(c.state.bounds),
	}
}

// auditTotality checks every lemma of the module, and everything it reaches.
func (c *Checker) auditTotality(program *Program) {
	c.totality.bodies = make(map[string]Binding, len(program.Bindings))
	var lemmas []string
	for _, binding := range program.Bindings {
		if binding.Value == nil {
			continue
		}
		c.totality.bodies[binding.Name] = binding
		if _, isLemma := c.lemmaPredicate(binding); isLemma {
			lemmas = append(lemmas, binding.Name)
		}
	}
	spans := map[string]syntax.Span{}
	for _, declaration := range c.currentDeclarations {
		switch d := declaration.(type) {
		case *syntax.ValueDecl:
			spans[d.Name] = d.Span
		case *syntax.RecDecl:
			spans[d.Name] = d.Span
		}
	}
	reached := map[functionRef]bool{}
	for _, lemma := range lemmas {
		c.checkLemmaTotality(lemma, spans[lemma], reached)
	}
	for function := range reached {
		owner := c.ownerOf(function.module)
		if owner == nil {
			continue
		}
		if count := owner.functionFacts(function.name).unfollowed; count > 0 {
			if program.UnfollowedApplications == nil {
				program.UnfollowedApplications = map[string]int{}
			}
			program.UnfollowedApplications[function.module+":"+function.name] = count
		}
	}
}

// checkLemmaTotality walks the functions a lemma reaches, breadth first, and reports
// each problem that no earlier lemma reported. reached collects every function any
// lemma of the module reaches.
func (c *Checker) checkLemmaTotality(lemma string, lemmaSpan syntax.Span, reached map[functionRef]bool) {
	seen := map[functionRef]bool{}
	queue := []functionRef{{c.file, lemma}}
	for len(queue) > 0 {
		current := queue[0]
		queue = queue[1:]
		if seen[current] {
			continue
		}
		seen[current] = true
		reached[current] = true
		owner := c.ownerOf(current.module)
		if owner == nil {
			continue
		}
		facts := owner.functionFacts(current.name)
		for _, problem := range slices.Concat(facts.impure, owner.groupTermination(current.name)) {
			c.reportTotality(lemma, lemmaSpan, problem)
		}
		queue = append(queue, facts.callees...)
	}
}

func (c *Checker) reportTotality(lemma string, lemmaSpan syntax.Span, problem *totalityProblem) {
	if c.totality.reported == nil {
		c.totality.reported = map[*totalityProblem]bool{}
	}
	if c.totality.reported[problem] {
		return
	}
	c.totality.reported[problem] = true
	span, subject := problem.span, "lemma `"+lemma+"`"
	if problem.module != c.file {
		span = lemmaSpan
		subject += " reaches `" + problem.function + "` of module " + problem.module + ", which"
	} else if problem.function != lemma {
		subject += " reaches `" + problem.function + "`, which"
	}
	c.report(span, lemma, subject+" "+problem.message, nil, nil)
}

// ownerOf is the checker of the named module, or nil when it is unknown.
func (c *Checker) ownerOf(module string) *Checker {
	if module == c.file {
		return c
	}
	return c.totality.registry[module]
}

// lemmaPredicate returns the predicate P of a binding that is a lemma: a lambda whose type is a
// function with one parameter list whose result is Proof<P> (design.md#lemmas). A function
// that returns a function is not one, even when the last result is a Proof.
func (c *Checker) lemmaPredicate(binding Binding) (types.PredicateExpr, bool) {
	if _, isFunction := binding.Value.(*Lambda); !isFunction {
		return nil, false
	}
	return c.functionProofPredicate(binding.Type)
}

// functionProofPredicate returns the predicate P when t is a function type whose result is Proof<P>.
func (c *Checker) functionProofPredicate(t types.Type) (types.PredicateExpr, bool) {
	function, ok := c.u.Resolve(t).(types.Func)
	if !ok {
		return nil, false
	}
	inline, inlineBase, ok := types.WhereOuter(c.u.Resolve(function.Result()))
	if !ok || !types.Equal(inlineBase, types.Unit) {
		return nil, false
	}
	return inline.Predicate, true
}

// functionFacts reads the body of one of this module's functions once.
func (c *Checker) functionFacts(name string) *functionFacts {
	if facts, done := c.totality.functions[name]; done {
		return facts
	}
	facts := &functionFacts{}
	if c.totality.functions == nil {
		c.totality.functions = map[string]*functionFacts{}
	}
	c.totality.functions[name] = facts
	binding, ok := c.totality.bodies[name]
	if !ok {
		return facts
	}
	lambda, isFunction := binding.Value.(*Lambda)
	if !isFunction {
		return facts
	}
	problem := func(span syntax.Span, message string) {
		facts.impure = append(facts.impure, &totalityProblem{module: c.file, function: name, span: span, message: message})
	}
	if c.resultIsEffect(binding.Type) {
		problem(lambda.Span, "is not pure: its result type is an Effect")
	}
	params := lambdaParameterSet(lambda)
	seen := map[functionRef]bool{}
	call := func(callee functionRef) {
		if !seen[callee] {
			seen[callee] = true
			facts.callees = append(facts.callees, callee)
		}
	}
	walkDescent(lambda.Body, nil, func(x Expr, _ descentEnv) {
		node, isCall := x.(*Call)
		if !isCall {
			return
		}
		text := c.sourceSlice(node.Span)
		switch callee := node.Function.(type) {
		case *Select:
			if callee.ServiceLabel != "" {
				problem(node.Span, "is not pure: it calls the service member `"+callee.ServiceLabel+"."+callee.Field+"` in `"+text+"`")
				return
			}
			facts.unfollowed++
		case *Name:
			switch kind, target := c.classifyCallee(callee); kind {
			case targetForeign:
				problem(node.Span, "is not pure: it calls the foreign function `"+callee.Text+"` in `"+text+"`, whose body the checker cannot see")
				return
			case targetFunction:
				call(target)
			default:
				if callee.Declaration.Module == "" {
					facts.unfollowed++
				}
			}
		default:
			facts.unfollowed++
		}
		if _, effect := effectResult(c.u.Resolve(node.Type)); effect {
			problem(node.Span, "is not pure: `"+text+"` returns an Effect")
		}
	})
	// The requires of a function, and the Proof predicate of a lemma, are read when
	// the lemma is proved, so they reach functions too.
	predicates := []types.PredicateExpr{binding.Requires}
	if proof, isLemma := c.lemmaPredicate(binding); isLemma {
		predicates = append(predicates, proof)
	}
	for _, predicate := range predicates {
		if predicate == nil {
			continue
		}
		mapPredNames(predicate, func(name types.PredName) types.PredicateExpr {
			if params[name.Name] {
				return name
			}
			id, known := c.scope.lookup(name.Name)
			if !known {
				return name
			}
			if owner := c.ownerOf(id.Module); owner != nil {
				if target, isBody := owner.totality.bodies[id.Name]; isBody {
					if _, isFunction := target.Value.(*Lambda); isFunction {
						call(functionRef{id.Module, id.Name})
					}
				}
			}
			return name
		})
	}
	return facts
}

type callTarget uint8

const (
	// targetOpaque is a callee the check does not follow: a local, a core kernel, a
	// constructor, or a name it cannot resolve.
	targetOpaque callTarget = iota
	targetFunction
	targetForeign
)

// classifyCallee says what a call to a name reaches. A name with no declaration is a
// local, so the call applies a function value.
func (c *Checker) classifyCallee(name *Name) (callTarget, functionRef) {
	id := name.Declaration
	if id.Module == "" || id.Module == coreModule {
		return targetOpaque, functionRef{}
	}
	owner := c.ownerOf(id.Module)
	if owner == nil {
		return targetOpaque, functionRef{}
	}
	if foreign, isForeign := owner.foreignMembers[id.Name]; isForeign && foreign.Name != "" {
		return targetForeign, functionRef{}
	}
	if binding, isBody := owner.totality.bodies[id.Name]; isBody {
		if _, isFunction := binding.Value.(*Lambda); isFunction {
			return targetFunction, functionRef{id.Module, id.Name}
		}
	}
	return targetOpaque, functionRef{}
}

// resultIsEffect reports whether a function type returns an Effect after every arrow.
func (c *Checker) resultIsEffect(t types.Type) bool {
	t = c.u.Resolve(t)
	for {
		function, ok := t.(types.Func)
		if !ok {
			break
		}
		t = c.u.Resolve(function.Result())
	}
	_, effect := effectResult(t)
	return effect
}

func effectResult(t types.Type) (types.Type, bool) {
	_, _, value, ok := types.EffectParts(t)
	return value, ok
}

func lambdaParameterSet(lambda *Lambda) map[string]bool {
	params := make(map[string]bool, len(lambda.Parameters))
	for _, name := range lambda.Parameters {
		params[name] = true
	}
	return params
}

// groupTermination returns why the recursion group of one of this module's functions
// may not terminate, or nil when it does.
func (c *Checker) groupTermination(name string) []*totalityProblem {
	group := c.totality.groupOf[name]
	if group == 0 {
		return nil
	}
	if problems, done := c.totality.terminates[group]; done {
		return problems
	}
	if c.totality.terminates == nil {
		c.totality.terminates = map[int][]*totalityProblem{}
	}
	problems := c.checkGroupMeasure(c.totality.groups[group-1])
	c.totality.terminates[group] = problems
	return problems
}

// recursiveCall is one call from a member of a group to a member of the same group.
type recursiveCall struct {
	caller *Binding
	call   *Call
	env    descentEnv
	site   callSite
}

type measureKind uint8

const (
	structuralMeasure measureKind = iota
	fallingIntMeasure
)

// checkGroupMeasure looks for the one measure of a recursion group, and when none
// works, names each call that does not descend under the best candidate.
func (c *Checker) checkGroupMeasure(members []string) []*totalityProblem {
	inGroup := make(map[string]bool, len(members))
	for _, member := range members {
		inGroup[member] = true
	}
	var calls []recursiveCall
	arity := -1
	for _, member := range members {
		binding, ok := c.totality.bodies[member]
		if !ok {
			continue
		}
		lambda, isFunction := binding.Value.(*Lambda)
		if !isFunction {
			continue
		}
		if arity < 0 || len(lambda.Parameters) < arity {
			arity = len(lambda.Parameters)
		}
		env := descentEnv{}
		for i, parameter := range lambda.Parameters {
			env[parameter] = nameFacts{param: i, part: -1}
		}
		walkDescent(lambda.Body, env, func(x Expr, env descentEnv) {
			call, isCall := x.(*Call)
			if !isCall {
				return
			}
			callee, isName := call.Function.(*Name)
			if !isName || callee.Declaration.Module != c.file || !inGroup[callee.Declaration.Name] {
				return
			}
			calls = append(calls, recursiveCall{caller: &binding, call: call, env: env, site: c.totality.sites[call]})
		})
	}
	if len(calls) == 0 {
		return nil
	}
	if arity < 0 {
		arity = 0
	}
	var best []*totalityProblem
	bestFailures := -1
	for position := 0; position < arity; position++ {
		for _, kind := range []measureKind{structuralMeasure, fallingIntMeasure} {
			// An int is never bound by a constructor pattern, so only the falling
			// measure can hold there, and the diagnostic names the one that can.
			if kind == structuralMeasure && c.isIntParameter(calls[0].caller.Type, position) {
				continue
			}
			var failures []*totalityProblem
			for _, rc := range calls {
				if reason, ok := c.descends(rc, position, kind, inGroup); !ok {
					failures = append(failures, c.nonDescending(rc, position, kind, members, reason))
				}
			}
			if len(failures) == 0 {
				return nil
			}
			if bestFailures < 0 || len(failures) < bestFailures {
				best, bestFailures = failures, len(failures)
			}
		}
	}
	if best != nil {
		return best
	}
	// A group of functions with no parameter has nothing to descend on.
	for _, rc := range calls {
		best = append(best, c.nonDescending(rc, 0, structuralMeasure, members, "the function has no parameter to descend on"))
	}
	return best
}

func (c *Checker) nonDescending(rc recursiveCall, position int, kind measureKind, members []string, reason string) *totalityProblem {
	measure := fmt.Sprintf("structural descent on parameter %d", position+1)
	if kind == fallingIntMeasure {
		measure = fmt.Sprintf("a falling int on parameter %d", position+1)
	}
	if position < len(rc.caller.Value.(*Lambda).Parameters) {
		measure += " (`" + rc.caller.Value.(*Lambda).Parameters[position] + "`)"
	}
	group := ""
	if len(members) > 1 {
		group = " of the recursive group " + strings.Join(members, ", ")
	}
	text := c.sourceSlice(rc.call.Span)
	return &totalityProblem{
		module:   c.file,
		function: rc.caller.Name,
		span:     rc.call.Span,
		message:  "does not terminate: the call `" + text + "` does not descend under the best measure" + group + ", " + measure + ": " + reason,
	}
}

// descends reports whether one recursive call descends under a measure, and when it
// does not, says why.
func (c *Checker) descends(rc recursiveCall, position int, kind measureKind, group map[string]bool) (string, bool) {
	if position >= len(rc.call.Arguments) {
		return "the call has no argument at that position", false
	}
	argument := rc.call.Arguments[position]
	text := c.sourceSlice(argument.Info().Span)
	if kind == structuralMeasure {
		name, isName := argument.(*Name)
		if isName {
			if facts, bound := rc.env[name.Text]; bound && facts.part == position {
				return "", true
			}
		}
		return "the argument `" + text + "` is not a variable that a match on that parameter bound inside a constructor pattern", false
	}
	parameters := rc.caller.Value.(*Lambda).Parameters
	if position >= len(parameters) || !c.isIntParameter(rc.caller.Type, position) {
		return "that parameter is not an int", false
	}
	if !fallsByLiteral(argument, rc.env, position) {
		return "the argument `" + text + "` is not that parameter minus a positive int literal", false
	}
	offset := len(rc.call.Arguments) - len(rc.site.arguments)
	if rc.site.arguments == nil || position < offset {
		return "the checker kept no facts for this call", false
	}
	nonNegative := &syntax.Binary{
		Operator: syntax.LessEqual,
		Left:     &syntax.Literal{Kind: syntax.IntLit, Value: "0"},
		Right:    rc.site.arguments[position-offset],
	}
	if !c.holdsAtSite(nonNegative, rc.site, group) {
		return "the decider cannot prove `" + text + " >= 0` at the call from the requires and the facts of its branch", false
	}
	return "", true
}

// holdsAtSite asks the decider whether a demand holds under the facts a call had,
// without the facts that state the result of a function in the group being checked.
func (c *Checker) holdsAtSite(demand syntax.Expr, site callSite, group map[string]bool) bool {
	known := make([]fact, 0, len(site.known))
	for _, f := range site.known {
		if !group[f.origin] {
			known = append(known, f)
		}
	}
	priorKnown, priorBranch, priorBounds := c.state.knownFacts, c.state.branchFacts, c.state.bounds
	c.state.knownFacts, c.state.branchFacts, c.state.bounds = known, site.branch, site.bounds
	defer func() { c.state.knownFacts, c.state.branchFacts, c.state.bounds = priorKnown, priorBranch, priorBounds }()
	return c.demandHolds(demand)
}

// isIntParameter reports whether the parameter at position has type int.
func (c *Checker) isIntParameter(function types.Type, position int) bool {
	signature, ok := c.u.Resolve(function).(types.Func)
	if !ok || position >= len(signature.Parameters()) {
		return false
	}
	t := c.u.Resolve(signature.Parameters()[position])
	for {
		slotted, ok := t.(types.Slotted)
		if !ok {
			return types.Equal(t, types.Int)
		}
		t = c.u.Resolve(slotted.Rest())
	}
}

// fallsByLiteral reports whether the argument is the caller's parameter at position
// minus a positive int literal.
func fallsByLiteral(argument Expr, env descentEnv, position int) bool {
	minus, ok := argument.(*Binary)
	if !ok || minus.Operator != syntax.Minus {
		return false
	}
	left, ok := minus.Left.(*Name)
	if !ok {
		return false
	}
	if facts, bound := env[left.Text]; !bound || facts.param != position {
		return false
	}
	right, ok := minus.Right.(*Literal)
	if !ok {
		return false
	}
	value, err := strconv.ParseInt(right.Value, 10, 64)
	return err == nil && value > 0
}

// nameFacts says what a name in a function's body stands for: param is the index of the
// caller's own parameter the name is, and part is the index of the parameter the name is
// a piece of, bound by a constructor pattern. Both are -1 when they do not apply.
type nameFacts struct{ param, part int }

// descentEnv maps the names in scope to what they stand for. A name that is not in the
// map is not a parameter and not a piece of one: a binder that shadows a parameter
// removes it. The map is never changed in place.
type descentEnv map[string]nameFacts

func (e descentEnv) without(names []string) descentEnv {
	if len(names) == 0 {
		return e
	}
	next := make(descentEnv, len(e))
	for name, facts := range e {
		next[name] = facts
	}
	for _, name := range names {
		delete(next, name)
	}
	return next
}

// root is the parameter a name is, or is a piece of.
func (e descentEnv) root(name string) (int, bool) {
	facts, ok := e[name]
	switch {
	case !ok:
		return 0, false
	case facts.param >= 0:
		return facts.param, true
	case facts.part >= 0:
		return facts.part, true
	}
	return 0, false
}

// constructorBound lists the names a pattern binds inside a constructor pattern.
func constructorBound(pattern syntax.Pattern) []string {
	switch pattern.Kind {
	case syntax.ConstructorPattern:
		return pattern.BoundNames()
	case syntax.OrPattern:
		var names []string
		for _, alternative := range pattern.Alternatives {
			names = append(names, constructorBound(alternative)...)
		}
		return names
	case syntax.ArrayPattern, syntax.TuplePattern:
		var names []string
		for _, element := range pattern.Elements {
			names = append(names, constructorBound(element)...)
		}
		return names
	}
	return nil
}

// walkDescent visits every node of a checked expression before its children, with the
// parameters and pieces of parameters that are in scope there. A binder that reuses
// the name of a parameter hides it from the nodes inside.
func walkDescent(x Expr, env descentEnv, visit func(Expr, descentEnv)) {
	if x == nil {
		return
	}
	visit(x, env)
	walk := func(child Expr) { walkDescent(child, env, visit) }
	switch n := x.(type) {
	case *Lambda:
		walkDescent(n.Body, env.without(n.Parameters), visit)
	case *Call:
		walk(n.Function)
		for _, argument := range n.Arguments {
			walk(argument)
		}
	case *Construct:
		for _, field := range n.Fields {
			walk(field.Value)
		}
	case *Record:
		for _, field := range n.Fields {
			walk(field.Value)
		}
	case *Update:
		walk(n.Base)
		for _, field := range n.Fields {
			walk(field.Value)
		}
	case *Select:
		walk(n.Value)
	case *Unary:
		walk(n.Operand)
	case *Binary:
		walk(n.Left)
		walk(n.Right)
	case *Range:
		walk(n.Lo)
		walk(n.Hi)
	case *If:
		walk(n.Condition)
		walk(n.Then)
		walk(n.Else)
	case *Match:
		walk(n.Value)
		scrutinee, isName := n.Value.(*Name)
		for _, arm := range n.Arms {
			armEnv := env.without(arm.Pattern.BoundNames())
			if isName {
				if root, ok := env.root(scrutinee.Text); ok {
					for _, name := range constructorBound(arm.Pattern) {
						armEnv = armEnv.with(name, nameFacts{param: -1, part: root})
					}
				}
			}
			walkDescent(arm.Guard, armEnv, visit)
			walkDescent(arm.Body, armEnv, visit)
		}
	case *Do:
		inner := env
		for _, step := range n.Steps {
			walkDescent(step.Value, inner, visit)
			if step.Name != "" {
				inner = inner.without([]string{step.Name})
			}
		}
	case *Let:
		inner := env
		for _, binding := range n.Bindings {
			walkDescent(binding.Value, inner, visit)
			inner = inner.without([]string{binding.Name})
		}
		walkDescent(n.Body, inner, visit)
	case *Provide:
		walk(n.LayersExpr)
		walk(n.Body)
	case *Array:
		for _, element := range n.Elements {
			walk(element.Value)
		}
	case *Tuple:
		for _, element := range n.Elements {
			walk(element)
		}
	}
}

// with returns a copy of the environment that also binds name.
func (e descentEnv) with(name string, facts nameFacts) descentEnv {
	next := make(descentEnv, len(e)+1)
	for key, value := range e {
		next[key] = value
	}
	next[name] = facts
	return next
}

// auditLemmaReferences rejects every reference to a top-level lemma that is not the callee
// of a direct call, in every expression the program owns (expressionRoots). A lemma passed on,
// bound or returned would be called where the totality check and the erasure of lemma calls
// cannot see it.
func (c *Checker) auditLemmaReferences(program *Program) {
	walkChecked(program, func(x, parent Expr) {
		name, ok := x.(*Name)
		if !ok || !c.isLemma(name.Declaration) {
			return
		}
		if program.Lemmas == nil {
			program.Lemmas = map[DeclarationID]bool{}
		}
		program.Lemmas[name.Declaration] = true
		if call, isCall := parent.(*Call); isCall && call.Function == x {
			return
		}
		c.report(name.Span, name.Text, "lemma `"+name.Text+"` is used as a value; lemmas are called directly, never passed, bound or returned", nil, nil)
	})
}

// isLemma reports whether a declaration is a top-level lemma.
func (c *Checker) isLemma(id DeclarationID) bool {
	if id.Module == "" {
		return false
	}
	owner := c.ownerOf(id.Module)
	if owner == nil {
		return false
	}
	body, ok := owner.totality.bodies[id.Name]
	if !ok {
		return false
	}
	_, lemma := owner.lemmaPredicate(body)
	return lemma
}
