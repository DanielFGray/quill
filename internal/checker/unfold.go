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

const (
	maxUnfoldRounds = 4
	maxUnfoldSteps  = 128
)

type unfoldFunction struct {
	id       DeclarationID
	name     string
	module   string
	body     syntax.Expr
	typ      types.Type
	bindings decider.Bindings
	// kindBinding says what the types show of a binding id of the definition's
	// module, answered by the module's own unifier.
	kindBinding func(id int) bindingKind
	// bindingType gives the type of a binding id of the definition, so a copy of the
	// binding keeps it. It is nil for a definition whose types are not at hand.
	bindingType  func(id int) types.Type
	identities   map[string]DeclarationID
	constructors map[string]constructor
}

// unfoldEntailment adds equations for certified calls before the decider runs.
// It uses the same facts and no case split: an unknown branch adds no equation.
func (c *Checker) unfoldEntailment(demand syntax.Expr, facts []syntax.Expr, pass string) bool {
	if !c.unfoldingEnabled || c.checkingTermination {
		// Array lengths are non-negative whether or not a lemma unfolds.
		roots := append([]syntax.Expr{demand}, facts...)
		withLengths := append(append([]syntax.Expr(nil), facts...), c.arrayLengthFacts(roots, facts)...)
		return decider.Entails(demand, withLengths, c.bindings, c.typing())
	}
	freshIDs := map[int]int{}
	demand = c.canonicalizeUnfoldNames(demand, c.identities, freshIDs)
	canonicalFacts := make([]syntax.Expr, len(facts))
	for i, fact := range facts {
		canonicalFacts[i] = c.canonicalizeUnfoldNames(fact, c.identities, freshIDs)
	}
	facts = canonicalFacts
	known := append([]syntax.Expr(nil), facts...)
	base := c.newFactBase()
	base.sync(known)
	var exposed []syntax.Expr
	unfolded := map[string]struct{}{}
	undecided := map[string]undecidedWalk{}
	bodies := map[string]syntax.Expr{}
	lengthFacts := map[string]struct{}{}
	work := &unfoldBudget{remaining: maxUnfoldSteps}
	trace := c.newUnfoldTrace(pass)
	roundCapped := false
	for round := 0; round < maxUnfoldRounds; round++ {
		trace.startRound(round)
		roots := append([]syntax.Expr{demand}, known...)
		roots = append(roots, exposed...)
		for _, fact := range c.arrayLengthFacts(roots, append(append([]syntax.Expr(nil), known...), exposed...)) {
			key := c.exprKey(fact)
			if _, present := lengthFacts[key]; !present {
				lengthFacts[key] = struct{}{}
				known = append(known, fact)
				base.sync(known)
				roots = append(roots, fact)
			}
		}
		exposed = nil
		added := false
		seenThisRound := map[string]struct{}{}
		for _, root := range roots {
			walkInnermostFirst(root, func(node syntax.Expr) bool {
				call, ok := node.(*syntax.Call)
				if !ok {
					return false
				}
				key := c.exprKey(call)
				if _, done := unfolded[key]; done {
					return false
				}
				if _, seen := seenThisRound[key]; seen {
					return false
				}
				seenThisRound[key] = struct{}{}
				definition, found := c.unfoldDefinition(call)
				// Only a call with a definition is an attempted unfolding; a primitive
				// such as Array.length costs nothing.
				if found && !work.spend() {
					return true
				}
				if !found {
					c.recordUnfoldHint(call)
					return false
				}
				right, expanded, discovered := c.undecidedOrUnfold(undecided, key, definition, call, base, work)
				trace.attempt(call, maxUnfoldSteps-work.remaining, expanded)
				exposed = append(exposed, discovered...)
				if work.exhausted {
					return true
				}
				if !expanded {
					return false
				}
				right = c.constructorTerms(right)
				unfolded[key] = struct{}{}
				bodies[key] = right
				known = append(known, &syntax.Binary{Operator: syntax.Equal, Left: call, Right: right, Identity: true})
				base.sync(known)
				known = append(known, c.unfoldedTruth(call, right, base)...)
				base.sync(known)
				added = true
				return false
			})
			if work.exhausted {
				break
			}
		}
		if work.exhausted || (round == maxUnfoldRounds-1 && c.hasPendingUnfold(demand, known, exposed, unfolded, seenThisRound)) {
			work.capped = true
			roundCapped = !work.exhausted
			break
		}
		if !added {
			if len(exposed) > 0 && round < maxUnfoldRounds-1 {
				continue
			}
			break
		}
	}
	if work.capped {
		c.unfoldCapHits++
	}
	for _, fact := range c.arrayLengthFacts(append([]syntax.Expr{demand}, known...), known) {
		if _, present := lengthFacts[c.exprKey(fact)]; !present {
			known = append(known, fact)
		}
	}
	base.sync(known)
	proved := base.plain.Entails(demand)
	if !proved {
		expanded, changed := c.expandBooleanCalls(demand, bodies, maxUnfoldRounds)
		proved = changed && base.plain.Entails(expanded)
	}
	if !proved || work.capped {
		trace.finish(work, roundCapped, known)
		c.keepTrace(trace)
	}
	return proved
}

// expandBooleanCalls replaces a call by its unfolded body where the call is a
// whole demand or an operand of and, or and not. The equation call == body is
// known, so the body holds exactly when the call does; the decider matches an atom
// only against facts, so a demand that is a recursive predicate is proved through
// its body. depth bounds the nesting of bodies that name further unfolded calls.
func (c *Checker) expandBooleanCalls(demand syntax.Expr, bodies map[string]syntax.Expr, depth int) (syntax.Expr, bool) {
	switch n := demand.(type) {
	case *syntax.Binary:
		if n.Operator != syntax.And && n.Operator != syntax.Or {
			return demand, false
		}
		left, leftChanged := c.expandBooleanCalls(n.Left, bodies, depth)
		right, rightChanged := c.expandBooleanCalls(n.Right, bodies, depth)
		if !leftChanged && !rightChanged {
			return demand, false
		}
		return &syntax.Binary{Operator: n.Operator, Left: left, Right: right}, true
	case *syntax.Unary:
		if n.Operator != syntax.Not {
			return demand, false
		}
		operand, changed := c.expandBooleanCalls(n.Operand, bodies, depth)
		if !changed {
			return demand, false
		}
		return &syntax.Unary{Operator: syntax.Not, Operand: operand}, true
	case *syntax.Call:
		body, ok := bodies[c.exprKey(n)]
		if !ok || depth == 0 {
			return demand, false
		}
		inner, _ := c.expandBooleanCalls(body, bodies, depth-1)
		return inner, true
	}
	return demand, false
}

// unfoldedTruth carries a known call atom into its definition. When the call
// holds, its unfolded body holds, and the decider then reads the body's
// conjuncts as facts. When the call is known false, the body is false. The
// equation `call == body` alone does not give this: the decider reads an
// equality as congruence, not as a statement about each conjunct.
func (c *Checker) unfoldedTruth(call *syntax.Call, body syntax.Expr, base *factBase) []syntax.Expr {
	if base.entails(call) {
		return []syntax.Expr{body}
	}
	if base.entails(&syntax.Unary{Operator: syntax.Not, Operand: call}) {
		return []syntax.Expr{&syntax.Unary{Operator: syntax.Not, Operand: body}}
	}
	return nil
}

type unfoldBudget struct {
	remaining int
	exhausted bool
	capped    bool
}

func (b *unfoldBudget) spend() bool {
	if b.remaining == 0 {
		b.exhausted = true
		b.capped = true
		return false
	}
	b.remaining--
	return true
}

func (c *Checker) hasPendingUnfold(demand syntax.Expr, facts, exposed []syntax.Expr, unfolded, seen map[string]struct{}) bool {
	roots := append([]syntax.Expr{demand}, facts...)
	roots = append(roots, exposed...)
	for _, root := range roots {
		if walkSyntaxUntil(root, func(node syntax.Expr) bool {
			call, ok := node.(*syntax.Call)
			if !ok {
				return false
			}
			key := c.exprKey(call)
			if _, done := unfolded[key]; done {
				return false
			}
			if _, tried := seen[key]; tried {
				return false
			}
			_, found := c.unfoldDefinition(call)
			return found
		}) {
			return true
		}
	}
	return false
}

func (c *Checker) unfoldDefinition(call *syntax.Call) (unfoldFunction, bool) {
	name, ok := call.Function.(*syntax.Name)
	if !ok || c.bindings[name] != 0 {
		return unfoldFunction{}, false
	}
	id, found := c.unfoldNameIDs[name.Text]
	if !found {
		id = c.identities[name.Text]
	}
	if id == (DeclarationID{}) {
		return unfoldFunction{}, false
	}
	definition, found := c.unfoldDefinitions[id]
	return definition, found
}

func (c *Checker) canonicalUnfoldName(id DeclarationID) string {
	// Source-module identity keeps an imported body's helper distinct from a
	// same-spelled declaration in the caller.
	name := "\x00unfold:" + id.Module + "\x00" + id.Name
	c.unfoldNameIDs[name] = id
	return name
}

func (c *Checker) canonicalizeUnfoldNames(expression syntax.Expr, identities map[string]DeclarationID, freshIDs map[int]int) syntax.Expr {
	definition := unfoldFunction{bindings: c.bindings, kindBinding: c.bindingKindOf, bindingType: func(id int) types.Type { return c.bindingTypes[id] }, identities: identities, constructors: c.constructors}
	return c.cloneForUnfold(definition, expression, nil, freshIDs)
}

// recordUnfoldHint notes why a call in a Proof goal has no definition to unfold.
// The call stays an atom for congruence; the note surfaces only if the goal fails.
func (c *Checker) recordUnfoldHint(call *syntax.Call) {
	if !isProofResult(c.env[c.currentBindingName]) || c.checkingTermination {
		return
	}
	name, direct := call.Function.(*syntax.Name)
	if !direct {
		return
	}
	callee := syntaxExprName(call.Function)
	if id, found := c.unfoldNameIDs[name.Text]; found {
		callee = id.Name
	}
	why := "no total definition is available"
	if c.foreignMembers[name.Text].Name != "" || c.foreignMembers[callee].Name != "" {
		why = "the call crosses a foreign boundary"
	} else if function, defined := c.localFunctionFor(name.Text); defined {
		if effect := c.effectInSourceBody(function.body); effect != "" {
			why = "its body calls " + effect + " and is not pure"
		} else if !c.pureCall(call) {
			why = "the function is effectful"
		} else {
			why = "the termination check did not accept the function"
		}
	} else if c.isCurrentParameter(name.Text) {
		why = "the callee is a local value"
	} else {
		return
	}
	hint := "cannot unfold " + callee + ": " + why
	if !slices.Contains(c.unfoldHints, hint) {
		c.unfoldHints = append(c.unfoldHints, hint)
	}
}

// unfoldHintText is the suffix a failed goal's diagnostic carries.
func (c *Checker) unfoldHintText() string {
	if len(c.unfoldHints) == 0 {
		return ""
	}
	return " (hint: " + strings.Join(c.unfoldHints, "; ") + ")"
}

func (c *Checker) localFunctionFor(name string) (unfoldFunction, bool) {
	if function, found := c.localFunctions[name]; found {
		return function, true
	}
	if id, found := c.unfoldNameIDs[name]; found {
		for _, function := range c.localFunctions {
			if function.id == id {
				return function, true
			}
		}
	}
	return unfoldFunction{}, false
}

func (c *Checker) isCurrentParameter(name string) bool {
	for _, declaration := range c.currentDeclarations {
		var declName string
		var body syntax.Expr
		switch d := declaration.(type) {
		case *syntax.ValueDecl:
			declName, body = d.Name, d.Body
		case *syntax.RecDecl:
			declName, body = d.Name, d.Body
		}
		if declName != c.currentBindingName {
			continue
		}
		parameters, _ := functionBody(body)
		for _, parameter := range parameters {
			if parameter.Name == name {
				return true
			}
		}
	}
	return false
}

// undecidedWalk is an unfolding that stopped at a branch the facts did not decide.
type undecidedWalk struct {
	// generation is how many facts the base held when the walk ran.
	generation int
	// steps is what the walk spent from the budget.
	steps      int
	discovered []syntax.Expr
}

// undecidedOrUnfold unfolds a call. A call whose walk stopped at an undecided
// branch is tried again in each later round, and while the base holds the same
// facts the walk stops at the same branch. The repeat then returns the stored
// discoveries and charges the stored steps, so the budget, the trace and the
// rounds are what a repeated walk would give. A budget that cannot cover the
// stored steps runs the walk, which stops where the budget ends.
func (c *Checker) undecidedOrUnfold(undecided map[string]undecidedWalk, key string, definition unfoldFunction, call *syntax.Call, base *factBase, work *unfoldBudget) (syntax.Expr, bool, []syntax.Expr) {
	generation := len(base.converted)
	if prior, ok := undecided[key]; ok && prior.generation == generation && work.remaining >= prior.steps {
		work.remaining -= prior.steps
		return nil, false, prior.discovered
	}
	before := work.remaining
	right, expanded, discovered := c.unfoldCall(definition, call, base, work)
	if !expanded && !work.exhausted {
		undecided[key] = undecidedWalk{generation: generation, steps: before - work.remaining, discovered: discovered}
	}
	return right, expanded, discovered
}

func (c *Checker) unfoldCall(definition unfoldFunction, call *syntax.Call, facts *factBase, work *unfoldBudget) (syntax.Expr, bool, []syntax.Expr) {
	parameters, body := functionBody(definition.body)
	if len(parameters) != len(call.Arguments) {
		return nil, false, nil
	}
	substitutions := map[int]syntax.Expr{}
	for i, parameter := range parameters {
		id, found := c.bindingInBody(definition.bindings, body, parameter.Name)
		if !found {
			continue
		}
		substitutions[id] = call.Arguments[i]
	}
	ids := map[int]int{}
	var discovered []syntax.Expr
	right, ok := c.unfoldBody(definition, body, substitutions, ids, facts, &discovered, work)
	return right, ok, discovered
}

func (c *Checker) unfoldBody(definition unfoldFunction, expression syntax.Expr, substitutions map[int]syntax.Expr, freshIDs map[int]int, facts *factBase, discovered *[]syntax.Expr, work *unfoldBudget) (syntax.Expr, bool) {
	switch n := expression.(type) {
	case *syntax.IfExpr:
		if !work.spend() {
			return nil, false
		}
		condition := c.cloneForUnfold(definition, n.Condition, substitutions, freshIDs)
		known := facts.entails(condition)
		if known {
			return c.unfoldBody(definition, n.Then, substitutions, freshIDs, facts, discovered, work)
		}
		negated := &syntax.Unary{ExprInfo: n.ExprInfo, Operator: syntax.Not, Operand: condition}
		if facts.entails(negated) {
			return c.unfoldBody(definition, n.Else, substitutions, freshIDs, facts, discovered, work)
		}
		*discovered = append(*discovered, condition)
		return nil, false
	case *syntax.MatchExpr:
		if !work.spend() {
			return nil, false
		}
		scrutinee := c.cloneForUnfold(definition, n.Value, substitutions, freshIDs)
		if len(n.Arms) > 0 && n.Arms[0].Pattern.Kind == syntax.ArrayPattern {
			return c.unfoldArrayMatch(definition, n, scrutinee, substitutions, freshIDs, facts, discovered, work)
		}
		constructor, found := c.knownConstructor(scrutinee, facts)
		if !found {
			*discovered = append(*discovered, scrutinee)
			return nil, false
		}
		for _, arm := range n.Arms {
			patternName := arm.Pattern.Name
			if id := definition.identities[patternName]; id != (DeclarationID{}) {
				patternName = c.canonicalUnfoldName(id)
			}
			if arm.Pattern.Kind != syntax.ConstructorPattern || patternName != constructorName(constructor) {
				continue
			}
			branch := cloneSubstitutions(substitutions)
			for _, field := range arm.Pattern.Fields {
				value, present := constructorField(constructor, field.Name)
				if !present {
					continue
				}
				if id, ok := c.bindingInBody(definition.bindings, arm.Body, field.Binding.Name); ok {
					branch[id] = value
				}
			}
			return c.unfoldBody(definition, arm.Body, branch, freshIDs, facts, discovered, work)
		}
		return nil, false
	case *syntax.LetExpr:
		branch := cloneSubstitutions(substitutions)
		for _, binding := range n.Bindings {
			value, ok := c.unfoldBody(definition, binding.Value, branch, freshIDs, facts, discovered, work)
			if !ok {
				value = c.cloneForUnfold(definition, binding.Value, branch, freshIDs)
			}
			if id, found := c.bindingInBody(definition.bindings, n.Body, binding.Name); found {
				branch[id] = value
			}
		}
		return c.unfoldBody(definition, n.Body, branch, freshIDs, facts, discovered, work)
	case *syntax.Lambda:
		return c.cloneForUnfold(definition, expression, substitutions, freshIDs), true
	default:
		return c.cloneForUnfold(definition, expression, substitutions, freshIDs), true
	}
}

func (c *Checker) knownConstructor(scrutinee syntax.Expr, base *factBase) (*syntax.Construct, bool) {
	// A scrutinee written as a constructor needs no fact to name its shape.
	if construct, ok := scrutinee.(*syntax.Construct); ok {
		return construct, true
	}
	candidates := base.constructs
	if len(candidates) == 0 {
		return nil, false
	}
	// One closure answers every candidate; a candidate is the constructor when
	// the facts entail it equal to the scrutinee, as base.entails reads a demand.
	answers := base.equalities(scrutinee, base.constructTerms)
	for i, answered := range answers {
		if answered {
			return candidates[i], true
		}
	}
	return nil, false
}

func expandFacts(c *Checker, facts []syntax.Expr) []syntax.Expr {
	result := make([]syntax.Expr, len(facts))
	for i, fact := range facts {
		result[i] = c.expandPredicateAlias(fact)
	}
	return result
}

func functionBody(expression syntax.Expr) ([]syntax.Binding, syntax.Expr) {
	var parameters []syntax.Binding
	for {
		lambda, ok := expression.(*syntax.Lambda)
		if !ok {
			return parameters, expression
		}
		parameters = append(parameters, lambda.Parameters...)
		expression = lambda.Body
	}
}

// bindingInBody finds the binding id that name has inside body: the least id of
// an occurrence of name within the body's span. A body's bindings are fixed once
// its module is checked, and a clone takes a fresh, larger id, so a found id is
// kept for the next unfolding of the same body.
func (c *Checker) bindingInBody(bindings decider.Bindings, body syntax.Expr, name string) (int, bool) {
	key := bodyName{body, name}
	if id, cached := c.bodyBindings[key]; cached {
		return id, true
	}
	id, found := bindingInBody(bindings, body, name)
	if found {
		if c.bodyBindings == nil {
			c.bodyBindings = map[bodyName]int{}
		}
		c.bodyBindings[key] = id
	}
	return id, found
}

type bodyName struct {
	body syntax.Expr
	name string
}

func bindingInBody(bindings decider.Bindings, body syntax.Expr, name string) (int, bool) {
	span := body.Info().Span
	var id int
	found := false
	for occurrence, binding := range bindings {
		at := occurrence.Info().Span
		if occurrence.Text != name || at.Start.Offset < span.Start.Offset || at.End.Offset > span.End.Offset {
			continue
		}
		if !found || binding < id {
			id, found = binding, true
		}
	}
	return id, found
}

func (c *Checker) cloneForUnfold(definition unfoldFunction, expression syntax.Expr, substitutions map[int]syntax.Expr, freshIDs map[int]int) syntax.Expr {
	if expression == nil {
		return nil
	}
	switch n := expression.(type) {
	case *syntax.Name:
		if term, constructor := constructorValue(n, nil, definition.constructors, definition.bindings); constructor {
			return c.cloneForUnfold(definition, term, substitutions, freshIDs)
		}
		return c.cloneUnfoldName(definition, n, substitutions, freshIDs)
	case *syntax.Literal:
		return &syntax.Literal{ExprInfo: n.ExprInfo, Kind: n.Kind, Value: n.Value}
	case *syntax.Call:
		if name, ok := n.Function.(*syntax.Name); ok {
			if term, constructor := constructorValue(name, n.Arguments, definition.constructors, definition.bindings); constructor {
				term.ExprInfo = n.ExprInfo
				return c.cloneForUnfold(definition, term, substitutions, freshIDs)
			}
		}
		arguments := make([]syntax.Expr, len(n.Arguments))
		for i, argument := range n.Arguments {
			arguments[i] = c.cloneForUnfold(definition, argument, substitutions, freshIDs)
		}
		return c.copyCallType(n, &syntax.Call{ExprInfo: n.ExprInfo, Function: c.cloneForUnfold(definition, n.Function, substitutions, freshIDs), Arguments: arguments})
	case *syntax.Construct:
		fields := make([]syntax.PayloadField, len(n.Fields))
		for i, field := range n.Fields {
			fields[i] = syntax.PayloadField{Span: field.Span, Name: field.Name, Value: c.cloneForUnfold(definition, field.Value, substitutions, freshIDs)}
		}
		// The constructor's identifier names its declaration; its fields hold values.
		var constructor syntax.Expr
		if name, ok := n.Constructor.(*syntax.Name); ok {
			constructor = c.cloneUnfoldName(definition, name, substitutions, freshIDs)
		} else {
			constructor = c.cloneForUnfold(definition, n.Constructor, substitutions, freshIDs)
		}
		return &syntax.Construct{ExprInfo: n.ExprInfo, Constructor: constructor, Fields: fields}
	case *syntax.RecordExpr:
		fields := make([]syntax.PayloadField, len(n.Fields))
		for i, field := range n.Fields {
			fields[i] = syntax.PayloadField{Span: field.Span, Name: field.Name, Value: c.cloneForUnfold(definition, field.Value, substitutions, freshIDs)}
		}
		return &syntax.RecordExpr{ExprInfo: n.ExprInfo, Base: c.cloneForUnfold(definition, n.Base, substitutions, freshIDs), Fields: fields}
	case *syntax.Select:
		return &syntax.Select{ExprInfo: n.ExprInfo, Value: c.cloneForUnfold(definition, n.Value, substitutions, freshIDs), Field: n.Field}
	case *syntax.Unary:
		return &syntax.Unary{ExprInfo: n.ExprInfo, Operator: n.Operator, Operand: c.cloneForUnfold(definition, n.Operand, substitutions, freshIDs)}
	case *syntax.Binary:
		return &syntax.Binary{ExprInfo: n.ExprInfo, Operator: n.Operator, Left: c.cloneForUnfold(definition, n.Left, substitutions, freshIDs), Right: c.cloneForUnfold(definition, n.Right, substitutions, freshIDs), Identity: n.Identity}
	case *syntax.RangeExpr:
		return &syntax.RangeExpr{ExprInfo: n.ExprInfo, Lo: c.cloneForUnfold(definition, n.Lo, substitutions, freshIDs), Hi: c.cloneForUnfold(definition, n.Hi, substitutions, freshIDs)}
	case *syntax.Array:
		elements := make([]syntax.ArrayElement, len(n.Elements))
		for i, element := range n.Elements {
			elements[i] = syntax.ArrayElement{Value: c.cloneForUnfold(definition, element.Value, substitutions, freshIDs), Spread: element.Spread}
		}
		return &syntax.Array{ExprInfo: n.ExprInfo, Elements: elements}
	case *syntax.IfExpr:
		return &syntax.IfExpr{ExprInfo: n.ExprInfo, Condition: c.cloneForUnfold(definition, n.Condition, substitutions, freshIDs), Then: c.cloneForUnfold(definition, n.Then, substitutions, freshIDs), Else: c.cloneForUnfold(definition, n.Else, substitutions, freshIDs)}
	case *syntax.MatchExpr:
		arms := make([]syntax.Arm, len(n.Arms))
		copy(arms, n.Arms)
		for i := range arms {
			arms[i].Body = c.cloneForUnfold(definition, n.Arms[i].Body, substitutions, freshIDs)
		}
		return &syntax.MatchExpr{ExprInfo: n.ExprInfo, Value: c.cloneForUnfold(definition, n.Value, substitutions, freshIDs), Arms: arms}
	case *syntax.LetExpr:
		bindings := make([]syntax.LetBinding, len(n.Bindings))
		copy(bindings, n.Bindings)
		for i := range bindings {
			bindings[i].Value = c.cloneForUnfold(definition, n.Bindings[i].Value, substitutions, freshIDs)
		}
		return &syntax.LetExpr{ExprInfo: n.ExprInfo, Bindings: bindings, Body: c.cloneForUnfold(definition, n.Body, substitutions, freshIDs)}
	case *syntax.DoExpr:
		steps := make([]syntax.Step, len(n.Steps))
		copy(steps, n.Steps)
		for i := range steps {
			steps[i].Value = c.cloneForUnfold(definition, n.Steps[i].Value, substitutions, freshIDs)
		}
		return &syntax.DoExpr{ExprInfo: n.ExprInfo, Steps: steps, Result: c.cloneForUnfold(definition, n.Result, substitutions, freshIDs)}
	case *syntax.ProvideExpr:
		return &syntax.ProvideExpr{ExprInfo: n.ExprInfo, Layers: c.cloneForUnfold(definition, n.Layers, substitutions, freshIDs), Body: c.cloneForUnfold(definition, n.Body, substitutions, freshIDs)}
	default:
		return expression
	}
}

func (c *Checker) cloneUnfoldName(definition unfoldFunction, name *syntax.Name, substitutions map[int]syntax.Expr, freshIDs map[int]int) syntax.Expr {
	if id := definition.bindings[name]; id != 0 {
		if replacement, ok := substitutions[id]; ok {
			return cloneCallerExpr(replacement, c.bindings)
		}
		if freshIDs[id] == 0 {
			c.bindingSeq++
			freshIDs[id] = c.bindingSeq
			if definition.kindBinding != nil {
				c.clonedKinds[c.bindingSeq] = definition.kindBinding(id)
			}
			if definition.bindingType != nil {
				if typ := definition.bindingType(id); typ != nil {
					c.bindingTypes[c.bindingSeq] = typ
				}
			}
		}
		out := &syntax.Name{ExprInfo: name.ExprInfo, Text: name.Text, Kind: name.Kind}
		c.bindings[out] = freshIDs[id]
		return out
	}
	if declaration := definition.identities[name.Text]; declaration != (DeclarationID{}) {
		return &syntax.Name{ExprInfo: name.ExprInfo, Text: c.canonicalUnfoldName(declaration), Kind: name.Kind}
	}
	return &syntax.Name{ExprInfo: name.ExprInfo, Text: name.Text, Kind: name.Kind}
}

func cloneCallerExpr(expression syntax.Expr, bindings decider.Bindings) syntax.Expr {
	if name, ok := expression.(*syntax.Name); ok {
		copy := &syntax.Name{ExprInfo: name.ExprInfo, Text: name.Text, Kind: name.Kind}
		if id := bindings[name]; id != 0 {
			bindings[copy] = id
		}
		return copy
	}
	return expression
}

func cloneSubstitutions(source map[int]syntax.Expr) map[int]syntax.Expr {
	clone := make(map[int]syntax.Expr, len(source)+1)
	for id, expression := range source {
		clone[id] = expression
	}
	return clone
}

func walkSyntaxUntil(expression syntax.Expr, visit func(syntax.Expr) bool) bool {
	stack := []syntax.Expr{expression}
	for len(stack) > 0 {
		last := len(stack) - 1
		node := stack[last]
		stack = stack[:last]
		if node == nil {
			continue
		}
		if visit(node) {
			return true
		}
		children := syntaxChildren(node)
		for i := len(children) - 1; i >= 0; i-- {
			stack = append(stack, children[i])
		}
	}
	return false
}

func syntaxChildren(expression syntax.Expr) []syntax.Expr {
	var children []syntax.Expr
	add := func(child syntax.Expr) {
		if child != nil {
			children = append(children, child)
		}
	}
	switch n := expression.(type) {
	case *syntax.Lambda:
		add(n.Body)
	case *syntax.Call:
		add(n.Function)
		children = append(children, n.Arguments...)
	case *syntax.Construct:
		add(n.Constructor)
		for _, field := range n.Fields {
			add(field.Value)
		}
	case *syntax.RecordExpr:
		add(n.Base)
		for _, field := range n.Fields {
			add(field.Value)
		}
	case *syntax.Select:
		add(n.Value)
	case *syntax.Unary:
		add(n.Operand)
	case *syntax.Binary:
		add(n.Left)
		add(n.Right)
	case *syntax.RangeExpr:
		add(n.Lo)
		add(n.Hi)
	case *syntax.Array:
		for _, element := range n.Elements {
			add(element.Value)
		}
	case *syntax.IfExpr:
		add(n.Condition)
		add(n.Then)
		add(n.Else)
	case *syntax.MatchExpr:
		add(n.Value)
		for _, arm := range n.Arms {
			add(arm.Body)
		}
	case *syntax.LetExpr:
		for _, binding := range n.Bindings {
			add(binding.Value)
		}
		add(n.Body)
	case *syntax.DoExpr:
		for _, step := range n.Steps {
			add(step.Value)
		}
		add(n.Result)
	case *syntax.ProvideExpr:
		add(n.Layers)
		add(n.Body)
	}
	return children
}

// exprKey is structuralExprKey over this checker's bindings, computed once per node.
func (c *Checker) exprKey(expression syntax.Expr) string {
	if key, ok := c.exprKeys[expression]; ok {
		return key
	}
	key := structuralExprKey(expression, c.bindings)
	c.exprKeys[expression] = key
	return key
}

func structuralExprKey(expression syntax.Expr, bindings decider.Bindings) string {
	var key strings.Builder
	writeExprKey(&key, expression, bindings)
	return key.String()
}

func writeExprKey(key *strings.Builder, expression syntax.Expr, bindings decider.Bindings) {
	writeText := func(value string) {
		key.WriteString(strconv.Itoa(len(value)))
		key.WriteByte(':')
		key.WriteString(value)
	}
	switch n := expression.(type) {
	case *syntax.Name:
		key.WriteByte('n')
		key.WriteString(strconv.Itoa(bindings[n]))
		key.WriteByte(':')
		writeText(n.Text)
	case *syntax.Literal:
		key.WriteByte('l')
		key.WriteString(strconv.Itoa(int(n.Kind)))
		key.WriteByte(':')
		writeText(n.Value)
	case *syntax.Call:
		key.WriteByte('c')
		writeExprKey(key, n.Function, bindings)
		for _, argument := range n.Arguments {
			writeExprKey(key, argument, bindings)
		}
		key.WriteByte(';')
	case *syntax.Construct:
		key.WriteByte('C')
		writeExprKey(key, n.Constructor, bindings)
		writeFieldsKey(key, n.Fields, bindings)
	case *syntax.RecordExpr:
		key.WriteByte('r')
		writeExprKey(key, n.Base, bindings)
		writeFieldsKey(key, n.Fields, bindings)
	case *syntax.Select:
		key.WriteByte('s')
		writeText(n.Field)
		writeExprKey(key, n.Value, bindings)
	case *syntax.Unary:
		key.WriteByte('u')
		key.WriteString(strconv.Itoa(int(n.Operator)))
		key.WriteByte(':')
		writeExprKey(key, n.Operand, bindings)
	case *syntax.Binary:
		key.WriteByte('b')
		key.WriteString(strconv.Itoa(int(n.Operator)))
		key.WriteByte(':')
		writeExprKey(key, n.Left, bindings)
		writeExprKey(key, n.Right, bindings)
	case *syntax.RangeExpr:
		key.WriteByte('g')
		writeExprKey(key, n.Lo, bindings)
		writeExprKey(key, n.Hi, bindings)
	case *syntax.Array:
		key.WriteByte('a')
		for _, element := range n.Elements {
			key.WriteString(strconv.FormatBool(element.Spread))
			writeExprKey(key, element.Value, bindings)
		}
		key.WriteByte(';')
	case *syntax.IfExpr:
		key.WriteByte('i')
		writeExprKey(key, n.Condition, bindings)
		writeExprKey(key, n.Then, bindings)
		writeExprKey(key, n.Else, bindings)
	case *syntax.MatchExpr:
		key.WriteByte('m')
		writeExprKey(key, n.Value, bindings)
		for _, arm := range n.Arms {
			writePatternKey(key, arm.Pattern)
			writeExprKey(key, arm.Body, bindings)
		}
		key.WriteByte(';')
	case *syntax.LetExpr:
		key.WriteByte('t')
		for _, binding := range n.Bindings {
			writeText(binding.Name)
			writeExprKey(key, binding.Value, bindings)
		}
		writeExprKey(key, n.Body, bindings)
	case *syntax.DoExpr:
		key.WriteByte('d')
		for _, step := range n.Steps {
			if step.Binding != nil {
				writeText(step.Binding.Name)
			}
			writeExprKey(key, step.Value, bindings)
		}
		writeExprKey(key, n.Result, bindings)
		key.WriteByte(';')
	case *syntax.ProvideExpr:
		key.WriteByte('p')
		writeExprKey(key, n.Layers, bindings)
		writeExprKey(key, n.Body, bindings)
	default:
		key.WriteByte('?')
		key.WriteString(fmt.Sprintf("%T", expression))
	}
}

func writeFieldsKey(key *strings.Builder, fields []syntax.PayloadField, bindings decider.Bindings) {
	for _, field := range fields {
		key.WriteString(strconv.Itoa(len(field.Name)))
		key.WriteByte(':')
		key.WriteString(field.Name)
		writeExprKey(key, field.Value, bindings)
	}
	key.WriteByte(';')
}

func writePatternKey(key *strings.Builder, pattern syntax.Pattern) {
	key.WriteString(strconv.Itoa(int(pattern.Kind)))
	key.WriteByte(':')
	key.WriteString(pattern.Name)
	key.WriteByte(':')
	if pattern.Binding != nil {
		key.WriteString(pattern.Binding.Name)
	}
	for _, field := range pattern.Fields {
		key.WriteString(field.Name)
		key.WriteByte('=')
		key.WriteString(field.Binding.Name)
	}
	for _, element := range pattern.Elements {
		writePatternKey(key, element)
	}
	key.WriteByte(';')
}

func constructorName(construct *syntax.Construct) string {
	name, _ := construct.Constructor.(*syntax.Name)
	if name == nil {
		return ""
	}
	return name.Text
}

func constructorField(construct *syntax.Construct, name string) (syntax.Expr, bool) {
	for _, field := range construct.Fields {
		if field.Name == name {
			return field.Value, true
		}
	}
	return nil, false
}

func (c *Checker) unfoldableType(t types.Type) bool {
	if !c.pureType(t) || isProofResult(t) {
		return false
	}
	return true
}

func (c *Checker) pureType(t types.Type) bool {
	for {
		function, ok := c.u.Resolve(t).(types.Func)
		if !ok {
			break
		}
		t = function.Result()
	}
	_, _, _, effectful := types.EffectParts(c.u.Resolve(t))
	return !effectful
}

// arrayLengthFacts states what the language fixes about array lengths. Every length
// the demand or the facts mention is at least 0, and the length of an array literal
// is its element count plus the lengths of its spreads. A term that an established
// fact equates with an array literal has the literal's length; roots only say which
// lengths occur.
func (c *Checker) arrayLengthFacts(roots, established []syntax.Expr) []syntax.Expr {
	var bounds []syntax.Expr
	seen := map[string]struct{}{}
	literals := c.equatedLiterals(established)
	for _, root := range roots {
		walkSyntaxUntil(root, func(node syntax.Expr) bool {
			call, ok := node.(*syntax.Call)
			if !ok || !c.isArrayLength(call) {
				return false
			}
			key := c.exprKey(call)
			if _, done := seen[key]; !done {
				seen[key] = struct{}{}
				bounds = append(bounds, &syntax.Binary{Operator: syntax.LessEqual, Left: &syntax.Literal{Kind: syntax.IntLit, Value: "0"}, Right: call})
				if equation, ok := c.literalLengthEquation(call); ok {
					bounds = append(bounds, equation)
				}
				// A term known equal to a literal has the literal's length.
				for _, literal := range literals[c.exprKey(call.Arguments[0])] {
					literalLength := &syntax.Call{Function: call.Function, Arguments: []syntax.Expr{literal}}
					bounds = append(bounds, &syntax.Binary{Operator: syntax.Equal, Left: call, Right: literalLength, Identity: true})
					if equation, ok := c.literalLengthEquation(literalLength); ok {
						bounds = append(bounds, equation)
					}
				}
			}
			return false
		})
	}
	return bounds
}

// equatedLiterals maps the key of each term that an established fact equates
// with an array literal, on either side, to those literals. A fact is read
// through `and` only: an equation under `not`, `or`, `if`, `match` or a lambda
// is not established, and the demand is not a fact.
func (c *Checker) equatedLiterals(established []syntax.Expr) map[string][]*syntax.Array {
	literals := map[string][]*syntax.Array{}
	for _, fact := range established {
		for _, conjunct := range syntaxConjuncts(fact) {
			binary, ok := conjunct.(*syntax.Binary)
			if !ok || binary.Operator != syntax.Equal {
				continue
			}
			for _, sides := range [][2]syntax.Expr{{binary.Left, binary.Right}, {binary.Right, binary.Left}} {
				if literal, ok := sides[1].(*syntax.Array); ok {
					if _, isLiteral := sides[0].(*syntax.Array); !isLiteral {
						key := c.exprKey(sides[0])
						literals[key] = append(literals[key], literal)
					}
				}
			}
		}
	}
	return literals
}

func (c *Checker) isArrayLength(call *syntax.Call) bool {
	member, ok := call.Function.(*syntax.Select)
	if !ok || member.Field != "length" || len(call.Arguments) != 1 {
		return false
	}
	qualifier, ok := member.Value.(*syntax.Name)
	if !ok {
		return false
	}
	if id, canonical := c.unfoldNameIDs[qualifier.Text]; canonical {
		return id == CoreArrayDeclarationID
	}
	return qualifier.Text == "Array" && c.bindings[qualifier] == 0
}

// literalLengthEquation states the length of an array literal: each element adds
// one, and a spread adds the length of the array it spreads.
func (c *Checker) literalLengthEquation(length *syntax.Call) (syntax.Expr, bool) {
	array, ok := length.Arguments[0].(*syntax.Array)
	if !ok {
		return nil, false
	}
	count := 0
	var spreads []syntax.Expr
	for _, element := range array.Elements {
		if element.Spread {
			spreads = append(spreads, &syntax.Call{Function: length.Function, Arguments: []syntax.Expr{element.Value}})
		} else {
			count++
		}
	}
	var total syntax.Expr = &syntax.Literal{Kind: syntax.IntLit, Value: strconv.Itoa(count)}
	for _, spread := range spreads {
		total = &syntax.Binary{Operator: syntax.Plus, Left: total, Right: spread}
	}
	return &syntax.Binary{Operator: syntax.Equal, Left: length, Right: total, Identity: true}, true
}

// unfoldArrayMatch selects the arm of a match on an array whose shape a fact
// states, as `xs == [a, ...rest]`. An arm is skipped only when the literal's
// length rules it out and taken only when the literal's length guarantees it, so
// an undecided shape adds no equation.
func (c *Checker) unfoldArrayMatch(definition unfoldFunction, match *syntax.MatchExpr, scrutinee syntax.Expr, substitutions map[int]syntax.Expr, freshIDs map[int]int, facts *factBase, discovered *[]syntax.Expr, work *unfoldBudget) (syntax.Expr, bool) {
	literal := c.knownArray(scrutinee, facts)
	if literal == nil {
		*discovered = append(*discovered, scrutinee)
		return nil, false
	}
	prefix := 0 // elements before the first spread: the literal has at least this many
	exact := true
	for _, element := range literal.Elements {
		if element.Spread {
			exact = false
			break
		}
		prefix++
	}
	for _, arm := range match.Arms {
		fixed, rest := arm.Pattern.Shape()
		taken := (!rest && exact && fixed == len(literal.Elements)) || (rest && fixed <= prefix)
		excluded := (!rest && fixed < prefix) || (!rest && exact && fixed != len(literal.Elements)) || (rest && exact && fixed > len(literal.Elements))
		if !taken {
			if excluded {
				continue
			}
			return nil, false
		}
		branch := cloneSubstitutions(substitutions)
		position := 0
		for _, element := range arm.Pattern.Elements {
			switch element.Kind {
			case syntax.VariablePattern:
				if id, ok := c.bindingInBody(definition.bindings, arm.Body, element.Binding.Name); ok {
					branch[id] = literal.Elements[position].Value
				}
				position++
			case syntax.RestPattern:
				if element.Binding == nil {
					continue
				}
				remaining := literal.Elements[position:]
				var value syntax.Expr = &syntax.Array{Elements: remaining}
				if len(remaining) == 1 && remaining[0].Spread {
					value = remaining[0].Value
				}
				if id, ok := c.bindingInBody(definition.bindings, arm.Body, element.Binding.Name); ok {
					branch[id] = value
				}
			default:
				return nil, false
			}
		}
		return c.unfoldBody(definition, arm.Body, branch, freshIDs, facts, discovered, work)
	}
	return nil, false
}

// knownArray finds an array literal the facts equal to the scrutinee.
func (c *Checker) knownArray(scrutinee syntax.Expr, base *factBase) *syntax.Array {
	for _, candidate := range base.arrays {
		if base.entails(&syntax.Binary{Operator: syntax.Equal, Left: scrutinee, Right: candidate}) {
			return candidate
		}
	}
	return nil
}

// walkInnermostFirst visits every node with its descendants before it, so a
// nested call `f(g(x))` unfolds g first and f can read the result in one round.
func walkInnermostFirst(expression syntax.Expr, visit func(syntax.Expr) bool) bool {
	var nodes []syntax.Expr
	walkSyntaxUntil(expression, func(node syntax.Expr) bool {
		nodes = append(nodes, node)
		return false
	})
	for i := len(nodes) - 1; i >= 0; i-- {
		if visit(nodes[i]) {
			return true
		}
	}
	return false
}
