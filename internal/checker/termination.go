package checker

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

type terminationFunction struct {
	name string
	body syntax.Expr
	span syntax.Span
	typ  types.Type
}

type recursiveCall struct {
	callee         string
	call           *syntax.Call
	desc           map[int]map[string]bool
	facts          []syntax.Expr
	measureAllowed bool
	measureOwners  map[int]bool
}

// checkLemmaTermination checks each lemma and every local function it calls.
func (c *Checker) checkLemmaTermination(declarations []syntax.Decl) {
	priorTermination := c.checkingTermination
	c.checkingTermination = true
	defer func() { c.checkingTermination = priorTermination }()
	functions := map[string]terminationFunction{}
	var functionNames []string
	for _, declaration := range declarations {
		name, body, ok := valueDeclName(declaration)
		if !ok {
			continue
		}
		var span syntax.Span
		switch d := declaration.(type) {
		case *syntax.ValueDecl:
			span = d.Span
		case *syntax.RecDecl:
			span = d.Span
		}
		typ := c.u.Resolve(c.env[name])
		functions[name] = terminationFunction{name: name, body: body, span: span, typ: typ}
		functionNames = append(functionNames, name)
	}
	if len(functions) == 0 {
		return
	}
	c.localFunctions = c.localUnfoldFunctions(declarations)

	graph := map[string][]string{}
	callGraph := map[string][]string{}
	for _, name := range functionNames {
		function := functions[name]
		for _, reference := range references(function.body, nil) {
			if functions[reference.name].name != "" {
				graph[name] = append(graph[name], reference.name)
				if reference.call {
					callGraph[name] = append(callGraph[name], reference.name)
				}
			}
		}
		for _, reference := range typeCalls(function.typ) {
			if functions[reference.name].name != "" {
				graph[name] = append(graph[name], reference.name)
				callGraph[name] = append(callGraph[name], reference.name)
			}
		}
	}

	needed := map[string]bool{}
	var include func(string)
	include = func(name string) {
		if needed[name] {
			return
		}
		needed[name] = true
		for _, callee := range graph[name] {
			include(callee)
		}
	}
	for _, name := range functionNames {
		function := functions[name]
		if isProofResult(function.typ) {
			c.unfoldNeeded = true
			include(name)
		}
	}

	activeFunctions := map[string]terminationFunction{}
	allFunctions := map[string]bool{}
	// An importing proof may need any function from this module. Check every
	// declaration for certification, but report failures only along local proofs.
	for name, function := range functions {
		activeFunctions[name] = function
		allFunctions[name] = true
	}
	groups := stronglyConnectedNames(activeFunctions, activeCallGraph(allFunctions, activeFunctions, callGraph))
	groupOf := map[string][]string{}
	for _, group := range groups {
		for _, name := range group {
			groupOf[name] = group
		}
	}
	rejected := map[string]bool{}
	// A lemma's definition is erased (design.md#lemmas), so a reference to a
	// lemma other than as the callee of a direct call has nothing to emit.
	// Reject it in every function the module declares, not only those a lemma
	// reaches: a lemma passed as a value from ordinary code would leave a
	// dangling reference after erasure. A lemma imported from another module is
	// not in functions, so its type is read from c.env.
	for _, name := range functionNames {
		function := functions[name]
		for _, reference := range references(function.body, nil) {
			typ := functions[reference.name].typ
			if typ == nil {
				typ = c.env[reference.name]
			}
			if reference.call || !IsLemmaFunction(typ) {
				continue
			}
			c.report(function.span, reference.name, "lemma termination: lemma "+reference.name+" is used as a value; a lemma can only be called", nil, nil)
		}
	}
	for _, name := range functionNames {
		function := functions[name]
		for _, reference := range references(function.body, nil) {
			if !reference.call && functions[reference.name].name != "" {
				if needed[name] {
					c.report(function.span, reference.name, "lemma termination: checked function "+reference.name+" is used as a value", nil, nil)
				}
				rejected[name] = true
			}
		}
		if effect := c.effectInSourceBody(function.body); effect != "" {
			if needed[name] {
				c.report(function.span, name, "lemma termination: effectful call "+effect+" is not allowed", nil, nil)
			}
			rejected[name] = true
		}
		group := groupOf[name]
		calls := recursiveCalls(function.body, parameterNames(function.body))
		for _, call := range calls {
			if resultIsTypeVariable(functions[call.callee].typ) && call.callee != "" {
				if needed[name] {
					c.report(call.call.Span, call.callee, "lemma result cannot pass through call to "+call.callee+" because its result is a type variable", nil, nil)
				}
				rejected[name] = true
			}
		}
		if !isRecursiveName(name, group, callGraph) || name != group[0] {
			continue
		}
		positions := commonDescentPositions(group, functions)
		if len(positions) == 0 {
			if name == group[0] && needed[name] {
				c.report(function.span, name, "lemma termination: recursive group "+strings.Join(group, ", ")+" has no common descending parameter position", nil, nil)
			}
			for _, member := range group {
				rejected[member] = true
			}
			continue
		}
		measure, chosen := chooseMeasure(c, group, functions, positions)
		for _, member := range group {
			for _, call := range recursiveCalls(functions[member].body, parameterNames(functions[member].body)) {
				if !containsName(group, call.callee) {
					continue
				}
				if chosen && callDescends(c, call, functions[member], functions[call.callee], measure) {
					continue
				}
				if needed[member] {
					c.report(call.call.Span, call.callee, "lemma termination: recursive call "+call.callee+" does not descend at one shared parameter position", nil, nil)
				}
				rejected[member] = true
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for name := range allFunctions {
			if rejected[name] {
				continue
			}
			for _, callee := range graph[name] {
				if rejected[callee] {
					rejected[name] = true
					changed = true
					break
				}
			}
		}
	}
	c.verifiedUnfolding = map[DeclarationID]unfoldFunction{}
	for name := range allFunctions {
		if rejected[name] {
			continue
		}
		definition, found := c.localFunctions[name]
		if !found || !c.unfoldableType(definition.typ) {
			continue
		}
		c.verifiedUnfolding[definition.id] = definition
	}
}

func (c *Checker) localUnfoldFunctions(declarations []syntax.Decl) map[string]unfoldFunction {
	functions := map[string]unfoldFunction{}
	bindings := make(decider.Bindings, len(c.bindings))
	for name, id := range c.bindings {
		bindings[name] = id
	}
	identities := make(map[string]DeclarationID, len(c.identities))
	for name, id := range c.identities {
		identities[name] = id
	}
	constructors := make(map[string]constructor, len(c.constructors))
	for name, value := range c.constructors {
		constructors[name] = value
	}
	for _, declaration := range declarations {
		name, body, ok := valueDeclName(declaration)
		if !ok {
			continue
		}
		functions[name] = unfoldFunction{
			id: c.identities[name], name: name, body: body, typ: c.u.Resolve(c.env[name]),
			module: c.file, bindings: bindings, kindBinding: c.bindingKindOf, identities: identities, constructors: constructors,
		}
	}
	return functions
}

func typeCalls(t types.Type) []reference {
	var calls []reference
	var visit func(types.Type)
	visit = func(typ types.Type) {
		switch node := typ.(type) {
		case types.Func:
			for _, parameter := range node.Parameters() {
				visit(parameter)
			}
			if precondition := node.Precondition(); precondition != nil {
				for _, ref := range references(predicateToSyntax(precondition.Predicate, nil), nil) {
					if ref.call {
						calls = append(calls, ref)
					}
				}
			}
			visit(node.Result())
		case types.Inline:
			visit(node.Base)
			for _, ref := range references(predicateToSyntax(node.Predicate, nil), nil) {
				if ref.call {
					calls = append(calls, ref)
				}
			}
		case types.Apply:
			for _, argument := range node.Args {
				visit(argument)
			}
		case types.RecordType:
			visit(node.Row())
		case types.RowExtend:
			visit(node.Value())
			visit(node.Tail())
		case types.RowCase:
			visit(node.Value())
			visit(node.Tail())
		}
	}
	visit(t)
	return calls
}

func activeCallGraph(needed map[string]bool, functions map[string]terminationFunction, graph map[string][]string) map[string][]string {
	active := make(map[string][]string, len(functions))
	for name := range functions {
		for _, callee := range graph[name] {
			if needed[callee] {
				active[name] = append(active[name], callee)
			}
		}
	}
	return active
}

func resultIsTypeVariable(t types.Type) bool {
	for {
		function, ok := t.(types.Func)
		if !ok {
			_, isVariable := t.(types.Var)
			return isVariable
		}
		t = function.Result()
	}
}

func isProofResult(t types.Type) bool {
	for {
		function, ok := t.(types.Func)
		if !ok {
			break
		}
		t = function.Result()
	}
	inline, ok := t.(types.Inline)
	return ok && types.Equal(inline.Base, types.Unit)
}

// IsLemmaFunction reports whether t is a function whose result, after every
// arrow, is a Proof. A bare Proof value is not a lemma: the emitter keeps its
// binding, so using one as a value does not dangle after erasure.
func IsLemmaFunction(t types.Type) bool {
	if _, ok := t.(types.Func); !ok {
		return false
	}
	return isProofResult(t)
}

func functionParameters(t types.Type) ([]types.Type, []string) {
	var typesOut []types.Type
	var names []string
	for {
		function, ok := t.(types.Func)
		if !ok {
			return typesOut, names
		}
		typesOut = append(typesOut, function.Parameters()...)
		names = append(names, function.ParameterNames()...)
		t = function.Result()
	}
}

func stronglyConnectedNames(functions map[string]terminationFunction, graph map[string][]string) [][]string {
	names := make([]string, 0, len(functions))
	for name := range functions {
		names = append(names, name)
	}
	slices.Sort(names)
	indices := map[string]int{}
	edges := map[int][]int{}
	nodes := make([]int, len(names))
	for i, name := range names {
		indices[name] = i
		nodes[i] = i
	}
	for name, callees := range graph {
		for _, callee := range callees {
			if index, ok := indices[callee]; ok {
				edges[indices[name]] = append(edges[indices[name]], index)
			}
		}
	}
	groups := stronglyConnected(nodes, edges)
	result := make([][]string, len(groups))
	for i, group := range groups {
		for _, index := range group {
			result[i] = append(result[i], names[index])
		}
		slices.Sort(result[i])
	}
	return result
}

func copyOwners(source map[string]int) map[string]int {
	copy := make(map[string]int, len(source))
	for name, position := range source {
		copy[name] = position
	}
	return copy
}

func isRecursiveName(name string, group []string, graph map[string][]string) bool {
	if len(group) > 1 {
		return true
	}
	for _, callee := range graph[name] {
		if callee == name {
			return true
		}
	}
	return false
}

func commonDescentPositions(group []string, functions map[string]terminationFunction) []int {
	firstTypes, _ := functionParameters(functions[group[0]].typ)
	var positions []int
	for i := range firstTypes {
		valid := true
		for _, member := range group[1:] {
			typ, _ := functionParameters(functions[member].typ)
			if i >= len(typ) || !types.Equal(typ[i], firstTypes[i]) {
				valid = false
				break
			}
		}
		if valid {
			positions = append(positions, i)
		}
	}
	return positions
}

func containsName(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}

// callDescends reports whether the call decreases the group's measure.
func callDescends(c *Checker, call recursiveCall, caller, callee terminationFunction, measure groupMeasure) bool {
	position := measure.position
	params, _ := functionParameters(caller.typ)
	calleeParams, _ := functionParameters(callee.typ)
	if position >= len(call.call.Arguments) || position >= len(calleeParams) {
		return false
	}
	if measure.kind == structuralMeasure {
		name, ok := call.call.Arguments[position].(*syntax.Name)
		return ok && call.desc[position][name.Text]
	}
	if !call.measureAllowed || !call.measureOwners[position] || position >= len(params) || !types.Equal(params[position], types.Int) {
		return false
	}
	facts := callFacts(call, caller)
	if measure.kind == risingMeasure {
		return c.risesToBound(call, caller, position, measure.bound, facts)
	}
	parameter := parameterName(caller.body, position)
	bindFunctionParameter(parameter, caller.body, c.bindings)
	metric, nonnegative := measureGoals(call.call.Arguments[position], parameter)
	metricGoal := metric.(*syntax.Binary)
	metricProved := decider.SameExpr(metricGoal.Left, metricGoal.Right, c.bindings) || c.entails(metric, facts)
	return metricProved && c.entails(nonnegative, facts)
}

// groupMeasure is the one measure that every recursive call of a group must
// decrease: a parameter position and a kind. A rising measure also fixes its
// bound B, the same term for every call.
type groupMeasure struct {
	position int
	kind     measureKind
	bound    syntax.Expr
}

type measureKind int

const (
	structuralMeasure measureKind = iota
	fallingMeasure
	risingMeasure
)

// chooseMeasure returns the first measure, by position and then kind, that
// every recursive call in the group decreases. A rising measure applies only
// to a group of one function.
func chooseMeasure(c *Checker, group []string, functions map[string]terminationFunction, positions []int) (groupMeasure, bool) {
	type groupCall struct {
		member string
		call   recursiveCall
	}
	var calls []groupCall
	for _, member := range group {
		for _, call := range recursiveCalls(functions[member].body, parameterNames(functions[member].body)) {
			if containsName(group, call.callee) {
				calls = append(calls, groupCall{member, call})
			}
		}
	}
	all := func(measure groupMeasure) bool {
		for _, entry := range calls {
			if !callDescends(c, entry.call, functions[entry.member], functions[entry.call.callee], measure) {
				return false
			}
		}
		return true
	}
	for _, position := range positions {
		for _, kind := range []measureKind{structuralMeasure, fallingMeasure} {
			if measure := (groupMeasure{position: position, kind: kind}); all(measure) {
				return measure, true
			}
		}
		if len(group) != 1 {
			continue
		}
		for _, entry := range calls {
			for _, bound := range c.risingCandidates(entry.call, functions[entry.member], position) {
				if measure := (groupMeasure{position: position, kind: risingMeasure, bound: bound}); all(measure) {
					return measure, true
				}
			}
		}
	}
	return groupMeasure{}, false
}

func callFacts(call recursiveCall, caller terminationFunction) []syntax.Expr {
	facts := append([]syntax.Expr(nil), call.facts...)
	if precondition := functionPrecondition(caller.typ, caller.body); precondition != nil {
		facts = append(facts, precondition)
	}
	return facts
}

// risingStep returns the rising argument's parameter-plus-literal shape: the
// step must be an integer literal of at least 1 and the left side must be the
// parameter itself (by binding identity).
func (c *Checker) risingStep(call recursiveCall, function terminationFunction, position int) (*syntax.Name, *syntax.Binary, bool) {
	argument, ok := call.call.Arguments[position].(*syntax.Binary)
	if !ok || argument.Operator != syntax.Plus {
		return nil, nil, false
	}
	step, ok := argument.Right.(*syntax.Literal)
	if !ok || step.Kind != syntax.IntLit {
		return nil, nil, false
	}
	amount, closed := decider.ClosedValue(step)
	parameter := parameterName(function.body, position)
	bindFunctionParameter(parameter, function.body, c.bindings)
	if !closed || amount < 1 || amount != math.Trunc(amount) || !decider.SameExpr(argument.Left, parameter, c.bindings) {
		return nil, nil, false
	}
	return parameter, argument, true
}

// risingCandidates lists the bounds the facts at the call offer for a rising
// argument: the greater side of each known comparison whose lesser side is the
// parameter, or the parameter plus a literal, and that the call keeps unchanged.
func (c *Checker) risingCandidates(call recursiveCall, function terminationFunction, position int) []syntax.Expr {
	if position >= len(call.call.Arguments) || !call.measureAllowed || !call.measureOwners[position] {
		return nil
	}
	parameter, _, ok := c.risingStep(call, function, position)
	if !ok {
		return nil
	}
	var candidates []syntax.Expr
	for _, bound := range risingBounds(callFacts(call, function), parameter, c.bindings) {
		if c.boundIsShared(bound, call, function) {
			candidates = append(candidates, bound)
		}
	}
	return candidates
}

// risesToBound reports whether the call's argument rises by a positive integer
// literal and stays at or below the group's bound B. B names only parameters the
// call passes unchanged, so it has the same value at every level, and the
// measure B - parameter falls by the literal and stays at least 0
// (design.md#lemmas).
func (c *Checker) risesToBound(call recursiveCall, function terminationFunction, position int, bound syntax.Expr, facts []syntax.Expr) bool {
	_, argument, ok := c.risingStep(call, function, position)
	return ok && c.boundIsShared(bound, call, function) && c.entails(&syntax.Binary{Operator: syntax.LessEqual, Left: argument, Right: bound}, facts)
}

// risingBounds lists the greater side of each known comparison whose lesser
// side is the parameter, or the parameter plus a literal.
func risingBounds(facts []syntax.Expr, parameter *syntax.Name, bindings decider.Bindings) []syntax.Expr {
	var bounds []syntax.Expr
	var visit func(syntax.Expr)
	visit = func(fact syntax.Expr) {
		for _, conjunct := range syntaxConjuncts(fact) {
			switch n := conjunct.(type) {
			case *syntax.Unary:
				if comparison, ok := n.Operand.(*syntax.Binary); ok && n.Operator == syntax.Not {
					visit(&syntax.Binary{Operator: negateComparison(comparison.Operator), Left: comparison.Left, Right: comparison.Right})
				}
			case *syntax.Binary:
				if bound, ok := risingBound(n, parameter, bindings); ok {
					bounds = append(bounds, bound)
				}
			}
		}
	}
	for _, fact := range facts {
		visit(fact)
	}
	return bounds
}

// risingBound is the greater side of a comparison whose lesser side is the
// parameter, or the parameter plus a literal.
func risingBound(n *syntax.Binary, parameter *syntax.Name, bindings decider.Bindings) (syntax.Expr, bool) {
	lesser, greater := n.Left, n.Right
	switch n.Operator {
	case syntax.Less, syntax.LessEqual:
	case syntax.Greater, syntax.GreaterEqual:
		lesser, greater = greater, lesser
	default:
		return nil, false
	}
	if sum, ok := lesser.(*syntax.Binary); ok && sum.Operator == syntax.Plus {
		if _, closed := decider.ClosedValue(sum.Right); closed {
			lesser = sum.Left
		}
	}
	return greater, decider.SameExpr(lesser, parameter, bindings)
}

// boundIsShared reports whether bound names only parameters of function that
// the call passes back unchanged, plus module-level functions.
func (c *Checker) boundIsShared(bound syntax.Expr, call recursiveCall, function terminationFunction) bool {
	parameters := parameterNames(function.body)
	shared := true
	walkSyntaxUntil(bound, func(node syntax.Expr) bool {
		name, ok := node.(*syntax.Name)
		if !ok {
			return false
		}
		position := slices.Index(parameters, name.Text)
		if position < 0 {
			// A name with a binding id is a local; only an unbound name that the
			// module environment declares is module-level.
			if _, global := c.env[name.Text]; !global || c.bindings[name] != 0 {
				shared = false
			}
			return !shared
		}
		parameter := &syntax.Name{Text: name.Text}
		bindFunctionParameter(parameter, function.body, c.bindings)
		passed, ok := call.call.Arguments[position].(*syntax.Name)
		_, bound := c.bindings[name]
		shared = ok && passed.Text == name.Text && c.bindings[passed] == c.bindings[parameter] && (!bound || c.bindings[name] == c.bindings[parameter])
		return !shared
	})
	return shared
}

func bindFunctionParameter(target *syntax.Name, body syntax.Expr, bindings decider.Bindings) {
	span := body.Info().Span
	var parameterID int
	found := false
	for name, id := range bindings {
		at := name.Info().Span
		if name.Text != target.Text || at.Start.Offset < span.Start.Offset || at.End.Offset > span.End.Offset {
			continue
		}
		if !found || id < parameterID {
			parameterID = id
			found = true
		}
	}
	if found {
		bindings[target] = parameterID
	}
}

func addOne(expression syntax.Expr) syntax.Expr {
	if difference, ok := expression.(*syntax.Binary); ok && difference.Operator == syntax.Minus {
		if amount, closed := decider.ClosedValue(difference.Right); closed && amount >= 1 {
			if amount == 1 {
				return difference.Left
			}
			return &syntax.Binary{Operator: syntax.Minus, Left: difference.Left, Right: &syntax.Literal{Kind: syntax.IntLit, Value: strconv.FormatFloat(amount-1, 'f', -1, 64)}}
		}
	}
	value := &syntax.Binary{Operator: syntax.Plus, Left: expression, Right: &syntax.Literal{Kind: syntax.IntLit, Value: "1"}}
	if number, ok := decider.ClosedValue(value); ok {
		return &syntax.Literal{Kind: syntax.IntLit, Value: strconv.FormatFloat(number, 'f', -1, 64)}
	}
	return value
}

func measureGoals(argument syntax.Expr, parameter *syntax.Name) (syntax.Expr, syntax.Expr) {
	metric := &syntax.Binary{Operator: syntax.LessEqual, Left: addOne(argument), Right: parameter}
	nonnegativeLeft := &syntax.Literal{Kind: syntax.IntLit, Value: "0"}
	nonnegativeRight := argument
	if difference, ok := argument.(*syntax.Binary); ok && difference.Operator == syntax.Minus {
		if amount, closed := decider.ClosedValue(difference.Right); closed && amount >= 0 {
			nonnegativeLeft = &syntax.Literal{Kind: syntax.IntLit, Value: strconv.FormatFloat(amount, 'f', -1, 64)}
			nonnegativeRight = difference.Left
		}
	}
	nonnegative := &syntax.Binary{Operator: syntax.LessEqual, Left: nonnegativeLeft, Right: nonnegativeRight}
	return metric, nonnegative
}

func functionPrecondition(t types.Type, body syntax.Expr) syntax.Expr {
	function, ok := t.(types.Func)
	if !ok || function.Precondition() == nil {
		return nil
	}
	names := parameterNames(body)
	args := map[string]syntax.Expr{}
	for i, name := range function.ParameterNames() {
		if i < len(names) {
			args[name] = &syntax.Name{Text: names[i]}
		}
	}
	return predicateToSyntax(function.Precondition().Predicate, args)
}

func parameterNames(body syntax.Expr) []string {
	var names []string
	for {
		lambda, ok := body.(*syntax.Lambda)
		if !ok {
			return names
		}
		for _, parameter := range lambda.Parameters {
			names = append(names, parameter.Name)
		}
		body = lambda.Body
	}
}

func parameterName(body syntax.Expr, position int) *syntax.Name {
	for {
		lambda, ok := body.(*syntax.Lambda)
		if !ok {
			return &syntax.Name{}
		}
		if position < len(lambda.Parameters) {
			return &syntax.Name{Text: lambda.Parameters[position].Name}
		}
		position -= len(lambda.Parameters)
		body = lambda.Body
	}
}

func recursiveCalls(expression syntax.Expr, parameters []string) []recursiveCall {
	with := func(base map[string]bool, names ...string) map[string]bool {
		copy := copyNames(base)
		for _, name := range names {
			copy[name] = true
		}
		return copy
	}
	copyOwners := func(base map[string]int) map[string]int {
		copy := make(map[string]int, len(base))
		for name, position := range base {
			copy[name] = position
		}
		return copy
	}
	owners := map[string]int{}
	for position, name := range parameters {
		owners[name] = position
	}
	var calls []recursiveCall
	var walk func(syntax.Expr, map[string]bool, map[string]int, map[int]map[string]bool, []syntax.Expr, bool)
	walk = func(x syntax.Expr, locals map[string]bool, owner map[string]int, smaller map[int]map[string]bool, facts []syntax.Expr, measureAllowed bool) {
		if x == nil {
			return
		}
		switch n := x.(type) {
		case *syntax.Lambda:
			names := make([]string, len(n.Parameters))
			for i, p := range n.Parameters {
				names[i] = p.Name
			}
			childOwners := copyOwners(owner)
			for _, name := range names {
				delete(childOwners, name)
			}
			childDescendants := copyDescendants(smaller)
			for _, name := range names {
				deleteOwnerAndDescent(name, childOwners, childDescendants)
			}
			walk(n.Body, with(locals, names...), childOwners, childDescendants, facts, false)
		case *syntax.Call:
			if name, ok := n.Function.(*syntax.Name); ok && !locals[name.Text] {
				measureOwners := map[int]bool{}
				for _, position := range owner {
					measureOwners[position] = true
				}
				calls = append(calls, recursiveCall{callee: name.Text, call: n, desc: smaller, facts: facts, measureAllowed: measureAllowed, measureOwners: measureOwners})
			}
			walk(n.Function, locals, owner, smaller, facts, measureAllowed)
			for _, arg := range n.Arguments {
				walk(arg, locals, owner, smaller, facts, measureAllowed)
			}
		case *syntax.MatchExpr:
			walk(n.Value, locals, owner, smaller, facts, measureAllowed)
			for _, arm := range n.Arms {
				child := with(locals, arm.Pattern.BoundNames()...)
				strict := copyDescendants(smaller)
				childOwners := copyOwners(owner)
				position, matched := -1, false
				if name, ok := n.Value.(*syntax.Name); ok {
					position, matched = owner[name.Text]
				}
				for _, boundName := range arm.Pattern.BoundNames() {
					deleteOwnerAndDescent(boundName, childOwners, strict)
				}
				if matched {
					if strict[position] == nil {
						strict[position] = map[string]bool{}
					}
					if patternHasSubterm(arm.Pattern) {
						for _, boundName := range arm.Pattern.BoundNames() {
							strict[position][boundName] = true
							childOwners[boundName] = position
						}
					}
				}
				walk(arm.Body, child, childOwners, strict, facts, measureAllowed)
			}
		case *syntax.IfExpr:
			walk(n.Condition, locals, owner, smaller, facts, measureAllowed)
			walk(n.Then, locals, owner, smaller, append(append([]syntax.Expr{}, facts...), n.Condition), measureAllowed)
			negated := &syntax.Unary{Operator: syntax.Not, Operand: n.Condition}
			elseFacts := append(append([]syntax.Expr{}, facts...), negated)
			if disjunction, ok := n.Condition.(*syntax.Binary); ok && disjunction.Operator == syntax.Or {
				elseFacts = append(elseFacts,
					&syntax.Unary{Operator: syntax.Not, Operand: disjunction.Left},
					&syntax.Unary{Operator: syntax.Not, Operand: disjunction.Right},
				)
			}
			walk(n.Else, locals, owner, smaller, elseFacts, measureAllowed)
		case *syntax.Binary:
			walk(n.Left, locals, owner, smaller, facts, measureAllowed)
			rightFacts := facts
			switch n.Operator {
			case syntax.And:
				rightFacts = append(append([]syntax.Expr{}, facts...), n.Left)
			case syntax.Or:
				rightFacts = append(append([]syntax.Expr{}, facts...), &syntax.Unary{Operator: syntax.Not, Operand: n.Left})
			}
			walk(n.Right, locals, owner, smaller, rightFacts, measureAllowed)
		case *syntax.Unary:
			walk(n.Operand, locals, owner, smaller, facts, measureAllowed)
		case *syntax.Construct:
			walk(n.Constructor, locals, owner, smaller, facts, measureAllowed)
			for _, f := range n.Fields {
				walk(f.Value, locals, owner, smaller, facts, measureAllowed)
			}
		case *syntax.RecordExpr:
			walk(n.Base, locals, owner, smaller, facts, measureAllowed)
			for _, f := range n.Fields {
				walk(f.Value, locals, owner, smaller, facts, measureAllowed)
			}
		case *syntax.Select:
			walk(n.Value, locals, owner, smaller, facts, measureAllowed)
		case *syntax.DoExpr:
			for _, step := range n.Steps {
				walk(step.Value, locals, owner, smaller, facts, measureAllowed)
				if step.Binding != nil {
					locals = with(locals, step.Binding.Name)
					owner = copyOwners(owner)
					smaller = copyDescendants(smaller)
					delete(owner, step.Binding.Name)
					deleteOwnerAndDescent(step.Binding.Name, owner, smaller)
				}
			}
			walk(n.Result, locals, owner, smaller, facts, measureAllowed)
		case *syntax.LetExpr:
			for _, binding := range n.Bindings {
				walk(binding.Value, locals, owner, smaller, facts, measureAllowed)
				locals = with(locals, binding.Name)
				owner = copyOwners(owner)
				smaller = copyDescendants(smaller)
				delete(owner, binding.Name)
				deleteOwnerAndDescent(binding.Name, owner, smaller)
			}
			walk(n.Body, locals, owner, smaller, facts, measureAllowed)
		case *syntax.ProvideExpr:
			walk(n.Layers, locals, owner, smaller, facts, measureAllowed)
			walk(n.Body, locals, owner, smaller, facts, measureAllowed)
		case *syntax.RangeExpr:
			walk(n.Lo, locals, owner, smaller, facts, measureAllowed)
			walk(n.Hi, locals, owner, smaller, facts, measureAllowed)
		case *syntax.Array:
			for _, element := range n.Elements {
				walk(element.Value, locals, owner, smaller, facts, measureAllowed)
			}
		}
	}
	body := expression
	for {
		lambda, ok := body.(*syntax.Lambda)
		if !ok {
			break
		}
		body = lambda.Body
	}
	locals := map[string]bool{}
	for _, name := range parameters {
		locals[name] = true
	}
	walk(body, locals, owners, nil, nil, true)
	return calls
}

func copyDescendants(source map[int]map[string]bool) map[int]map[string]bool {
	copy := map[int]map[string]bool{}
	for position, names := range source {
		copy[position] = copyNames(names)
	}
	return copy
}

func deleteOwnerAndDescent(name string, owners map[string]int, descendants map[int]map[string]bool) {
	delete(owners, name)
	for _, names := range descendants {
		delete(names, name)
	}
}

func patternHasSubterm(pattern syntax.Pattern) bool {
	switch pattern.Kind {
	case syntax.ConstructorPattern:
		return true
	case syntax.ArrayPattern:
		return len(pattern.Elements) > 0 && pattern.Elements[0].Kind != syntax.RestPattern
	}
	return false
}

func (c *Checker) effectInSourceBody(body syntax.Expr) string {
	var effect string
	var visit func(syntax.Expr, map[string]bool)
	visit = func(expression syntax.Expr, bound map[string]bool) {
		if expression == nil || effect != "" {
			return
		}
		walkChildren := func(children ...syntax.Expr) {
			for _, child := range children {
				visit(child, bound)
			}
		}
		switch n := expression.(type) {
		case *syntax.Call:
			if selected, ok := n.Function.(*syntax.Select); ok {
				if service, ok := selected.Value.(*syntax.Name); ok && !bound[service.Text] && c.services[service.Text].typ != nil {
					effect = selected.Field
					return
				}
				if refined, ok := selected.Value.(*syntax.Name); ok && !bound[refined.Text] && selected.Field == "check" && c.refinements[refined.Text].base != nil {
					effect = refined.Text + ".check"
					return
				}
			}
			if name, ok := n.Function.(*syntax.Name); ok && !bound[name.Text] && c.foreignMembers[name.Text].Name != "" {
				effect = name.Text
				return
			}
			calleeType := c.syntaxCalleeType(n.Function, bound)
			typ := calleeType
			for range n.Arguments {
				if typ == nil {
					break
				}
				function, ok := c.u.Resolve(typ).(types.Func)
				if !ok {
					break
				}
				typ = function.Result()
			}
			if typ != nil {
				if _, _, _, ok := types.EffectParts(c.u.Resolve(typ)); ok {
					effect = syntaxExprName(n.Function)
					return
				}
			}
			walkChildren(n.Function)
			for _, arg := range n.Arguments {
				visit(arg, bound)
			}
		case *syntax.Lambda:
			child := copyNames(bound)
			for _, parameter := range n.Parameters {
				child[parameter.Name] = true
			}
			visit(n.Body, child)
		case *syntax.MatchExpr:
			visit(n.Value, bound)
			for _, arm := range n.Arms {
				child := copyNames(bound)
				for _, name := range arm.Pattern.BoundNames() {
					child[name] = true
				}
				visit(arm.Body, child)
			}
		case *syntax.IfExpr:
			walkChildren(n.Condition, n.Then, n.Else)
		case *syntax.Binary:
			walkChildren(n.Left, n.Right)
		case *syntax.Unary:
			walkChildren(n.Operand)
		case *syntax.Construct:
			walkChildren(n.Constructor)
			for _, field := range n.Fields {
				visit(field.Value, bound)
			}
		case *syntax.RecordExpr:
			walkChildren(n.Base)
			for _, field := range n.Fields {
				visit(field.Value, bound)
			}
		case *syntax.Select:
			walkChildren(n.Value)
		case *syntax.DoExpr:
			for _, step := range n.Steps {
				visit(step.Value, bound)
				if step.Binding != nil {
					bound = copyNames(bound)
					bound[step.Binding.Name] = true
				}
			}
			visit(n.Result, bound)
		case *syntax.LetExpr:
			for _, binding := range n.Bindings {
				visit(binding.Value, bound)
				bound = copyNames(bound)
				bound[binding.Name] = true
			}
			visit(n.Body, bound)
		case *syntax.ProvideExpr:
			walkChildren(n.Layers, n.Body)
		case *syntax.RangeExpr:
			walkChildren(n.Lo, n.Hi)
		case *syntax.Array:
			for _, element := range n.Elements {
				visit(element.Value, bound)
			}
		}
	}
	visit(body, map[string]bool{})
	return effect
}

func copyNames(names map[string]bool) map[string]bool {
	copy := make(map[string]bool, len(names)+1)
	for name, value := range names {
		copy[name] = value
	}
	return copy
}

func syntaxExprName(expression syntax.Expr) string {
	switch n := expression.(type) {
	case *syntax.Name:
		return n.Text
	case *syntax.Select:
		return n.Field
	default:
		return "call"
	}
}

func (c *Checker) syntaxCalleeType(expression syntax.Expr, bound map[string]bool) types.Type {
	switch n := expression.(type) {
	case *syntax.Name:
		if !bound[n.Text] {
			if typ := c.env[n.Text]; typ != nil {
				return c.u.Resolve(typ)
			}
		}
	case *syntax.Select:
		base, ok := n.Value.(*syntax.Name)
		if ok && !bound[base.Text] {
			if service, found := c.services[base.Text]; found {
				if record, ok := c.u.Resolve(service.typ).(types.RecordType); ok {
					for row := record.Row(); ; {
						switch member := row.(type) {
						case types.RowExtend:
							if member.Label == n.Field {
								return c.u.Resolve(member.Value())
							}
							row = member.Tail()
						default:
							return nil
						}
					}
				}
			}
		}
	}
	return nil
}
