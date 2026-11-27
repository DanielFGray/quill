package checker

import (
	"fmt"
	"slices"
	"strings"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

func (c *Checker) inferLambda(lambda *syntax.Lambda, local map[string]localBinding, expected types.Type, parameterBounds map[int]decider.Interval) Expr {
	defer c.enterThunk()()
	if parameterBounds == nil {
		parameterBounds = c.lambdaBounds
	}
	if expected != nil {
		expected = c.u.Resolve(expected)
	}
	parameterTypes := make([]types.Type, len(lambda.Parameters))
	var bodyExpected types.Type
	if function, ok := c.u.Resolve(expected).(types.Func); ok && len(function.Parameters()) == len(lambda.Parameters) {
		copy(parameterTypes, function.Parameters())
		bodyExpected = function.Result()
	} else {
		for i, p := range lambda.Parameters {
			parameterTypes[i] = p.Type
		}
	}
	for i, p := range lambda.Parameters {
		if p.Unit {
			c.unify(p.Span, "lambda parameter", types.Unit, parameterTypes[i])
		}
	}
	child := copyEnv(local)
	priorBounds := c.state.bounds
	c.state.bounds = copyBounds(priorBounds)
	names := make([]string, len(lambda.Parameters))
	for i, p := range lambda.Parameters {
		c.bindLocal(child, p.Name, parameterTypes[i])
		binding := child[p.Name]
		if interval, ok := c.intervalForType(parameterTypes[i]); ok {
			c.state.bounds[decider.Key{ID: binding.id}] = interval
		}
		if interval, ok := parameterBounds[i]; ok {
			c.state.bounds[decider.Key{ID: binding.id}] = interval
		}
		names[i] = p.Name
	}
	c.recordLambdaParameters(lambda, child, names)
	c.tagParameterProofs(child, names)
	// The body is checked against the tagged result, so its proofs name the lambda's
	// bindings. The lambda's own type keeps the declared spelling (declaredResult).
	declaredResult := bodyExpected
	if bodyExpected != nil {
		bodyExpected = tagResultNames(bodyExpected, child, names)
	}
	// Hold the body to a declared result fact (design.md#result-facts): a `bool where
	// b -> b => P` result checks every tail path by implication, not by
	// unification.
	rf := c.resultFactOf(bodyExpected)
	if rf != nil {
		rf.name = c.state.currentBindingName
		rf.lambda = lambda
		_, rf.assumed = c.returnedByAssumption(lambda)
		if function, ok := c.u.Resolve(expected).(types.Func); ok {
			rf.params = function.ParameterNames()
		}
		bodyExpected = widenEffectResultRefinement(bodyExpected)
	}
	savedFact := c.state.resultFact
	savedTail := c.state.resultFactTail
	c.state.resultFact = rf
	c.state.resultFactTail = rf != nil
	// A function's own `requires` is a fact inside its body: the caller
	// guaranteed it, so the body may rely on it (design.md#preconditions).
	savedKnown := c.state.knownFacts
	c.state.knownFacts = append(append([]fact(nil), c.state.knownFacts...), c.refinedParameterFacts(names, parameterTypes, child)...)
	var requires types.PredicateExpr
	if function, ok := c.u.Resolve(expected).(types.Func); ok {
		if precondition := function.Precondition(); precondition != nil {
			requires = c.checkPredicateDemands(precondition.Predicate, precondition.Params, child, lambda.Info().Span)
			// The body may rely on the demand as a caller's discharge reads it: a protocol
			// fact whose implementation the parameter types select is its body here too.
			known, _ := c.expandProtocolFacts(precondition.Predicate, factScopeOf(precondition.Params, function.Parameters(), nil))
			assumed := fact{atom: c.predicateSyntax(known, precondition.Params, child)}
			c.state.knownFacts = append(append([]fact(nil), c.state.knownFacts...), assumed)
		}
		if rf != nil && c.proofResult(rf.expected) {
			c.checkPredicateDemands(rf.predicate, rf.params, child, lambda.Info().Span)
		}
		for _, parameterType := range parameterTypes {
			proof, proofBase, ok := types.WhereOuter(c.u.Resolve(parameterType))
			if ok && types.Equal(proofBase, types.Unit) {
				atom := c.predicateSyntax(proof.Predicate, function.ParameterNames(), child)
				c.state.knownFacts = append(c.state.knownFacts, fact{atom: atom})
			}
		}
	}
	savedLambdaBounds := c.lambdaBounds
	c.lambdaBounds = nil
	savedFactTail := c.state.factTail
	c.state.factTail = nil
	body := c.infer(lambda.Body, child, bodyExpected)
	c.state.factTail = savedFactTail
	c.lambdaBounds = savedLambdaBounds
	if rf != nil {
		switch lambda.Body.(type) {
		case *syntax.DoExpr, *syntax.IfExpr, *syntax.LetExpr, *syntax.MatchExpr:
			// enforced on each tail path during inference
		default:
			c.checkResultFactTail(lambda.Body, body.Info().Type, child)
		}
	}
	c.state.knownFacts = savedKnown
	c.state.resultFact = savedFact
	c.state.resultFactTail = savedTail
	c.state.bounds = priorBounds
	// A lambda body meets its declared result here (design.md#refined-types-are-nominal): a refined body
	// widens to a base result, and any other value meets a refined result
	// only through R.check. On either verdict the node's result is the
	// declared one, so the binding's own flow reports nothing twice, with the Host
	// mark of the body's value carried onto it (design.md#foreign-host-type).
	resultType := body.Info().Type
	if bodyExpected != nil {
		if _, unknown := c.u.Head(bodyExpected).(types.Var); !unknown {
			if rf == nil {
				c.flow(lambda.Body.Info().Span, "result", bodyExpected, body.Info().Type, lambda.Body)
			} else if _, _, _, isEffect := types.EffectParts(c.u.Resolve(declaredResult)); isEffect {
				c.flow(lambda.Body.Info().Span, "result", bodyExpected, body.Info().Type, lambda.Body)
			}
			resultType = types.CarryHost(c.u.Resolve(declaredResult), c.u.Resolve(body.Info().Type))
		}
	}
	result := types.NamedFunction(parameterTypes, names, resultType)
	if expected != nil {
		function, ok := c.u.Resolve(expected).(types.Func)
		if ok && function.Precondition() != nil {
			demand := function.Precondition()
			result = result.WithPrecondition(demand.Params, demand.Predicate)
		}
	}
	return &Lambda{ExprInfo: ExprInfo{Span: lambda.Info().Span, Type: result}, Parameters: names, Body: body, Requires: requires}
}

func (c *Checker) inferProof(name *syntax.Name, local map[string]localBinding, expected types.Type) Expr {
	info := func(t types.Type) ExprInfo { return ExprInfo{Span: name.Span, Type: t} }
	if expected != nil {
		proof, proofBase, ok := types.WhereOuter(c.u.Resolve(expected))
		if !ok || !types.Equal(proofBase, types.Unit) {
			c.report(name.Span, name.Text, "this proof must establish an expected Proof type", nil, nil)
			return &Literal{ExprInfo: info(types.Unit), Value: ""}
		}
		tail := c.state.factTail
		if tail == nil {
			tail = name
		}
		c.unfoldNote = ""
		if !c.inlineFactKnownAt(proof, proofBase, local, tail) {
			c.report(name.Span, name.Text, "this proof must establish "+types.PredicateString(proof.Predicate, nil)+c.ownerNote(proof.Predicate)+c.takeUnfoldNote(), nil, nil)
		}
		return &Literal{ExprInfo: info(types.Qualify(proofBase, proof)), Value: ""}
	}
	c.report(name.Span, name.Text, "this proof must establish an expected Proof type", nil, nil)
	return &Literal{ExprInfo: info(types.Unit), Value: ""}
}

func (c *Checker) inlineFactKnownAt(inline types.Where, inlineBase types.Type, local map[string]localBinding, tail syntax.Expr) bool {
	predicate, ok := inlineFactPred(inline, inlineBase)
	if !ok {
		return false
	}
	args := make(map[string]syntax.Expr, len(local))
	for name, binding := range local {
		node := &syntax.Name{Text: name}
		c.bindings[node] = binding.id
		args[name] = node
	}
	c.bindTaggedNames(predicate, args)
	fact := predicateToSyntax(predicate, args)
	return c.entails(fact, c.knownFactsAt(tail))
}

func (c *Checker) inferOKExpected(call *syntax.Call, local map[string]localBinding, expected types.Type) (Expr, bool) {
	_, _, expectedValue, isEffect := types.EffectParts(c.u.Resolve(expected))
	if !isEffect {
		return nil, false
	}
	functionValue := c.infer(call.Function, local, nil)
	function, ok := c.u.Resolve(functionValue.Info().Type).(types.Func)
	if !ok || len(function.Parameters()) != 1 {
		return nil, false
	}
	_, _, functionResultValue, resultIsEffect := types.EffectParts(c.u.Resolve(function.Result()))
	if !resultIsEffect {
		return nil, false
	}
	c.unify(call.Info().Span, "result", expectedValue, functionResultValue)
	argument := c.infer(call.Arguments[0], local, function.Parameters()[0])
	c.flow(call.Arguments[0].Info().Span, "call", function.Parameters()[0], argument.Info().Type, call.Arguments[0])
	return &Call{ExprInfo: ExprInfo{Span: call.Info().Span, Type: c.u.Resolve(function.Result())}, Function: functionValue, Arguments: []Expr{argument}}, true
}

// inferOverlayUpdate checks `{ ...base, ...overlay }` (design.md#record-update). The
// overlay's fields replace the base's, so the base must hold every one of them: the
// base is unified with the same row a literal update of those fields demands. The
// result is a let that binds the overlay once and an Update that reads each field from it.
func (c *Checker) inferOverlayUpdate(n *syntax.RecordExpr, base Expr, local map[string]localBinding, info func(types.Type) ExprInfo) Expr {
	overlay := c.infer(n.Overlay, local, nil)
	overlayType := c.u.Resolve(c.expandAliases(c.u.Resolve(overlay.Info().Type)))
	entries := coreRecordEntries(overlayType)
	if len(entries) == 0 {
		c.report(n.Overlay.Info().Span, "record update", "record update: the second spread must be a record with fields", nil, nil)
		return &Record{ExprInfo: info(c.freshType())}
	}
	slices.SortFunc(entries, func(a, b types.Entry) int { return strings.Compare(a.Label, b.Label) })
	labels := make([]string, len(entries))
	for i, entry := range entries {
		labels[i] = entry.Label
	}
	tail := c.freshRow()
	tail.Lacks = labels
	inputRow := types.Type(tail)
	for _, label := range labels {
		inputRow = types.Member(label, c.freshType(), inputRow)
	}
	c.unify(n.Span, "record update", base.Info().Type, types.Record(inputRow))
	name := fmt.Sprintf("$overlay%d", n.Span.Start.Offset)
	bound := &Name{ExprInfo: ExprInfo{Span: n.Overlay.Info().Span, Type: overlayType}, Text: name}
	fields := make([]RecordField, len(entries))
	output := types.Type(tail)
	for i, entry := range entries {
		fields[i] = RecordField{Label: entry.Label, Value: &Select{ExprInfo: ExprInfo{Span: n.Overlay.Info().Span, Type: entry.Type}, Value: bound, Field: entry.Label}}
		output = types.Member(entry.Label, entry.Type, output)
	}
	update := &Update{ExprInfo: info(types.Record(output)), Base: base, Fields: fields}
	return &Let{ExprInfo: update.ExprInfo, Bindings: []LetBinding{{Name: name, Value: overlay}}, Body: update}
}

// inferNamedUpdate checks `{ ...p, f: e }` and `{ ...p, ...q }` where p has a named
// record type T (design.md#record-update). T's one constructor builds the result: the
// base is read at one instantiation of T, the result is T at a second, fresh one, and
// a field that is not updated is read from the base, so it ties the two instantiations
// together at that field's type. It answers false when the base is not a named type,
// and the structural rules take over.
func (c *Checker) inferNamedUpdate(n *syntax.RecordExpr, base Expr, local map[string]localBinding, info func(types.Type) ExprInfo) (Expr, bool) {
	app, ok := c.u.Head(base.Info().Type).(types.Apply)
	if !ok {
		return nil, false
	}
	constructors := c.constructorsOf(constructorID(app.Con))
	if len(constructors) == 0 {
		return nil, false
	}
	failed := func() (Expr, bool) { return &Record{ExprInfo: info(c.freshType())}, true }
	if len(constructors) > 1 {
		c.report(n.Span, "record update", fmt.Sprintf("record update: %s has %d constructors, and only a type with one constructor has fields to update", c.print(c.u.Resolve(base.Info().Type)), len(constructors)), nil, nil)
		return failed()
	}
	con := constructors[0]
	if c.refuseOpaque(n.Span, con) {
		return failed()
	}
	resultOf := func(t types.Type) types.Type {
		if f, ok := t.(types.Func); ok {
			return f.Result()
		}
		return t
	}
	oldType, oldFields := c.instantiateConstructor(con)
	newType, newFields := c.instantiateConstructor(con)
	c.unify(n.Span, "record update", resultOf(oldType), base.Info().Type)

	baseName := fmt.Sprintf("$base%d", n.Span.Start.Offset)
	bound := &Name{ExprInfo: ExprInfo{Span: n.Base.Info().Span, Type: base.Info().Type}, Text: baseName}
	values := map[string]Expr{}
	bindings := []LetBinding{{Name: baseName, Value: base}}
	known := func(label string, span syntax.Span) bool {
		if _, declared := newFields[label]; !declared {
			c.report(span, label, fmt.Sprintf("record update: %s has no field %s", c.print(c.u.Resolve(base.Info().Type)), label), nil, nil)
			return false
		}
		return true
	}
	if n.Overlay != nil {
		overlay := c.infer(n.Overlay, local, nil)
		overlayType := c.u.Resolve(c.expandAliases(c.u.Resolve(overlay.Info().Type)))
		var entries []types.Entry
		if view, named := c.singleConstructorRecord(types.Record(types.RowEmpty{}), overlayType); named {
			entries = coreRecordEntries(view)
		} else {
			entries = coreRecordEntries(overlayType)
		}
		if len(entries) == 0 {
			c.report(n.Overlay.Info().Span, "record update", "record update: the second spread must be a record with fields", nil, nil)
			return failed()
		}
		overlayName := fmt.Sprintf("$overlay%d", n.Span.Start.Offset)
		overlayBound := &Name{ExprInfo: ExprInfo{Span: n.Overlay.Info().Span, Type: overlayType}, Text: overlayName}
		bindings = append(bindings, LetBinding{Name: overlayName, Value: overlay})
		for _, entry := range entries {
			if !known(entry.Label, n.Overlay.Info().Span) {
				continue
			}
			c.flow(n.Overlay.Info().Span, entry.Label, newFields[entry.Label], entry.Type, n.Overlay)
			values[entry.Label] = &Select{ExprInfo: ExprInfo{Span: n.Overlay.Info().Span, Type: entry.Type}, Value: overlayBound, Field: entry.Label}
		}
	}
	for _, field := range n.Fields {
		if _, twice := values[field.Name]; twice {
			c.report(field.Span, field.Name, "S12: duplicate record field", nil, nil)
			continue
		}
		if !known(field.Name, field.Span) {
			c.infer(field.Value, local, nil)
			continue
		}
		value := c.infer(field.Value, local, newFields[field.Name])
		c.flow(field.Span, field.Name, newFields[field.Name], value.Info().Type, field.Value)
		values[field.Name] = value
	}
	ordered := make([]RecordField, 0, len(con.order))
	for _, label := range con.order {
		value, updated := values[label]
		if !updated {
			c.unify(n.Span, label, newFields[label], oldFields[label])
			value = &Select{ExprInfo: ExprInfo{Span: n.Base.Info().Span, Type: oldFields[label]}, Value: bound, Field: label}
		}
		ordered = append(ordered, RecordField{Label: label, Value: value})
	}
	build := &Construct{ExprInfo: info(resultOf(newType)), Constructor: c.constructorName(con), Fields: ordered, Representation: con.repr}
	return &Let{ExprInfo: build.ExprInfo, Bindings: bindings, Body: build}, true
}

// constructorName is a constructor's declared name, which is its tag at run time,
// whichever name the file binds it under.
func (c *Checker) constructorName(con constructor) string {
	for id, candidate := range c.constructorsOfType(con.parent) {
		if candidate.ordinal == con.ordinal {
			return id.Name
		}
	}
	return ""
}

func (c *Checker) inferLet(expression *syntax.LetExpr, local map[string]localBinding, expected types.Type) Expr {
	child := copyEnv(local)
	savedKnown := c.state.knownFacts
	bindings := make([]LetBinding, 0, len(expression.Bindings))
	seen := map[string]bool{}
	for _, binding := range expression.Bindings {
		if seen[binding.Name] {
			c.report(binding.Span, binding.Name, "duplicate local let binding", nil, nil)
		}
		seen[binding.Name] = true
		value := c.infer(binding.Value, child, nil)
		bindings = append(bindings, LetBinding{Name: binding.Name, Value: value})
		c.bindLocalValue(child, binding.Name, binding.Value, value.Info().Type)
		c.addProofResultFact(value.Info().Type, binding.Value, value)
		if c.addReturnedResultFact(value.Info().Type, binding.Value, binding.Name, child) {
			c.widenResultBinding(binding.Name, child)
		}
		c.addLetEquation(binding.Name, binding.Value, child[binding.Name], value.Info().Type)
	}
	body := c.infer(expression.Body, child, expected)
	if c.state.resultFact != nil && c.state.resultFactTail && !resultTailChecksItself(expression.Body) {
		c.checkResultFactTail(expression.Body, body.Info().Type, child)
	}
	c.state.knownFacts = savedKnown
	return &Let{ExprInfo: ExprInfo{Span: expression.Info().Span, Type: body.Info().Type}, Bindings: bindings, Body: body}
}

// addLetEquation makes `name == value` known in the let body when the value is
// pure: its type is not an Effect and equals itself (equalsItself), and every call in it is pure. The name keeps
// its binding identity, so the decider reads the equation as a definition of
// that binding (design.md#let-equations). An effectful value adds nothing.
func (c *Checker) addLetEquation(name string, source syntax.Expr, local localBinding, valueType types.Type) {
	// The name equals its value only where the value equals itself under the
	// emitted ==: not a float scalar, whose === is false for NaN.
	if !c.pureType(valueType) || isProofResult(valueType) || !c.equalsItself(valueType) {
		return
	}
	pure := true
	walkSyntaxUntil(source, func(node syntax.Expr) bool {
		if call, ok := node.(*syntax.Call); ok && !c.pureCall(call) {
			pure = false
		}
		return !pure
	})
	if !pure {
		return
	}
	ref := &syntax.Name{Text: name, Kind: syntax.LowerName}
	c.bindings[ref] = local.id
	equation := &syntax.Binary{Operator: syntax.Equal, Left: ref, Right: source, Identity: true}
	c.state.knownFacts = append(append([]fact(nil), c.state.knownFacts...), fact{atom: equation})
}

// pureType reports whether t, after every arrow, is not an Effect.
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

// isProofResult reports whether t, after every arrow, is a Proof: unit refined
// by a predicate.
func isProofResult(t types.Type) bool {
	for {
		function, ok := t.(types.Func)
		if !ok {
			break
		}
		t = function.Result()
	}
	_, inlineBase, ok := types.WhereOuter(t)
	return ok && types.Equal(inlineBase, types.Unit)
}

func (c *Checker) inferIf(expression *syntax.IfExpr, local map[string]localBinding, expected types.Type) Expr {
	condition := c.infer(expression.Condition, local, nil)
	c.flow(expression.Condition.Info().Span, "if condition", types.Bool, condition.Info().Type, expression.Condition)
	priorFacts := c.state.branchFacts
	priorBounds := c.state.bounds
	priorKnown := c.state.knownFacts
	c.state.branchFacts = withBranchFact(priorFacts, expression.Condition, true)
	c.state.bounds = copyBounds(priorBounds)
	c.narrowBranch(expression.Condition, true)
	c.state.knownFacts = c.introduceImplication(expression.Condition, local, priorKnown)
	thenBranch := c.infer(expression.Then, local, expected)
	thenSide := c.siblingHere(expression.Then.Info().Span, expression.Then)
	// Compounds (do/if/let/match) check their own tails while inferred; reporting
	// again at the branch span duplicates the leaf diagnostic (and points at the
	// enclosing else/then rather than the failing return).
	if c.state.resultFact != nil && c.state.resultFactTail && !resultTailChecksItself(expression.Then) {
		c.checkResultFactTail(expression.Then, thenBranch.Info().Type, local)
	}
	c.state.branchFacts = withBranchFact(priorFacts, expression.Condition, false)
	c.state.bounds = copyBounds(priorBounds)
	c.narrowBranch(expression.Condition, false)
	c.state.knownFacts = priorKnown
	elseBranch := c.infer(expression.Else, local, expected)
	elseSide := c.siblingHere(expression.Else.Info().Span, expression.Else)
	if c.state.resultFact != nil && c.state.resultFactTail && !resultTailChecksItself(expression.Else) {
		c.checkResultFactTail(expression.Else, elseBranch.Info().Type, local)
	}
	c.state.bounds = priorBounds
	c.state.branchFacts = priorFacts
	c.state.knownFacts = priorKnown
	joined := c.joinBranches(expression.Span, "if branches", thenBranch.Info().Type, elseBranch.Info().Type, [2]sibling{thenSide, elseSide})
	joined = c.carryHost(joined, thenBranch, elseBranch)
	return &If{ExprInfo: ExprInfo{Span: expression.Span, Type: joined}, Condition: condition, Then: thenBranch, Else: elseBranch}
}

// inferRightOperand infers the right operand of a binary operator. `and` and
// `or` short-circuit, so the right operand runs only where the left is true (`and`)
// or false (`or`): it is checked under that fact, as an `if` branch is, and a call
// there meets its `requires` from the conjuncts to its left (design.md#narrowing).
func (c *Checker) inferRightOperand(n *syntax.Binary, local map[string]localBinding) Expr {
	if n.Operator != syntax.And && n.Operator != syntax.Or {
		return c.infer(n.Right, local, nil)
	}
	truth := n.Operator == syntax.And
	priorFacts, priorBounds := c.state.branchFacts, c.state.bounds
	c.state.branchFacts = withBranchFact(priorFacts, n.Left, truth)
	c.state.bounds = copyBounds(priorBounds)
	c.narrowBranch(n.Left, truth)
	right := c.infer(n.Right, local, nil)
	c.state.branchFacts, c.state.bounds = priorFacts, priorBounds
	return right
}

func resultTailChecksItself(expression syntax.Expr) bool {
	switch expression.(type) {
	case *syntax.IfExpr, *syntax.LetExpr, *syntax.MatchExpr, *syntax.DoExpr:
		return true
	default:
		return false
	}
}

// markMutableCandidates identifies bindings that must stay monomorphic even
// when a declaration that uses them appears earlier in the file. Their final
// restriction is confirmed from the resolved inferred type after inference.
func (c *Checker) markMutableCandidates(file *syntax.File) {
	for changed := true; changed; {
		changed = false
		for _, declaration := range file.Declarations {
			var name string
			var typ types.Type
			var body syntax.Expr
			switch declaration := declaration.(type) {
			case *syntax.ValueDecl:
				name, typ, body = declaration.Name, declaration.Type, declaration.Body
			case *syntax.RecDecl:
				name, typ, body = declaration.Name, declaration.Type, declaration.Body
			default:
				continue
			}
			if !c.isMonomorphic(name) && (containsMutableType(c.expandAliases(typ)) || c.mutableCandidateExpr(body)) {
				c.define(name).monomorphic = true
				changed = true
			}
		}
	}
}

func (c *Checker) mutableCandidateExpr(expression syntax.Expr) bool {
	switch expression := expression.(type) {
	case *syntax.Name:
		return c.isMonomorphic(expression.Text)
	case *syntax.Lambda:
		return c.mutableCandidateExpr(expression.Body)
	case *syntax.Call:
		if selectExpr, ok := expression.Function.(*syntax.Select); ok {
			if base, ok := selectExpr.Value.(*syntax.Name); ok && (c.scope.id(base.Text) == CoreMapDeclarationID || c.scope.id(base.Text) == CoreRefDeclarationID) && selectExpr.Field == "new" {
				return true
			}
		}
		return c.mutableCandidateExpr(expression.Function)
	case *syntax.Construct:
		for _, field := range expression.Fields {
			if c.mutableCandidateExpr(field.Value) {
				return true
			}
		}
	case *syntax.RecordExpr:
		if c.mutableCandidateExpr(expression.Base) {
			return true
		}
		if c.mutableCandidateExpr(expression.Overlay) {
			return true
		}
		for _, field := range expression.Fields {
			if c.mutableCandidateExpr(field.Value) {
				return true
			}
		}
	case *syntax.Select:
		return c.mutableCandidateExpr(expression.Value)
	case *syntax.MatchExpr:
		for _, arm := range expression.Arms {
			if c.mutableCandidateExpr(arm.Body) {
				return true
			}
		}
	case *syntax.DoExpr:
		if expression.Result != nil {
			return c.mutableCandidateExpr(expression.Result)
		}
		if len(expression.Steps) > 0 {
			return c.mutableCandidateExpr(expression.Steps[len(expression.Steps)-1].Value)
		}
	}
	return false
}

func copyEnv(src map[string]localBinding) map[string]localBinding {
	dst := map[string]localBinding{}
	for k, v := range src {
		dst[k] = v
	}
	return dst
}

// bindLocal records one name a local scope introduces, with a fresh binding id,
// so a later shadowing binding of the same name gets a different id.
func (c *Checker) bindLocal(child map[string]localBinding, name string, typ types.Type) {
	c.bindingSeq++
	child[name] = localBinding{typ: typ, id: c.bindingSeq}
	c.bindingTypes[c.bindingSeq] = typ
}
