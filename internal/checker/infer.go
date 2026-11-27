package checker

import (
	"errors"
	"fmt"
	"slices"

	"quill/internal/decider"
	"quill/internal/syntax"
	"quill/internal/types"
)

func (c *Checker) infer(x syntax.Expr, local map[string]localBinding, expected types.Type) Expr {
	e := c.inferNode(x, local, expected)
	if call, ok := x.(*syntax.Call); ok && e != nil {
		// Record the inferred type before a requires-clause Effect<…, bool> is
		// read as bool: purity must still see the Effect (design.md#refinement-decider).
		c.callTypes[call] = e.Info().Type
		if c.state.readingPredicate {
			if _, _, value, effect := types.EffectParts(c.u.Head(e.Info().Type)); effect && c.u.Head(value) == types.Bool {
				e.Info().Type = types.Bool
			}
		}
		c.addDirectResultFact(call, e, local)
	}
	return e
}

func (c *Checker) inferNode(x syntax.Expr, local map[string]localBinding, expected types.Type) Expr {
	if expected != nil {
		expected = c.u.Head(expected)
	}
	if c.proofResult(expected) {
		if name, ok := x.(*syntax.Name); ok && c.isCoreProofName(name, local) {
			return c.inferProof(name, local, expected)
		}
	}
	info := func(t types.Type) ExprInfo { return ExprInfo{Span: x.Info().Span, Type: t} }
	switch n := x.(type) {
	case *syntax.Literal:
		if n.Kind == syntax.IntLit && !intLiteralInSafeRange(n.Value) {
			c.report(n.Info().Span, n.Value, "int literal out of safe range: "+n.Value, nil, nil)
		}
		return &Literal{ExprInfo: info(n.Type), Value: n.Value}
	case *syntax.Name:
		if n.Kind == syntax.UpperName {
			if con, ok := c.constructorNamed(n.Text); ok {
				if c.refuseOpaque(n.Span, con) {
					return &Name{ExprInfo: info(c.freshType()), Text: n.Text}
				}
				typ, _ := c.instantiateConstructor(con)
				return &Name{ExprInfo: info(typ), Text: c.declaredName(n.Text), Declaration: c.scope.id(n.Text), Representation: con.repr}
			}
		}
		if b, ok := local[n.Text]; ok {
			c.bindings[n] = b.id
			// Each use of a local opens the Effects it produces (design.md#effect-rows-open-at-each-use).
			return &Name{ExprInfo: info(c.u.OpenPositiveEffects(b.typ)), Text: n.Text}
		}
		c.requireEntryForm(n)
		declaration := c.scope.id(n.Text)
		if declaration == coreProof {
			c.report(n.Span, n.Text, "this proof must establish an expected Proof type", nil, nil)
			return &Literal{ExprInfo: info(types.Unit), Value: ""}
		}
		if declaration == coreErr {
			c.report(n.Span, n.Text, "err-as-a-value: err can only be called directly as err(error)", nil, nil)
			return &Name{ExprInfo: info(c.freshType()), Text: n.Text}
		}
		if declaration == coreExpect {
			c.report(n.Span, n.Text, "expect-as-a-value: expect can only be called directly as expect(condition)", nil, nil)
			return &Name{ExprInfo: info(c.freshType()), Text: n.Text}
		}
		if read, isMember := c.memberRead(n.Span, declaration); isMember {
			return read
		}
		if t, ok := c.valueType(n.Text); ok {
			if scheme := c.schemeOf(n.Text); scheme != nil && !c.state.open[n.Text] && !c.isMonomorphic(n.Text) {
				instance := c.u.InstantiateQualified(*scheme)
				instance.Predicates = withoutDistinct(instance.Predicates)
				c.state.activePredicates = append(c.state.activePredicates, instance.Predicates...)
				return &Name{ExprInfo: ExprInfo{Span: n.Span, Type: instance.Type, Predicates: instance.Predicates}, Text: n.Text, Declaration: declaration, Intrinsic: intrinsicFor(declaration)}
			}
			if _, isCon := c.constructorNamed(n.Text); !isCon {
				if c.isMonomorphic(n.Text) || c.state.open[n.Text] {
					// No quantifier: the variables are shared, the Effects it produces still open.
					t = c.u.OpenPositiveEffects(t)
				} else {
					t = c.u.Instantiate(t)
				}
			}
			return &Name{ExprInfo: info(t), Text: n.Text, Declaration: declaration, Intrinsic: intrinsicFor(declaration)}
		}
		if name, ok := c.inferFactName(n, info); ok {
			return name
		}
		if value, isModule := c.moduleValue(n, info); isModule {
			return value
		}
		if service, declared := c.services[n.Text]; declared {
			surface := c.declaredSurface(n.Text, service)
			read := types.EffectOf(types.Record(types.Member(n.Text, surface, types.RowEmpty{})), types.RowEmpty{}, surface)
			return &Name{ExprInfo: info(c.u.OpenPositiveEffects(read)), Text: n.Text, ServiceRead: n.Text}
		}
		c.report(n.Span, n.Text, c.unboundMessage(n.Text, "unbound name "+n.Text, c.valueNamesInScope(local)), nil, nil)
		return &Name{ExprInfo: info(c.freshType()), Text: n.Text}
	case *syntax.Lambda:
		return c.inferLambda(n, local, expected, nil)
	case *syntax.Call:
		if !c.state.readingPredicate {
			if body, isPredicate := c.expandPredicateValue(n, local); isPredicate {
				return c.inferExpandedPredicate(n, body, local, expected)
			}
		}
		if c.isAssumeCall(n, local) {
			return c.inferAssumeCall(n, local, info)
		}
		if expected != nil && c.isBuiltinOKCall(n.Function, local) && len(n.Arguments) == 1 {
			if result, ok := c.inferOKExpected(n, local, expected); ok {
				return result
			}
		}
		if c.isBuiltinExpectCall(n.Function, local) {
			return c.expectCall(n, local)
		}
		if c.isBuiltinErrCall(n.Function, local) && len(n.Arguments) == 1 {
			arg := c.infer(n.Arguments[0], local, nil)
			argType := c.u.Resolve(arg.Info().Type)
			// A union value raises the row it is a case of; any other value is one case.
			var failures types.Type
			if union, isUnion := argType.(types.UnionType); isUnion {
				failures = union.Row()
			} else if variable, isVar := argType.(types.Var); isVar && !c.u.IsRigid(variable) {
				// An argument of unknown type is a value of some case whose label is
				// not known yet: make it a union over an open row with no cases, so
				// the caller's tag lands in that row (design.md#value-unions).
				row := c.freshRow()
				union, _ := c.union(n.Span, "err", row)
				c.unify(n.Span, "err", variable, union)
				failures = row
			} else {
				// A declared type variable is a case under its written name; a value with
				// no run-time test (a record, a function) is refused by Distinct.
				label := unionLabel(argType)
				if v, isVar := argType.(types.Var); isVar {
					label = headName(v)
				}
				one, _ := c.union(n.Span, "err", types.Case(label, argType, c.freshRow()))
				failures = one.Row()
			}
			fn := &Name{ExprInfo: info(c.freshType()), Text: "err", Declaration: coreErr, Intrinsic: ErrIntrinsic}
			return &Call{ExprInfo: info(types.EffectOf(types.Record(c.freshRow()), failures, c.freshType())), Function: fn, Arguments: []Expr{arg}}
		}
		args := make([]Expr, len(n.Arguments))
		var fn Expr
		if lambda, isLambda := n.Function.(*syntax.Lambda); isLambda && len(lambda.Parameters) == len(n.Arguments) {
			// An applied lambda types each parameter by its argument, as `let` types
			// its binding, so the body is checked against the arguments' own types.
			result := expected
			if result == nil {
				result = c.freshType()
			}
			parameterTypes := make([]types.Type, len(n.Arguments))
			names := make([]string, len(n.Arguments))
			for i, argument := range n.Arguments {
				args[i] = c.infer(argument, local, nil)
				parameterTypes[i] = args[i].Info().Type
				names[i] = lambda.Parameters[i].Name
			}
			fn = c.inferLambda(lambda, local, types.NamedFunction(parameterTypes, names, result), nil)
		} else {
			fn = c.infer(n.Function, local, nil)
		}
		lambdaArgs := make([]*syntax.Lambda, len(n.Arguments))
		for i, arg := range n.Arguments {
			lambdaArgs[i], _ = arg.(*syntax.Lambda)
		}
		function, knownFunction := c.u.Head(fn.Info().Type).(types.Func)
		if !knownFunction {
			// The callee is not yet known to be a function: give it the shape of
			// this call so one path below checks the arity and every argument.
			shape := make([]types.Type, len(n.Arguments))
			for i := range shape {
				shape[i] = c.freshType()
			}
			function = types.Function(shape, c.freshType())
			c.unify(n.Info().Span, "call", fn.Info().Type, function)
		}
		parameters := function.Parameters()
		if len(parameters) != len(n.Arguments) {
			if len(n.Arguments) < len(parameters) {
				index := len(n.Arguments)
				names := function.ParameterNames()
				label := fmt.Sprintf("%d", index+1)
				if index < len(names) && names[index] != "" {
					label = names[index]
				}
				c.report(n.Info().Span, "call", "missing argument "+label, nil, nil)
			} else {
				c.report(n.Arguments[len(parameters)].Info().Span, "call", fmt.Sprintf("extra argument %d", len(parameters)+1), nil, nil)
			}
			for i, arg := range n.Arguments {
				args[i] = c.infer(arg, local, nil)
			}
			return &Call{ExprInfo: info(c.u.Resolve(function.Result())), Function: fn, Arguments: args}
		}
		entry := c.entryFormOf(n.Function, local)
		// Argument k stands for parameter k in every later parameter's type and in
		// the result (design.md#lemmas). One predicate per argument serves both.
		// An argument's predicate is read only once the argument is inferred:
		// pureTerm types a call it has not seen as a call outside any body, which
		// would resolve the argument's local names as globals. An argument still
		// uninferred when a later parameter needs it is a lambda, which has no
		// predicate of its own and stands for a fresh name.
		names := function.ParameterNames()
		predicates := make([]types.PredicateExpr, len(n.Arguments))
		predicateOf := func(i int) types.PredicateExpr {
			if predicates[i] == nil {
				if args[i] == nil {
					c.bindingSeq++
					predicates[i] = types.PredName{Name: c.sourceSlice(n.Arguments[i].Info().Span), ID: c.bindingSeq}
				} else {
					predicates[i] = c.argumentPredicate(n.Arguments[i], local)
				}
			}
			return predicates[i]
		}
		parameters = slices.Clone(parameters)
		substituteEarlier := func(i int) {
			if i == 0 || i >= len(parameters) {
				return
			}
			earlier := make([]types.PredicateExpr, i)
			for k := range earlier {
				earlier[k] = predicateOf(k)
			}
			parameters[i] = c.substituteArguments(parameters[i], names[:min(i, len(names))], earlier)
		}
		// Infer non-lambda arguments first. Their types can determine callback
		// parameter types, which lets field access in a lambda see its record.
		// hinted marks an argument whose expected type the call's own expected type
		// changed, so a mismatch there names the result the call must give.
		hinted := make([]bool, len(n.Arguments))
		checkArgument := func(i int, arg syntax.Expr, av Expr, inferStart int) {
			args[i] = av
			// A call has enough context to say which parameter a literal's rejected
			// part was destined for.
			defer func() {
				parameter := fmt.Sprintf("argument %d", i+1)
				if names := function.ParameterNames(); i < len(names) && names[i] != "" {
					parameter = names[i]
				}
				for d := inferStart; d < len(c.diagnostics); d++ {
					if c.diagnostics[d].Part {
						c.diagnostics[d].Message += fmt.Sprintf(" (%s expects %s for %s%s)", c.callName(n.Function), c.printHoles(c.u.Resolve(parameters[i])), parameter, c.toGive(expected, hinted[i]))
						c.diagnostics[d].Part = false
					}
				}
			}()
			diagnosticStart := len(c.diagnostics)
			if !c.flow(arg.Info().Span, "call", parameters[i], av.Info().Type, arg) {
				// A call has enough context to say which parameter rejected this
				// argument. Keep flow's type rules, but replace its generic mismatch.
				calleeName := c.callName(n.Function)
				parameter := fmt.Sprintf("argument %d", i+1)
				if names := function.ParameterNames(); i < len(names) && names[i] != "" {
					parameter = names[i]
				}
				argument := c.sourceSlice(arg.Info().Span)
				if argument == "" {
					argument = "this value"
				}
				sentence := fmt.Sprintf("%s expects %s for %s%s, but %s has type %s", calleeName,
					c.printHoles(c.u.Resolve(parameters[i])), parameter, c.toGive(expected, hinted[i] && !c.headsDiffer(parameters[i], av.Info().Type)), argument,
					c.printHoles(c.u.Resolve(av.Info().Type)))
				c.rewriteMismatch(diagnosticStart, arg.Info().Span, sentence)
				if name, ok := fn.(*Name); ok && argumentHints[name.Declaration] != "" && diagnosticStart < len(c.diagnostics) && c.diagnostics[diagnosticStart].Mismatch != nil {
					c.diagnostics[diagnosticStart].Message += ". " + argumentHints[name.Declaration]
				}
			}
		}
		for i, arg := range n.Arguments {
			if lambdaArgs[i] != nil {
				continue
			}
			inferStart := len(c.diagnostics)
			substituteEarlier(i)
			if args[i] == nil {
				var hint types.Type
				hint, hinted[i] = c.argumentHint(function.Result(), expected, parameters[i])
				args[i] = c.infer(arg, local, hint)
			}
			checkArgument(i, arg, args[i], inferStart)
		}
		for i, arg := range n.Arguments {
			if lambdaArgs[i] == nil {
				continue
			}
			var callbackBounds map[int]decider.Interval
			if i == 2 && c.isSeqFoldSyntax(n.Function) && len(n.Arguments) == 3 {
				if bounds, ok := c.closedRangeBounds(n.Arguments[0]); ok {
					if callback := lambdaArgs[i]; callback != nil && len(callback.Parameters) == 2 {
						callbackBounds = map[int]decider.Interval{1: bounds}
					}
				}
			}
			inferStart := len(c.diagnostics)
			substituteEarlier(i)
			expectedArg, hint := c.argumentHint(function.Result(), expected, parameters[i])
			hinted[i] = hint
			c.state.pendingEntry = entry
			if i == 2 && c.isSeqFoldSyntax(n.Function) && len(n.Arguments) == 3 {
				previous := c.lambdaBounds
				c.lambdaBounds = callbackBounds
				args[i] = c.infer(arg, local, expectedArg)
				c.lambdaBounds = previous
			} else {
				args[i] = c.infer(arg, local, expectedArg)
			}
			c.state.pendingEntry = noEntry
			checkArgument(i, arg, args[i], inferStart)
		}
		if function.Precondition() != nil {
			// The demand is checked after the body, so it keeps the whole type now.
			c.deferDemand(demandSite{Span: n.Span, Callee: c.preconditionCalleeName(n.Function), Arguments: n.Arguments, Parameters: parameters, Constraints: fn.Info().Predicates},
				c.u.Resolve(function).(types.Func).Precondition(), local)
		} else if c.recursiveCall(n.Function, local) {
			c.deferDemand(demandSite{Span: n.Span, Callee: c.state.currentBindingName, Arguments: n.Arguments, Parameters: parameters, Constraints: fn.Info().Predicates},
				c.state.recursiveDemand, local)
		}
		// Arguments determine protocol outputs before a caller reads fields or
		// applies another operator to this result.
		c.improveKnownInstances(c.state.activePredicates)
		for i := range predicates {
			predicateOf(i)
		}
		checked := &Call{ExprInfo: info(c.substituteArguments(c.u.Resolve(function.Result()), names, predicates)), Function: fn, Arguments: args}
		c.recordRecursiveCall(n, checked)
		return checked
	case *syntax.Construct:
		name, ok := n.Constructor.(*syntax.Name)
		if !ok {
			c.report(n.Span, "construct", "constructor expected", nil, nil)
			return &Construct{ExprInfo: info(c.freshType())}
		}
		con, ok := c.constructorNamed(name.Text)
		if !ok {
			c.report(n.Span, name.Text, c.unboundMessage(name.Text, "unknown constructor", nil), nil, nil)
			return &Construct{ExprInfo: info(c.freshType())}
		}
		if c.refuseOpaque(n.Span, con) {
			return &Construct{ExprInfo: info(c.freshType())}
		}
		fields := map[string]Expr{}
		result, ctorFields := c.instantiateConstructor(con)
		seenFields := map[string]bool{}
		for _, field := range n.Fields {
			if seenFields[field.Name] {
				c.report(field.Span, field.Name, "S12: duplicate constructor field", nil, nil)
			}
			seenFields[field.Name] = true
		}
		if f, ok := result.(types.Func); ok {
			payload := types.Type(types.RowEmpty{})
			if len(n.Fields) > 0 {
				entries := []types.Entry{}
				for _, pf := range n.Fields {
					entries = append(entries, types.Entry{Label: pf.Name, Type: ctorFields[pf.Name]})
				}
				payload = types.Row(entries...)
			}
			c.unify(n.Span, name.Text, f.Parameters()[0], types.Record(payload))
			result = f.Result()
		}
		for _, f := range n.Fields {
			// The field's type is the literal's expected type, as a call argument's
			// parameter type is (design.md#refined-types-are-nominal).
			ft := fieldType(ctorFields, f.Name)
			v := c.infer(f.Value, local, ft)
			fields[f.Name] = v
			if ft == nil {
				c.report(f.Span, f.Name, "unknown constructor field", nil, nil)
			} else {
				c.flow(f.Span, f.Name, ft, v.Info().Type, f.Value)
			}
		}
		ordered := make([]RecordField, 0, len(fields))
		for _, label := range con.order {
			if value, ok := fields[label]; ok {
				ordered = append(ordered, RecordField{Label: label, Value: value})
			}
		}
		return &Construct{ExprInfo: info(result), Constructor: c.declaredName(name.Text), Fields: ordered, Representation: con.repr}
	case *syntax.RecordExpr:
		if n.Base == nil {
			expectedFields := map[string]types.Type{}
			if expected != nil {
				for _, entry := range coreRecordEntries(c.u.Resolve(expected)) {
					expectedFields[entry.Label] = entry.Type
				}
			}
			return c.inferRecordLiteral(n, local, expectedFields, true)
		}
		base := c.infer(n.Base, local, nil)
		if update, ok := c.inferNamedUpdate(n, base, local, info); ok {
			return update
		}
		if n.Overlay != nil {
			return c.inferOverlayUpdate(n, base, local, info)
		}
		labels := make([]string, 0, len(n.Fields))
		for _, field := range n.Fields {
			if !slices.Contains(labels, field.Name) {
				labels = append(labels, field.Name)
			}
		}
		slices.Sort(labels)
		tail := c.freshRow()
		tail.Lacks = labels
		inputRow := types.Type(tail)
		for _, label := range labels {
			inputRow = types.Member(label, c.freshType(), inputRow)
		}
		input := types.Type(types.Record(inputRow))
		c.unify(n.Span, "record update", base.Info().Type, input)
		fields := c.inferRecordLiteral(n, local, nil, true).(*Record).Fields
		output := types.Type(tail)
		for _, label := range labels {
			for _, field := range fields {
				if field.Label == label {
					output = types.Member(label, field.Value.Info().Type, output)
					break
				}
			}
		}
		return &Update{ExprInfo: info(types.Record(output)), Base: base, Fields: fields}
	case *syntax.Select:
		if qualifier, ok := n.Value.(*syntax.Name); ok {
			if protocol, protocolID, found := c.qualifierProtocol(qualifier); found {
				for _, method := range protocol.declaration.Methods {
					if method.Name != n.Field {
						continue
					}
					replacements := map[string]types.Type{}
					arguments := make([]types.Type, len(protocol.declaration.Params))
					for i, parameter := range protocol.declaration.Params {
						target := c.freshType()
						replacements[parameter.Name] = target
						arguments[i] = target
					}
					predicates := []types.Predicate{{Module: protocolID.Module, Protocol: protocol.declaration.Name, Args: arguments}}
					predicates = append(predicates, protocol.constraints[method.Name]...)
					qualified := c.u.SubstituteQualified(types.Qualified{Type: method.Type, Predicates: predicates}, replacements)
					instance := c.u.InstantiateQualified(qualified)
					c.state.activePredicates = append(c.state.activePredicates, instance.Predicates...)
					return &Select{ExprInfo: ExprInfo{Span: n.Span, Type: instance.Type, Predicates: instance.Predicates}, Field: method.Name, Protocol: protocol.declaration.Name}
				}
				if fact, declared := protocolFactNamed(protocol, n.Field); declared {
					return c.inferProtocolFact(n, qualifier.Text, protocol, fact)
				}
				c.report(n.Span, n.Field, "protocol: unknown method "+qualifier.Text+"."+n.Field, nil, nil)
				return &Select{ExprInfo: info(c.freshType()), Field: n.Field, Protocol: qualifier.Text}
			}
			_, shadowed := local[qualifier.Text]
			if !shadowed {
				if service, found := c.services[qualifier.Text]; found {
					surface := c.declaredSurface(qualifier.Text, service)
					methods, _ := serviceSurface(surface)
					for _, method := range methods {
						if method.Label == n.Field {
							return &Select{ExprInfo: info(c.serviceMethodType(qualifier.Text, surface, method.Type)), Field: n.Field, ServiceLabel: qualifier.Text}
						}
					}
					c.report(n.Span, n.Field, "service: unknown method "+qualifier.Text+"."+n.Field, nil, nil)
					return &Select{ExprInfo: info(c.freshType()), Field: n.Field, ServiceLabel: qualifier.Text}
				}
			}
		}
		v := c.infer(n.Value, local, nil)
		return &Select{ExprInfo: info(c.readField(n.Span, n.Field, v.Info().Type)), Value: v, Field: n.Field}
	case *syntax.Unary:
		v := c.infer(n.Operand, local, nil)
		if n.Operator == syntax.Not {
			c.flow(n.Span, "not", types.Bool, v.Info().Type, n.Operand)
			return &Unary{ExprInfo: info(types.Bool), Operator: n.Operator, Operand: v}
		}
		// Unary minus resolves through Neg (design.md#operator-protocols). int and
		// float emit the plain operator; any other type needs a Neg
		// implementation, and a type with none is refused.
		out := c.refinementBase(v.Info().Type)
		var predicates []types.Predicate
		if !types.Equal(out, types.Int) && !types.Equal(out, types.Float) {
			predicate := types.Predicate{Module: CoreNegDeclarationID.Module, Protocol: CoreNegDeclarationID.Name, Args: []types.Type{out}}
			predicates = []types.Predicate{predicate}
			c.state.activePredicates = append(c.state.activePredicates, predicate)
		}
		return &Unary{ExprInfo: ExprInfo{Span: n.Span, Type: out, Predicates: predicates}, Operator: n.Operator, Operand: v}
	case *syntax.Binary:
		l := c.infer(n.Left, local, nil)
		r := c.inferRightOperand(n, local)
		var out types.Type = c.freshType()
		switch n.Operator {
		case syntax.Plus, syntax.Minus, syntax.Star, syntax.Slash, syntax.Percent:
			lt, rt := c.widenedOperands(l.Info().Type, r.Info().Type)
			left, right := c.u.Resolve(lt), c.u.Resolve(rt)
			var predicates []types.Predicate
			if types.Equal(left, right) && (types.Equal(left, types.Float) || (types.Equal(left, types.Int) && n.Operator != syntax.Slash && n.Operator != syntax.Percent)) {
				out = left
			} else {
				predicate := types.Predicate{Module: coreModule, Protocol: arithmeticProtocol(n.Operator).Name, Args: []types.Type{left, right, out}}
				reduced, failed := c.reducePredicate(predicate)
				if failed != nil {
					c.report(n.Span, "operator", "protocol: no implementation for "+c.operatorConstraintKey(*failed), nil, nil)
				}
				c.state.activePredicates = append(c.state.activePredicates, reduced...)
				predicates = []types.Predicate{predicate}
				out = c.u.Resolve(out)
				if failed == nil {
					c.deferOperatorDemand(n, predicate, local)
				}
			}
			return &Binary{ExprInfo: ExprInfo{Span: n.Span, Type: out, Predicates: predicates}, Operator: n.Operator, Left: l, Right: r}
		case syntax.Concat:
			// `++` resolves through Append (design.md#operator-protocols). string
			// and array emit the plain JavaScript operator; any other type needs
			// an Append implementation.
			lt, rt := c.widenedOperands(l.Info().Type, r.Info().Type)
			c.unify(n.Span, "operator", lt, rt)
			left := c.u.Resolve(lt)
			var predicates []types.Predicate
			if !isAppendPrimitive(left) {
				predicate := operatorPredicate(CoreAppendDeclarationID, left)
				predicates = []types.Predicate{predicate}
				c.state.activePredicates = append(c.state.activePredicates, predicate)
			}
			out = left
			return &Binary{ExprInfo: ExprInfo{Span: n.Span, Type: out, Predicates: predicates}, Operator: n.Operator, Left: l, Right: r}
		case syntax.Equal, syntax.NotEqual:
			lt, rt := c.widenedOperands(l.Info().Type, r.Info().Type)
			c.unify(n.Span, "operator", lt, rt)
			out = types.Bool
		case syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual:
			// Comparisons resolve through Ord (design.md#ord). A known primitive
			// emits the plain operator with no dictionary; any other type needs
			// an Ord implementation. gt and ge swap arguments at the use.
			// Use widened operands for unification (so Port < int still typechecks),
			// but resolve Ord on the operand as written, falling back to the base
			// only when no Ord implementation exists for the refined type.
			lt, rt := c.widenedOperands(l.Info().Type, r.Info().Type)
			c.unify(n.Span, "operator", lt, rt)
			out = types.Bool
			leftType := l.Info().Type
			ordType := c.ordResolutionType(leftType)
			var predicates []types.Predicate
			if !isOrdPrimitive(ordType) {
				predicate := types.Predicate{Module: CoreOrdDeclarationID.Module, Protocol: CoreOrdDeclarationID.Name, Args: []types.Type{ordType}}
				predicates = []types.Predicate{predicate}
				c.state.activePredicates = append(c.state.activePredicates, predicate)
			}
			return &Binary{ExprInfo: ExprInfo{Span: n.Span, Type: out, Predicates: predicates}, Operator: n.Operator, Left: l, Right: r}
		case syntax.And, syntax.Or:
			c.flow(n.Span, "operator", types.Bool, l.Info().Type, n.Left)
			c.flow(n.Span, "operator", types.Bool, r.Info().Type, n.Right)
			out = types.Bool
		default:
			c.report(n.Span, "operator", "unknown binary operator", nil, nil)
		}
		return &Binary{ExprInfo: info(out), Operator: n.Operator, Left: l, Right: r}
	case *syntax.RangeExpr:
		l := c.infer(n.Lo, local, nil)
		r := c.infer(n.Hi, local, nil)
		c.flow(n.Span, "range", types.Int, l.Info().Type, n.Lo)
		c.flow(n.Span, "range", types.Int, r.Info().Type, n.Hi)
		return &Range{ExprInfo: info(c.seqType(types.Int)), Lo: l, Hi: r}
	case *syntax.DoExpr:
		return c.inferDo(n, local, expected)
	case *syntax.ProvideExpr:
		return c.inferProvide(n, local, info)
	case *syntax.LetExpr:
		return c.inferLet(n, local, expected)
	case *syntax.IfExpr:
		return c.inferIf(n, local, expected)
	case *syntax.Array:
		// element is the fold of the elements so far, nil until the first one gives
		// it a type. An empty literal gets a fresh element type.
		var element types.Type
		// An expected union element type is check mode: each element injects
		// into it (design.md#union-joins), where siblings alone would refuse.
		expectedUnion, injecting := types.UnionType{}, false
		var wantElement types.Type
		if expected != nil {
			if want, ok := types.ArrayElement(c.u.Resolve(expected)); ok {
				wantElement = want
				expectedUnion, injecting = want.(types.UnionType)
			}
		}
		if injecting {
			// Check mode: the element type is the context's union, not a fold of
			// the elements.
			element = expectedUnion
		}
		values := make([]ArrayElement, 0, len(n.Elements))
		// elementSide is where the element type so far came from: the first element, which
		// stops being one expression once a join makes the type.
		var elementSide sibling
		var spreads []Expr
		for _, item := range n.Elements {
			var itemWant types.Type
			if !item.Spread {
				itemWant = wantElement
			}
			value := c.infer(item.Value, local, itemWant)
			values = append(values, ArrayElement{Value: value, Spread: item.Spread})
			if item.Spread {
				spreads = append(spreads, value)
			} else if injecting {
				c.inject(item.Value.Info().Span, "array element", expectedUnion, value.Info().Type)
			} else {
				// Elements are siblings with no direction between them: each
				// one joins the accumulated element type (design.md#refined-types-are-nominal).
				elementType := c.flowPart(item.Value.Info().Span, "array element", wantElement, value, item.Value)
				if element == nil {
					// The fold has no seed: the first element is the accumulated type.
					element = elementType
					elementSide = c.siblingHere(item.Value.Info().Span, item.Value)
				} else {
					element = c.joinBranches(item.Value.Info().Span, "array element", element, elementType, [2]sibling{elementSide, c.siblingHere(item.Value.Info().Span, item.Value)})
					elementSide = sibling{span: elementSide.span}
				}
			}
		}
		// A spread is an array of the whole fold, so it unifies after every element
		// has joined: no spread meets a fold that has no element yet.
		if element == nil {
			element = c.freshType()
		}
		for _, spread := range spreads {
			c.unify(spread.Info().Span, "array spread", types.ArrayOf(element), spread.Info().Type)
		}
		return &Array{ExprInfo: info(types.ArrayOf(element)), Elements: values}
	case *syntax.Tuple:
		elements := make([]Expr, len(n.Elements))
		elementTypes := make([]types.Type, len(n.Elements))
		var expectedElements []types.Type
		if expected != nil {
			expectedElements, _ = types.TupleElements(c.u.Resolve(expected))
		}
		for i, item := range n.Elements {
			var want types.Type
			if len(expectedElements) == len(n.Elements) {
				want = expectedElements[i]
			}
			value := c.infer(item, local, want)
			elements[i] = value
			elementTypes[i] = c.flowPart(item.Info().Span, "tuple element", want, value, item)
		}
		return &Tuple{ExprInfo: info(types.TupleOf(elementTypes...)), Elements: elements}
	case *syntax.MatchExpr:
		return c.inferMatch(n, local, expected)
	}
	c.report(x.Info().Span, "expression", "unsupported expression", nil, nil)
	return &Literal{ExprInfo: info(c.freshType())}
}

// argumentHint is the type an argument is inferred against: its parameter, as the call's
// expected type would make it, and whether that expected type changed it. The call's result is unified with expected for the reading
// and the unification is undone, so the expected type shapes how the argument is inferred,
// a lambda's parameters and a record literal's members, and the call keeps the type its
// arguments give it, as TypeScript's contextual typing does. So `Layer.succeed({ ... })`
// under `Layer<never, never, M>` checks its record against M's surface, refinements and
// requires clauses included, and a Host function a call passes on stays marked
// (design.md#expected-type-into-a-call). An Effect or a Layer unifies only its value: the
// requirement and error rows of a step are composed into its block's rows, not equal to
// them. An expected type that is still a variable says nothing, and parameter is the hint.
func (c *Checker) argumentHint(result, expected, parameter types.Type) (types.Type, bool) {
	if expected == nil {
		return parameter, false
	}
	result, expected = c.u.Resolve(result), c.u.Resolve(expected)
	if _, unknown := expected.(types.Var); unknown {
		return parameter, false
	}
	if _, _, value, isEffect := types.EffectParts(result); isEffect {
		_, _, want, wantEffect := types.EffectParts(expected)
		if !wantEffect {
			return parameter, false
		}
		result, expected = value, want
	} else if _, _, value, isLayer := types.LayerParts(result); isLayer {
		_, _, want, wantLayer := types.LayerParts(expected)
		if !wantLayer {
			return parameter, false
		}
		result, expected = value, want
	}
	hint := parameter
	_ = c.u.Transact(func() error {
		if err := c.u.Unify(result, expected); err != nil {
			return err
		}
		hint = c.u.Resolve(parameter)
		return errReadOnly
	})
	return hint, c.print(hint) != c.print(c.u.Resolve(parameter))
}

// toGive is the clause a mismatch adds when the call's expected type chose its
// argument's expected type, so the reader sees where that type came from. A caller
// leaves it out where the argument and the parameter differ in their constructor, an
// Effect given for a Layer: the expected type chooses only type arguments, so it took
// no part in that mismatch.
func (c *Checker) toGive(expected types.Type, hinted bool) string {
	if !hinted {
		return ""
	}
	return " to give " + c.printHoles(c.u.Resolve(expected))
}

// headsDiffer reports whether a and b are known to have different outer constructors.
func (c *Checker) headsDiffer(a, b types.Type) bool {
	head := func(t types.Type) string {
		switch node := c.u.Head(t).(type) {
		case types.Apply:
			return node.Con.Module + "." + node.Con.Name
		case types.Func:
			return "function"
		case types.RecordType:
			return "record"
		}
		return ""
	}
	ha, hb := head(a), head(b)
	return ha != "" && hb != "" && ha != hb
}

// errReadOnly ends a Transact whose bindings were only read, so the unifier undoes them.
var errReadOnly = errors.New("read only")

// inferRecordLiteral infers a record literal with no base. Each field's value is inferred
// against expected's type for its label, so a member lambda proves the result facts its type
// states. With check set, each value then flows into that type; without it the types are
// hints only, which a provide gives its keys so that the layer checks report a key's own
// mismatch (design.md#expected-type-into-a-call).
func (c *Checker) inferRecordLiteral(n *syntax.RecordExpr, local map[string]localBinding, expected map[string]types.Type, check bool) Expr {
	fields := make([]RecordField, 0, len(n.Fields))
	entries := make([]types.Entry, 0, len(n.Fields))
	seen := map[string]bool{}
	for _, field := range n.Fields {
		// A capital key is a module, keyed by its identity (design.md#module-label).
		label := field.Name
		if key, isModule := c.moduleKey(label); isModule {
			label = key
			if field.Name == syntax.SelfName {
				c.state.selfKeys = append(c.state.selfKeys, field.Span)
			}
		} else if message, unknown := c.unknownModuleLabel(types.Entry{Label: label}); unknown {
			c.report(field.Span, field.Name, message, nil, nil)
		}
		if seen[label] {
			c.report(field.Span, field.Name, "S12: duplicate record field", nil, nil)
		}
		seen[label] = true
		value := c.infer(field.Value, local, expected[label])
		fields = append(fields, RecordField{Label: label, Value: value})
		typ := value.Info().Type
		if check {
			typ = c.flowPart(field.Span, field.Name, expected[label], value, field.Value)
		}
		entries = append(entries, types.Entry{Label: label, Type: typ})
	}
	return &Record{ExprInfo: ExprInfo{Span: n.Span, Type: types.Record(types.Row(entries...))}, Fields: fields}
}
