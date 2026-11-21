package types

import (
	"path"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

// Print renders a type on one line. The result can be read back without
// guessing where one type ends and the next begins, and nothing is cut short: a
// type that needs a long line gets a long line, because a shortened type says
// something false about the type.
//
// It names each module label by its file's base name, as a type printed outside
// any file must; a file's checker prints through its own ModuleNames.
func Print(t Type) string {
	return ModuleNames(nil).Print(t)
}

// ModuleNames is how one file names module labels when it prints a type: the path
// of each module the file imports under a namespace, to that namespace's name. Any
// other module prints as the PascalCase of its file's base name, and nil names every
// module that way (design.md#r-is-written-as-a-union).
type ModuleNames map[string]string

// Print renders t as the package's Print does, with each module label named as
// names says.
func (names ModuleNames) Print(t Type) string {
	p := printer{visiting: map[any]bool{}, aliases: map[string]string{}, usedAliases: map[string]bool{}, modules: names}
	walkType(t, func(node Type) {
		name, _, _, _, variable := variableName(node)
		if variable && !strings.Contains(name, "/") {
			p.aliases[name] = name
			p.usedAliases[name] = true
		}
	})
	return p.typeString(t, precArrow)
}

// Precedence, loosest first.
//
// The arrow is the only operator with an order, and it associates to the right,
// so `a -> b -> c` is `a -> (b -> c)`: the result takes the rest of the
// expression, and a function in the parameter position is therefore the one
// function that needs parentheses. A parameter list prints as a parenthesised,
// comma-separated list, so `(int, string) -> bool` is one function of two
// parameters. Everything else is delimited by its own brackets or braces, which
// end where they end.
const (
	precArrow = iota
	precApply
	precAtomic
)

// cycleMarker stands in for a type the printer is already inside.
//
// No type can point at itself, because the representation is built from values.
// A caller can still close the loop by storing a value back into the argument
// slice it came from, and a printer that follows that loop hangs the checker
// that called it, so the printer refuses to walk into the same slice twice.
const cycleMarker = "<cycle>"

// A rowLayout is the notation one kind of row prints in. tailSep joins the row
// that stands for the rest, which is not the join used between members.
type rowLayout struct {
	left, right, sep, tailSep string
	values                    bool
}

var (
	// A record row is a set of named fields, so every member prints as
	// `label: value`.
	recordLayout = rowLayout{left: "{ ", right: " }", sep: ", ", tailSep: " | ", values: true}

	// A union row is a set of cases, so a member prints as its label alone: the
	// label is the tag a pattern match reads, and Union builds each case around
	// the named type, so the label already says what the case is.
	unionLayout = rowLayout{left: "(", right: ")", sep: " | ", tailSep: " | "}
)

// printer holds what one call needs: the argument slices it is walking right now,
// keyed by the address of the slice's first element.
type printer struct {
	visiting    map[any]bool
	aliases     map[string]string
	usedAliases map[string]bool
	// holes, when set, marks an unbound variable as an undetermined hole
	// instead of a polymorphic name (design.md#refinement-types's Unknown
	// compared to a bound variable). The audit of residual types prints through
	// this, so "the checker did not determine this" is readable.
	holes     map[string]bool
	holeCount int
	modules   ModuleNames
}

// PrintHoles renders a type with every unbound variable shown as a hole. It is
// for a type the checker has already resolved: after Resolve, a surviving
// variable is free, so marking it `?` is honest. A scheme, whose variables are
// quantified, must not print through this.
func PrintHoles(t Type) string {
	return ModuleNames(nil).PrintHoles(t)
}

// PrintHoles renders t as the package's PrintHoles does, with each module label
// named as names says.
func (names ModuleNames) PrintHoles(t Type) string {
	p := printer{
		visiting: map[any]bool{}, aliases: map[string]string{}, usedAliases: map[string]bool{},
		holes: map[string]bool{}, modules: names,
	}
	return p.typeString(t, precArrow)
}

// holeName renders one undetermined variable. The same source name reuses the
// same hole so Add<a1,a1,int> prints as Add<?, ?, int>, not Add<?, ?a, int>.
// Distinct names stay distinct: the first is `?`; a second is `?a`; a third
// `?b`.
func (p *printer) holeName(name string) string {
	if shown, ok := p.aliases[name]; ok {
		return shown
	}
	var shown string
	if p.holeCount == 0 {
		shown = "?"
	} else {
		shown = "?" + string(rune('a'+p.holeCount-1))
	}
	p.holeCount++
	p.aliases[name] = shown
	return shown
}

// typeString renders t. need is the precedence the surrounding position demands,
// so anything looser is parenthesised.
func (p *printer) typeString(t Type, need int) string {
	switch t := t.(type) {
	case Primitive:
		return t.name
	case Var:
		// Lowercase variables use the source spelling, including in open rows.
		if p.holes != nil {
			return p.holeName(t.Name)
		}
		return p.variableName(t.Name)
	case RowEmpty:
		return parenthesise("never", precAtomic, need)
	case RowVar:
		if p.holes != nil {
			return parenthesise(p.holeName(t.Name), precAtomic, need)
		}
		return parenthesise(p.variableName(t.Name), precAtomic, need)
	case RowExtend:
		return p.rowString(t, recordLayout, need, false)
	case RowCase:
		return p.rowString(t, unionLayout, need, false)
	case RecordType:
		return p.rowString(t.Row(), recordLayout, need, false)
	case UnionType:
		return p.rowString(t.Row(), unionLayout, need, false)
	case Apply:
		return p.applyString(t, need)
	case ApplyVar:
		var b strings.Builder
		b.WriteString(p.typeString(t.Head, precApply))
		b.WriteByte('<')
		for i, arg := range t.Args {
			if i > 0 {
				b.WriteString(", ")
			}
			// A type argument prints a union bare: Effect<never, A | B, int>, and a
			// one-tag row bare: Effect<never, A, int>. Elsewhere unions keep
			// parentheses so (A | B) -> C and { e: (A | B) } stay readable.
			b.WriteString(p.typeArgString(arg))
		}
		b.WriteByte('>')
		return parenthesise(b.String(), precApply, need)
	case Slotted:
		switch q := t.Outer().(type) {
		case Named:
			return parenthesise(q.Name, precApply, need)
		case Where:
			return parenthesise(p.typeString(t.Rest(), precApply)+" where "+q.Binder+" -> "+PredicateString(q.Predicate, nil), precArrow, need)
		case QVar:
			return p.typeString(t.Rest(), need)
		}
	case Func:
		key := nodeKey(t)
		if !p.enter(key) {
			return cycleMarker
		}
		defer p.leave(key)
		form := ""
		if parameters := t.Parameters(); len(parameters) == 1 {
			form = p.typeString(parameters[0], precApply) + " -> " + p.typeString(t.Result(), precArrow)
		} else {
			var b strings.Builder
			b.WriteByte('(')
			for i, parameter := range t.Parameters() {
				if i > 0 {
					b.WriteString(", ")
				}
				b.WriteString(p.typeString(parameter, precArrow))
			}
			b.WriteString(") -> ")
			b.WriteString(p.typeString(t.Result(), precArrow))
			form = b.String()
		}
		if precondition := t.Precondition(); precondition != nil {
			form += " requires " + PredicateString(precondition.Predicate, nil)
		}
		if t.host {
			return parenthesise("Host ("+form+")", precApply, need)
		}
		return parenthesise(form, precArrow, need)
	}
	// Type is closed, so no other case exists. The printer still has to return
	// something, because a message with a hole in it is worse than one that says
	// it met something it cannot print.
	return "<unknown>"
}

// applyString renders a constructor applied to arguments.
func (p *printer) applyString(a Apply, need int) string {
	if elements, isTuple := TupleElements(a); isTuple {
		// A tuple prints by position, `(a, b)` or `(a, b, c)`, not as a named
		// application. Its own parentheses give it atomic precedence.
		parts := make([]string, len(elements))
		for i, element := range elements {
			parts[i] = p.typeString(element, precApply)
		}
		return parenthesise("("+strings.Join(parts, ", ")+")", precAtomic, need)
	}
	if len(a.Args) == 0 {
		// A constructor that takes no arguments is a named type, so it needs no
		// brackets of its own.
		return parenthesise(a.Con.Name, precApply, need)
	}
	key := nodeKey(a)
	if !p.enter(key) {
		return cycleMarker
	}
	defer p.leave(key)

	var b strings.Builder
	b.WriteString(a.Con.Name)
	b.WriteByte('<')
	for i, arg := range a.Args {
		if i > 0 {
			b.WriteString(", ")
		}
		if i < len(a.Con.Params) && a.Con.Params[i].Record {
			b.WriteString(p.recordArgString(arg))
			continue
		}
		b.WriteString(p.typeArgString(arg))
	}
	b.WriteByte('>')
	return parenthesise(b.String(), precApply, need)
}

// recordArgString renders the argument of a record parameter, such as Effect's R:
// `{ | r }` as r, the empty record as never, and an R that holds a module in the
// union form (design.md#r-is-a-record, design.md#r-is-written-as-a-union).
func (p *printer) recordArgString(arg Type) string {
	if v, ok := OpenRecordVariable(arg); ok {
		return p.typeArgString(v)
	}
	record, ok := arg.(RecordType)
	if !ok {
		return p.typeArgString(arg)
	}
	if _, empty := record.Row().(RowEmpty); empty {
		return p.typeArgString(RowEmpty{})
	}
	if union, isUnion := p.requirementUnion(record); isUnion {
		return union
	}
	return p.typeArgString(arg)
}

// OpenRecordVariable returns r for `{ | r }`, the form a variable written in a
// record slot such as Effect's R reads as (design.md#r-is-a-record). The printer
// writes it back as the bare r.
func OpenRecordVariable(t Type) (RowVar, bool) {
	if record, ok := t.(RecordType); ok {
		if v, ok := record.Row().(RowVar); ok {
			return v, true
		}
	}
	return RowVar{}, false
}

// typeArgString renders a type in a constructor argument. Unions print bare
// there (including a one-tag row); every other position keeps union parentheses.
func (p *printer) typeArgString(t Type) string {
	switch t := t.(type) {
	case RowCase:
		return p.rowString(t, unionLayout, precApply, true)
	case UnionType:
		return p.rowString(t.Row(), unionLayout, precApply, true)
	}
	return p.typeString(t, precApply)
}

// rowString renders the members of a row in layout's notation, with whatever
// stands for the rest of the row last. bareUnion omits the surrounding
// parentheses: used only for a union that is a direct type argument.
func (p *printer) rowString(t Type, layout rowLayout, need int, bareUnion bool) string {
	key := nodeKey(t)
	if !p.enter(key) {
		return cycleMarker
	}
	defer p.leave(key)
	members, tail := flattenRow(t)
	if len(members) == 0 {
		if layout.values {
			if tail == nil {
				return "{}"
			}
			return parenthesise(layout.left+"| "+p.tailString(tail)+layout.right, precAtomic, need)
		}
		// A row with no members is whatever stands behind them: the tail, or
		// `never` when nothing does.
		if tail == nil {
			return parenthesise("never", precAtomic, need)
		}
		return p.typeString(tail, precAtomic)
	}

	parts := make([]string, 0, len(members))
	if !layout.values {
		members = slices.CompactFunc(members, func(a, b Entry) bool { return a.Label == b.Label })
	}
	for _, m := range members {
		if name, isModule := p.modules.Module(m.Label); isModule && layout.values {
			// A module entry holds the module's own surface, so its name says it all
			// (design.md#label-shorthand).
			parts = append(parts, name)
			continue
		}
		if layout.values {
			parts = append(parts, m.Label+": "+p.typeString(m.Type, precApply))
			continue
		}
		// A union case prints the type it stands for, so its arguments show:
		// Array<int> rather than the bare head Array. The label is that type's
		// head, which the row-label diagnostics already name.
		parts = append(parts, p.typeString(m.Type, precApply))
	}
	body := strings.Join(parts, layout.sep)
	if tail != nil {
		body += layout.tailSep + p.tailString(tail)
	}
	if bareUnion && !layout.values {
		return body
	}
	return parenthesise(layout.left+body+layout.right, precAtomic, need)
}

// tailString renders the tail of a row. In hole mode a free row variable there
// is not an undetermined type: it stands for the cases the row may still gain,
// so it prints as `...`. Any other tail prints as a type.
func (p *printer) tailString(tail Type) string {
	if _, free := tail.(RowVar); free && p.holes != nil {
		return "..."
	}
	return p.typeString(tail, precAtomic)
}

// parenthesise wraps s when its precedence is looser than the position it is
// going into needs, and leaves it alone when it is tight enough.
func parenthesise(s string, prec, need int) string {
	if prec < need {
		return "(" + s + ")"
	}
	return s
}

// enter records a slice the printer is about to walk into, and reports false if
// it is already walking into it.
func (p *printer) enter(key any) bool {
	if key == nil {
		return true
	}
	if p.visiting[key] {
		return false
	}
	p.visiting[key] = true
	return true
}

// leave forgets a slice the printer has finished with, so a type that appears
// twice side by side is printed twice.
func (p *printer) leave(key any) {
	if key != nil {
		delete(p.visiting, key)
	}
}

func (p *printer) variableName(name string) string {
	if alias, ok := p.aliases[name]; ok {
		return alias
	}
	alias := name
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		alias = name[i+1:]
	}
	if len(alias) > 0 && alias[0] >= '0' && alias[0] <= '9' {
		alias = "a" + alias
	}
	for p.usedAliases[alias] {
		alias += "_"
	}
	p.aliases[name] = alias
	p.usedAliases[alias] = true
	return alias
}

// PredicateString renders a precondition predicate as Quill source. replace maps
// a parameter name to the text that stands for it at a call; a name not in
// replace prints as itself. A nil replace renders the predicate as declared.
func PredicateString(pred PredicateExpr, replace map[string]string) string {
	switch p := pred.(type) {
	case PredName:
		if text, ok := replace[p.Name]; ok {
			return text
		}
		return p.Name
	case PredInt:
		return p.Text
	case PredString:
		return strconv.Quote(p.Text)
	case PredFloat:
		return p.Text
	case PredBool:
		return strconv.FormatBool(p.Value)
	case PredUnit:
		return "()"
	case PredRecord:
		fields := make([]string, len(p.Fields))
		for i, field := range p.Fields {
			fields[i] = field.Name + ": " + PredicateString(field.Value, replace)
		}
		body := strings.Join(fields, ", ")
		if p.Constructor != "" {
			if body == "" {
				return p.Constructor
			}
			return p.Constructor + " { " + body + " }"
		}
		return "{ " + body + " }"
	case PredArray:
		elements := make([]string, len(p.Elements))
		for i, element := range p.Elements {
			elements[i] = PredicateString(element, replace)
		}
		return "[" + strings.Join(elements, ", ") + "]"
	case PredUnary:
		return p.Op + parenthesise(PredicateString(p.Operand, replace), precApply, precApply)
	case PredBinary:
		return PredicateString(p.Left, replace) + " " + p.Op + " " + PredicateString(p.Right, replace)
	case PredSelect:
		return PredicateString(p.Value, replace) + "." + p.Field
	case PredCall:
		// `f()` is a call of one unit argument (design.md#one-call-form), and prints as
		// it is written.
		if len(p.Arguments) == 1 {
			if _, unit := p.Arguments[0].(PredUnit); unit {
				return PredicateString(p.Function, replace) + "()"
			}
		}
		arguments := make([]string, len(p.Arguments))
		for i, argument := range p.Arguments {
			arguments[i] = PredicateString(argument, replace)
		}
		return PredicateString(p.Function, replace) + "(" + strings.Join(arguments, ", ") + ")"
	case PredImplies:
		return PredicateString(p.Left, replace) + " => " + PredicateString(p.Right, replace)
	}
	return "<precondition>"
}

// ModuleLabels is each module label of a row in t, in the order a walk meets them.
func ModuleLabels(t Type) []string {
	var labels []string
	walkType(t, func(node Type) {
		if extend, ok := node.(RowExtend); ok && IsModuleLabel(extend.Label) {
			labels = append(labels, extend.Label)
		}
	})
	return labels
}

// IsModuleLabel reports whether label is a module label. A module label is keyed by
// the module's path, and a record field never holds a `/` or ends in `.quill` or,
// for a literate module, `.quill.md`.
func IsModuleLabel(label string) bool {
	return strings.Contains(label, "/") || strings.HasSuffix(label, ".quill") || strings.HasSuffix(label, ".quill.md")
}

// Module is the name label prints under, and whether label is a module label: the
// name of the namespace the printing file imports the module under, or else the
// PascalCase of the base name of the module's file, so resource-module-tally.quill
// prints as ResourceModuleTally.
func (names ModuleNames) Module(label string) (string, bool) {
	if !IsModuleLabel(label) {
		return "", false
	}
	if name, imported := names[label]; imported {
		return name, true
	}
	var name strings.Builder
	base := strings.TrimSuffix(strings.TrimSuffix(path.Base(label), ".md"), ".quill")
	for _, word := range strings.FieldsFunc(base, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		name.WriteString(strings.ToUpper(word[:1]) + word[1:])
	}
	return name.String(), true
}

// requirementUnion writes an R that holds a module in the union form R is written
// in, `Clock | Console | r` (design.md#r-is-written-as-a-union). An R of services
// alone keeps the brace form. Source has no form for an R that holds both, so a
// printed one shows the services as a brace part beside the modules.
func (p *printer) requirementUnion(record RecordType) (string, bool) {
	members, tail := flattenRow(record.Row())
	var modules []string
	var services []Entry
	for _, m := range members {
		if name, isModule := p.modules.Module(m.Label); isModule {
			modules = append(modules, name)
		} else {
			services = append(services, m)
		}
	}
	if len(modules) == 0 {
		return "", false
	}
	slices.Sort(modules)
	parts := slices.Compact(modules)
	if len(services) > 0 {
		var row Type = RowEmpty{}
		for i := len(services) - 1; i >= 0; i-- {
			row = Member(services[i].Label, services[i].Type, row)
		}
		parts = append([]string{p.typeString(Record(row), precApply)}, parts...)
	}
	if tail != nil {
		parts = append(parts, p.tailString(tail))
	}
	return strings.Join(parts, " | "), true
}
