package checker

import (
	"math/big"
	"strconv"

	"quill/internal/syntax"
	"quill/internal/types"
)

// bindMatchPattern checks one pattern against its scrutinee and adds its bindings.
func (c *Checker) bindMatchPattern(pattern syntax.Pattern, expected types.Type, child map[string]localBinding, bound map[string]bool) bool {
	switch pattern.Kind {
	case syntax.WildcardPattern:
		return true
	case syntax.VariablePattern:
		// Keep an inline refinement on a variable binding: narrowing still
		// needs the fact (design.md#narrowing). Every other pattern meets a
		// plain type, so the scrutinee widens first.
		c.bindName(bound, child, pattern.Binding, expected)
		return true
	}
	expected = c.matchScrutineeType(expected)
	if union, ok := expected.(types.UnionType); ok && pattern.Kind != syntax.OrPattern {
		// A pattern on a union takes its own case out (design.md#union-narrowing),
		// so the union's row must hold that case. Unifying the whole union with
		// the case type would instead put the case into a union.
		caseType, ok := c.takeCase(pattern, union)
		if pattern.Kind == syntax.TypedPattern {
			// The name is bound even when the case is refused, so its uses do not
			// report again as unbound.
			if pattern.Binding != nil && caseType != nil {
				c.bindName(bound, child, pattern.Binding, caseType)
			}
			return ok
		}
		if !ok {
			return false
		}
		expected = caseType
	}
	switch pattern.Kind {
	case syntax.LiteralPattern:
		c.unifyRule(pattern.Span, pattern.Value.Value, "S5", expected, literalPatternType(pattern))
		return true
	case syntax.OrPattern:
		if len(pattern.Alternatives) == 0 {
			return false
		}
		var canonical map[string]types.Type
		valid := true
		for _, alternative := range pattern.Alternatives {
			branch := copyEnv(child)
			branchNames := map[string]bool{}
			valid = c.bindMatchPattern(alternative, expected, branch, branchNames) && valid
			branchTypes := make(map[string]types.Type, len(branchNames))
			for name := range branchNames {
				branchTypes[name] = branch[name].typ
			}
			if canonical == nil {
				canonical = branchTypes
				continue
			}
			if len(branchTypes) != len(canonical) {
				c.report(alternative.Span, "or-pattern", "S5: every or-pattern alternative must bind the same names", nil, nil)
				valid = false
				continue
			}
			for name, typ := range canonical {
				other, ok := branchTypes[name]
				if !ok {
					c.report(alternative.Span, name, "S5: every or-pattern alternative must bind the same names", nil, nil)
					valid = false
					continue
				}
				c.unifyRule(alternative.Span, name, "S5", typ, other)
			}
		}
		for name, typ := range canonical {
			if bound[name] {
				c.report(pattern.Span, name, "S12: a pattern binds the name "+name+" twice", nil, nil)
				valid = false
				continue
			}
			bound[name] = true
			c.bindLocal(child, name, typ)
		}
		return valid
	case syntax.ArrayPattern:
		element, ok := types.ArrayElement(c.u.Resolve(expected))
		if !ok {
			if _, unknown := c.u.Resolve(expected).(types.Var); unknown {
				element = c.freshType()
				c.unifyRule(pattern.Span, "array pattern", "S5", expected, types.ArrayOf(element))
			} else {
				c.report(pattern.Span, types.Array.Name, "S5: an array pattern needs an Array", nil, expected)
				return false
			}
		}
		for _, part := range pattern.Elements {
			if part.Kind == syntax.RestPattern {
				if part.Binding != nil {
					c.bindName(bound, child, part.Binding, types.ArrayOf(element))
				}
				continue
			}
			c.bindMatchPattern(part, element, child, bound)
		}
		return true
	case syntax.TuplePattern:
		resolved := c.u.Resolve(expected)
		elements, isTuple := types.TupleElements(resolved)
		if !isTuple {
			if _, unknown := resolved.(types.Var); unknown {
				// The scrutinee's shape is not fixed yet: the pattern says it is a
				// tuple of this arity, so bind it to a tuple of fresh elements.
				fresh := make([]types.Type, len(pattern.Elements))
				for i := range fresh {
					fresh[i] = c.freshType()
				}
				c.unifyRule(pattern.Span, "tuple pattern", "S5", expected, types.TupleOf(fresh...))
				elements, isTuple = fresh, true
			} else {
				c.report(pattern.Span, "tuple", "S5: a tuple pattern needs a tuple type", nil, expected)
				return false
			}
		}
		if len(pattern.Elements) != len(elements) {
			c.report(pattern.Span, "tuple pattern",
				"S5: a tuple pattern needs "+strconv.Itoa(len(elements))+" elements and this one has "+strconv.Itoa(len(pattern.Elements)),
				nil, expected)
			// Bind the positions both lengths share so the arm body's names
			// still resolve and the arity error is the only diagnostic.
			common := len(elements)
			if len(pattern.Elements) < common {
				common = len(pattern.Elements)
			}
			for i := 0; i < common; i++ {
				c.bindMatchPattern(pattern.Elements[i], elements[i], child, bound)
			}
			return false
		}
		for i, part := range pattern.Elements {
			c.bindMatchPattern(part, elements[i], child, bound)
		}
		return true
	case syntax.TypedPattern:
		c.report(pattern.Span, "typed pattern", "S5: a typed pattern takes a case out of a value union, and this scrutinee is not one", nil, expected)
		if pattern.Binding != nil {
			c.bindName(bound, child, pattern.Binding, c.expandAliases(pattern.Type))
		}
		return false
	case syntax.ConstructorPattern:
		if pattern.Name == "true" || pattern.Name == "false" {
			c.unifyRule(pattern.Span, pattern.Name, "S5", expected, types.Bool)
			return true
		}
		if _, isArray := types.ArrayElement(c.u.Resolve(expected)); isArray {
			c.report(pattern.Span, types.Array.Name, "S5: every arm must be an array pattern", nil, expected)
			return false
		}
		con, ok := c.constructorNamed(pattern.Name)
		if !ok {
			c.report(pattern.Span, pattern.Name, c.unboundMessage(pattern.Name, "S5: pattern is not an inhabitant of the scrutinee type", nil), nil, expected)
			return false
		}
		if c.refuseOpaque(pattern.Span, con) {
			return false
		}
		constructorType, fields := c.instantiateConstructor(con)
		if function, ok := constructorType.(types.Func); ok {
			constructorType = function.Result()
		}
		c.unifyRule(pattern.Span, pattern.Name, "S5", expected, constructorType)
		valid := true
		seenFields := map[string]bool{}
		for _, field := range pattern.Fields {
			if seenFields[field.Name] {
				c.report(field.Span, field.Name, "S12: duplicate pattern label", nil, nil)
				valid = false
			}
			seenFields[field.Name] = true
			fieldType, exists := fields[field.Name]
			if !exists {
				c.report(field.Span, field.Name, "S5: pattern names no field of this constructor", nil, nil)
				valid = false
				continue
			}
			if field.Pattern != nil {
				valid = c.bindMatchPattern(*field.Pattern, fieldType, child, bound) && valid
			} else {
				c.bindName(bound, child, &field.Binding, fieldType)
			}
		}
		return valid
	default:
		return false
	}
}

// bindEffectMatchPattern removes only complete error tags from an Effect row.
func (c *Checker) bindEffectMatchPattern(arm syntax.Arm, row types.Type, seen map[string]bool, child map[string]localBinding) ([]string, bool, bool) {
	if arm.Guard != nil {
		c.report(arm.GuardSpan, "guard", "S5: Effect matches do not allow guards", nil, nil)
		return nil, false, false
	}
	var branches []syntax.Pattern
	var flatten func(syntax.Pattern)
	flatten = func(pattern syntax.Pattern) {
		if pattern.Kind == syntax.OrPattern {
			for _, alternative := range pattern.Alternatives {
				flatten(alternative)
			}
			return
		}
		branches = append(branches, pattern)
	}
	flatten(arm.Pattern)
	var tags []string
	catchesAll := false
	valid := true
	var canonical map[string]types.Type
	for _, pattern := range branches {
		switch pattern.Kind {
		case syntax.WildcardPattern, syntax.VariablePattern:
			if len(branches) != 1 {
				c.report(pattern.Span, "or-pattern", "S5: an Effect catch-all cannot be combined with tag alternatives", nil, nil)
				valid = false
				continue
			}
			// The binder is a value of one case of what the arms left, with the
			// scrutinee's own tail (design.md#catch-all-binder).
			if pattern.Kind == syntax.VariablePattern {
				var catchType types.Type = c.freshType()
				residual := filterRow(c.u.Resolve(row), seen)
				if only, single := residual.(types.RowCase); single && types.Equal(only.Tail(), types.RowEmpty{}) {
					// A closed row of one case is a value of that case.
					catchType = only.Value()
				} else if union, ok := c.union(pattern.Span, "catch-all", residual); ok {
					catchType = union
				}
				c.bindName(map[string]bool{}, child, pattern.Binding, catchType)
			}
			catchesAll = true
		case syntax.ConstructorPattern:
			if pattern.Name == "true" || pattern.Name == "false" || len(pattern.Fields) == 0 && pattern.Name == "" {
				c.report(pattern.Span, "pattern", "S5: Effect matches need whole error tags", nil, nil)
				valid = false
				continue
			}
			// A row label is the declared name, so a qualified tag finds its case
			// (design.md#namespace-imports).
			caseType, found := findCase(row, syntax.DeclaredName(pattern.Name))
			con, known := c.constructorNamed(pattern.Name)
			if !found || !known {
				c.report(pattern.Span, pattern.Name, "S5: pattern is not an inhabitant of the Effect error row", nil, row)
				valid = false
				continue
			}
			if c.refuseOpaque(pattern.Span, con) {
				valid = false
				continue
			}
			constructorType, fields := c.instantiateConstructor(con)
			if function, ok := constructorType.(types.Func); ok {
				constructorType = function.Result()
			}
			c.unifyRule(pattern.Span, pattern.Name, "S5", caseType, constructorType)
			branch := copyEnv(child)
			branchNames := map[string]bool{}
			fieldNames := map[string]bool{}
			for _, field := range pattern.Fields {
				if fieldNames[field.Name] {
					c.report(field.Span, field.Name, "S12: duplicate pattern label", nil, nil)
					valid = false
				}
				fieldNames[field.Name] = true
				fieldType, exists := fields[field.Name]
				if !exists || field.Pattern != nil {
					c.report(field.Span, field.Name, "S5: Effect matches cannot test part of an error tag", nil, caseType)
					valid = false
					continue
				}
				c.bindName(branchNames, branch, &field.Binding, fieldType)
			}
			branchTypes := make(map[string]types.Type, len(branchNames))
			for name := range branchNames {
				branchTypes[name] = branch[name].typ
			}
			if canonical == nil {
				canonical = branchTypes
			} else {
				if len(branchTypes) != len(canonical) {
					c.report(pattern.Span, "or-pattern", "S5: every or-pattern alternative must bind the same names", nil, nil)
					valid = false
				}
				for name, typ := range canonical {
					other, ok := branchTypes[name]
					if !ok {
						c.report(pattern.Span, name, "S5: every or-pattern alternative must bind the same names", nil, nil)
						valid = false
						continue
					}
					c.unifyRule(pattern.Span, name, "S5", typ, other)
				}
			}
			tags = append(tags, syntax.DeclaredName(pattern.Name))
		default:
			message := "S5: Effect matches need whole error tags or a catch-all"
			name := "pattern"
			if pattern.Kind == syntax.ArrayPattern {
				name = types.Array.Name
				message = "S5: a match on an Effect takes failure tags, not array patterns"
			}
			c.report(pattern.Span, name, message, nil, nil)
			valid = false
		}
	}
	if canonical != nil && !catchesAll {
		bound := map[string]bool{}
		for name, typ := range canonical {
			c.bindName(bound, child, &syntax.Binding{Name: name, Span: arm.Pattern.Span}, typ)
		}
	}
	return tags, catchesAll, valid
}

// coverCases adds to covered the labels of the value-union cases an unguarded
// arm's pattern takes whole: a typed pattern, or a constructor pattern whose
// fields are all names or `_`. A pattern that tests a field covers none.
func (c *Checker) coverCases(pattern syntax.Pattern, covered map[string]bool) {
	switch pattern.Kind {
	case syntax.OrPattern:
		for _, alternative := range pattern.Alternatives {
			c.coverCases(alternative, covered)
		}
	case syntax.TypedPattern:
		if caseType, ok := c.patternCase(pattern); ok {
			covered[unionLabel(caseType)] = true
		}
	case syntax.ConstructorPattern:
		if pattern.Name == "true" || pattern.Name == "false" {
			return
		}
		for _, field := range pattern.Fields {
			if !irrefutable(field.Pattern) {
				return
			}
		}
		if caseType, ok := c.patternCase(pattern); ok {
			covered[unionLabel(caseType)] = true
		}
	}
}

// residualUnion is what a catch-all binder holds in a value match: the
// scrutinee's union less the cases earlier arms covered whole, the one case left
// when only one is, and the scrutinee itself when the scrutinee is not a value
// union or no case is left (design.md#catch-all-binder).
func (c *Checker) residualUnion(span syntax.Span, scrutinee types.Type, covered map[string]bool) types.Type {
	if len(covered) == 0 {
		return scrutinee
	}
	union, ok := c.matchScrutineeType(scrutinee).(types.UnionType)
	if !ok {
		return scrutinee
	}
	residual := filterRow(c.u.Resolve(union.Row()), covered)
	if _, empty := residual.(types.RowEmpty); empty {
		return scrutinee
	}
	if only, single := residual.(types.RowCase); single && types.Equal(only.Tail(), types.RowEmpty{}) {
		return only.Value()
	}
	if narrowed, ok := c.union(span, "catch-all", residual); ok {
		return narrowed
	}
	return scrutinee
}

func literalPatternKey(pattern *syntax.Pattern) string {
	if pattern == nil || pattern.Kind != syntax.LiteralPattern || pattern.Value == nil {
		return ""
	}
	value := pattern.Value.Value
	switch pattern.Value.Kind {
	case syntax.IntLit:
		if integer, ok := new(big.Int).SetString(value, 10); ok {
			value = integer.String()
		}
	case syntax.FloatLit:
		if number, err := strconv.ParseFloat(value, 64); err == nil {
			if number == 0 {
				value = "0"
			} else {
				value = strconv.FormatFloat(number, 'g', -1, 64)
			}
		}
	}
	return strconv.Itoa(int(pattern.Value.Kind)) + ":" + value
}

// takeCase checks that a union holds the case a pattern matches, and returns
// the case's type, which is known even when the union refuses the case. The union's row is unified with that case and a fresh tail:
// a closed row without the case refuses it, a declared tail cannot take it, and
// an open tail gains it, which wakes the union's Distinct constraint.
func (c *Checker) takeCase(pattern syntax.Pattern, union types.UnionType) (types.Type, bool) {
	caseType, ok := c.patternCase(pattern)
	if !ok {
		c.report(pattern.Span, "pattern", "S5: this pattern matches no case of a value union; match a case with a constructor, a literal, an array or a typed pattern", nil, union)
		return nil, false
	}
	if pattern.Kind == syntax.TypedPattern {
		if variable, ok := writtenVariable(caseType); ok {
			c.report(pattern.Span, "typed pattern", "S5: a typed pattern's type names the type variable "+variable+", and no rule scopes a type variable inside a body; write the case's type without one, or match an Array case with an array pattern", nil, nil)
			return caseType, false
		}
		if _, tested := c.u.CaseTests(caseType); !tested {
			c.report(pattern.Span, "typed pattern", "S5: a typed pattern picks a case out of a union by its run-time test, and "+types.Print(caseType)+" has none", nil, nil)
			return caseType, false
		}
	}
	if err := c.u.Unify(union.Row(), types.Case(unionLabel(caseType), caseType, c.freshRow())); err != nil {
		c.reportUnify(pattern.Span, "pattern", "S5: "+types.Print(union)+" cannot hold the case "+types.Print(caseType)+" this pattern matches: "+mismatchReason(err), union, caseType, err)
		return caseType, false
	}
	return caseType, true
}

// patternCase is the type of the union case a pattern matches: a typed
// pattern's type, a constructor's type, a literal's type or an Array. Other
// patterns match no single case. It reports nothing, so coverage can ask it too.
func (c *Checker) patternCase(pattern syntax.Pattern) (types.Type, bool) {
	switch pattern.Kind {
	case syntax.TypedPattern:
		return c.boundUnions(c.expandAliases(pattern.Type)), true
	case syntax.LiteralPattern:
		return literalPatternType(pattern), true
	case syntax.ArrayPattern:
		return types.ArrayOf(c.freshType()), true
	case syntax.ConstructorPattern:
		if pattern.Name == "true" || pattern.Name == "false" {
			return types.Bool, true
		}
		con, ok := c.constructorNamed(pattern.Name)
		if !ok {
			return nil, false
		}
		constructorType, _ := c.instantiateConstructor(con)
		if function, ok := constructorType.(types.Func); ok {
			constructorType = function.Result()
		}
		return constructorType, true
	}
	return nil, false
}

// literalPatternType is the type of the literal a literal pattern matches.
func literalPatternType(pattern syntax.Pattern) types.Type {
	switch pattern.Value.Kind {
	case syntax.FloatLit:
		return types.Float
	case syntax.StringLit:
		return types.String
	}
	return types.Int
}

// writtenVariable is the first type or row variable a written type names.
func writtenVariable(t types.Type) (string, bool) {
	var name string
	types.ContainsType(t, func(node types.Type) bool {
		switch v := node.(type) {
		case types.Var, types.RowVar:
			name = types.Print(v)
		}
		return name != ""
	})
	return name, name != ""
}
