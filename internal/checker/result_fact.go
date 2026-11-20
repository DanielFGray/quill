package checker

import (
	"fmt"
	"math"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

// predicateToSyntax converts a precondition predicate to a syntax expression,
// replacing each parameter name with the call argument that stands for it. The
// argument expressions keep their own binding identities, so the decider
// compares names by binding, not spelling.
func predicateToSyntax(pred types.PredicateExpr, args map[string]syntax.Expr) syntax.Expr {
	switch p := pred.(type) {
	case types.PredName:
		if arg, ok := args[predBindingKey(p)]; ok {
			return arg
		}
		return &syntax.Name{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Text: p.Name, Module: p.Module}
	case types.PredInt:
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At), Type: types.Int}, Kind: syntax.IntLit, Value: p.Text}
	case types.PredString:
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At), Type: types.String}, Kind: syntax.StringLit, Value: p.Text}
	case types.PredFloat:
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At), Type: types.Float}, Kind: syntax.FloatLit, Value: p.Text}
	case types.PredBool:
		kind, value := syntax.False, "false"
		if p.Value {
			kind, value = syntax.True, "true"
		}
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At), Type: types.Bool}, Kind: kind, Value: value}
	case types.PredUnit:
		return &syntax.Literal{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At), Type: types.Unit}, Kind: syntax.Unit}
	case types.PredRecord:
		fields := make([]syntax.PayloadField, len(p.Fields))
		for i, field := range p.Fields {
			fields[i] = syntax.PayloadField{Name: field.Name, Value: predicateToSyntax(field.Value, args)}
		}
		if p.Constructor == "" {
			return &syntax.RecordExpr{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Fields: fields}
		}
		name := &syntax.Name{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Text: p.Constructor, Kind: syntax.UpperName}
		return &syntax.Construct{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Constructor: name, Fields: fields}
	case types.PredArray:
		elements := make([]syntax.ArrayElement, len(p.Elements))
		for i, element := range p.Elements {
			elements[i] = syntax.ArrayElement{Value: predicateToSyntax(element, args)}
		}
		return &syntax.Array{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Elements: elements}
	case types.PredUnary:
		return &syntax.Unary{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Operator: predicateOp(p.Op), Operand: predicateToSyntax(p.Operand, args)}
	case types.PredBinary:
		return &syntax.Binary{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Operator: predicateOp(p.Op), Left: predicateToSyntax(p.Left, args), Right: predicateToSyntax(p.Right, args)}
	case types.PredSelect:
		value := predicateToSyntax(p.Value, args)
		if field := literalRecordField(value, p.Field); field != nil {
			return field
		}
		return &syntax.Select{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Value: value, Field: p.Field}
	case types.PredCall:
		arguments := make([]syntax.Expr, len(p.Arguments))
		for i, argument := range p.Arguments {
			arguments[i] = predicateToSyntax(argument, args)
		}
		function := predicateToSyntax(p.Function, args)
		if selected, isSelect := function.(*syntax.Select); isSelect && p.Dictionary > 0 {
			selected.Constraint = p.Constraint
		}
		return &syntax.Call{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Function: function, Arguments: arguments}
	case types.PredImplies:
		return &syntax.Binary{ExprInfo: syntax.ExprInfo{Span: syntaxSpan(p.At)}, Operator: syntax.FatArrow, Left: predicateToSyntax(p.Left, args), Right: predicateToSyntax(p.Right, args)}
	}
	return nil
}

func literalRecordField(value syntax.Expr, field string) syntax.Expr {
	var fields []syntax.PayloadField
	switch record := value.(type) {
	case *syntax.RecordExpr:
		if record.Base != nil {
			return nil
		}
		fields = record.Fields
	case *syntax.Construct:
		fields = record.Fields
	default:
		return nil
	}
	for _, candidate := range fields {
		if candidate.Name == field {
			return candidate.Value
		}
	}
	return nil
}

// checkAtom returns the predicate form of a check atom: the call a `<-` step
// runs, whose result is the value a later `if` tests. It is a call to a
// bool-returning callee (design.md#fact-atoms), which the caller has already seen
// produce a bool result.
func (c *Checker) checkAtom(value syntax.Expr) (types.PredicateExpr, bool) {
	call, ok := value.(*syntax.Call)
	if !ok {
		return nil, false
	}
	return syntax.PredicateFromExpr(call)
}

// checkAtomSyntax is checkAtom widened to the value's type: a name whose type is
// an Effect returning bool is a check passed as a value, and its atom is the name
// itself (design.md#fact-atoms, design.md#proof-values).
func (c *Checker) checkAtomSyntax(value syntax.Expr, typ types.Type) (types.PredicateExpr, bool) {
	if call, ok := value.(*syntax.Call); ok {
		return c.checkAtom(call)
	}
	if _, ok := value.(*syntax.Name); ok && c.isEffectBool(typ) {
		return syntax.PredicateFromExpr(value)
	}
	return nil, false
}

// isEffectBool reports whether t is an Effect whose result is a bool, bare or
// refined (design.md#fact-atoms).
func (c *Checker) isEffectBool(t types.Type) bool {
	if _, _, valueType, isEffect := types.EffectParts(c.u.Resolve(t)); isEffect {
		return isBoolResult(valueType)
	}
	return false
}

// isBoolResult reports whether a check's result is a bool, bare or refined with
// an inline result fact (design.md#fact-atoms, design.md#result-facts).
func isBoolResult(t types.Type) bool {
	if types.Equal(t, types.Bool) {
		return true
	}
	if _, inlineBase, ok := types.WhereOuter(t); ok {
		return types.Equal(inlineBase, types.Bool)
	}
	return false
}

// narrowFacts computes the facts a true value of the check `value` establishes
// (design.md#narrowing, design.md#result-facts): the check atom itself, and any result fact the
// check's result type declares, with the check's arguments substituted for its
// parameter names. checked is the check's checked call.
func (c *Checker) narrowFacts(value syntax.Expr, checked Expr) []fact {
	facts := []fact{{atom: value, checkText: c.sourceSlice(value.Info().Span)}}
	checkedCall, ok := checked.(*Call)
	if !ok {
		return facts
	}
	function, ok := c.u.Resolve(checkedCall.Function.Info().Type).(types.Func)
	if !ok {
		return facts
	}
	result := function.Result()
	if _, _, valueType, isEffect := types.EffectParts(c.u.Resolve(result)); isEffect {
		result = valueType
	}
	inline, _, ok := types.WhereOuter(c.u.Resolve(result))
	if !ok {
		return facts
	}
	implies, ok := inline.Predicate.(types.PredImplies)
	if !ok {
		return facts
	}
	call, ok := value.(*syntax.Call)
	if !ok {
		return facts
	}
	args := make(map[string]syntax.Expr, len(call.Arguments))
	argTexts := make(map[string]string, len(call.Arguments))
	names := function.ParameterNames()
	for i, name := range names {
		if i < len(call.Arguments) {
			args[name] = call.Arguments[i]
			argTexts[name] = c.argumentText(call.Arguments[i])
		}
	}
	facts = append(facts, fact{
		atom:      predicateToSyntax(implies.Right, args),
		checkText: c.sourceSlice(value.Info().Span),
		factPred:  implies.Right,
		argTexts:  argTexts,
	})
	return facts
}

// addProofResultFact introduces the fact a Proof-valued result states, when the
// step or let that produced it runs it (design.md#proof-values). The result's
// predicate already names the bindings it is about (design.md#proof-values), so
// the fact is the predicate itself. The one exception is a call whose proof is a
// parameter's check: that check's own result fact needs the call's argument syntax.
func (c *Checker) addProofResultFact(result types.Type, source syntax.Expr, checked Expr) {
	inline, inlineBase, isProof := types.WhereOuter(c.u.Resolve(result))
	if !isProof || !types.Equal(inlineBase, types.Unit) {
		return
	}
	if call, isCall := source.(*syntax.Call); isCall {
		if checkedCall, isCheckedCall := checked.(*Call); isCheckedCall {
			if facts, narrowed := c.narrowProofCall(call, checkedCall); narrowed {
				c.state.knownFacts = append(c.state.knownFacts, facts...)
				return
			}
		}
	}
	before := len(c.state.knownFacts)
	c.state.knownFacts = append(c.state.knownFacts, c.proofFact(inline.Predicate))
	c.tagOrigin(before, source)
}

// addReturnedResultFact makes a pure value refinement available after a checked
// Quill call has been bound. General Effect results remain unsupported here.
func (c *Checker) addReturnedResultFact(result types.Type, source syntax.Expr, name string, local map[string]localBinding) bool {
	if !c.trustedResultCall(source, local) {
		return false
	}
	before := len(c.state.knownFacts)
	added := c.addKnownReturnedResultFact(result, name, local)
	c.tagOrigin(before, source)
	return added
}

// tagOrigin marks the facts from index `from` on as the result of the function that
// `source` calls.
func (c *Checker) tagOrigin(from int, source syntax.Expr) {
	call, ok := source.(*syntax.Call)
	if !ok {
		return
	}
	callee, ok := call.Function.(*syntax.Name)
	if !ok {
		return
	}
	for i := from; i < len(c.state.knownFacts); i++ {
		c.state.knownFacts[i].origin = callee.Text
	}
}

func (c *Checker) addKnownReturnedResultFact(result types.Type, name string, local map[string]localBinding) bool {
	inline, inlineBase, ok := types.WhereOuter(c.u.Resolve(result))
	if !ok || inline.Binder == "" || types.Equal(inlineBase, types.Unit) || types.Equal(inlineBase, types.Bool) {
		return false
	}
	binding, ok := local[name]
	if !ok {
		return false
	}
	predicate := mapPredNames(inline.Predicate, func(predName types.PredName) types.PredicateExpr {
		if predName.Name == inline.Binder && predName.ID == 0 {
			return types.PredName{Name: name, ID: binding.id, At: predName.At}
		}
		return predName
	})
	c.state.knownFacts = append(c.state.knownFacts, c.proofFact(predicate))
	return true
}

// addDirectResultFact makes a checked pure call's result predicate available at
// the call expression. The fact contains the call itself, so it is valid for
// strict operators without inventing a local binding identity.
func (c *Checker) addDirectResultFact(source syntax.Expr, checked Expr, local map[string]localBinding) {
	call, ok := source.(*syntax.Call)
	if !ok || !c.trustedResultCall(source, local) {
		return
	}
	defer c.tagOrigin(len(c.state.knownFacts), source)
	checkedCall, ok := checked.(*Call)
	if !ok {
		return
	}
	function, ok := c.u.Resolve(checkedCall.Function.Info().Type).(types.Func)
	if !ok {
		return
	}
	result := c.u.Resolve(function.Result())
	if _, _, _, isEffect := types.EffectParts(result); isEffect {
		return
	}
	inline, inlineBase, ok := types.WhereOuter(result)
	if !ok || inline.Binder == "" || types.Equal(inlineBase, types.Unit) || types.Equal(inlineBase, types.Bool) {
		return
	}
	parameterArgs := make(map[string]syntax.Expr, len(call.Arguments))
	parameterNames := make(map[string]bool, len(function.ParameterNames()))
	for i, name := range function.ParameterNames() {
		parameterNames[name] = true
		if i < len(call.Arguments) {
			parameterArgs[name] = call.Arguments[i]
		}
	}
	args := make(map[string]syntax.Expr, len(parameterArgs)+1)
	valid := true
	mapPredNames(inline.Predicate, func(name types.PredName) types.PredicateExpr {
		if name.Name == inline.Binder && name.ID == 0 {
			args[predBindingKey(name)] = call
		} else if argument, ok := parameterArgs[name.Name]; ok {
			args[predBindingKey(name)] = argument
		} else if parameterNames[name.Name] {
			valid = false
		} else if name.ID != 0 {
			node := &syntax.Name{Text: name.Name}
			c.bindings[node] = name.ID
			args[predBindingKey(name)] = node
		}
		return name
	})
	if !valid {
		return
	}
	predicate := predicateToSyntax(inline.Predicate, args)
	c.state.knownFacts = append(c.state.knownFacts, fact{atom: predicate, checkText: c.sourceSlice(source.Info().Span)})
}

// trustedResultCall accepts only calls to functions whose implementation Quill
// checked. Function parameters and host functions can carry written types but no
// checked body at this call site. A member of a service in scope is trusted too:
// a layer that implements the surface must produce each fact the member states
// (design.md#any-implementation-valid).
func (c *Checker) trustedResultCall(source syntax.Expr, local map[string]localBinding) bool {
	call, ok := source.(*syntax.Call)
	if !ok {
		return false
	}
	if member, isSelect := call.Function.(*syntax.Select); isSelect {
		if label, isName := member.Value.(*syntax.Name); isName {
			_, shadowed := local[label.Text]
			_, isService := c.services[label.Text]
			return isService && !shadowed
		}
		return false
	}
	name, ok := call.Function.(*syntax.Name)
	if !ok {
		return false
	}
	if binding, found := local[name.Text]; found {
		return binding.trustedFunction
	}
	if c.state.currentBindingName == name.Text {
		return true
	}
	return c.hostValue(c.scope.id(name.Text)) == nil
}

func (c *Checker) bindLocalValue(local map[string]localBinding, name string, value syntax.Expr, typ types.Type) {
	trustedFunction := c.trustedFunctionValue(value, local)
	trustedEffectResult := c.trustedEffectResultValue(value, typ, local)
	c.bindLocal(local, name, typ)
	binding := local[name]
	binding.trustedFunction = trustedFunction
	binding.trustedEffectResult = trustedEffectResult
	local[name] = binding
}

func (c *Checker) trustedEffectResultValue(value syntax.Expr, typ types.Type, local map[string]localBinding) bool {
	_, _, result, isEffect := types.EffectParts(c.u.Resolve(typ))
	if !isEffect {
		return false
	}
	inline, inlineBase, ok := types.WhereOuter(c.u.Resolve(result))
	if !ok || inline.Binder == "" || types.Equal(inlineBase, types.Unit) || types.Equal(inlineBase, types.Bool) {
		return false
	}
	switch source := value.(type) {
	case *syntax.Call:
		return c.trustedResultCall(source, local)
	case *syntax.Name:
		binding, ok := local[source.Text]
		return ok && binding.trustedEffectResult
	default:
		return false
	}
}

func (c *Checker) trustedFunctionValue(value syntax.Expr, local map[string]localBinding) bool {
	switch expression := value.(type) {
	case *syntax.Lambda:
		return true
	case *syntax.Name:
		if binding, found := local[expression.Text]; found {
			return binding.trustedFunction
		}
		return c.hostValue(c.scope.id(expression.Text)) == nil
	}
	return false
}

// widenResultBinding erases the carried refinement from an ordinary value's
// type after addReturnedResultFact has moved its predicate into the local facts.
// Operators can then use the base type without discarding the checked fact.
func (c *Checker) widenResultBinding(name string, local map[string]localBinding) {
	binding, ok := local[name]
	if !ok {
		return
	}
	_, inlineBase, ok := types.WhereOuter(c.u.Resolve(binding.typ))
	if !ok || types.Equal(inlineBase, types.Unit) || types.Equal(inlineBase, types.Bool) {
		return
	}
	binding.typ = inlineBase
	local[name] = binding
	c.bindingTypes[binding.id] = inlineBase
}

// resultFactOf reads the predicate a function result declares and holds its body
// to (design.md#result-facts, design.md#proof-values). General value predicates
// apply to pure results; Effects retain the existing proof and boolean-check
// contracts until their success payload can be validated safely.
func (c *Checker) resultFactOf(t types.Type) *resultFactCheck {
	t = c.u.Resolve(t)
	_, _, valueType, isEffect := types.EffectParts(t)
	if isEffect {
		t = valueType
	}
	inline, inlineBase, ok := types.WhereOuter(c.u.Resolve(t))
	if !ok {
		return nil
	}
	if isEffect && types.Equal(inlineBase, types.Bool) {
		if _, booleanImplication := inline.Predicate.(types.PredImplies); !booleanImplication {
			return nil
		}
	}
	predicate := inline.Predicate
	var when types.PredicateExpr
	// A boolean implication states its right side only when the result is true,
	// so a returned value owes the right side where its own value holds.
	// Other inline refinements state a predicate about the returned value itself.
	if implies, ok := predicate.(types.PredImplies); ok && types.Equal(inlineBase, types.Bool) {
		predicate, when = implies.Right, implies.Left
	}
	expected := types.Qualify(inlineBase, inline)
	if !types.Equal(inlineBase, types.Unit) {
		expected = inlineBase
	}
	return &resultFactCheck{predicate: predicate, when: when, binder: inline.Binder, expected: expected}
}

func widenEffectResultRefinement(t types.Type) types.Type {
	requirements, errors, result, isEffect := types.EffectParts(t)
	if !isEffect {
		return t
	}
	_, inlineBase, refined := types.WhereOuter(result)
	if !refined || types.Equal(inlineBase, types.Unit) {
		return t
	}
	return types.EffectOf(requirements, errors, inlineBase)
}

// resultFactSyntax renders a result fact as a syntax expression over the local
// bindings: each parameter name reads the parameter's binding, so the decider
// compares the fact's names by binding identity, never spelling.
func (c *Checker) resultFactSyntax(rf *resultFactCheck, local map[string]localBinding, result syntax.Expr) (fact, when syntax.Expr) {
	args := make(map[string]syntax.Expr, len(rf.params)+1)
	for _, name := range rf.params {
		if binding, ok := local[name]; ok {
			node := &syntax.Name{Text: name}
			c.bindings[node] = binding.id
			args[name] = node
		}
	}
	if rf.binder != "" {
		if call, ok := result.(*syntax.Call); ok && len(call.Arguments) == 1 && c.isBuiltinOKCall(call.Function, local) {
			result = call.Arguments[0]
		}
		args[rf.binder] = result
	}
	c.bindTaggedNames(rf.predicate, args)
	if rf.when != nil {
		when = predicateToSyntax(rf.when, args)
	}
	return predicateToSyntax(rf.predicate, args), when
}

// predicateSyntax renders a predicate over parameter names as a syntax expression
// over the local bindings: each parameter name reads the parameter's binding, so
// the decider compares the names by binding identity, never spelling.
func (c *Checker) predicateSyntax(pred types.PredicateExpr, params []string, local map[string]localBinding) syntax.Expr {
	args := make(map[string]syntax.Expr, len(params))
	for _, name := range params {
		if binding, ok := local[name]; ok {
			node := &syntax.Name{Text: name}
			c.bindings[node] = binding.id
			args[name] = node
		}
	}
	c.bindTaggedNames(pred, args)
	return predicateToSyntax(pred, args)
}

// checkResultFactTail checks one returned value against the declared result,
// then checks the result fact it promises (design.md#result-facts).
func (c *Checker) checkResultFactTail(tail syntax.Expr, actual types.Type, local map[string]localBinding) {
	rf := c.state.resultFact
	if rf == nil {
		return
	}
	// A tail that diverges (err) produces no value, so it produces no proof and
	// needs no fact (design.md#proof-values).
	if call, ok := tail.(*syntax.Call); ok && c.isBuiltinErrCall(call.Function, local) {
		return
	}
	if call, ok := tail.(*syntax.Call); ok && c.isBuiltinOKCall(call.Function, local) && len(call.Arguments) == 1 && resultTailChecksItself(call.Arguments[0]) {
		return
	}
	if _, _, value, isEffect := types.EffectParts(c.u.Resolve(actual)); isEffect {
		actual = value
	}
	_, unknownActual := c.u.Head(actual).(types.Var)
	if c.proofResult(rf.expected) && !c.proofResult(actual) && !unknownActual {
		c.report(tail.Info().Span, rf.name, fmt.Sprintf("declared Proof result (%s) cannot accept body of type %s", types.Print(rf.expected), types.Print(actual)), nil, nil)
		return
	}
	flowed := c.flow(tail.Info().Span, "result", rf.expected, actual, tail)
	if !flowed {
		return
	}
	if c.proofResult(rf.expected) {
		return
	}
	fact, when := c.resultFactSyntax(rf, local, tail)
	facts := c.knownFactsAt(tail)
	if when != nil {
		facts = append(facts, when)
	}
	if c.entails(fact, facts) {
		return
	}
	if c.assumeTail(tail, rf) {
		return
	}
	expanded := c.expandPredicateAliasExpr(rf.predicate)
	c.report(tail.Info().Span, rf.name, rf.name+"'s result must imply "+types.PredicateString(rf.predicate, nil)+"; in this branch nothing is known of "+types.PredicateString(expanded, nil)+c.ownerNote(rf.predicate), nil, nil)
}

func (c *Checker) proofResult(result types.Type) bool {
	if result == nil {
		return false
	}
	result = c.u.Head(result)
	if _, _, value, isEffect := types.EffectParts(result); isEffect {
		result = c.u.Head(value)
	}
	_, proofBase, ok := types.WhereOuter(result)
	return ok && types.Equal(c.u.Head(proofBase), types.Unit)
}

// predicateOp maps a precondition operator string to its syntax token kind.
func predicateOp(op string) syntax.Kind {
	switch op {
	case "and":
		return syntax.And
	case "or":
		return syntax.Or
	case "not":
		return syntax.Not
	case "==":
		return syntax.Equal
	case "!=":
		return syntax.NotEqual
	case "<":
		return syntax.Less
	case "<=":
		return syntax.LessEqual
	case ">":
		return syntax.Greater
	case ">=":
		return syntax.GreaterEqual
	case "+":
		return syntax.Plus
	case "-":
		return syntax.Minus
	case "*":
		return syntax.Star
	case "/":
		return syntax.Slash
	case "%":
		return syntax.Percent
	}
	return syntax.Invalid
}

// argumentText names a call argument in a diagnostic: its source text when the
// span is readable, else the name or literal it is.
func (c *Checker) argumentText(argument syntax.Expr) string {
	if text := c.sourceSlice(argument.Info().Span); text != "" {
		return text
	}
	naming, _ := c.valueText(argument)
	return naming
}

// preconditionCalleeName names the function a call discharges a precondition
// for, as the reader wrote it: `Array.at` for a direct call, `get` for an alias.
func (c *Checker) preconditionCalleeName(function syntax.Expr) string {
	switch function := function.(type) {
	case *syntax.Name:
		return function.Text
	case *syntax.Select:
		if base, ok := function.Value.(*syntax.Name); ok {
			return base.Text + "." + function.Field
		}
		return function.Field
	}
	return c.callName(function)
}

func (c *Checker) intervalForType(t types.Type) (decider.Interval, bool) {
	r, _, ok := types.NamedOuter(c.u.Head(t))
	if !ok {
		return decider.Interval{}, false
	}
	info, ok := c.refinementNamed(r.Name)
	if !ok {
		return decider.Interval{}, false
	}
	return predicateInterval(info.binder, info.predicate)
}

// predicateInterval reads the bounded parameter shape without solving a
// predicate. It accepts conjunctions of binder-to-closed comparisons.
func predicateInterval(binder string, predicate syntax.Expr) (decider.Interval, bool) {
	interval := decider.Interval{Lo: math.Inf(-1), Hi: math.Inf(1)}
	lower, upper := false, false
	read := func(expr syntax.Expr) bool {
		comparison, ok := expr.(*syntax.Binary)
		if !ok {
			return false
		}
		name, leftName := comparison.Left.(*syntax.Name)
		other, rightName := comparison.Right.(*syntax.Name)
		var value float64
		var op syntax.Kind = comparison.Operator
		if leftName && name.Text == binder {
			v, closed := decider.ClosedValue(comparison.Right)
			if !closed {
				return false
			}
			value = v
		} else if rightName && other.Text == binder {
			v, closed := decider.ClosedValue(comparison.Left)
			if !closed {
				return false
			}
			value = v
			switch op {
			case syntax.Less:
				op = syntax.Greater
			case syntax.LessEqual:
				op = syntax.GreaterEqual
			case syntax.Greater:
				op = syntax.Less
			case syntax.GreaterEqual:
				op = syntax.LessEqual
			default:
				return false
			}
		} else {
			return false
		}
		switch op {
		case syntax.Greater, syntax.GreaterEqual:
			open := op == syntax.Greater
			if !lower || value > interval.Lo || (value == interval.Lo && !open && interval.LoOpen) {
				interval.Lo, interval.LoOpen = value, open
			}
			lower = true
		case syntax.Less, syntax.LessEqual:
			open := op == syntax.Less
			if !upper || value < interval.Hi || (value == interval.Hi && !open && interval.HiOpen) {
				interval.Hi, interval.HiOpen = value, open
			}
			upper = true
		default:
			return false
		}
		return true
	}
	for _, conjunct := range syntaxConjuncts(predicate) {
		if !read(conjunct) {
			return decider.Interval{}, false
		}
	}
	if !lower || !upper || interval.Lo > interval.Hi || (interval.Lo == interval.Hi && (interval.LoOpen || interval.HiOpen)) {
		return decider.Interval{}, false
	}
	return interval, true
}
