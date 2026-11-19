package checker

import (
	"quill/internal/syntax"
	"quill/internal/types"
)

type blockMonadMode uint8

const (
	blockMonadNone blockMonadMode = iota
	blockMonadEffect
	blockMonadGeneric
)

type blockInference struct {
	steps        []Step
	last         types.Type
	effects      []types.Type
	requirements []types.Type
	monad        types.Type
	// first is the type of the block's first monadic step, so a step of another
	// kind can name both types.
	first types.Type
	mode  blockMonadMode
}

func (c *Checker) inferDo(expression *syntax.DoExpr, local map[string]localBinding, expected types.Type) Expr {
	child := copyEnv(local)
	state := blockInference{steps: make([]Step, 0, len(expression.Steps)+1), last: types.Unit}
	savedTail, savedKnown, savedFactTail := c.state.resultFactTail, c.state.knownFacts, c.state.factTail
	for index, step := range expression.Steps {
		c.state.factTail = step.Value
		last := expression.Result == nil && index == len(expression.Steps)-1
		tail := last && savedTail
		c.state.resultFactTail = tail
		stepExpected := types.Type(nil)
		if last {
			stepExpected = expected
		}
		value := c.infer(step.Value, child, stepExpected)
		checked, keep := c.inferBlockStep(expression, step, value, child, &state)
		if keep {
			state.steps = append(state.steps, checked)
		}
		if tail && c.state.resultFact != nil && !resultTailChecksItself(step.Value) {
			c.checkResultFactTail(step.Value, value.Info().Type, child)
		}
	}
	if expression.Result != nil {
		c.state.factTail = expression.Result
		c.state.resultFactTail = savedTail
		c.inferBlockResult(expression, c.infer(expression.Result, child, expected), child, &state, savedTail)
	}
	// When Result is nil the last step is already checked in the loop above;
	// checking it again here printed the same result-fact diagnostic twice.
	c.state.resultFactTail, c.state.knownFacts, c.state.factTail = savedTail, savedKnown, savedFactTail
	return c.checkedBlock(expression, state)
}

func (c *Checker) inferBlockStep(expression *syntax.DoExpr, step syntax.Step, value Expr, child map[string]localBinding, state *blockInference) (Step, bool) {
	constructor, genericResult, isMonad := monadApplication(c.u.Resolve(value.Info().Type))
	req, err, result, isEffect := c.effectRows(value.Info().Type)
	if !isEffect && step.Kind == syntax.EffectStep && !isMonad {
		constructor, genericResult, isMonad = c.inferMonadApplication(step.Span, value.Info().Type)
	}
	name := ""
	if step.Binding != nil {
		name = step.Binding.Name
	}

	switch step.Kind {
	case syntax.ValueStep:
		if step.Binding == nil {
			c.report(step.Span, "block step", "a let step needs a binding", nil, value.Info().Type)
			return Step{}, false
		}
		c.bindLocalValue(child, name, step.Value, value.Info().Type)
		if c.addReturnedResultFact(value.Info().Type, step.Value, name, child) {
			c.widenResultBinding(name, child)
		}
		c.addLetEquation(name, step.Value, child[name], value.Info().Type)
		return Step{Name: name, Value: value, Kind: step.Kind}, true
	case syntax.EffectStep, syntax.DiscardStep:
		if !isEffect && !isMonad {
			return c.inferPureBlockStep(expression, step, value, name)
		}
		c.recordBlockMonad(step.Span, value, isEffect, req, err, result, constructor, genericResult, state)
		if step.Kind == syntax.EffectStep && step.Binding != nil {
			c.bindBlockResult(step, value, child, name, isEffect, result, genericResult)
		}
		kind := step.Kind
		if state.mode == blockMonadGeneric && kind == syntax.DiscardStep && isMonad {
			kind = syntax.EffectStep
		}
		if isEffect {
			c.addProofResultFact(result, step.Value, value)
			if step.Kind == syntax.EffectStep && step.Binding != nil && c.trustedEffectResultValue(step.Value, value.Info().Type, child) && c.addKnownReturnedResultFact(result, name, child) {
				c.widenResultBinding(name, child)
			}
		}
		return Step{Name: name, Value: value, Kind: kind}, true
	default:
		c.report(step.Span, "block step", "unknown block step kind", nil, nil)
		return Step{}, false
	}
}

func (c *Checker) inferPureBlockStep(expression *syntax.DoExpr, step syntax.Step, value Expr, name string) (Step, bool) {
	if step.Kind == syntax.EffectStep {
		message := "`<-` requires a value of a Monad"
		if expression.Result == nil {
			message = "S10: each do step must be a Monad value"
		}
		c.report(step.Span, "block bind", message, nil, value.Info().Type)
		return Step{}, false
	}
	if expression.Result == nil {
		c.report(step.Span, "do step", "S10: each do step must be a Monad value", nil, value.Info().Type)
		return Step{}, false
	}
	return Step{Name: name, Value: value, Kind: step.Kind}, true
}

func (c *Checker) recordBlockMonad(span syntax.Span, value Expr, isEffect bool, requirement, effect, result, constructor, genericResult types.Type, state *blockInference) {
	if state.first == nil {
		state.first = value.Info().Type
	}
	if isEffect {
		if state.mode == blockMonadGeneric {
			// The block keeps its first kind, so a later step is judged against
			// that kind and not against the one refused here.
			c.reportBlockMix(span, "block bind", state, value)
			return
		}
		state.mode = blockMonadEffect
		state.requirements = append(state.requirements, requirement)
		state.effects = append(state.effects, effect)
		state.last = result
		return
	}
	if state.mode == blockMonadEffect {
		c.reportBlockMix(span, "block bind", state, value)
	} else if state.mode == blockMonadNone {
		state.mode = blockMonadGeneric
		state.monad = constructor
	} else {
		c.unify(span, "block monad", state.monad, constructor)
	}
	state.last = genericResult
}

// reportBlockMix refuses a step whose monad differs in kind from the block's
// earlier steps: an Effect block lowers to a generator, and any other Monad goes
// through its dictionary, so one block cannot hold both.
func (c *Checker) reportBlockMix(span syntax.Span, name string, state *blockInference, value Expr) {
	message := "a block cannot sequence " + types.Print(c.u.Resolve(state.first)) + " and " + types.Print(c.u.Resolve(value.Info().Type))
	c.report(span, name, message, nil, nil)
}

func (c *Checker) bindBlockResult(step syntax.Step, value Expr, child map[string]localBinding, name string, isEffect bool, result, genericResult types.Type) {
	typ := result
	if !isEffect {
		typ = genericResult
	}
	if isEffect {
		if atom, isCheck := c.checkAtomSyntax(step.Value, value.Info().Type); isCheck && isBoolResult(c.u.Resolve(result)) {
			typ = types.InlineWhere(types.Bool, "b", types.PredImplies{Left: types.PredName{Name: "b"}, Right: atom})
			c.bindLocal(child, name, typ)
			binding := child[name]
			binding.facts = c.narrowFacts(step.Value, value)
			child[name] = binding
			return
		}
	}
	c.bindLocal(child, name, typ)
}

func (c *Checker) inferBlockResult(expression *syntax.DoExpr, value Expr, child map[string]localBinding, state *blockInference, savedTail bool) {
	req, err, result, isEffect := c.effectRows(value.Info().Type)
	constructor, genericResult, isMonad := monadApplication(c.u.Resolve(value.Info().Type))
	if isEffect {
		c.recordBlockMonad(expression.Result.Info().Span, value, true, req, err, result, nil, nil, state)
		state.steps = append(state.steps, Step{Value: value, Kind: syntax.EffectStep})
	} else if isMonad && state.mode == blockMonadGeneric {
		c.unify(expression.Result.Info().Span, "block result", state.monad, constructor)
		state.last = genericResult
		state.steps = append(state.steps, Step{Value: value, Kind: syntax.EffectStep})
	} else if isMonad && state.mode == blockMonadEffect {
		c.reportBlockMix(expression.Result.Info().Span, "block result", state, value)
		state.last = genericResult
		state.steps = append(state.steps, Step{Value: value, Kind: syntax.EffectStep})
	} else {
		state.last = value.Info().Type
		state.steps = append(state.steps, Step{Value: value, Kind: syntax.DiscardStep})
	}
	if savedTail && c.state.resultFact != nil && !resultTailChecksItself(expression.Result) {
		c.checkResultFactTail(expression.Result, value.Info().Type, child)
	}
}

func (c *Checker) checkedBlock(expression *syntax.DoExpr, state blockInference) Expr {
	if expression.Result == nil && state.mode == blockMonadNone {
		state.mode = blockMonadEffect
		state.last = types.Unit
	}
	typ := state.last
	if state.mode == blockMonadEffect {
		typ = types.EffectOf(types.Record(c.composeRows(expression.Span, state.requirements)), c.composeRows(expression.Span, state.effects), state.last)
	} else if state.mode == blockMonadGeneric {
		predicate := types.Predicate{Module: c.scope.id("Monad").Module, Protocol: "Monad", Args: []types.Type{state.monad}}
		c.state.activePredicates = append(c.state.activePredicates, predicate)
		typ = applyMonad(state.monad, state.last)
		return &Do{ExprInfo: ExprInfo{Span: expression.Span, Type: typ, Predicates: []types.Predicate{predicate}}, Steps: state.steps}
	}
	return &Do{ExprInfo: ExprInfo{Span: expression.Span, Type: typ}, Steps: state.steps}
}

// monadApplication separates a type constructor from the value it contains.
// A Monad is the constructor with its final value argument removed.
func monadApplication(value types.Type) (constructor, result types.Type, ok bool) {
	switch value := value.(type) {
	case types.Apply:
		if len(value.Args) == 0 {
			return nil, nil, false
		}
		args := append([]types.Type(nil), value.Args...)
		result = args[len(args)-1]
		constructor = types.Apply{Con: value.Con, Args: args[:len(args)-1]}
		return constructor, result, true
	case types.ApplyVar:
		if len(value.Args) == 0 {
			return nil, nil, false
		}
		args := append([]types.Type(nil), value.Args...)
		result = args[len(args)-1]
		constructor = types.ApplyVar{Head: value.Head, Args: args[:len(args)-1]}
		return constructor, result, true
	default:
		return nil, nil, false
	}
}

func (c *Checker) inferMonadApplication(span syntax.Span, value types.Type) (constructor, result types.Type, ok bool) {
	value = c.u.Resolve(value)
	if constructor, result, ok := monadApplication(value); ok {
		return constructor, result, true
	}
	if _, unresolved := value.(types.Var); !unresolved {
		return nil, nil, false
	}
	candidate := types.ApplyVar{Head: c.freshType(), Args: []types.Type{c.freshType()}}
	if !c.unify(span, "block bind", value, candidate) {
		return nil, nil, false
	}
	return monadApplication(c.u.Resolve(value))
}

func applyMonad(constructor, result types.Type) types.Type {
	switch constructor := constructor.(type) {
	case types.Apply:
		args := append([]types.Type(nil), constructor.Args...)
		return types.Apply{Con: constructor.Con, Args: append(args, result)}
	case types.ApplyVar:
		args := append([]types.Type(nil), constructor.Args...)
		return types.ApplyVar{Head: constructor.Head, Args: append(args, result)}
	default:
		panic("checker: monad constructor is not an application")
	}
}
