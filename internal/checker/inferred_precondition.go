package checker

import (
	"slices"

	"quill/internal/syntax"
	"quill/internal/types"
)

// A binding with no signature generalises its constraints, and the protocol facts of those
// constraints generalise with them (design.md#protocol-facts): a demand of the body that
// stays open only because it names such a fact becomes the binding's precondition.

// inferPrecondition gives the function binding `name` the precondition its open
// protocol-fact demands make, and returns its type. A demand that names anything but the
// binding's parameters stays queued, with a note that says why. A recursive call checks
// against the precondition once it is known, with the precondition a fact inside the body.
func (c *Checker) inferPrecondition(name string, body syntax.Expr, t types.Type, generalised []types.Predicate) types.Type {
	recursive := c.state.recursiveDemand
	c.state.recursiveDemand = nil
	lambda, isLambda := body.(*syntax.Lambda)
	function, isFunction := c.u.Head(t).(types.Func)
	if recursive == nil {
		return t
	}
	dropRecursive := func() {
		c.demands = slices.DeleteFunc(c.demands, func(d deferredDemand) bool { return d.precondition == recursive })
	}
	if !isLambda || !isFunction {
		dropRecursive()
		return t
	}
	parameters := parameterIndex{ids: c.lambdaParameters[lambda], names: make([]string, len(lambda.Parameters))}
	for i, parameter := range lambda.Parameters {
		parameters.names[i] = parameter.Name
	}
	var moved []types.PredicateExpr
	var queue []deferredDemand
	if len(generalised) > 0 {
		moved, queue = c.moveOpenFactDemands(name, parameters, recursive)
	} else {
		queue = c.demands
	}
	c.demands = queue
	if len(moved) == 0 {
		dropRecursive()
		return t
	}
	recursive.Params, recursive.Predicate = parameters.names, conjoinPredicates(moved)
	for i := range c.demands {
		if c.demands[i].precondition == recursive {
			c.demands[i].known = append(c.demands[i].known, c.ownPrecondition(recursive, parameters))
		}
	}
	c.demands = queue
	return function.WithPrecondition(recursive.Params, recursive.Predicate)
}

// parameterIndex identifies a binding's parameters by binding id, in order.
type parameterIndex struct {
	ids   []int
	names []string
}

// moveOpenFactDemands takes each demand of the binding out of the queue and returns the
// conjuncts that name a protocol fact no implementation expands, lifted over the
// binding's parameters, with the queue that remains. Recursive calls stay queued.
func (c *Checker) moveOpenFactDemands(name string, parameters parameterIndex, recursive *types.Precondition) ([]types.PredicateExpr, []deferredDemand) {
	knownFacts, branchFacts, bounds, binding := c.state.knownFacts, c.state.branchFacts, c.state.bounds, c.state.currentBindingName
	defer func() {
		c.state.knownFacts, c.state.branchFacts, c.state.bounds, c.state.currentBindingName = knownFacts, branchFacts, bounds, binding
	}()
	var moved []types.PredicateExpr
	seen := map[string]bool{}
	queue := make([]deferredDemand, 0, len(c.demands))
	for _, d := range c.demands {
		if d.binding != name || d.precondition == recursive {
			queue = append(queue, d)
			continue
		}
		c.state.knownFacts, c.state.branchFacts, c.state.bounds, c.state.currentBindingName = d.known, d.branch, d.bounds, d.binding
		open := c.expandDemand(d.site, d.precondition)
		var stays []types.PredicateExpr
		for i, conjunct := range open.conjuncts {
			if open.holds[i] || !c.mentionsProtocolFact(conjunct) {
				stays = append(stays, conjunct)
				continue
			}
			lifted, outside, ok := c.liftConjunct(conjunct, open.args, parameters)
			if !ok {
				stays = append(stays, conjunct)
				if outside != "" && d.site.Note == "" {
					d.site.Note = "; it names " + outside + ", which is not a parameter of " + name
				}
				continue
			}
			if key := types.PredicateString(lifted, nil); !seen[key] {
				seen[key] = true
				moved = append(moved, lifted)
			}
		}
		if len(stays) > 0 {
			d.precondition = &types.Precondition{Params: d.precondition.Params, Predicate: conjoinPredicates(stays)}
			queue = append(queue, d)
		}
	}
	return moved, queue
}

// liftConjunct rewrites a conjunct, whose names are the callee's parameters, over the
// binding's own parameters through the site's arguments. It fails with the first name
// the arguments use that is not a parameter, or with none when an argument has a form
// a precondition cannot hold.
func (c *Checker) liftConjunct(conjunct types.PredicateExpr, args map[string]syntax.Expr, parameters parameterIndex) (types.PredicateExpr, string, bool) {
	replacements := make(map[string]types.PredicateExpr, len(args))
	argumentTypes := make(map[string]types.Type, len(args))
	for name, argument := range args {
		lifted, outside, ok := c.liftArgument(argument, parameters)
		if !ok {
			return nil, outside, false
		}
		replacements[name] = lifted
		argumentTypes[name] = c.groundType(argument.Info().Type)
	}
	// The lifted arguments are terms over the binding's parameters; each fact use keeps
	// the type of the site argument it replaces, for selection where the binding is called.
	return substitutePredicate(withArgumentTypes(conjunct, argumentTypes), replacements), "", true
}

// liftArgument reads an argument expression as a predicate over the binding's parameters:
// a parameter or a field selection of one, a literal, or arithmetic and comparison of those.
func (c *Checker) liftArgument(argument syntax.Expr, parameters parameterIndex) (types.PredicateExpr, string, bool) {
	switch n := argument.(type) {
	case *syntax.Name:
		if n.Kind != syntax.UpperName {
			if i := slices.Index(parameters.ids, c.bindings[n]); c.bindings[n] != 0 && i >= 0 {
				return types.PredName{Name: parameters.names[i]}, "", true
			}
			return nil, n.Text, false
		}
	case *syntax.Select:
		// A selection is a term over the parameter it reads, `n.a.b` as `n` is.
		base, outside, ok := c.liftArgument(n.Value, parameters)
		if !ok {
			return nil, outside, false
		}
		return types.PredSelect{Value: base, Field: n.Field}, "", true
	case *syntax.Literal:
		lifted, ok := syntax.PredicateFromExpr(n)
		return lifted, "", ok
	case *syntax.Unary:
		operand, outside, ok := c.liftArgument(n.Operand, parameters)
		if ok && (n.Operator == syntax.Not || n.Operator == syntax.Minus) {
			return types.PredUnary{Op: n.Operator.String(), Operand: operand}, "", true
		}
		return nil, outside, false
	case *syntax.Binary:
		left, outside, ok := c.liftArgument(n.Left, parameters)
		if !ok {
			return nil, outside, false
		}
		right, outside, ok := c.liftArgument(n.Right, parameters)
		if !ok || n.Operator == syntax.FatArrow {
			return nil, outside, false
		}
		return types.PredBinary{Op: n.Operator.String(), Left: left, Right: right}, "", true
	}
	return nil, "", false
}

// ownPrecondition is the binding's precondition as a fact over its own parameters: what
// a recursive call may rely on, as the caller guaranteed it.
func (c *Checker) ownPrecondition(precondition *types.Precondition, parameters parameterIndex) fact {
	args := make(map[string]syntax.Expr, len(parameters.names))
	for i, name := range parameters.names {
		node := &syntax.Name{Text: name}
		c.bindings[node] = parameters.ids[i]
		args[name] = node
	}
	return fact{atom: predicateToSyntax(precondition.Predicate, args)}
}

// recordLambdaParameters remembers the binding ids a lambda's parameters were given.
func (c *Checker) recordLambdaParameters(lambda *syntax.Lambda, scope map[string]localBinding, names []string) {
	if c.lambdaParameters == nil {
		c.lambdaParameters = map[*syntax.Lambda][]int{}
	}
	ids := make([]int, len(names))
	for i, name := range names {
		ids[i] = scope[name].id
	}
	c.lambdaParameters[lambda] = ids
}

// recursiveCall reports whether callee names the binding being inferred, whose
// precondition is not yet known.
func (c *Checker) recursiveCall(callee syntax.Expr, local map[string]localBinding) bool {
	name, ok := callee.(*syntax.Name)
	if !ok || c.state.recursiveDemand == nil || name.Text != c.state.currentBindingName {
		return false
	}
	_, shadowed := local[name.Text]
	return !shadowed
}
