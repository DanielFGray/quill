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
		c.bindName(bound, child, pattern.Binding, expected)
		return true
	case syntax.LiteralPattern:
		literalType := types.Int
		switch pattern.Value.Kind {
		case syntax.FloatLit:
			literalType = types.Float
		case syntax.StringLit:
			literalType = types.String
		}
		c.unifyRule(pattern.Span, pattern.Value.Value, "S5", expected, literalType)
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
	case syntax.ConstructorPattern:
		if pattern.Name == "true" || pattern.Name == "false" {
			c.unifyRule(pattern.Span, pattern.Name, "S5", expected, types.Bool)
			return true
		}
		if _, isArray := types.ArrayElement(c.u.Resolve(expected)); isArray {
			c.report(pattern.Span, types.Array.Name, "S5: every arm must be an array pattern", nil, expected)
			return false
		}
		con, ok := c.constructors[pattern.Name]
		if !ok {
			c.report(pattern.Span, pattern.Name, "S5: pattern is not an inhabitant of the scrutinee type", nil, expected)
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

func patternFactsSupported(pattern syntax.Pattern) bool {
	if pattern.Kind != syntax.ConstructorPattern && pattern.Kind != syntax.ArrayPattern {
		return false
	}
	for _, field := range pattern.Fields {
		if field.Pattern != nil {
			return false
		}
	}
	for _, element := range pattern.Elements {
		if element.Kind != syntax.VariablePattern && element.Kind != syntax.RestPattern && element.Kind != syntax.ConstructorPattern {
			return false
		}
	}
	return true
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
			catchType := filterRow(row, seen)
			if pattern.Kind == syntax.VariablePattern {
				c.bindName(map[string]bool{}, child, pattern.Binding, catchType)
			}
			catchesAll = true
		case syntax.ConstructorPattern:
			if pattern.Name == "true" || pattern.Name == "false" || len(pattern.Fields) == 0 && pattern.Name == "" {
				c.report(pattern.Span, "pattern", "S5: Effect matches need whole error tags", nil, nil)
				valid = false
				continue
			}
			caseType, found := findCase(row, pattern.Name)
			con, known := c.constructors[pattern.Name]
			if !found || !known {
				c.report(pattern.Span, pattern.Name, "S5: pattern is not an inhabitant of the Effect error row", nil, row)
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
			tags = append(tags, pattern.Name)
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
