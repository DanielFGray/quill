package emit

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/types"
)

type constructorRow struct {
	patterns        []*syntax.Pattern
	arm             checker.Arm
	target          string
	scrutineeIsName bool
	arrayOffset     arrayOffset
	linearArray     bool
}

type constructorColumn struct {
	target      string
	arrayOffset arrayOffset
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
	column         constructorColumn
	representation types.Representation
	cases          []constructorCase
	other          constructorNode
	plain          bool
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

// testCase is one branch of a testSwitch: a JavaScript condition and the tree for
// the values it accepts. An empty test is the last branch, taken when no test
// before it passed and no default exists.
type testCase struct {
	test string
	body constructorNode
}

// testSwitch is an if / else-if chain over run-time tests. An array match tests
// lengths; a column whose cases need different tests (a value union) tests each
// case's kind (kindMatrix).
type testSwitch struct {
	cases []testCase
	other constructorNode
}

func (testSwitch) isConstructorNode() {}

type constructorLeaf struct {
	row  constructorRow
	next constructorNode
}

func (constructorLeaf) isConstructorNode() {}

type constructorFailure struct{}

func (constructorFailure) isConstructorNode() {}

func (e *emitter) constructorMatchStmts(n *checker.Match, loop *tailContext) ([]string, bool) {
	e.refuseUnsupportedConstructorMatch(n)
	scrutinee := e.jsWith(n.Value, nil)
	target := scrutinee
	var before []string
	matchOffset, linearArray := noOffset, false
	if _, ok := n.Value.(*checker.Name); !ok {
		target = e.temp("v")
		before = append(before, "const "+target+" = "+scrutinee+";")
	} else if loop != nil && isArrayMatch(n) {
		if offset, param, found := loop.offsetOf(n.Value); found {
			name := n.Value.(*checker.Name).Text
			target = loop.array(name)
			matchOffset, linearArray = offset, true
			loop.matchOffsets[n] = offset
			outer := loop.arrayParam
			loop.arrayParam = param
			defer func() {
				loop.arrayParam = outer
				delete(loop.matchOffsets, n)
			}()
		}
	}
	tree := e.buildConstructorTree(n, target, matchOffset, linearArray)
	body, converted := e.emitConstructorTreeStmts(tree, loop, 0)
	return append(before, body...), converted
}

func (e *emitter) constructorMatchExpr(n *checker.Match, stmts *[]string, effect bool) (string, int) {
	e.refuseUnsupportedConstructorMatch(n)
	scrutinee := e.jsWith(n.Value, stmts)
	target := scrutinee
	var before []string
	if _, ok := n.Value.(*checker.Name); !ok {
		target = e.temp("v")
		before = append(before, "const "+target+" = "+scrutinee+";")
	}
	expression, prec := e.emitConstructorTreeExpr(e.buildConstructorTree(n, target, noOffset, false), effect)
	if len(before) == 0 {
		return expression, prec
	}
	var b strings.Builder
	b.WriteString("\n")
	for _, line := range before {
		b.WriteString(line + "\n")
	}
	b.WriteString("return " + expression + ";\n")
	return e.iife(b.String()), precPostfix
}

func (e *emitter) buildConstructorTree(match *checker.Match, target string, offset arrayOffset, linearArray bool) constructorNode {
	rows := make([]constructorRow, 0, len(match.Arms))
	_, scrutineeIsName := match.Value.(*checker.Name)
	for i := range match.Arms {
		arm := match.Arms[i]
		row := constructorRow{
			patterns: []*syntax.Pattern{&match.Arms[i].Pattern}, arm: arm,
			target: target, scrutineeIsName: scrutineeIsName, arrayOffset: offset, linearArray: linearArray,
		}
		rows = append(rows, expandConstructorRow(row)...)
	}
	column := constructorColumn{target: target, arrayOffset: offset}
	return e.buildConstructorMatrix(rows, []constructorColumn{column})
}

type expandedPattern struct {
	pattern         *syntax.Pattern
	representations map[*syntax.Pattern]types.Representation
}

func expandConstructorRow(row constructorRow) []constructorRow {
	if len(row.patterns) == 0 || row.patterns[0] == nil {
		return []constructorRow{row}
	}
	expanded := expandPatternAlternatives(row.patterns[0], row.arm.ElementRepresentation)
	rows := make([]constructorRow, 0, len(expanded))
	for _, alternative := range expanded {
		arm := row.arm
		arm.Pattern = *alternative.pattern
		if len(alternative.representations) > 0 {
			arm.ElementRepresentation = make(map[*syntax.Pattern]types.Representation, len(arm.ElementRepresentation)+len(alternative.representations))
			for pattern, representation := range row.arm.ElementRepresentation {
				arm.ElementRepresentation[pattern] = representation
			}
			for pattern, representation := range alternative.representations {
				arm.ElementRepresentation[pattern] = representation
			}
		}
		patterns := append([]*syntax.Pattern(nil), row.patterns...)
		patterns[0] = alternative.pattern
		rows = append(rows, constructorRow{
			patterns: patterns, arm: arm, target: row.target, scrutineeIsName: row.scrutineeIsName,
			arrayOffset: row.arrayOffset, linearArray: row.linearArray,
		})
	}
	return rows
}

func expandPatternAlternatives(pattern *syntax.Pattern, representations map[*syntax.Pattern]types.Representation) []expandedPattern {
	if pattern.Kind == syntax.OrPattern {
		var alternatives []expandedPattern
		for i := range pattern.Alternatives {
			alternatives = append(alternatives, expandPatternAlternatives(&pattern.Alternatives[i], representations)...)
		}
		return alternatives
	}
	clone := *pattern
	clone.Fields = append([]syntax.PatternField(nil), pattern.Fields...)
	clone.Elements = append([]syntax.Pattern(nil), pattern.Elements...)
	base := expandedPattern{pattern: &clone, representations: make(map[*syntax.Pattern]types.Representation)}
	if representation, ok := representations[pattern]; ok {
		base.representations[&clone] = representation
	}
	results := []expandedPattern{base}
	for i := range pattern.Fields {
		if pattern.Fields[i].Pattern == nil {
			continue
		}
		choices := expandPatternAlternatives(pattern.Fields[i].Pattern, representations)
		var next []expandedPattern
		for _, partial := range results {
			for _, choice := range choices {
				combined := *partial.pattern
				combined.Fields = append([]syntax.PatternField(nil), partial.pattern.Fields...)
				combined.Fields[i].Pattern = choice.pattern
				reps := mergePatternRepresentations(partial.representations, choice.representations)
				if representation, ok := representations[pattern]; ok {
					reps[&combined] = representation
				}
				next = append(next, expandedPattern{pattern: &combined, representations: reps})
			}
		}
		results = next
	}
	for i := range pattern.Elements {
		choices := expandPatternAlternatives(&pattern.Elements[i], representations)
		var next []expandedPattern
		for _, partial := range results {
			for _, choice := range choices {
				combined := *partial.pattern
				combined.Elements = append([]syntax.Pattern(nil), partial.pattern.Elements...)
				combined.Elements[i] = *choice.pattern
				reps := mergePatternRepresentations(partial.representations, choice.representations)
				// The copy gives every element a new address, so each element's entry
				// moves to it, not only the one this choice sets.
				for j := range combined.Elements {
					if representation, ok := partial.representations[&partial.pattern.Elements[j]]; ok && j != i {
						reps[&combined.Elements[j]] = representation
					}
				}
				if representation, ok := choice.representations[choice.pattern]; ok {
					reps[&combined.Elements[i]] = representation
				}
				if representation, ok := representations[pattern]; ok {
					reps[&combined] = representation
				}
				next = append(next, expandedPattern{pattern: &combined, representations: reps})
			}
		}
		results = next
	}
	return results
}

func mergePatternRepresentations(left, right map[*syntax.Pattern]types.Representation) map[*syntax.Pattern]types.Representation {
	merged := make(map[*syntax.Pattern]types.Representation, len(left)+len(right))
	for pattern, representation := range left {
		merged[pattern] = representation
	}
	for pattern, representation := range right {
		merged[pattern] = representation
	}
	return merged
}

func hasOrPattern(arms []checker.Arm) bool {
	var containsOr func(*syntax.Pattern) bool
	containsOr = func(pattern *syntax.Pattern) bool {
		if pattern == nil {
			return false
		}
		if pattern.Kind == syntax.OrPattern {
			return true
		}
		for i := range pattern.Alternatives {
			if containsOr(&pattern.Alternatives[i]) {
				return true
			}
		}
		for i := range pattern.Fields {
			if containsOr(pattern.Fields[i].Pattern) {
				return true
			}
		}
		for i := range pattern.Elements {
			if containsOr(&pattern.Elements[i]) {
				return true
			}
		}
		return false
	}
	for i := range arms {
		if containsOr(&arms[i].Pattern) {
			return true
		}
	}
	return false
}

func (e *emitter) buildConstructorMatrix(rows []constructorRow, columns []constructorColumn) constructorNode {
	if len(rows) == 0 {
		return constructorFailure{}
	}
	columnIndex := -1
	for i := range columns {
		for _, row := range rows {
			if i < len(row.patterns) && (isConstructorPattern(row.patterns[i]) || isLiteralPattern(row.patterns[i]) || isArrayPattern(row.patterns[i]) || isTuplePattern(row.patterns[i]) || isTypedPattern(row.patterns[i])) {
				columnIndex = i
				break
			}
		}
		if columnIndex >= 0 {
			break
		}
	}
	if columnIndex < 0 {
		leaf := constructorLeaf{row: rows[0]}
		if rows[0].arm.Guard != nil {
			leaf.next = e.buildConstructorMatrix(rows[1:], columns)
		}
		return leaf
	}
	if kinds, typed := e.columnKinds(rows, columnIndex); len(kinds) > 1 || typed {
		return e.buildKindMatrix(rows, columns, columnIndex, kinds)
	}
	representation := columnRepresentation(rows, columnIndex)
	if hasLiteralPattern(rows, columnIndex) {
		return e.buildLiteralMatrix(rows, columns, columnIndex)
	}
	if hasArrayPattern(rows, columnIndex) {
		return e.buildArrayMatrix(rows, columns, columnIndex)
	}
	if hasTuplePattern(rows, columnIndex) {
		return e.buildTupleMatrix(rows, columns, columnIndex)
	}

	cases := constructorCases(rows, columnIndex)
	plain := representation == types.PlainObject
	if plain && len(cases) != 1 {
		panic("emit: plain-object constructor column has multiple constructors")
	}
	for i := range cases {
		caseValue := &cases[i]
		fieldColumns := make([]constructorColumn, len(caseValue.fields))
		for fieldIndex, fieldName := range caseValue.fields {
			fieldTarget := columns[columnIndex].target + "." + fieldName
			fieldColumns[fieldIndex] = constructorColumn{target: fieldTarget}
		}
		caseRows := specializeConstructorRows(rows, columnIndex, caseValue.name, caseValue.fields)
		caseColumns := spliceConstructorColumns(columns, columnIndex, fieldColumns)
		caseValue.body = e.buildConstructorMatrix(caseRows, caseColumns)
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
			arrayOffset: row.arrayOffset, linearArray: row.linearArray,
		})
	}
	if len(otherRows) > 0 && !plain {
		otherColumns := append(append([]constructorColumn(nil), columns[:columnIndex]...), columns[columnIndex+1:]...)
		other = e.buildConstructorMatrix(otherRows, otherColumns)
	}
	return constructorSwitch{column: columns[columnIndex], representation: representation, cases: cases, other: other, plain: plain}
}

func (e *emitter) buildLiteralMatrix(rows []constructorRow, columns []constructorColumn, columnIndex int) constructorNode {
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
		cases[i].body = e.buildConstructorMatrix(caseRows, caseColumns)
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
		other = e.buildConstructorMatrix(otherRows, otherColumns)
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

func (e *emitter) buildArrayMatrix(rows []constructorRow, columns []constructorColumn, columnIndex int) constructorNode {
	column := columns[columnIndex]
	exactLengths := map[int]bool{}
	restThresholds := map[int]bool{}
	for _, row := range rows {
		pattern := row.patterns[columnIndex]
		if !isArrayPattern(pattern) {
			continue
		}
		fixed, rest := pattern.Shape()
		if rest {
			restThresholds[fixed] = true
		} else {
			exactLengths[fixed] = true
		}
	}
	var exact []int
	for length := range exactLengths {
		exact = append(exact, length)
	}
	sort.Ints(exact)
	var cases []testCase
	for _, length := range exact {
		caseRows, caseColumns := specializeArrayRows(rows, columns, columnIndex, length, false)
		cases = append(cases, testCase{
			test: arrayLengthCondition(column, "===", length),
			body: e.buildConstructorMatrix(caseRows, caseColumns),
		})
	}
	var thresholds []int
	for threshold := range restThresholds {
		thresholds = append(thresholds, threshold)
	}
	sort.Sort(sort.Reverse(sort.IntSlice(thresholds)))
	for _, threshold := range thresholds {
		caseRows, caseColumns := specializeArrayRows(rows, columns, columnIndex, threshold, true)
		cases = append(cases, testCase{
			test: arrayLengthCondition(column, ">=", threshold),
			body: e.buildConstructorMatrix(caseRows, caseColumns),
		})
	}
	var otherRows []constructorRow
	for _, row := range rows {
		if constructorPatternIrrefutable(row.patterns[columnIndex]) {
			otherRows = append(otherRows, withoutPatternColumn(row, columnIndex))
		}
	}
	var other constructorNode
	if len(otherRows) == 0 {
		other = constructorFailure{}
	} else {
		otherColumns := append(append([]constructorColumn(nil), columns[:columnIndex]...), columns[columnIndex+1:]...)
		other = e.buildConstructorMatrix(otherRows, otherColumns)
	}
	if len(cases) > 0 && len(otherRows) == 0 {
		cases[len(cases)-1].test = ""
	}
	return testSwitch{cases: cases, other: other}
}

func specializeArrayRows(rows []constructorRow, columns []constructorColumn, columnIndex, length int, restOnly bool) ([]constructorRow, []constructorColumn) {
	fieldCount := 0
	var candidates []constructorRow
	for _, row := range rows {
		pattern := row.patterns[columnIndex]
		if isArrayPattern(pattern) {
			fixed, rest := pattern.Shape()
			if restOnly {
				if !rest || fixed > length {
					continue
				}
			} else if (!rest && fixed != length) || (rest && fixed > length) {
				continue
			}
			if fixed > fieldCount {
				fieldCount = fixed
			}
		} else if !constructorPatternIrrefutable(pattern) {
			continue
		}
		candidates = append(candidates, row)
	}
	fieldColumns := make([]constructorColumn, fieldCount)
	for i := range fieldColumns {
		fieldColumns[i] = constructorColumn{
			target: columns[columnIndex].target + "[" + columns[columnIndex].arrayOffset.advance(i).value() + "]",
		}
	}
	specialized := make([]constructorRow, 0, len(candidates))
	for _, row := range candidates {
		patterns := make([]*syntax.Pattern, fieldCount)
		if pattern := row.patterns[columnIndex]; isArrayPattern(pattern) {
			for i, element := range pattern.Elements {
				if element.Kind != syntax.RestPattern && i < len(patterns) {
					patterns[i] = &pattern.Elements[i]
				}
			}
		}
		combined := make([]*syntax.Pattern, 0, len(row.patterns)-1+fieldCount)
		combined = append(combined, row.patterns[:columnIndex]...)
		combined = append(combined, patterns...)
		combined = append(combined, row.patterns[columnIndex+1:]...)
		specialized = append(specialized, rowWithPatterns(row, combined))
	}
	return specialized, spliceConstructorColumns(columns, columnIndex, fieldColumns)
}

func arrayLengthCondition(column constructorColumn, operator string, length int) string {
	actual := column.target + ".length"
	if column.arrayOffset != noOffset {
		actual += " - " + column.arrayOffset.operand()
	}
	return actual + " " + operator + " " + strconv.Itoa(length)
}

func (e *emitter) buildTupleMatrix(rows []constructorRow, columns []constructorColumn, columnIndex int) constructorNode {
	arity := -1
	for _, row := range rows {
		if pattern := row.patterns[columnIndex]; isTuplePattern(pattern) {
			arity = len(pattern.Elements)
			break
		}
	}
	fieldColumns := make([]constructorColumn, arity)
	for i := range fieldColumns {
		fieldColumns[i] = constructorColumn{
			target: columns[columnIndex].target + "[" + strconv.Itoa(i) + "]",
		}
	}
	var specialized []constructorRow
	for _, row := range rows {
		pattern := row.patterns[columnIndex]
		if isTuplePattern(pattern) && len(pattern.Elements) != arity {
			continue
		}
		if !isTuplePattern(pattern) && !constructorPatternIrrefutable(pattern) {
			continue
		}
		patterns := make([]*syntax.Pattern, arity)
		if isTuplePattern(pattern) {
			for i := range pattern.Elements {
				patterns[i] = &pattern.Elements[i]
			}
		}
		combined := make([]*syntax.Pattern, 0, len(row.patterns)-1+arity)
		combined = append(combined, row.patterns[:columnIndex]...)
		combined = append(combined, patterns...)
		combined = append(combined, row.patterns[columnIndex+1:]...)
		specialized = append(specialized, rowWithPatterns(row, combined))
	}
	return e.buildConstructorMatrix(specialized, spliceConstructorColumns(columns, columnIndex, fieldColumns))
}

func rowWithPatterns(row constructorRow, patterns []*syntax.Pattern) constructorRow {
	row.patterns = patterns
	return row
}

func hasArrayPattern(rows []constructorRow, columnIndex int) bool {
	for _, row := range rows {
		if isArrayPattern(row.patterns[columnIndex]) {
			return true
		}
	}
	return false
}

func hasTuplePattern(rows []constructorRow, columnIndex int) bool {
	for _, row := range rows {
		if isTuplePattern(row.patterns[columnIndex]) {
			return true
		}
	}
	return false
}

func isArrayPattern(pattern *syntax.Pattern) bool {
	return pattern != nil && pattern.Kind == syntax.ArrayPattern
}

func isTypedPattern(pattern *syntax.Pattern) bool {
	return pattern != nil && pattern.Kind == syntax.TypedPattern
}

func isTuplePattern(pattern *syntax.Pattern) bool {
	return pattern != nil && pattern.Kind == syntax.TuplePattern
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
	return rowWithPatterns(row, patterns)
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
		specialized = append(specialized, rowWithPatterns(row, patterns))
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
			if current.row.arm.Guard == nil && current.row.scrutineeIsName && e.readsNestedFieldsDirectly(current.row.arm) && loop == nil {
				body, isConverted := e.stmts(armBodyThrough(current.row.arm, current.row.target), loop)
				out, converted = body, isConverted
				return
			}
			armBody := current.row.arm.Body
			var bindings []string
			var restore func()
			if current.row.linearArray && loop != nil {
				bindings, armBody, restore = e.linearArrayArm(current.row, loop)
			} else {
				bindings = e.patternBindings(current.row.arm.Pattern, current.row.target, armBody)
			}
			var body []string
			var isConverted bool
			if restore == nil {
				body, isConverted = e.stmts(armBody, loop)
			} else {
				func() {
					defer restore()
					body, isConverted = e.stmts(armBody, loop)
				}()
			}
			if current.row.arm.Guard == nil {
				out = append(out, bindings...)
				out = append(out, body...)
			} else {
				guard := e.jsWith(current.row.arm.Guard, nil)
				fallback, fallbackConverted := e.emitConstructorTreeStmts(current.next, loop, 2)
				converted = converted || fallbackConverted
				out = append(out, "{")
				for _, binding := range bindings {
					out = append(out, "  "+binding)
				}
				out = append(out, "  if ("+guard+") {")
				for _, line := range body {
					out = append(out, "    "+line)
				}
				out = append(out, "  } else {")
				out = append(out, fallback...)
				out = append(out, "  }")
				out = append(out, "}")
				converted = converted || isConverted
				return
			}
			converted = converted || isConverted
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
		if current.representation != types.StringLiteral && current.representation != types.NotData {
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
	case testSwitch:
		out := make([]string, 0, len(current.cases)*4+2)
		converted := false
		for i, c := range current.cases {
			if c.test == "" && i == 0 {
				body, didConvert := e.emitConstructorTreeStmts(c.body, loop, depth)
				return body, didConvert
			}
			if i == 0 {
				out = append(out, indent+"if ("+c.test+") {")
			} else if c.test == "" {
				out[len(out)-1] += " else {"
			} else {
				out[len(out)-1] += " else if (" + c.test + ") {"
			}
			body, didConvert := e.emitConstructorTreeStmts(c.body, loop, depth+1)
			converted = converted || didConvert
			out = append(out, body...)
			out = append(out, indent+"}")
		}
		if current.other != nil && (len(current.cases) == 0 || current.cases[len(current.cases)-1].test != "") {
			if len(current.cases) == 0 {
				body, didConvert := e.emitConstructorTreeStmts(current.other, loop, depth)
				return body, didConvert
			}
			out[len(out)-1] += " else {"
			body, didConvert := e.emitConstructorTreeStmts(current.other, loop, depth+1)
			converted = converted || didConvert
			out = append(out, body...)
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

// emitConstructorTreeExpr emits a decision tree and reports the precedence of its
// text. A switch is a chain of parenthesised ternaries, and a branch of a ternary
// takes any expression, so only a leaf or a single-case passthrough carries the
// precedence of an arm body.
func (e *emitter) emitConstructorTreeExpr(node constructorNode, effect bool) (string, int) {
	const noMatch = `(()=>{ throw new Error("non-exhaustive match"); })()`
	switch current := node.(type) {
	case constructorLeaf:
		var expression string
		var prec int
		e.withPatternLocals(current.row.arm.Pattern.BoundNames(), func() {
			if current.row.arm.Guard == nil && e.readsNestedFieldsDirectly(current.row.arm) {
				expression, prec = e.armValue(armBodyThrough(current.row.arm, current.row.target), effect)
				return
			}
			bindings := e.patternBindings(current.row.arm.Pattern, current.row.target, current.row.arm.Body)
			value, valuePrec := e.armValue(current.row.arm.Body, effect)
			if current.row.arm.Guard != nil {
				guard := e.jsWith(current.row.arm.Guard, nil)
				next, _ := e.emitConstructorTreeExpr(current.next, effect)
				value = "(" + guard + " ? " + value + " : " + next + ")"
				valuePrec = precPostfix
			}
			if len(bindings) == 0 {
				expression, prec = value, valuePrec
				return
			}
			var b strings.Builder
			b.WriteString("\n")
			for _, binding := range bindings {
				b.WriteString(binding + "\n")
			}
			b.WriteString("return " + value + ";\n")
			expression, prec = e.iife(b.String()), precPostfix
		})
		return expression, prec
	case constructorFailure:
		return noMatch, precPostfix
	case constructorSwitch:
		if current.plain {
			if len(current.cases) == 0 {
				return noMatch, precPostfix
			}
			return e.emitConstructorTreeExpr(current.cases[0].body, effect)
		}
		fallback := noMatch
		if current.other != nil {
			fallback, _ = e.emitConstructorTreeExpr(current.other, effect)
		}
		for i := len(current.cases) - 1; i >= 0; i-- {
			c := current.cases[i]
			target := current.column.target
			if current.representation != types.StringLiteral && current.representation != types.NotData {
				target += "._tag"
			}
			literal := strconv.Quote(c.name)
			if c.boolean {
				literal = c.name
			}
			body, _ := e.emitConstructorTreeExpr(c.body, effect)
			fallback = "(" + target + " === " + literal + " ? " + body + " : " + fallback + ")"
		}
		return fallback, precPostfix
	case literalSwitch:
		fallback := noMatch
		if current.other != nil {
			fallback, _ = e.emitConstructorTreeExpr(current.other, effect)
		}
		for i := len(current.cases) - 1; i >= 0; i-- {
			c := current.cases[i]
			body, _ := e.emitConstructorTreeExpr(c.body, effect)
			fallback = "(" + current.column.target + " === " + literalPatternValue(c.kind, c.value) + " ? " + body + " : " + fallback + ")"
		}
		return fallback, precPostfix
	case testSwitch:
		fallback, prec := e.emitConstructorTreeExpr(current.other, effect)
		start := len(current.cases) - 1
		if start >= 0 && current.cases[start].test == "" {
			fallback, prec = e.emitConstructorTreeExpr(current.cases[start].body, effect)
			start--
		}
		for i := start; i >= 0; i-- {
			c := current.cases[i]
			body, _ := e.emitConstructorTreeExpr(c.body, effect)
			fallback = "(" + c.test + " ? " + body + " : " + fallback + ")"
			prec = precPostfix
		}
		return fallback, prec
	default:
		panic(fmt.Sprintf("emit: unknown constructor decision node %T", node))
	}
}

func (e *emitter) linearArrayArm(row constructorRow, loop *tailContext) ([]string, checker.Expr, func()) {
	pattern := row.arm.Pattern
	if pattern.Kind != syntax.ArrayPattern {
		return e.patternBindings(pattern, row.target+".slice("+row.arrayOffset.value()+")", row.arm.Body), row.arm.Body, nil
	}
	body := row.arm.Body
	var restore func()
	if rest := restPattern(pattern); rest != nil && rest.Binding != nil {
		fixed, _ := pattern.Shape()
		restOffset := row.arrayOffset.advance(fixed)
		previousOffset, hadOffset := loop.restOffsets[rest.Binding.Name]
		previousArray, hadArray := loop.restArrays[rest.Binding.Name]
		loop.restOffsets[rest.Binding.Name] = restOffset
		loop.restArrays[rest.Binding.Name] = row.target
		restore = func() {
			if hadOffset {
				loop.restOffsets[rest.Binding.Name] = previousOffset
			} else {
				delete(loop.restOffsets, rest.Binding.Name)
			}
			if hadArray {
				loop.restArrays[rest.Binding.Name] = previousArray
			} else {
				delete(loop.restArrays, rest.Binding.Name)
			}
		}
		body = linearRestSlices(body, rest.Binding.Name, row.target, restOffset, loop)
	}
	var bindings []string
	for i, element := range pattern.Elements {
		if element.Kind == syntax.RestPattern {
			continue
		}
		index := row.target + "[" + row.arrayOffset.advance(i).value() + "]"
		bindings = append(bindings, e.patternBindings(element, index, body)...)
	}
	return bindings, body, restore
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
	arrayRoot := isArrayMatch(match)
	tupleRoot := isTupleMatch(match)
	booleanRoot := types.Equal(match.Value.Info().Type, types.Bool)
	unionRoot := isUnionMatch(match)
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
		case syntax.ArrayPattern:
			for i := range pattern.Elements {
				if pattern.Elements[i].Kind != syntax.RestPattern {
					check(&pattern.Elements[i], false)
				}
			}
		case syntax.TuplePattern:
			for i := range pattern.Elements {
				check(&pattern.Elements[i], false)
			}
		case syntax.WildcardPattern, syntax.VariablePattern, syntax.TypedPattern:
		case syntax.OrPattern:
			for i := range pattern.Alternatives {
				check(&pattern.Alternatives[i], root)
			}
		case syntax.LiteralPattern:
			if unionRoot || (!literalRoot && !root) {
				return
			}
			e.refuseMatchAt(pattern.Span, "literal patterns")
		case syntax.RestPattern:
			e.refuseMatchAt(pattern.Span, "rest subpatterns")
		default:
			e.refuseMatchAt(pattern.Span, "this subpattern")
		}
	}
	for i := range match.Arms {
		arm := &match.Arms[i]
		if literalRoot && isLiteralOrPattern(&arm.Pattern) {
			continue
		}
		if arm.Pattern.Kind == syntax.OrPattern {
			check(&arm.Pattern, true)
			continue
		}
		if unionRoot {
			// A union column takes any pattern kind: kindMatrix tests each case's kind.
			check(&arm.Pattern, true)
			continue
		}
		if hasGuardedArm(match.Arms) && (arm.Pattern.Kind == syntax.WildcardPattern || arm.Pattern.Kind == syntax.VariablePattern) {
			continue
		}
		if arrayRoot {
			switch arm.Pattern.Kind {
			case syntax.ArrayPattern:
				check(&arm.Pattern, true)
				continue
			case syntax.WildcardPattern, syntax.VariablePattern:
				continue
			default:
				e.refuseMatchAt(arm.Pattern.Span, "a pattern other than an array, wildcard or binding pattern")
			}
		}
		if tupleRoot {
			switch arm.Pattern.Kind {
			case syntax.TuplePattern:
				check(&arm.Pattern, true)
				continue
			case syntax.WildcardPattern, syntax.VariablePattern:
				continue
			default:
				e.refuseMatchAt(arm.Pattern.Span, "a pattern other than a tuple, wildcard or binding pattern")
			}
		}
		if booleanRoot {
			switch arm.Pattern.Kind {
			case syntax.ConstructorPattern:
				check(&arm.Pattern, true)
				continue
			case syntax.WildcardPattern, syntax.VariablePattern:
				continue
			default:
				e.refuseMatchAt(arm.Pattern.Span, "a pattern other than a constructor, wildcard or binding pattern")
			}
		}
		if literalRoot {
			switch arm.Pattern.Kind {
			case syntax.LiteralPattern, syntax.WildcardPattern, syntax.VariablePattern:
				continue
			default:
				e.refuseMatchAt(arm.Pattern.Span, "a pattern other than a literal, wildcard or binding pattern")
			}
		}
		if arm.Pattern.Kind != syntax.ConstructorPattern && !constructorPatternIrrefutable(&arm.Pattern) {
			e.refuseMatchAt(arm.Pattern.Span, "a pattern other than a constructor pattern")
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
		case syntax.OrPattern:
			if !isLiteralOrPattern(&arm.Pattern) {
				return false
			}
			sawLiteral = true
		case syntax.WildcardPattern, syntax.VariablePattern:
		default:
			return false
		}
	}
	return sawLiteral
}

// isLiteralOrPattern reports whether a pattern is a literal, or an or-pattern whose
// alternatives are all literals: one arm that tests the scrutinee against several values.
func isLiteralOrPattern(pattern *syntax.Pattern) bool {
	switch pattern.Kind {
	case syntax.LiteralPattern:
		return true
	case syntax.OrPattern:
		for i := range pattern.Alternatives {
			if !isLiteralOrPattern(&pattern.Alternatives[i]) {
				return false
			}
		}
		return len(pattern.Alternatives) > 0
	}
	return false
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

// isUnionMatch reports whether the scrutinee is a value union, whose cases a
// match tells apart by run-time test (design.md#union-narrowing).
func isUnionMatch(match *checker.Match) bool {
	_, ok := match.Value.Info().Type.(types.UnionType)
	return ok
}

// columnRepresentation is how the constructor values of one pattern column look
// at run time. A column handed to the constructor switch holds one kind of value,
// so the first constructor pattern speaks for all of them (kindMatrix splits a
// column of several kinds first).
func columnRepresentation(rows []constructorRow, columnIndex int) types.Representation {
	for _, row := range rows {
		if pattern := row.patterns[columnIndex]; isConstructorPattern(pattern) {
			return row.arm.ElementRepresentation[pattern]
		}
	}
	return types.NotData
}

// valueKind is the run-time test that picks a pattern's values out of a union:
// the test Distinct compares (design.md#value-unions). The kinds are in test
// order, and the object kind comes last because it has the broadest test.
type valueKind int

const (
	kindString  valueKind = iota // a string, or a value of an all-nullary type
	kindNumber                   // int or float
	kindBoolean                  // true or false
	kindArray                    // an Array (a tuple is one at run time)
	kindObject                   // a tagged object, or a plain one
	valueKindCount
)

// test is the JavaScript condition that holds when target is a value of this kind.
func (k valueKind) test(target string) string {
	switch k {
	case kindString:
		return "typeof " + target + ` === "string"`
	case kindNumber:
		return "typeof " + target + ` === "number"`
	case kindBoolean:
		return "typeof " + target + ` === "boolean"`
	case kindArray:
		return "Array.isArray(" + target + ")"
	}
	return "typeof " + target + ` === "object" && ` + target + " !== null"
}

// patternKind is the kind of value a refutable pattern matches.
func (e *emitter) patternKind(row constructorRow, pattern *syntax.Pattern) valueKind {
	switch pattern.Kind {
	case syntax.ConstructorPattern:
		if pattern.Name == "true" || pattern.Name == "false" {
			return kindBoolean
		}
		if row.arm.ElementRepresentation[pattern] == types.StringLiteral {
			return kindString
		}
		return kindObject
	case syntax.LiteralPattern:
		switch pattern.Value.Kind {
		case syntax.StringLit:
			return kindString
		case syntax.True, syntax.False:
			return kindBoolean
		}
		return kindNumber
	case syntax.ArrayPattern, syntax.TuplePattern:
		return kindArray
	}
	return e.typedPatternKind(pattern)
}

// typedPatternKind is the kind of value a typed pattern takes out of a union,
// read from the run-time tests the checker recorded on the pattern
// (syntax.Pattern.Tests), which already resolve aliases and declared types.
func (e *emitter) typedPatternKind(pattern *syntax.Pattern) valueKind {
	if len(pattern.Tests) == 0 {
		panic("emit: a typed pattern reached the emitter without the checker's run-time tests")
	}
	switch test := pattern.Tests[0]; {
	case test == types.NumberTest:
		return kindNumber
	case test == types.StringTest:
		return kindString
	case test == types.BooleanTest:
		return kindBoolean
	case test == types.ArrayTest:
		return kindArray
	}
	return kindObject
}

// typedTags is the _tag values a typed pattern of a tagged declared type
// matches, and nil for every other pattern.
func typedTags(pattern *syntax.Pattern) []string {
	if !isTypedPattern(pattern) {
		return nil
	}
	var tags []string
	for _, test := range pattern.Tests {
		if tag, ok := strings.CutPrefix(test, types.TaggedPrefix); ok {
			tags = append(tags, tag)
		}
	}
	return tags
}

// buildTaggedObjects tells the typed patterns of the object kind apart by tag:
// two tagged types in one union are both objects, and only their _tag differs.
// A group holds the rows of one typed pattern's tag set, with every row that
// does not test a tag set itself, in source order so the first matching arm
// still wins.
func (e *emitter) buildTaggedObjects(rows []constructorRow, columns []constructorColumn, columnIndex int) constructorNode {
	column := columns[columnIndex]
	var groups [][]string
	for _, row := range rows {
		tags := typedTags(row.patterns[columnIndex])
		if tags != nil && !slices.ContainsFunc(groups, func(g []string) bool { return slices.Equal(g, tags) }) {
			groups = append(groups, tags)
		}
	}
	cases := make([]testCase, 0, len(groups))
	for _, group := range groups {
		var groupRows []constructorRow
		for _, row := range rows {
			pattern := row.patterns[columnIndex]
			if tags := typedTags(pattern); tags != nil {
				if !slices.Equal(tags, group) {
					continue
				}
				patterns := append([]*syntax.Pattern(nil), row.patterns...)
				patterns[columnIndex] = &syntax.Pattern{Kind: syntax.WildcardPattern, Span: pattern.Span}
				row = rowWithPatterns(row, patterns)
			}
			groupRows = append(groupRows, row)
		}
		tests := make([]string, len(group))
		for i, tag := range group {
			tests[i] = column.target + "._tag === " + strconv.Quote(tag)
		}
		cases = append(cases, testCase{test: strings.Join(tests, " || "), body: e.buildConstructorMatrix(groupRows, columns)})
	}
	var otherRows []constructorRow
	for _, row := range rows {
		if typedTags(row.patterns[columnIndex]) == nil {
			otherRows = append(otherRows, row)
		}
	}
	if len(otherRows) == 0 {
		cases[len(cases)-1].test = ""
		return testSwitch{cases: cases, other: constructorFailure{}}
	}
	return testSwitch{cases: cases, other: e.buildConstructorMatrix(otherRows, columns)}
}

// columnKinds lists the kinds of value a column's refutable patterns match, in
// test order.
func (e *emitter) columnKinds(rows []constructorRow, columnIndex int) (kinds []valueKind, typed bool) {
	var present [valueKindCount]bool
	for _, row := range rows {
		pattern := row.patterns[columnIndex]
		if constructorPatternIrrefutable(pattern) {
			continue
		}
		typed = typed || pattern.Kind == syntax.TypedPattern
		present[e.patternKind(row, pattern)] = true
	}
	for kind := valueKind(0); kind < valueKindCount; kind++ {
		if present[kind] {
			kinds = append(kinds, kind)
		}
	}
	return kinds, typed
}

// buildKindMatrix tells the cases of one column apart by kind. Each kind's rows
// are the rows that match it plus the catch-all rows, in source order, so the
// first matching arm still wins; each kind gets a decision tree over those rows,
// which handles a column of one kind. A typed pattern has taken its case out by
// then, so it stands as a wildcard that still binds (patternBindings). Catch-all
// rows also form the default branch. With no catch-all the last kind needs no
// test: the checker proved the match exhaustive.
func (e *emitter) buildKindMatrix(rows []constructorRow, columns []constructorColumn, columnIndex int, kinds []valueKind) constructorNode {
	column := columns[columnIndex]
	cases := make([]testCase, 0, len(kinds))
	for _, kind := range kinds {
		var kindRows []constructorRow
		tagged := false
		for _, row := range rows {
			pattern := row.patterns[columnIndex]
			switch {
			case constructorPatternIrrefutable(pattern):
			case e.patternKind(row, pattern) != kind:
				continue
			case typedTags(pattern) != nil:
				tagged = true
			case pattern.Kind == syntax.TypedPattern:
				patterns := append([]*syntax.Pattern(nil), row.patterns...)
				patterns[columnIndex] = &syntax.Pattern{Kind: syntax.WildcardPattern, Span: pattern.Span}
				row = rowWithPatterns(row, patterns)
			}
			kindRows = append(kindRows, row)
		}
		body := constructorNode(nil)
		if tagged {
			body = e.buildTaggedObjects(kindRows, columns, columnIndex)
		} else {
			body = e.buildConstructorMatrix(kindRows, columns)
		}
		cases = append(cases, testCase{test: kind.test(column.target), body: body})
	}
	var otherRows []constructorRow
	for _, row := range rows {
		if constructorPatternIrrefutable(row.patterns[columnIndex]) {
			otherRows = append(otherRows, withoutPatternColumn(row, columnIndex))
		}
	}
	if len(otherRows) == 0 {
		cases[len(cases)-1].test = ""
		return testSwitch{cases: cases, other: constructorFailure{}}
	}
	otherColumns := append(append([]constructorColumn(nil), columns[:columnIndex]...), columns[columnIndex+1:]...)
	return testSwitch{cases: cases, other: e.buildConstructorMatrix(otherRows, otherColumns)}
}
