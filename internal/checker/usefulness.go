package checker

import (
	"slices"
	"strconv"
	"strings"

	"quill/internal/syntax"
	"quill/internal/types"
)

// Exhaustiveness and reachability are one question asked twice: is a row q useful
// against the rows above it, meaning does q match a value that none of them matches?
// A match is non-exhaustive when the question is yes for a row of wildcards the
// width of the scrutinee's type, and an arm is unreachable when the answer is no for
// the arm's own row.
//
// The algorithm is Maranget's usefulness algorithm, "Warnings for pattern matching",
// Journal of Functional Programming 17(5) 2007, section 3: U(P, q) over a matrix of
// rows and a row, both vectors of patterns, a nil entry being the wildcard. It is
// written here in the paper's witness-producing form (section 3.2, algorithm I), so
// the answer carries the value it found rather than a yes alone, and a diagnostic
// can name it.
//
// Three steps of the paper are shorter here than in the paper, and each follows from
// what the language can write:
//
//   - A constructor pattern's fields bind names (P50), so a row that names a
//     constructor states nothing below it: specialising on a constructor drops the
//     column. A match has one column to begin with, so the columns below are exactly
//     the elements a length case states.
//   - An array pattern is a slice the way rustc's pattern analysis treats one: a
//     fixed shape of n elements is the case "length n", a rest pattern with k fixed
//     elements is the case "length >= k", and the lengths are split at the longest
//     fixed count among the rows and the query (rustc_pattern_analysis, pattern.rs,
//     Slice and SliceKind::VarLen, and the split in usefulness_variable).
//   - A name is written only in element position (P54) and a record has no case to
//     pick a value out of, so a column no arm refutes - one every head of which is a
//     name, a wildcard, or a case of a type with none - is not split at all. It takes
//     the paper's default matrix: the rows that match it outright keep their tails and
//     the walk continues on the columns beside it. This is where the walk ends, since
//     every other step either drops a column or replaces one with the elements a
//     length case states.

// matchRow is one arm's remaining patterns, one per remaining column. A nil entry
// matches any value of its column: a constructor's unbound field, the elements a
// rest pattern absorbs, and the wildcard row a coverage question asks with.
type matchRow []*syntax.Pattern

// matchColumn is what one remaining column holds: the cases it can be split into,
// which a closed ADT's constructors and bool's two name, or a sequence, whose cases
// are lengths, or a value union, whose cases are its own.
type matchColumn struct {
	typ   types.Type
	slice bool
	tuple bool
	// union marks a value union: its cases are the union's cases, each a column
	// of its own type below it.
	union bool
}

// columnOf is the column a value of type t stands in. t is resolved.
func columnOf(t types.Type) matchColumn {
	_, slice := types.ArrayElement(t)
	_, tuple := types.TupleElements(t)
	_, union := t.(types.UnionType)
	return matchColumn{typ: t, slice: slice, tuple: tuple, union: union}
}

// matchCase is one case of a column: a constructor of a closed ADT or of bool, or a
// length of a sequence. A sequence case with longer set is every length above its
// own, which is the case a rest pattern takes, and the only case that does not
// state one position per element it stands for.
type matchCase struct {
	name         string
	length       int
	longer       bool
	literal      string
	literalValue *syntax.Literal
	fields       []matchColumn
	names        []string
	other        bool
	tuple        bool
	// member is set on a case of a value union: it reports whether a pattern that
	// is not irrefutable matches this case, which only the checker can tell from a
	// constructor's name. caseType is that case's type, and the case states one
	// column of it; an open tail is a case with no type that only a catch-all matches.
	member   func(*syntax.Pattern) bool
	caseType types.Type
}

// useful reports whether q matches a value that no row matches, and returns that
// value's patterns when it does: one pattern per column, which is the witness a
// diagnostic names. It is U(P, q) of the paper with the witness kept.
func (c *Checker) useful(rows []matchRow, q []*syntax.Pattern, cols []matchColumn) ([]syntax.Pattern, bool) {
	if len(rows) == 0 {
		// No arm stands here, so whatever q describes is unmatched.
		return queryWitness(q), true
	}
	if len(cols) == 0 {
		// An arm stands here, and a value of no columns is what it matches.
		return nil, false
	}
	head := cols[0]
	cases := c.columnCases(head, rows, q[0])
	if !refuted(head, rows, cases) {
		return c.besideColumn(rows, q, cols)
	}
	for _, k := range cases {
		if !k.accepts(q[0]) {
			// The query states another case, so no value it matches is this one.
			continue
		}
		specialised, query, columns := k.specialise(rows, q, cols)
		witness, missing := c.useful(specialised, query, columns)
		if !missing {
			continue
		}
		// The case is the front of the value found: the columns it states are the
		// front of the witness of the columns below it, and the rest of that witness
		// belongs to the columns below this one.
		width := k.width()
		return append([]syntax.Pattern{k.pattern(witness[:width])}, witness[width:]...), true
	}
	return nil, false
}

// refuted reports whether anything splits this column into cases. Nothing does when
// its type has none - int, a string, a record, where no pattern picks one value out
// of them - and nothing does when no row's head states one: a name matches any value
// of its own column and says nothing about the next, so the walk continues beside it
// and the row's tail is what decides the columns there.
func refuted(head matchColumn, rows []matchRow, cases []matchCase) bool {
	if len(cases) == 0 {
		return false
	}
	if head.union {
		// Every pattern that is not a name or `_` takes one case out of a union.
		return slices.ContainsFunc(rows, func(row matchRow) bool { return !irrefutable(patternAt(row, 0)) })
	}
	for _, row := range rows {
		pattern := patternAt(row, 0)
		if pattern == nil {
			continue
		}
		if head.slice && pattern.Kind == syntax.ArrayPattern {
			return true
		}
		if head.tuple && pattern.Kind == syntax.TuplePattern {
			return true
		}
		if !head.slice && !head.tuple && (pattern.Kind == syntax.ConstructorPattern || pattern.Kind == syntax.LiteralPattern) {
			return true
		}
	}
	return false
}

// besideColumn is the paper's default matrix, and where a column nothing refutes
// ends the walk. The arms that match the column outright are the rows of it, each
// with the column dropped, and the walk continues on the columns beside it: a row's
// tail is what decides those, which is why a name in one column says nothing about
// the next. The witness is a wildcard where the column stood, because no arm refuted
// it.
func (c *Checker) besideColumn(rows []matchRow, q []*syntax.Pattern, cols []matchColumn) ([]syntax.Pattern, bool) {
	var beside []matchRow
	for _, row := range rows {
		if irrefutable(patternAt(row, 0)) {
			beside = append(beside, row[1:])
		}
	}
	witness, missing := c.useful(beside, q[1:], cols[1:])
	if !missing {
		return nil, false
	}
	return append([]syntax.Pattern{anyValue()}, witness...), true
}

// specialise is the paper's S(k, P) with q specialised the same way: the rows that
// match the case, each with its head replaced by what the case states, q likewise,
// and the columns the case brings. A row's tail follows the head's own patterns,
// which is what decides a column beside a nested array pattern.
func (k matchCase) specialise(rows []matchRow, q []*syntax.Pattern, cols []matchColumn) ([]matchRow, []*syntax.Pattern, []matchColumn) {
	var matched []matchRow
	for _, row := range rows {
		if pattern := patternAt(row, 0); k.accepts(pattern) {
			matched = append(matched, append(k.positions(pattern, k.width()), row[1:]...))
		}
	}
	if k.width() == 0 {
		// A constructor states no sub-patterns, because a constructor pattern's
		// fields bind names (P50). Specialising on it drops the column.
		return matched, q[1:], cols[1:]
	}
	// A position of a length case holds an element of the column's own type, so
	// an array of arrays puts a sequence column below, an array of tuples a tuple
	// column, and an array of ints a column with no cases.
	if k.name != "" || k.tuple || k.member != nil {
		columns := append(append([]matchColumn(nil), k.fields...), cols[1:]...)
		return matched, append(k.positions(q[0], len(k.fields)), q[1:]...), columns
	}
	element, _ := types.ArrayElement(cols[0].typ)
	position := columnOf(element)
	columns := make([]matchColumn, 0, k.width()+len(cols)-1)
	for range k.width() {
		columns = append(columns, position)
	}
	return matched, append(k.positions(q[0], k.width()), q[1:]...), append(columns, cols[1:]...)
}

// accepts reports whether a pattern matches this case. Anything irrefutable matches
// every case, a constructor pattern matches its own, and an array pattern states a
// length: a rest pattern states every length from its own count up, which the case
// above the split is part of, and a fixed shape states one length.
func (k matchCase) accepts(pattern *syntax.Pattern) bool {
	if irrefutable(pattern) {
		return true
	}
	if k.member != nil {
		return k.member(pattern)
	}
	if pattern.Kind == syntax.ConstructorPattern {
		return k.name != "" && syntax.DeclaredName(pattern.Name) == k.name
	}
	if pattern.Kind == syntax.LiteralPattern {
		return (!k.other && k.literal != "" && literalPatternKey(pattern) == k.literal) || (k.other && literalPatternKey(pattern) == "")
	}
	if k.tuple {
		// A tuple has a fixed arity, so a tuple column's one case states one
		// element column per position of its type. A pattern of another length
		// matches no value of it, and counting it as matching this case would
		// read as coverage of a value the pattern cannot hold.
		return pattern.Kind == syntax.TuplePattern && len(pattern.Elements) == len(k.fields)
	}
	fixed, rest := pattern.Shape()
	if rest {
		return fixed <= k.length
	}
	return k.name == "" && !k.longer && fixed == k.length
}

// positions is what a pattern states at the positions a length case has: its own
// element patterns where it states them, and nil where it states none, because a
// rest pattern absorbs the rest of the array and a name matches any value. The
// caller has established that the pattern matches the case.
func (k matchCase) positions(pattern *syntax.Pattern, width int) []*syntax.Pattern {
	out := make([]*syntax.Pattern, width)
	if pattern == nil {
		return out
	}
	if k.member != nil {
		// A typed pattern takes its whole case, so it states nothing below it; any
		// other pattern of the case is a pattern of the case's own type.
		if width == 1 && pattern.Kind != syntax.TypedPattern {
			out[0] = pattern
		}
		return out
	}
	if k.name != "" && pattern.Kind == syntax.ConstructorPattern {
		for _, field := range pattern.Fields {
			for j, name := range k.fieldNames() {
				if field.Name == name && j < width && field.Pattern != nil {
					out[j] = field.Pattern
				}
			}
		}
		return out
	}
	if k.tuple && pattern.Kind == syntax.TuplePattern {
		for i := range out {
			out[i] = &pattern.Elements[i]
		}
		return out
	}
	if pattern.Kind != syntax.ArrayPattern {
		return out
	}
	for i := range out {
		if i >= len(pattern.Elements) {
			break
		}
		if element := &pattern.Elements[i]; element.Kind != syntax.RestPattern {
			out[i] = element
		}
	}
	return out
}

// width is how many element columns the case states: its own length, or L+1 for the
// case above the split, which stands for the shortest array in that region. A
// column of constructors states none, because a constructor's fields bind names.
func (k matchCase) width() int {
	if k.name != "" || k.tuple || k.member != nil {
		return len(k.fields)
	}
	if k.literal != "" || k.other {
		return 0
	}
	return k.length
}

// pattern is the case as a pattern, with the elements the columns below it found.
func (k matchCase) pattern(elements []syntax.Pattern) syntax.Pattern {
	if k.member != nil {
		if k.other {
			return anyValue()
		}
		if elements[0].Kind == syntax.VariablePattern {
			// No arm states anything of the case, so the witness names the case by
			// its type.
			return syntax.Pattern{Kind: syntax.TypedPattern, Type: k.caseType}
		}
		return elements[0]
	}
	if k.name != "" {
		pattern := syntax.Pattern{Kind: syntax.ConstructorPattern, Name: k.name}
		for i, name := range k.fieldNames() {
			if i < len(elements) && elements[i].Kind != syntax.VariablePattern {
				pattern.Fields = append(pattern.Fields, syntax.PatternField{Name: name, Pattern: &elements[i]})
			}
		}
		return pattern
	}
	if k.literalValue != nil {
		return syntax.Pattern{Kind: syntax.LiteralPattern, Value: k.literalValue}
	}
	if k.other {
		return anyValue()
	}
	if k.tuple {
		return tupleShape(elements)
	}
	return arrayShape(k.width(), elements)
}

// tupleShape is a tuple pattern of the given elements, with a wildcard for the
// positions the columns below returned nothing for. A tuple has a fixed arity,
// so the shape holds exactly len(elements) sub-patterns.
func tupleShape(elements []syntax.Pattern) syntax.Pattern {
	shape := make([]syntax.Pattern, len(elements))
	for i := range shape {
		if i < len(elements) {
			shape[i] = elements[i]
		} else {
			shape[i] = anyValue()
		}
	}
	return syntax.Pattern{Kind: syntax.TuplePattern, Elements: shape}
}

func (k matchCase) fieldNames() []string { return k.names }

// columnCases are the cases a column is split into. The order matters only for the
// witness: the algorithm finds a missing value whatever order it explores, and
// naming a case an arm already states points at the nearest miss rather than at the
// first gap in the column's cases.
func (c *Checker) columnCases(head matchColumn, rows []matchRow, query *syntax.Pattern) []matchCase {
	if head.slice {
		return sliceCases(rows, query)
	}
	if head.tuple {
		return tupleCases(head)
	}
	if head.union {
		return c.unionColumnCases(head)
	}
	if primitiveMatchType(head.typ) {
		seen := map[string]bool{}
		var cases []matchCase
		for _, row := range rows {
			pattern := patternAt(row, 0)
			if key := literalPatternKey(pattern); key != "" && !seen[key] {
				seen[key] = true
				cases = append(cases, matchCase{literal: key, literalValue: pattern.Value})
			}
		}
		if key := literalPatternKey(query); key != "" && !seen[key] {
			cases = append(cases, matchCase{literal: key, literalValue: query.Value})
		}
		return append(cases, matchCase{other: true})
	}
	return c.constructorCases(head.typ, rows)
}

func primitiveMatchType(t types.Type) bool {
	return types.Equal(t, types.Int) || types.Equal(t, types.Float) || types.Equal(t, types.String)
}

// unionColumnCases are the cases of a value union, one per case of its row, each stating
// one column of the case's type. A row whose tail is not closed can hold cases no
// arm names, so it has one more case that only a catch-all arm matches
// (design.md#union-narrowing).
func (c *Checker) unionColumnCases(head matchColumn) []matchCase {
	union := head.typ.(types.UnionType)
	var cases []matchCase
	for _, entry := range unionCases(c.u.Resolve(union.Row())) {
		caseType := c.u.Resolve(entry)
		label := unionLabel(caseType)
		cases = append(cases, matchCase{
			caseType: caseType,
			fields:   []matchColumn{columnOf(caseType)},
			member: func(pattern *syntax.Pattern) bool {
				patternType, ok := c.patternCase(*pattern)
				return ok && unionLabel(c.u.Resolve(patternType)) == label
			},
		})
	}
	if _, closed := rowRest(c.u.Resolve(union.Row())).(types.RowEmpty); !closed {
		cases = append(cases, matchCase{other: true, member: func(*syntax.Pattern) bool { return false }})
	}
	return cases
}

// tupleCases are the single case a tuple column splits into: the tuple itself,
// stating one element column per position. A tuple has a fixed arity, so there
// is exactly one case and it brings as many element columns as the type has
// elements, each of its own type (design.md#tuples).
func tupleCases(head matchColumn) []matchCase {
	elements, _ := types.TupleElements(head.typ)
	fields := make([]matchColumn, len(elements))
	for i, element := range elements {
		fields[i] = columnOf(element)
	}
	return []matchCase{{tuple: true, fields: fields}}
}

// sliceCases splits a sequence column the way rustc's pattern analysis splits a
// slice: every length from 0 to L, where L is the longest fixed count among the rows
// and the query, and one case for every length above L. The lengths the rows state
// come first, so a witness names a length an arm already uses.
func sliceCases(rows []matchRow, query *syntax.Pattern) []matchCase {
	longest, stated := 0, map[int]bool{}
	var cases []matchCase
	for _, row := range rows {
		pattern := patternAt(row, 0)
		if pattern == nil || pattern.Kind != syntax.ArrayPattern {
			continue
		}
		fixed, rest := pattern.Shape()
		if fixed > longest {
			longest = fixed
		}
		if !rest && !stated[fixed] {
			stated[fixed] = true
			cases = append(cases, matchCase{length: fixed})
		}
	}
	if query != nil && query.Kind == syntax.ArrayPattern {
		if fixed, _ := query.Shape(); fixed > longest {
			longest = fixed
		}
	}
	for length := 0; length <= longest; length++ {
		if !stated[length] {
			cases = append(cases, matchCase{length: length})
		}
	}
	return append(cases, matchCase{length: longest + 1, longer: true})
}

// constructorCases are a closed ADT's constructors, or bool's two, with the ones the
// rows state first.
func (c *Checker) constructorCases(typ types.Type, rows []matchRow) []matchCase {
	names := c.constructorNames(typ)
	stated := make(map[string]bool, len(names))
	cases := make([]matchCase, 0, len(names))
	for _, row := range rows {
		pattern := patternAt(row, 0)
		if pattern == nil || pattern.Kind != syntax.ConstructorPattern || stated[syntax.DeclaredName(pattern.Name)] {
			continue
		}
		if declared := syntax.DeclaredName(pattern.Name); slices.Contains(names, declared) {
			stated[declared] = true
			cases = append(cases, c.constructorCase(typ, declared))
		}
	}
	for _, name := range names {
		if !stated[name] {
			cases = append(cases, c.constructorCase(typ, name))
		}
	}
	return cases
}

func (c *Checker) constructorCase(typ types.Type, name string) matchCase {
	k := matchCase{name: name}
	con, ok := c.constructorOfType(typ, name)
	if !ok {
		return k
	}
	constructorType, fields := c.instantiateConstructor(con)
	if function, ok := constructorType.(types.Func); ok {
		constructorType = function.Result()
	}
	_ = c.u.Unify(typ, constructorType)
	for _, fieldName := range sortedFieldNames(fields) {
		k.names = append(k.names, fieldName)
		k.fields = append(k.fields, columnOf(c.u.Resolve(fields[fieldName])))
	}
	return k
}

func sortedFieldNames(fields map[string]types.Type) []string {
	names := make([]string, 0, len(fields))
	for name := range fields {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// constructorNames are the cases a column of a closed type has, and an empty list
// for a type with none, which is how Ref, Map and an Effect row are told apart from
// a closed ADT. bool's two are in the order they are written. A type from another
// module brings its member list rather than its constructors, because a constructor
// is not importable by name yet (S16).
func (c *Checker) constructorNames(typ types.Type) []string {
	if types.Equal(typ, types.Bool) {
		return []string{"true", "false"}
	}
	app, isApply := typ.(types.Apply)
	if !isApply {
		return nil
	}
	var names []string
	for name, constructor := range c.constructors {
		if constructor.parent == constructorID(app.Con) {
			names = append(names, syntax.DeclaredName(name))
		}
	}
	if len(names) == 0 {
		names = c.unionMembers[constructorID(app.Con)]
	}
	slices.Sort(names)
	names = slices.Compact(names)
	return names
}

// patternAt is the pattern a row holds at one column, and nil where the row states
// none, which is a column the row matches with any value.
func patternAt(row matchRow, index int) *syntax.Pattern {
	if index >= len(row) {
		return nil
	}
	return row[index]
}

// irrefutable reports whether a pattern matches any value of its column: a column
// the row states no pattern for, which is the wildcard, a name, and a rest element,
// which states the length it stands at and nothing beyond it.
func irrefutable(pattern *syntax.Pattern) bool {
	if pattern == nil {
		return true
	}
	return pattern.Kind == syntax.VariablePattern || pattern.Kind == syntax.RestPattern || pattern.Kind == syntax.WildcardPattern
}

// queryWitness is the value the query's own patterns describe, which is what the
// algorithm reports when no arm stands to match anything.
func queryWitness(q []*syntax.Pattern) []syntax.Pattern {
	out := make([]syntax.Pattern, len(q))
	for i, pattern := range q {
		if pattern == nil {
			out[i] = anyValue()
		} else {
			out[i] = *pattern
		}
	}
	return out
}

// anyValue is the wildcard a witness prints where the missing value's own shape is
// not what is at stake. It is never written: P46 has no wildcard pattern, so a
// witness describes a value rather than giving a pattern to paste.
func anyValue() syntax.Pattern {
	return syntax.Pattern{Kind: syntax.VariablePattern}
}

// arrayShape is an array pattern of the given length whose elements are the witness
// patterns the columns below returned, and a wildcard for the positions they said
// nothing about.
func arrayShape(length int, elements []syntax.Pattern) syntax.Pattern {
	shape := make([]syntax.Pattern, length)
	for i := range shape {
		if i < len(elements) {
			shape[i] = elements[i]
		} else {
			shape[i] = anyValue()
		}
	}
	return syntax.Pattern{Kind: syntax.ArrayPattern, Elements: shape}
}

// witnessText renders the missing pattern a diagnostic names. `_` is a column the
// witness leaves open, and a case with fields is named by its constructor, which is
// a pattern this language can write, because S6 lets a pattern bind any subset of a
// constructor's fields.
func witnessText(witness []syntax.Pattern) string {
	parts := make([]string, len(witness))
	for i, pattern := range witness {
		parts[i] = patternText(pattern)
	}
	return strings.Join(parts, " ")
}

func patternText(pattern syntax.Pattern) string {
	switch pattern.Kind {
	case syntax.ConstructorPattern:
		if len(pattern.Fields) == 0 {
			return pattern.Name
		}
		fields := make([]string, 0, len(pattern.Fields))
		for _, field := range pattern.Fields {
			value := "_"
			if field.Pattern != nil {
				value = patternText(*field.Pattern)
			} else if field.Binding.Name != "" {
				value = field.Binding.Name
			}
			fields = append(fields, field.Name+": "+value)
		}
		return pattern.Name + " {" + strings.Join(fields, ", ") + "}"
	case syntax.VariablePattern:
		return "_"
	case syntax.RestPattern:
		return "..."
	case syntax.TypedPattern:
		name := "_"
		if pattern.Binding != nil {
			name = pattern.Binding.Name
		}
		return name + " : " + types.Print(pattern.Type)
	case syntax.ArrayPattern:
		elements := make([]string, len(pattern.Elements))
		for i, element := range pattern.Elements {
			elements[i] = patternText(element)
		}
		return "[" + strings.Join(elements, ", ") + "]"
	case syntax.TuplePattern:
		elements := make([]string, len(pattern.Elements))
		for i, element := range pattern.Elements {
			elements[i] = patternText(element)
		}
		return "(" + strings.Join(elements, ", ") + ")"
	case syntax.LiteralPattern:
		if pattern.Value == nil {
			return "<literal>"
		}
		if pattern.Value.Kind == syntax.StringLit {
			return strconv.Quote(pattern.Value.Value)
		}
		return pattern.Value.Value
	}
	return pattern.Name
}

// checkMatchCoverage decides S1 for a match that is not on an Effect: it names one
// value the arms do not match when there is one, and reports an arm that matches no
// value the arms above it leave. scrutinee is the resolved value type.
func (c *Checker) checkMatchCoverage(span syntax.Span, scrutinee types.Type, arms []syntax.Arm) {
	if !c.validMatchScrutinee(scrutinee) {
		// S3 has the answer: there is no closed set of cases to cover, so there is
		// nothing for this rule to decide.
		return
	}
	cols := []matchColumn{columnOf(scrutinee)}
	var rows []matchRow
	armRows := make([][]matchRow, len(arms))
	for i := range arms {
		armRows[i] = expandPatternRows(arms[i].Pattern)
		if arms[i].Guard == nil {
			rows = append(rows, armRows[i]...)
		}
	}
	if witness, missing := c.useful(rows, make([]*syntax.Pattern, len(cols)), cols); missing {
		text := witnessText(witness)
		c.report(span, text, "non-exhaustive match: missing "+text, nil, nil)
	}
	for i := range arms {
		var prior []matchRow
		for j := 0; j < i; j++ {
			if arms[j].Guard == nil {
				prior = append(prior, armRows[j]...)
			}
		}
		allUseless := true
		for _, row := range armRows[i] {
			if _, useful := c.useful(prior, row, cols); useful {
				allUseless = false
				break
			}
			prior = append(prior, row)
		}
		if allUseless {
			c.report(arms[i].Span, "match", "unreachable arm: an earlier arm matches every value this one matches", nil, nil)
		}
	}
}

// expandPatternRows turns nested alternatives into the rows the matrix algorithm reads.
func expandPatternRows(pattern syntax.Pattern) []matchRow {
	if pattern.Kind == syntax.OrPattern {
		var rows []matchRow
		for _, alternative := range pattern.Alternatives {
			rows = append(rows, expandPatternRows(alternative)...)
		}
		return rows
	}
	partials := []syntax.Pattern{pattern}
	if pattern.Kind == syntax.ArrayPattern || pattern.Kind == syntax.TuplePattern {
		for i, element := range pattern.Elements {
			if element.Kind == syntax.RestPattern {
				continue
			}
			choices := expandPatternRows(element)
			var next []syntax.Pattern
			for _, base := range partials {
				for _, choice := range choices {
					copy := base
					copy.Elements = append([]syntax.Pattern(nil), base.Elements...)
					copy.Elements[i] = *choice[0]
					next = append(next, copy)
				}
			}
			partials = next
		}
	} else if pattern.Kind == syntax.ConstructorPattern {
		for i, field := range pattern.Fields {
			if field.Pattern == nil {
				continue
			}
			choices := expandPatternRows(*field.Pattern)
			var next []syntax.Pattern
			for _, base := range partials {
				for _, choice := range choices {
					copy := base
					copy.Fields = append([]syntax.PatternField(nil), base.Fields...)
					nested := *choice[0]
					copy.Fields[i].Pattern = &nested
					next = append(next, copy)
				}
			}
			partials = next
		}
	}
	rows := make([]matchRow, len(partials))
	for i := range partials {
		p := partials[i]
		rows[i] = matchRow{&p}
	}
	return rows
}

// constructorOfType is the constructor of typ declared as name, whichever name the
// file binds it under: bare, or qualified by a namespace (design.md#namespace-imports).
func (c *Checker) constructorOfType(typ types.Type, name string) (constructor, bool) {
	app, isApply := typ.(types.Apply)
	if !isApply {
		return constructor{}, false
	}
	if con, ok := c.constructors[name]; ok && con.parent == constructorID(app.Con) {
		return con, true
	}
	for bound, con := range c.constructors {
		if con.parent == constructorID(app.Con) && syntax.DeclaredName(bound) == name {
			return con, true
		}
	}
	return constructor{}, false
}
