package emit

import (
	"fmt"
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/syntax"
)

type constructorRow struct {
	patterns        []*syntax.Pattern
	arm             checker.Arm
	target          string
	scrutineeIsName bool
}

type constructorColumn struct {
	target         string
	representation checker.Representation
}

type constructorCase struct {
	name    string
	boolean bool
	fields  []string
	body    constructorNode
}

type constructorNode interface {
	isConstructorNode()
}

type constructorSwitch struct {
	column constructorColumn
	cases  []constructorCase
	other  constructorNode
	plain  bool
}

func (constructorSwitch) isConstructorNode() {}

type literalCase struct {
	kind  syntax.Kind
	value string
	body  constructorNode
}

type literalSwitch struct {
	column constructorColumn
	cases  []literalCase
	other  constructorNode
}

func (literalSwitch) isConstructorNode() {}

type constructorLeaf struct {
	row constructorRow
}

func (constructorLeaf) isConstructorNode() {}

type constructorFailure struct{}

func (constructorFailure) isConstructorNode() {}

func (e *emitter) constructorMatchStmts(n *checker.Match, loop *tailContext) ([]string, bool) {
	e.refuseUnsupportedConstructorMatch(n)
	scrutinee := e.jsWith(n.Value, nil)
	target := scrutinee
	var before []string
	if _, ok := n.Value.(*checker.Name); !ok {
		target = e.temp("v")
		before = append(before, "const "+target+" = "+scrutinee+";")
	}
	tree := buildConstructorTree(n, target)
	body, converted := e.emitConstructorTreeStmts(tree, loop, 0)
	return append(before, body...), converted
}

func (e *emitter) constructorMatchExpr(n *checker.Match, stmts *[]string, effect bool) string {
	e.refuseUnsupportedConstructorMatch(n)
	scrutinee := e.jsWith(n.Value, stmts)
	target := scrutinee
	var before []string
	if _, ok := n.Value.(*checker.Name); !ok {
		target = e.temp("v")
		before = append(before, "const "+target+" = "+scrutinee+";")
	}
	expression := e.emitConstructorTreeExpr(buildConstructorTree(n, target), effect)
	if len(before) == 0 {
		return expression
	}
	var b strings.Builder
	b.WriteString("(() => {\n")
	for _, line := range before {
		b.WriteString(line + "\n")
	}
	b.WriteString("return " + expression + ";\n})()")
	return b.String()
}

func buildConstructorTree(match *checker.Match, target string) constructorNode {
	rows := make([]constructorRow, 0, len(match.Arms))
	_, scrutineeIsName := match.Value.(*checker.Name)
	for i := range match.Arms {
		arm := match.Arms[i]
		rows = append(rows, constructorRow{
			patterns: []*syntax.Pattern{&match.Arms[i].Pattern}, arm: arm,
			target: target, scrutineeIsName: scrutineeIsName,
		})
	}
	column := constructorColumn{target: target, representation: match.Representation}
	return buildConstructorMatrix(rows, []constructorColumn{column})
}

func buildConstructorMatrix(rows []constructorRow, columns []constructorColumn) constructorNode {
	if len(rows) == 0 {
		return constructorFailure{}
	}
	columnIndex := -1
	for i := range columns {
		for _, row := range rows {
			if i < len(row.patterns) && (isConstructorPattern(row.patterns[i]) || isLiteralPattern(row.patterns[i])) {
				columnIndex = i
				break
			}
		}
		if columnIndex >= 0 {
			break
		}
	}
	if columnIndex < 0 {
		return constructorLeaf{row: rows[0]}
	}
	if hasLiteralPattern(rows, columnIndex) {
		return buildLiteralMatrix(rows, columns, columnIndex)
	}

	cases := constructorCases(rows, columnIndex)
	plain := columns[columnIndex].representation == checker.PlainObject
	if plain && len(cases) != 1 {
		panic("emit: plain-object constructor column has multiple constructors")
	}
	for i := range cases {
		caseValue := &cases[i]
		fieldColumns := make([]constructorColumn, len(caseValue.fields))
		for fieldIndex, fieldName := range caseValue.fields {
			fieldTarget := columns[columnIndex].target + "." + fieldName
			fieldRepresentation := constructorFieldRepresentation(rows, columnIndex, caseValue.name, fieldName)
			fieldColumns[fieldIndex] = constructorColumn{target: fieldTarget, representation: fieldRepresentation}
		}
		caseRows := specializeConstructorRows(rows, columnIndex, caseValue.name, caseValue.fields)
		caseColumns := spliceConstructorColumns(columns, columnIndex, fieldColumns)
		caseValue.body = buildConstructorMatrix(caseRows, caseColumns)
	}
	var other constructorNode
	var otherRows []constructorRow
	for _, row := range rows {
		if !constructorPatternIrrefutable(row.patterns[columnIndex]) {
			continue
		}
		patterns := make([]*syntax.Pattern, 0, len(row.patterns)-1)
		patterns = append(patterns, row.patterns[:columnIndex]...)
		patterns = append(patterns, row.patterns[columnIndex+1:]...)
		otherRows = append(otherRows, constructorRow{
			patterns: patterns, arm: row.arm, target: row.target, scrutineeIsName: row.scrutineeIsName,
		})
	}
	if len(otherRows) > 0 && !plain {
		otherColumns := append(append([]constructorColumn(nil), columns[:columnIndex]...), columns[columnIndex+1:]...)
		other = buildConstructorMatrix(otherRows, otherColumns)
	}
	return constructorSwitch{column: columns[columnIndex], cases: cases, other: other, plain: plain}
}

func buildLiteralMatrix(rows []constructorRow, columns []constructorColumn, columnIndex int) constructorNode {
	type key struct {
		kind  syntax.Kind
		value string
	}
	positions := make(map[key]int)
	var cases []literalCase
	for _, row := range rows {
		pattern := row.patterns[columnIndex]
		if !isLiteralPattern(pattern) {
			continue
		}
		patternKey := key{kind: pattern.Value.Kind, value: pattern.Value.Value}
		if _, exists := positions[patternKey]; exists {
			continue
		}
		positions[patternKey] = len(cases)
		cases = append(cases, literalCase{kind: pattern.Value.Kind, value: pattern.Value.Value})
	}
	for i := range cases {
		caseRows := specializeLiteralRows(rows, columnIndex, cases[i].kind, cases[i].value)
		caseColumns := append(append([]constructorColumn(nil), columns[:columnIndex]...), columns[columnIndex+1:]...)
		cases[i].body = buildConstructorMatrix(caseRows, caseColumns)
	}
	var otherRows []constructorRow
	for _, row := range rows {
		if !constructorPatternIrrefutable(row.patterns[columnIndex]) {
			continue
		}
		otherRows = append(otherRows, withoutPatternColumn(row, columnIndex))
	}
	var other constructorNode
	if len(otherRows) > 0 {
		otherColumns := append(append([]constructorColumn(nil), columns[:columnIndex]...), columns[columnIndex+1:]...)
		other = buildConstructorMatrix(otherRows, otherColumns)
	}
	return literalSwitch{column: columns[columnIndex], cases: cases, other: other}
}

func hasLiteralPattern(rows []constructorRow, columnIndex int) bool {
	for _, row := range rows {
		if isLiteralPattern(row.patterns[columnIndex]) {
			return true
		}
	}
	return false
}

func specializeLiteralRows(rows []constructorRow, columnIndex int, kind syntax.Kind, value string) []constructorRow {
	var specialized []constructorRow
	for _, row := range rows {
		pattern := row.patterns[columnIndex]
		if isLiteralPattern(pattern) && (pattern.Value.Kind != kind || pattern.Value.Value != value) {
			continue
		}
		if !isLiteralPattern(pattern) && !constructorPatternIrrefutable(pattern) {
			continue
		}
		specialized = append(specialized, withoutPatternColumn(row, columnIndex))
	}
	return specialized
}

func withoutPatternColumn(row constructorRow, columnIndex int) constructorRow {
	patterns := make([]*syntax.Pattern, 0, len(row.patterns)-1)
	patterns = append(patterns, row.patterns[:columnIndex]...)
	patterns = append(patterns, row.patterns[columnIndex+1:]...)
	return constructorRow{patterns: patterns, arm: row.arm, target: row.target, scrutineeIsName: row.scrutineeIsName}
}

func isLiteralPattern(pattern *syntax.Pattern) bool {
	return pattern != nil && pattern.Kind == syntax.LiteralPattern && pattern.Value != nil
}

func constructorCases(rows []constructorRow, columnIndex int) []constructorCase {
	positions := make(map[string]int)
	var cases []constructorCase
	for _, row := range rows {
		pattern := row.patterns[columnIndex]
		if !isConstructorPattern(pattern) {
			continue
		}
		index, exists := positions[pattern.Name]
		if !exists {
			index = len(cases)
			positions[pattern.Name] = index
			cases = append(cases, constructorCase{
				name: pattern.Name, boolean: pattern.Name == "true" || pattern.Name == "false",
			})
		}
		for _, field := range pattern.Fields {
			if !contains(cases[index].fields, field.Name) {
				cases[index].fields = append(cases[index].fields, field.Name)
			}
		}
	}
	return cases
}

func constructorFieldRepresentation(rows []constructorRow, columnIndex int, constructor, field string) checker.Representation {
	for _, row := range rows {
		pattern := row.patterns[columnIndex]
		if !isConstructorPattern(pattern) || pattern.Name != constructor {
			continue
		}
		for _, patternField := range pattern.Fields {
			if patternField.Name != field || !isConstructorPattern(patternField.Pattern) {
				continue
			}
			if patternField.Pattern.Name == "true" || patternField.Pattern.Name == "false" {
				return checker.NotData
			}
			representation, ok := row.arm.ElementRepresentation[patternField.Pattern]
			if !ok {
				panic("emit: checked arm has no nested constructor representation")
			}
			return representation
		}
	}
	return checker.NotData
}

func specializeConstructorRows(rows []constructorRow, columnIndex int, constructor string, fields []string) []constructorRow {
	var specialized []constructorRow
	for _, row := range rows {
		pattern := row.patterns[columnIndex]
		fieldPatterns := make([]*syntax.Pattern, len(fields))
		if isConstructorPattern(pattern) {
			if pattern.Name != constructor {
				continue
			}
			for _, field := range pattern.Fields {
				if field.Pattern == nil {
					continue
				}
				for i, name := range fields {
					if name == field.Name {
						fieldPatterns[i] = field.Pattern
						break
					}
				}
			}
		} else if !constructorPatternIrrefutable(pattern) {
			continue
		}
		patterns := make([]*syntax.Pattern, 0, len(row.patterns)-1+len(fieldPatterns))
		patterns = append(patterns, row.patterns[:columnIndex]...)
		patterns = append(patterns, fieldPatterns...)
		patterns = append(patterns, row.patterns[columnIndex+1:]...)
		specialized = append(specialized, constructorRow{
			patterns: patterns, arm: row.arm, target: row.target, scrutineeIsName: row.scrutineeIsName,
		})
	}
	return specialized
}

func spliceConstructorColumns(columns []constructorColumn, index int, fields []constructorColumn) []constructorColumn {
	out := make([]constructorColumn, 0, len(columns)-1+len(fields))
	out = append(out, columns[:index]...)
	out = append(out, fields...)
	out = append(out, columns[index+1:]...)
	return out
}

func (e *emitter) emitConstructorTreeStmts(node constructorNode, loop *tailContext, depth int) ([]string, bool) {
	indent := strings.Repeat("  ", depth)
	switch current := node.(type) {
	case constructorLeaf:
		var out []string
		var converted bool
		e.withPatternLocals(current.row.arm.Pattern.BoundNames(), func() {
			if current.row.scrutineeIsName && e.readsNestedFieldsDirectly(current.row.arm) && loop == nil {
				body, isConverted := e.stmts(armBodyThrough(current.row.arm, current.row.target), loop)
				out, converted = body, isConverted
				return
			}
			out = append(out, e.patternBindings(current.row.arm.Pattern, current.row.target, current.row.arm.Body)...)
			body, isConverted := e.stmts(current.row.arm.Body, loop)
			out = append(out, body...)
			converted = isConverted
		})
		for i := range out {
			out[i] = indent + out[i]
		}
		return out, converted
	case constructorFailure:
		return []string{indent + `throw new Error("non-exhaustive match");`}, false
	case constructorSwitch:
		if current.plain {
			if len(current.cases) == 0 {
				return []string{indent + `throw new Error("non-exhaustive match");`}, false
			}
			return e.emitConstructorTreeStmts(current.cases[0].body, loop, depth)
		}
		target := current.column.target
		if current.column.representation != checker.StringLiteral && current.column.representation != checker.NotData {
			target += "._tag"
		}
		out := []string{indent + "switch (" + target + ") {"}
		converted := false
		for _, c := range current.cases {
			label := strconv.Quote(c.name)
			if c.boolean {
				label = c.name
			}
			body, didConvert := e.emitConstructorTreeStmts(c.body, loop, depth+2)
			converted = converted || didConvert
			if !didConvert && len(body) == 1 && strings.HasPrefix(strings.TrimSpace(body[0]), "return ") {
				out = append(out, indent+"  case "+label+": "+strings.TrimSpace(body[0]))
				continue
			}
			out = append(out, indent+"  case "+label+": {")
			out = append(out, body...)
			if !constructorBodyTerminates(body) {
				out = append(out, indent+"    break;")
			}
			out = append(out, indent+"  }")
		}
		if current.other != nil {
			out = append(out, indent+"  default: {")
			body, didConvert := e.emitConstructorTreeStmts(current.other, loop, depth+2)
			out = append(out, body...)
			converted = converted || didConvert
			if !constructorBodyTerminates(body) {
				out = append(out, indent+"    break;")
			}
			out = append(out, indent+"  }")
		}
		out = append(out, indent+"}")
		return out, converted
	case literalSwitch:
		out := make([]string, 0, len(current.cases)*4+2)
		converted := false
		for i, c := range current.cases {
			keyword := "if"
			if i > 0 {
				keyword = "else if"
			}
			out = append(out, indent+keyword+" ("+current.column.target+" === "+literalPatternValue(c.kind, c.value)+") {")
			body, didConvert := e.emitConstructorTreeStmts(c.body, loop, depth+1)
			converted = converted || didConvert
			out = append(out, body...)
			out = append(out, indent+"}")
		}
		if current.other != nil {
			if len(current.cases) == 0 {
				body, didConvert := e.emitConstructorTreeStmts(current.other, loop, depth)
				return body, didConvert
			}
			out[len(out)-1] += " else {"
			body, didConvert := e.emitConstructorTreeStmts(current.other, loop, depth+1)
			converted = converted || didConvert
			out = append(out, body...)
			out = append(out, indent+"}")
		} else if len(current.cases) > 0 {
			out[len(out)-1] += " else {"
			out = append(out, strings.Repeat("  ", depth+1)+`throw new Error("non-exhaustive match");`)
			out = append(out, indent+"}")
		}
		return out, converted
	default:
		panic(fmt.Sprintf("emit: unknown constructor decision node %T", node))
	}
}

func constructorBodyTerminates(body []string) bool {
	if len(body) == 0 {
		return false
	}
	last := strings.TrimSpace(body[len(body)-1])
	return strings.HasPrefix(last, "return ") || strings.HasPrefix(last, "throw ") || last == "continue;"
}

func (e *emitter) emitConstructorTreeExpr(node constructorNode, effect bool) string {
	switch current := node.(type) {
	case constructorLeaf:
		var expression string
		e.withPatternLocals(current.row.arm.Pattern.BoundNames(), func() {
			if e.readsNestedFieldsDirectly(current.row.arm) {
				expression = e.armValue(armBodyThrough(current.row.arm, current.row.target), effect)
				return
			}
			bindings := e.patternBindings(current.row.arm.Pattern, current.row.target, current.row.arm.Body)
			value := e.armValue(current.row.arm.Body, effect)
			if len(bindings) == 0 {
				expression = value
				return
			}
			var b strings.Builder
			b.WriteString("(() => {\n")
			for _, binding := range bindings {
				b.WriteString(binding + "\n")
			}
			b.WriteString("return " + value + ";\n})()")
			expression = b.String()
		})
		return expression
	case constructorFailure:
		return `(()=>{ throw new Error("non-exhaustive match"); })()`
	case constructorSwitch:
		if current.plain {
			if len(current.cases) == 0 {
				return `(()=>{ throw new Error("non-exhaustive match"); })()`
			}
			return e.emitConstructorTreeExpr(current.cases[0].body, effect)
		}
		fallback := `(()=>{ throw new Error("non-exhaustive match"); })()`
		if current.other != nil {
			fallback = e.emitConstructorTreeExpr(current.other, effect)
		}
		for i := len(current.cases) - 1; i >= 0; i-- {
			c := current.cases[i]
			target := current.column.target
			if current.column.representation != checker.StringLiteral && current.column.representation != checker.NotData {
				target += "._tag"
			}
			literal := strconv.Quote(c.name)
			if c.boolean {
				literal = c.name
			}
			fallback = "(" + target + " === " + literal + " ? " + e.emitConstructorTreeExpr(c.body, effect) + " : " + fallback + ")"
		}
		return fallback
	case literalSwitch:
		fallback := `(()=>{ throw new Error("non-exhaustive match"); })()`
		if current.other != nil {
			fallback = e.emitConstructorTreeExpr(current.other, effect)
		}
		for i := len(current.cases) - 1; i >= 0; i-- {
			c := current.cases[i]
			fallback = "(" + current.column.target + " === " + literalPatternValue(c.kind, c.value) + " ? " + e.emitConstructorTreeExpr(c.body, effect) + " : " + fallback + ")"
		}
		return fallback
	default:
		panic(fmt.Sprintf("emit: unknown constructor decision node %T", node))
	}
}

func literalPatternValue(kind syntax.Kind, value string) string {
	if kind == syntax.StringLit {
		return strconv.Quote(value)
	}
	return value
}

func (e *emitter) readsNestedFieldsDirectly(arm checker.Arm) bool {
	if len(arm.Pattern.Fields) == 0 {
		return false
	}
	for _, field := range arm.Pattern.Fields {
		if field.Pattern != nil {
			return false
		}
	}
	return readsFieldsDirectly(arm.Body, arm, true)
}

func (e *emitter) refuseUnsupportedConstructorMatch(match *checker.Match) {
	literalRoot := isLiteralValueMatch(match)
	var check func(*syntax.Pattern, bool)
	check = func(pattern *syntax.Pattern, root bool) {
		if pattern == nil {
			return
		}
		switch pattern.Kind {
		case syntax.ConstructorPattern:
			for _, field := range pattern.Fields {
				check(field.Pattern, false)
			}
		case syntax.WildcardPattern, syntax.VariablePattern:
			if root {
				e.refuseMatchAt(pattern.Span, "root wildcard and binding patterns")
			}
		case syntax.OrPattern:
			e.refuseMatchAt(pattern.Span, "or-patterns")
		case syntax.LiteralPattern:
			if !literalRoot && !root {
				return
			}
			e.refuseMatchAt(pattern.Span, "literal match patterns")
		case syntax.ArrayPattern, syntax.TuplePattern:
			e.refuseMatchAt(pattern.Span, "array and tuple subpatterns")
		case syntax.RestPattern:
			e.refuseMatchAt(pattern.Span, "rest subpatterns")
		default:
			e.refuseMatchAt(pattern.Span, "unsupported constructor subpattern")
		}
	}
	for i := range match.Arms {
		arm := &match.Arms[i]
		if arm.Guarded {
			e.refuseMatchAt(arm.Pattern.Span, "guarded match arms")
		}
		if literalRoot {
			switch arm.Pattern.Kind {
			case syntax.LiteralPattern, syntax.WildcardPattern, syntax.VariablePattern:
				continue
			default:
				e.refuseMatchAt(arm.Pattern.Span, "literal, wildcard, and binding patterns")
			}
		}
		if arm.Pattern.Kind != syntax.ConstructorPattern {
			e.refuseMatchAt(arm.Pattern.Span, "constructor patterns")
		}
		check(&arm.Pattern, true)
	}
}

func isLiteralValueMatch(match *checker.Match) bool {
	if match == nil || len(match.Arms) == 0 || isBoolMatch(match.Arms) || isArrayMatch(match) || isTupleMatch(match) {
		return false
	}
	sawLiteral := false
	for _, arm := range match.Arms {
		switch arm.Pattern.Kind {
		case syntax.LiteralPattern:
			sawLiteral = true
		case syntax.WildcardPattern, syntax.VariablePattern:
		default:
			return false
		}
	}
	return sawLiteral
}

func isConstructorPattern(pattern *syntax.Pattern) bool {
	return pattern != nil && pattern.Kind == syntax.ConstructorPattern
}

func isConstructorValueMatch(match *checker.Match) bool {
	return match != nil && !isEffectType(match.Value.Info().Type) &&
		!isBoolMatch(match.Arms) && !isArrayMatch(match) && !isTupleMatch(match) &&
		len(match.Arms) > 0 && match.Arms[0].Pattern.Kind == syntax.ConstructorPattern
}

func constructorPatternIrrefutable(pattern *syntax.Pattern) bool {
	return pattern == nil || pattern.Kind == syntax.WildcardPattern || pattern.Kind == syntax.VariablePattern
}
