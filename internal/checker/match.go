package checker

import (
	"slices"
	"strconv"

	"quill/internal/syntax"
	"quill/internal/types"
)

// validMatchScrutinee reports whether t is a matchable scrutinee type. The
// caller widens an inline refinement first (matchScrutineeType); this does not
// resolve again.
func (c *Checker) validMatchScrutinee(t types.Type) bool {
	if types.Equal(t, types.Bool) || primitiveMatchType(t) {
		return true
	}
	if _, isUnion := t.(types.UnionType); isUnion {
		return true
	}
	if _, isTuple := types.TupleElements(t); isTuple {
		return true
	}
	app, ok := t.(types.Apply)
	if !ok {
		return false
	}
	// An Array is matchable on its length rather than on a tag (S1), so it is a
	// scrutinee the exhaustiveness rule can decide.
	return c.adtNames[constructorID(app.Con)] || constructorID(app.Con) == CoreArrayDeclarationID
}

// matchScrutineeType is the type patterns and coverage see: the scrutinee read through
// its inline refinements and its qualifier variables, because a match arm meets a plain
// ADT, bool, or literal type (design.md#refinement-types). A qualifier variable is not
// solved until the end of the declaration, and its set never changes the shape under it.
// A named refinement stays: it is the type the arm meets.
func (c *Checker) matchScrutineeType(t types.Type) types.Type {
	t = c.u.Resolve(t)
	for {
		slotted, ok := t.(types.Slotted)
		if !ok {
			return t
		}
		if _, named := slotted.Outer().(types.Named); named {
			return t
		}
		t = slotted.Rest()
	}
}

func (c *Checker) inferMatch(n *syntax.MatchExpr, local map[string]localBinding, expected types.Type) Expr {
	scrut := c.infer(n.Value, local, nil)
	st := c.u.Resolve(scrut.Info().Type)
	r, e, a, isEffect := c.effectRows(st)
	if !isEffect {
		a = st
		e = types.RowEmpty{}
		r = types.RowEmpty{}
	}
	var result types.Type
	// resultSide is where the match result so far came from: the guarded effect for an
	// Effect match, else the first arm, which stops being one expression once a join
	// makes the type.
	var resultSide sibling
	var errRows, reqRows []types.Type
	seen := map[string]bool{}
	arms := make([]Arm, 0, len(n.Arms))
	// addBody finishes one arm: it unifies the arm's body with the bodies before
	// it and grows the match's result type. Every kind of match finishes an arm
	// here, so the rule for combining two bodies is written once. An Effect
	// match seeds that result with the guarded effect's success type so each
	// handler arm must agree with it.
	addBody := func(arm syntax.Arm, body Expr, side sibling) {
		if isEffect {
			br, be, ba, ok := c.effectRows(body.Info().Type)
			if !ok {
				c.report(arm.Span, arm.Pattern.Name, "Effect match arms must return Effect", nil, body.Info().Type)
				return
			}
			if result == nil {
				result = a
				resultSide = sibling{span: scrut.Info().Span}
			}
			result = c.joinBranches(arm.Span, "match result", result, ba, [2]sibling{resultSide, {span: arm.Span}})
			errRows = append(errRows, be)
			reqRows = append(reqRows, br)
			return
		}
		if result == nil {
			result = body.Info().Type
			resultSide = side
			return
		}
		result = c.joinBranches(arm.Span, "match result", result, body.Info().Type, [2]sibling{resultSide, side})
		resultSide = sibling{span: resultSide.span}
	}
	patternsValid := true
	boolMatch := !isEffect && types.Equal(c.matchScrutineeType(a), types.Bool)
	var literalsAbove []*syntax.Literal
	covered := map[string]bool{}
	for _, arm := range n.Arms {
		child := copyEnv(local)
		checked := Arm{Pattern: arm.Pattern}
		priorKnown := c.state.knownFacts
		if isEffect {
			handled, catchesAll, valid := c.bindEffectMatchPattern(arm, e, seen, child)
			patternsValid = valid && patternsValid
			for _, name := range handled {
				if seen[name] {
					c.report(arm.Pattern.Span, name, "duplicate match case", nil, nil)
				}
				seen[name] = true
			}
			if catchesAll {
				seen["*"] = true
			}
		} else {
			scrutinee := a
			if arm.Pattern.Kind == syntax.VariablePattern {
				scrutinee = c.residualUnion(arm.Pattern.Span, a, covered)
			}
			valid := c.bindMatchPattern(arm.Pattern, scrutinee, child, map[string]bool{})
			patternsValid = valid && patternsValid
			if arm.Guard == nil {
				c.coverCases(arm.Pattern, covered)
			}
		}
		var body Expr
		priorBranches := c.state.branchFacts
		priorBounds := c.state.bounds
		if !isEffect {
			c.knowArmScrutinee(n.Value, arm, child, boolMatch, literalsAbove)
			if arm.Guard == nil {
				literalsAbove = append(literalsAbove, patternLiterals(arm.Pattern)...)
			}
		}
		if arm.Guard != nil {
			guard := c.infer(arm.Guard, child, types.Bool)
			c.unifyRule(arm.GuardSpan, "match guard", "S5", types.Bool, guard.Info().Type)
			if !c.pureTermCalls(arm.Guard) {
				c.report(arm.GuardSpan, "match guard", "S5: a match guard must be pure", nil, nil)
			} else {
				c.state.knownFacts = append(c.state.knownFacts, fact{atom: arm.Guard})
			}
			checked.Guard = guard
		}
		body = c.infer(arm.Body, child, expected)
		side := c.siblingHere(arm.Span, arm.Body)
		c.state.branchFacts = priorBranches
		c.state.bounds = priorBounds
		if c.state.resultFact != nil && c.state.resultFactTail && !resultTailChecksItself(arm.Body) {
			c.checkResultFactTail(arm.Body, body.Info().Type, child)
		}
		addBody(arm, body, side)
		checked.Body = body
		arms = append(arms, checked)
		c.state.knownFacts = priorKnown
	}
	for i := range arms {
		written := arms[i].Pattern
		representations := c.elementRepresentations(&written)
		arms[i].Pattern = written
		// The checked arm names each constructor as declared, so its tag is the same
		// however the file qualified it (design.md#namespace-imports).
		if declared, qualified := syntax.DeclaredPattern(written); qualified {
			arms[i].Pattern = declared
		}
		arms[i].ElementRepresentation = RemapRepresentations(&written, &arms[i].Pattern, representations)
	}
	if !isEffect {
		c.closeMatchedUnion(a, n.Arms)
		resolvedScrutinee := c.matchScrutineeType(a)
		if !c.validMatchScrutinee(resolvedScrutinee) {
			c.report(n.Span, "match", "S3: scrutinee must be a closed ADT, bool, int, float, string, Array, tuple, or value union", nil, resolvedScrutinee)
		}
		if patternsValid {
			c.checkMatchCoverage(n.Span, resolvedScrutinee, n.Arms)
		}
	}
	if isEffect {
		residual := filterRow(e, seen)
		if seen["*"] {
			residual = types.RowEmpty{}
		}
		// Unhandled tags stay errors. Requirements are the scrutinee's plus every arm's.
		result = types.EffectOf(types.Record(c.composeRows(n.Span, append(reqRows, r))), c.composeRows(n.Span, append(errRows, residual)), result)
	}
	if result == nil {
		result = c.freshType()
	}
	bodies := make([]Expr, len(arms))
	for i := range arms {
		bodies[i] = arms[i].Body
	}
	result = c.carryHost(result, bodies...)
	return &Match{ExprInfo: ExprInfo{Span: n.Span, Type: result}, Value: scrut, Arms: arms}
}

// knowArmScrutinee makes known, for the arm being checked, what its position in
// the match says about the scrutinee (design.md#narrowing). A literal arm knows
// scrutinee == literal. A wildcard or variable arm knows scrutinee != literal for
// each unguarded literal arm above it (literalsAbove). A guard does not change
// this: the guard's own fact is added by the caller, and a guarded arm adds
// nothing to literalsAbove because it may fall through.
//
// A bool scrutinee narrows as the branch of an `if` on it, so a bound such as
// `c >= 0` also reaches a range fold in the arm, and a true arm on a check binding
// makes the binding's result fact known, as `if v` does. Any other scrutinee
// narrows only if the decider can key it (matchScrutineeTerm); otherwise no arm
// learns anything.
func (c *Checker) knowArmScrutinee(value syntax.Expr, arm syntax.Arm, child map[string]localBinding, boolMatch bool, literalsAbove []*syntax.Literal) {
	own := patternLiterals(arm.Pattern)
	catchAll := arm.Pattern.Kind == syntax.WildcardPattern || arm.Pattern.Kind == syntax.VariablePattern
	if boolMatch {
		if truth, known := boolTruth(own, catchAll, literalsAbove); known {
			c.state.branchFacts = withBranchFact(c.state.branchFacts, value, truth)
			c.state.bounds = copyBounds(c.state.bounds)
			c.narrowBranch(value, truth)
			if truth {
				c.state.knownFacts = c.introduceImplication(value, child, c.state.knownFacts)
			}
		}
	}
	term := c.matchScrutineeTerm(value)
	if term == nil {
		return
	}
	known := slices.Clone(c.state.knownFacts)
	if patternFact, ok := c.matchPatternFact(term, arm.Pattern, child); ok {
		known = append(known, fact{atom: patternFact})
	}
	if catchAll && !boolMatch {
		for _, literal := range literalsAbove {
			known = append(known, fact{atom: &syntax.Binary{Operator: syntax.NotEqual, Left: term, Right: literal, Identity: literal.Kind != syntax.FloatLit}})
		}
	}
	c.state.knownFacts = known
}

// boolTruth is the truth of a bool scrutinee inside an arm: a lone literal arm
// knows its own value, and a catch-all arm knows the opposite of the one value the
// unguarded literals above it share. Both values above leave the arm unreachable.
func boolTruth(own []*syntax.Literal, catchAll bool, above []*syntax.Literal) (truth, known bool) {
	if len(own) == 1 {
		return own[0].Kind == syntax.True, true
	}
	if !catchAll || len(above) == 0 {
		return false, false
	}
	for _, literal := range above {
		if literal.Kind != above[0].Kind {
			return false, false
		}
	}
	return above[0].Kind == syntax.False, true
}

// patternLiterals lists the literal values a pattern matches on its own: a
// literal, `true`/`false`, or an or-pattern made only of those. Any other pattern
// gives none.
func patternLiterals(pattern syntax.Pattern) []*syntax.Literal {
	switch pattern.Kind {
	case syntax.LiteralPattern:
		return []*syntax.Literal{pattern.Value}
	case syntax.ConstructorPattern:
		switch pattern.Name {
		case "true":
			return []*syntax.Literal{{Kind: syntax.True, Value: "true"}}
		case "false":
			return []*syntax.Literal{{Kind: syntax.False, Value: "false"}}
		}
	case syntax.OrPattern:
		var all []*syntax.Literal
		for _, alternative := range pattern.Alternatives {
			literals := patternLiterals(alternative)
			if len(literals) == 0 {
				return nil
			}
			all = append(all, literals...)
		}
		return all
	}
	return nil
}

// matchScrutineeTerm returns the match value only when the decider can name it
// as a stable term. A call must be pure because the emitted program may evaluate
// it again when checking the branch fact.
func (c *Checker) matchScrutineeTerm(expression syntax.Expr) syntax.Expr {
	switch n := expression.(type) {
	case *syntax.Name:
		return n
	case *syntax.Select:
		if c.matchScrutineeTerm(n.Value) != nil {
			return n
		}
	case *syntax.Call:
		if !c.pureCall(n) {
			return nil
		}
		for _, argument := range n.Arguments {
			if c.matchScrutineeTerm(argument) == nil && !matchLiteralTerm(argument) {
				return nil
			}
		}
		return c.constructorTerms(n)
	case *syntax.Construct:
		return n
	}
	return nil
}

func matchLiteralTerm(expression syntax.Expr) bool {
	_, ok := expression.(*syntax.Literal)
	return ok
}

// matchPatternTerm rewrites a constructor pattern to its constructor call.
func (c *Checker) matchPatternTerm(pattern syntax.Pattern, child map[string]localBinding) (syntax.Expr, bool) {
	switch pattern.Kind {
	case syntax.ConstructorPattern:
		if pattern.Name == "true" || pattern.Name == "false" {
			kind := syntax.True
			if pattern.Name == "false" {
				kind = syntax.False
			}
			return &syntax.Literal{Kind: kind, Value: pattern.Name}, true
		}
		boundFields := map[string]syntax.Expr{}
		for _, field := range pattern.Fields {
			if term, bound := c.patternBindingTerm(field.Binding, child); bound {
				boundFields[field.Name] = term
			}
		}
		con, ok := c.constructorNamed(pattern.Name)
		if !ok {
			return nil, false
		}
		arguments := make([]syntax.Expr, len(con.order))
		for i, field := range con.order {
			term, found := boundFields[field]
			if !found {
				// A field the pattern leaves out or ignores still has a value. A fresh
				// name stands for it, so the arm fact names the whole constructor.
				term = c.unnamedFieldTerm(con, field)
			}
			arguments[i] = term
		}
		fields := make([]syntax.PayloadField, len(con.order))
		for i, name := range con.order {
			fields[i] = syntax.PayloadField{Name: name, Value: arguments[i]}
		}
		return &syntax.Construct{Constructor: &syntax.Name{Text: pattern.Name, Kind: syntax.UpperName}, Fields: fields}, true
	default:
		return nil, false
	}
}

// unnamedFieldTerm is a fresh name for a constructor field a pattern does not
// bind. Each call makes a distinct binding, so two ignored fields are never read
// as the same value. An int field keeps its type, so the decider can still use it.
func (c *Checker) unnamedFieldTerm(con constructor, field string) syntax.Expr {
	var typ types.Type = c.freshType()
	if declared, ok := con.fields[field]; ok && types.Equal(declared, types.Int) {
		typ = types.Int
	}
	c.bindingSeq++
	c.bindingTypes[c.bindingSeq] = typ
	node := &syntax.Name{Text: "_" + field, Kind: syntax.LowerName}
	c.bindings[node] = c.bindingSeq
	return node
}

// patternBindingTerm names a pattern field's binding. A field with no binding
// in scope, such as a wildcard, has no term here; matchPatternTerm gives it a
// fresh name.
func (c *Checker) patternBindingTerm(binding syntax.Binding, child map[string]localBinding) (syntax.Expr, bool) {
	local, ok := child[binding.Name]
	if !ok {
		return nil, false
	}
	node := &syntax.Name{Text: binding.Name, Kind: syntax.LowerName}
	c.bindings[node] = local.id
	return node, true
}

func (c *Checker) matchPatternFact(scrutinee syntax.Expr, pattern syntax.Pattern, child map[string]localBinding) (syntax.Expr, bool) {
	switch pattern.Kind {
	case syntax.WildcardPattern:
		return matchFactTrue(), true
	case syntax.VariablePattern:
		if pattern.Binding == nil {
			return nil, false
		}
		term, ok := c.patternBindingTerm(*pattern.Binding, child)
		if !ok {
			return nil, false
		}
		return matchFactEqual(scrutinee, term, true), true
	case syntax.LiteralPattern:
		term := pattern.Value
		return matchFactEqual(scrutinee, term, term.Kind != syntax.FloatLit), true
	case syntax.OrPattern:
		if len(pattern.Alternatives) == 0 {
			return nil, false
		}
		var alternatives []syntax.Expr
		for _, alternative := range pattern.Alternatives {
			fact, ok := c.matchPatternFact(scrutinee, alternative, child)
			if !ok {
				return nil, false
			}
			alternatives = append(alternatives, fact)
		}
		fact := alternatives[0]
		for _, alternative := range alternatives[1:] {
			fact = &syntax.Binary{Operator: syntax.Or, Left: fact, Right: alternative}
		}
		return fact, true
	case syntax.ArrayPattern:
		return c.arrayPatternFact(scrutinee, pattern, child)
	case syntax.ConstructorPattern:
		term, ok := c.matchPatternTerm(pattern, child)
		if !ok {
			return nil, false
		}
		facts := []syntax.Expr{matchFactEqual(scrutinee, term, true)}
		for _, field := range pattern.Fields {
			fieldTerm := c.constructorSelection(scrutinee, pattern.Name, field.Name)
			if field.Pattern == nil {
				binding, found := c.patternBindingTerm(field.Binding, child)
				if !found {
					return nil, false
				}
				facts = append(facts, matchFactEqual(fieldTerm, binding, true))
				continue
			}
			fact, found := c.matchPatternFact(fieldTerm, *field.Pattern, child)
			if !found {
				return nil, false
			}
			facts = append(facts, fact)
		}
		return matchFactAnd(facts), true
	default:
		return nil, false
	}
}

// arrayPatternFact states what an array pattern fixes about its scrutinee: the
// length (`[a, b]` is 2, `[a, ...rest]` is 1 plus the length of rest, `[a, ..._]`
// is at least 1) and, when every part has a term, the elements themselves
// (`xs == [a, ...rest]`). A wildcard part has no term, so only the length remains.
func (c *Checker) arrayPatternFact(scrutinee syntax.Expr, pattern syntax.Pattern, child map[string]localBinding) (syntax.Expr, bool) {
	fixed, hasRest := pattern.Shape()
	length := func(of syntax.Expr) syntax.Expr {
		return &syntax.Call{Function: &syntax.Select{Value: &syntax.Name{Text: types.Array.Name}, Field: "length"}, Arguments: []syntax.Expr{of}}
	}
	count := &syntax.Literal{Kind: syntax.IntLit, Value: strconv.Itoa(fixed)}
	var facts []syntax.Expr
	index := 0
	var lengthFact syntax.Expr
	if !hasRest {
		lengthFact = &syntax.Binary{Operator: syntax.Equal, Left: length(scrutinee), Right: count, Identity: true}
	}
	for _, element := range pattern.Elements {
		switch element.Kind {
		case syntax.RestPattern:
			if element.Binding == nil {
				lengthFact = &syntax.Binary{Operator: syntax.LessEqual, Left: count, Right: length(scrutinee)}
				continue
			}
			rest, bound := c.patternBindingTerm(*element.Binding, child)
			if !bound {
				return nil, false
			}
			lengthFact = &syntax.Binary{Operator: syntax.Equal, Left: length(scrutinee), Right: &syntax.Binary{Operator: syntax.Plus, Left: count, Right: length(rest)}, Identity: true}
		default:
			elementTerm := &syntax.Select{Value: scrutinee, Field: strconv.Itoa(index)}
			get := &syntax.Call{
				Function:  &syntax.Select{Value: &syntax.Name{Text: types.Array.Name, Kind: syntax.UpperName}, Field: "get"},
				Arguments: []syntax.Expr{scrutinee, &syntax.Literal{Kind: syntax.IntLit, Value: strconv.Itoa(index)}},
			}
			present := &syntax.Construct{
				Constructor: &syntax.Name{Text: "Some", Kind: syntax.UpperName},
				Fields:      []syntax.PayloadField{{Name: "value", Value: elementTerm}},
			}
			facts = append(facts, matchFactEqual(get, present, true))
			fact, ok := c.matchPatternFact(elementTerm, element, child)
			if !ok {
				return nil, false
			}
			facts = append(facts, fact)
			index++
		}
	}
	if lengthFact == nil {
		return nil, false
	}
	facts = append([]syntax.Expr{lengthFact}, facts...)
	return matchFactAnd(facts), true
}

func matchFactTrue() syntax.Expr {
	return &syntax.Literal{Kind: syntax.True, Value: "true"}
}

func matchFactEqual(left, right syntax.Expr, identity bool) syntax.Expr {
	return &syntax.Binary{Operator: syntax.Equal, Left: left, Right: right, Identity: identity}
}

func matchFactAnd(facts []syntax.Expr) syntax.Expr {
	if len(facts) == 0 {
		return matchFactTrue()
	}
	fact := facts[0]
	for _, next := range facts[1:] {
		fact = &syntax.Binary{Operator: syntax.And, Left: fact, Right: next}
	}
	return fact
}

// anyArrayPattern reports whether any arm is an array pattern, which is what
// makes a scrutinee of unknown type an Array rather than an ADT.
func anyArrayPattern(arms []syntax.Arm) bool {
	for _, arm := range arms {
		if arm.Pattern.Kind == syntax.ArrayPattern {
			return true
		}
	}
	return false
}

// checkArrayArm checks one arm of a match on an Array and binds the names its
// pattern introduces, and reports whether the pattern is one this rule can reason
// about.
func (c *Checker) checkArrayArm(arm syntax.Arm, scrutinee types.Type, child map[string]localBinding, checked *Arm) bool {
	if arm.Pattern.Kind != syntax.ArrayPattern {
		c.report(arm.Span, types.Array.Name, "S5: an Array is matched by its length, so every arm must be an array pattern", nil, c.u.Resolve(scrutinee))
		return false
	}
	c.bindArrayPattern(arm.Pattern, scrutinee, child, map[string]bool{})
	return true
}

// bindArrayPattern checks an array pattern against the type it must inhabit and
// binds what it names. The type is read once: the element type for every element
// pattern, and an array of it for a rest binding, which is a copy of the
// elements from the rest's own index on. A type that is not an array yet and not
// known to be another shape takes the array shape, because that is what the
// pattern says about the value it matches.
//
// bound holds the names this one pattern has already bound, so a name bound twice
// is reported where the second binding stands.
func (c *Checker) bindArrayPattern(pattern syntax.Pattern, array types.Type, child map[string]localBinding, bound map[string]bool) {
	resolved := c.u.Resolve(array)
	element, isArray := types.ArrayElement(resolved)
	if !isArray {
		fresh := c.freshType()
		if _, unknown := resolved.(types.Var); unknown && c.unify(pattern.Span, "array pattern", array, types.ArrayOf(fresh)) {
			element, isArray = fresh, true
		}
	}
	if !isArray {
		c.report(pattern.Span, types.Array.Name, "S5: an array pattern needs an Array", nil, resolved)
		element = c.freshType()
	}
	for _, item := range pattern.Elements {
		switch item.Kind {
		case syntax.VariablePattern:
			c.bindName(bound, child, item.Binding, element)
		case syntax.RestPattern:
			if item.Binding != nil {
				c.bindName(bound, child, item.Binding, types.ArrayOf(element))
			}
		default:
			c.bindElement(item, element, child, bound)
		}
	}
}

// bindName binds one name a pattern introduces, and reports it when the same
// pattern has already bound it. One name stands for one value, so a pattern that
// binds it twice states two values under one name, which nothing downstream can
// read: the emitted module would declare the name twice.
func (c *Checker) bindName(bound map[string]bool, child map[string]localBinding, binding *syntax.Binding, typ types.Type) {
	if bound[binding.Name] {
		c.report(binding.Span, binding.Name, "S12: a pattern binds the name "+binding.Name+" twice", nil, nil)
		return
	}
	bound[binding.Name] = true
	c.bindLocal(child, binding.Name, typ)
}

// bindElement checks one element pattern against the element type it matches and
// binds the names it introduces. A constructor element is checked as an arm's own
// constructor pattern is, one type down: the constructor's own type must be the
// element type, and each field it names binds that field's type.
func (c *Checker) bindElement(pattern syntax.Pattern, element types.Type, child map[string]localBinding, bound map[string]bool) {
	if pattern.Kind == syntax.ArrayPattern {
		c.bindArrayPattern(pattern, element, child, bound)
		return
	}
	if pattern.Name == "true" || pattern.Name == "false" {
		c.unify(pattern.Span, pattern.Name, element, types.Bool)
		return
	}
	con, known := c.constructorNamed(pattern.Name)
	if !known {
		c.report(pattern.Span, pattern.Name, "S5: pattern is not an inhabitant of the scrutinee type", nil, element)
		return
	}
	if c.refuseOpaque(pattern.Span, con) {
		return
	}
	patternType, fields := c.instantiateConstructor(con)
	if f, ok := patternType.(types.Func); ok {
		patternType = f.Result()
	}
	c.unifyRule(pattern.Span, pattern.Name, "S5", element, patternType)
	c.bindFields(pattern, fields, child, bound)
}

// bindFields binds the fields a constructor pattern names. A field the
// constructor does not have is an error rather than a new binding, so a pattern
// cannot invent a name the value does not carry.
func (c *Checker) bindFields(pattern syntax.Pattern, fields map[string]types.Type, child map[string]localBinding, bound map[string]bool) {
	labels := map[string]bool{}
	for _, f := range pattern.Fields {
		if labels[f.Name] {
			c.report(f.Span, f.Name, "S12: duplicate pattern label", nil, nil)
		}
		labels[f.Name] = true
		if ft := fields[f.Name]; ft != nil {
			c.bindName(bound, child, &f.Binding, c.u.Resolve(ft))
		} else {
			c.report(f.Span, f.Name, "S5: pattern names no field of this constructor", nil, nil)
		}
	}
}

// elementRepresentations records the target representation of every constructor
// node in a pattern. The map uses pattern-node pointers because the emitter needs
// the exact nested node when it writes a tag test. The same walk records on each
// typed pattern the run-time tests of its case (syntax.Pattern.Tests).
func (c *Checker) elementRepresentations(pattern *syntax.Pattern) map[*syntax.Pattern]types.Representation {
	var found map[*syntax.Pattern]types.Representation
	var visit func(*syntax.Pattern)
	visit = func(node *syntax.Pattern) {
		switch node.Kind {
		case syntax.ConstructorPattern:
			if node.Name != "true" && node.Name != "false" {
				if constructor, known := c.constructorNamed(node.Name); known {
					if found == nil {
						found = map[*syntax.Pattern]types.Representation{}
					}
					found[node] = constructor.repr
				}
			}
			for i := range node.Fields {
				if node.Fields[i].Pattern != nil {
					visit(node.Fields[i].Pattern)
				}
			}
		case syntax.TypedPattern:
			// The emitter cannot resolve an alias or a declared type, so the tests of
			// the case the pattern takes travel with it. A pattern with none was
			// reported by takeCase.
			node.Tests, _ = c.u.CaseTests(c.boundUnions(c.expandAliases(node.Type)))
		case syntax.ArrayPattern, syntax.TuplePattern:
			for i := range node.Elements {
				visit(&node.Elements[i])
			}
		case syntax.OrPattern:
			for i := range node.Alternatives {
				visit(&node.Alternatives[i])
			}
		}
	}
	visit(pattern)
	return found
}
