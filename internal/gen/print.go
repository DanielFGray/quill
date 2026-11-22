package gen

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// outService is the declaration of the one service the programs use to print.
const outService = "service out : { putInt: int -> unit, putBool: bool -> unit, putStr: string -> unit }"

// outEntry is the out service as one entry of a requirement row.
const outEntry = "out: { putInt: int -> unit, putBool: bool -> unit, putStr: string -> unit }"

// Source prints the program as Quill source. It is the only place that turns a tree
// into text. Every compound operand is parenthesised, so the printed program does not
// depend on operator precedence: the precedence rules are not under test here.
func (p *Program) Source() string { return printer{}.program(p) }

// Declaration is where one top-level function, lemma, entry or main lies in the printed
// source: the lines of its signature and its definition, counted from 1 and inclusive.
type Declaration struct {
	Name        string
	First, Last int
}

// SourceDeclarations prints the program and reports where each of its functions,
// lemmas, entries and main lies, in the same pass that prints them. A checker
// diagnostic names a line, and the declaration that holds the line is what it blames.
func (p *Program) SourceDeclarations() (string, []Declaration) {
	var declarations []Declaration
	source := printer{declarations: &declarations}.program(p)
	return source, declarations
}

// SourceMarking prints the program and finds the byte range of the text printed for
// node, which must be a node of p. The range is what a checker diagnostic is compared
// with to see whether it blames the node.
func (p *Program) SourceMarking(node *Expr) (source string, start, end int) {
	plain := p.Source()
	open, close := unusedRunes(plain)
	marked := printer{mark: node, open: open, close: close}.program(p)
	start = strings.IndexRune(marked, open)
	end = strings.IndexRune(marked, close) - utf8.RuneLen(open)
	if start < 0 || end < start {
		panic("gen: the marked node is not in the program")
	}
	return plain, start, end
}

// printer prints trees. mark, when set, is wrapped in the runes open and close where
// it is printed, so a caller can find its text. The caller picks runes the program
// does not print (unusedRunes), so no printed text can be taken for a mark.
//
// services are the program's declared services, which the requirement rows name.
type printer struct {
	mark        *Expr
	open, close rune
	services    []*Service
	// declarations, when set, receives the line range of each declaration printed.
	declarations *[]Declaration
}

// unusedRunes returns two private-use runes that do not occur in source.
func unusedRunes(source string) (open, close rune) {
	var found []rune
	for r := rune(0xE000); len(found) < 2; r++ {
		if !strings.ContainsRune(source, r) {
			found = append(found, r)
		}
	}
	return found[0], found[1]
}

func (pr printer) program(p *Program) string {
	var b strings.Builder
	pr.services = p.Services
	if p.Wire != nil {
		b.WriteString("import \"quill/prelude\"\n\n")
	}
	for _, tag := range p.Tags {
		b.WriteString("error " + tag + " { why: string }\n")
	}
	b.WriteString(outService + "\n")
	for _, s := range p.Services {
		b.WriteString(serviceDecl(s) + "\n")
	}
	for _, s := range p.Services {
		if s.Default != nil {
			b.WriteString("\n" + pr.layer(s, defaultLayer(s), s.Default))
		}
		if s.Provided != nil {
			b.WriteString("\n" + pr.layer(s, providedLayer(s), s.Provided))
		}
	}
	for _, d := range p.Datas {
		b.WriteString("\n" + dataDecl(d) + "\n")
	}
	for _, r := range p.Refined {
		b.WriteString("\ntype " + r.Name + " = int where " + r.Bound + " -> " + pr.expr(r.Pred) + "\n")
	}
	if p.Wire != nil {
		b.WriteString(p.Wire.source())
	}
	// declare writes one declaration after a blank line and records the lines it fills.
	declare := func(name, signature, definition string) {
		first := strings.Count(b.String(), "\n") + 2
		b.WriteString("\n" + name + " : " + signature + "\n")
		b.WriteString(name + " = " + definition + "\n")
		if pr.declarations != nil {
			*pr.declarations = append(*pr.declarations, Declaration{name, first, strings.Count(b.String(), "\n")})
		}
	}
	for _, f := range p.Funcs {
		declare(f.Name, pr.signature(f), pr.lambda(f))
	}
	for _, l := range p.Lemmas {
		declare(l.Name, pr.lemmaSignature(l), pr.lambda(l))
	}
	for _, e := range p.Entries {
		declare(e.Name, pr.typeOf(e.Type), pr.expr(e.Body))
	}
	// Main still needs a defaulted service no provide covers: it stays in the row
	// (design.md#defaults-stay-in-r), and the host contract is out alone.
	b.WriteString("\nmain : " + pr.typeOf(printed.Needing(pr.undischarged(p)...)) + " = " + pr.provide(p) + pr.mainBody(p.Main) + "\n")
	return b.String()
}

// provide is the head of main's body: the layers main provides, if any. It provides
// only a service main's entries read, because a provide key that nothing reads is
// refused (grammar.md S18).
func (pr printer) provide(p *Program) string {
	var layers []string
	reads := p.mainReqs()
	for _, s := range p.Services {
		if s.Provided != nil && slices.Contains(reads, s.Name) {
			layers = append(layers, providedLayer(s))
		}
	}
	if len(layers) == 0 {
		return ""
	}
	return "provide { " + strings.Join(layers, ", ") + " } in "
}

func defaultLayer(s *Service) string  { return s.Name + "Default" }
func providedLayer(s *Service) string { return s.Name + "Provided" }

// undischarged lists the names main's row keeps: what its entries need, less the
// services a provide supplies.
func (pr printer) undischarged(p *Program) []string {
	var names []string
	for _, name := range p.mainReqs() {
		if s := pr.service(name); s == nil || s.Provided == nil {
			names = append(names, name)
		}
	}
	return names
}

func (pr printer) service(name string) *Service {
	for _, s := range pr.services {
		if s.Name == name {
			return s
		}
	}
	return nil
}

// row prints a requirement row: out and the services it names, each with its surface.
func (pr printer) row(reqs []string) string {
	if len(reqs) == 0 {
		return "never"
	}
	entries := make([]string, len(reqs))
	for i, name := range reqs {
		entries[i] = outEntry
		if s := pr.service(name); s != nil {
			entries[i] = s.Name + ": " + surface(s)
		}
	}
	return "{ " + strings.Join(entries, ", ") + " }"
}

// surface is the record of functions a service declares.
func surface(s *Service) string {
	members := make([]string, len(s.Members))
	for i, m := range s.Members {
		members[i] = m.Name + ": " + paramTypes(m.Params) + " -> " + m.Result.String()
	}
	return "{ " + strings.Join(members, ", ") + " }"
}

func serviceDecl(s *Service) string {
	decl := "service " + s.Name + " : " + surface(s)
	if s.Default != nil {
		decl += " default " + defaultLayer(s)
	}
	return decl
}

// layer prints the layer that supplies s, with one body per member.
func (pr printer) layer(s *Service, name string, bodies []*Expr) string {
	members := make([]string, len(s.Members))
	for i, m := range s.Members {
		// The body sits in a record field, so a compound body is parenthesised.
		names := make([]string, len(m.Params))
		for j, p := range m.Params {
			names[j] = p.Name
		}
		params := strings.Join(names, ", ")
		if len(names) > 1 {
			params = "(" + params + ")"
		}
		members[i] = m.Name + ": " + params + " -> " + pr.operand(bodies[i])
	}
	provided := "{ " + s.Name + ": " + surface(s) + " }"
	return name + " : Effect<never, never, " + provided + ">\n" +
		name + " = ok({ " + s.Name + ": { " + strings.Join(members, ", ") + " } })\n"
}

// typeOf prints t; an effect names its requirement row, wherever it stands: as a
// result, or inside a function type or a record.
func (pr printer) typeOf(t Type) string {
	switch t.Kind {
	case KEff:
		return effectType(pr.row(t.Reqs), t)
	case KFun:
		return funType(t, pr.typeOf)
	case KRec:
		parts := make([]string, len(t.Fields))
		for i, f := range t.Fields {
			parts[i] = f.Name + ": " + pr.typeOf(f.Type)
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	}
	return t.String()
}

// paramList prints the parameter side of an arrow type.
func (pr printer) paramList(params []Param) string {
	types := make([]string, len(params))
	for i, p := range params {
		types[i] = pr.typeOf(p.Type)
	}
	if len(types) == 1 {
		return types[0]
	}
	return "(" + strings.Join(types, ", ") + ")"
}

func dataDecl(d Data) string {
	ctors := make([]string, len(d.Ctors))
	for i, c := range d.Ctors {
		ctors[i] = c.Name
		if len(c.Fields) > 0 {
			parts := make([]string, len(c.Fields))
			for j, f := range c.Fields {
				parts[j] = f.Name + ": " + f.Type.String()
			}
			ctors[i] += " { " + strings.Join(parts, ", ") + " }"
		}
	}
	return "type " + d.Name + " = | " + strings.Join(ctors, " | ")
}

// signature prints a function's type. A guarded function names its parameters, because
// the requires clause does.
func (pr printer) signature(f *Func) string {
	if f.guarded() {
		params := make([]string, len(f.Params))
		for i, p := range f.Params {
			params[i] = p.Name + ": " + pr.paramType(p)
		}
		text := "(" + strings.Join(params, ", ") + ") -> " + pr.typeOf(f.Result)
		if f.Requires != nil {
			text += " requires " + pr.expr(f.Requires)
		}
		return text
	}
	return pr.paramList(f.Params) + " -> " + pr.typeOf(f.Result)
}

// lemmaSignature prints a lemma's type: named parameters, the claim as the Proof's
// predicate, and the hypothesis.
func (pr printer) lemmaSignature(l *Func) string {
	params := make([]string, len(l.Params))
	for i, p := range l.Params {
		params[i] = p.Name + ": " + pr.typeOf(p.Type)
	}
	text := "(" + strings.Join(params, ", ") + ") -> Proof<" + pr.expr(l.Claim) + ">"
	if l.Requires != nil {
		text += " requires " + pr.expr(l.Requires)
	}
	return text
}

// paramType prints the type a signature writes for p: its refined type, else its own.
func (pr printer) paramType(p Param) string {
	if p.Refined != "" {
		return p.Refined
	}
	return pr.typeOf(p.Type)
}

// paramTypes prints the parameter side of an arrow type for parameters that are
// simple values, as a service member's are.
func paramTypes(params []Param) string { return printer{}.paramList(params) }

func (pr printer) lambda(f *Func) string {
	names := make([]string, len(f.Params))
	for i, p := range f.Params {
		names[i] = p.Name
	}
	return pr.lambdaText(names, f.Body)
}

// lambdaText prints `x -> body` or `(x, y) -> body`. A body that is itself a lambda
// is parenthesised, so its arrow is not read as part of the parameter list.
func (pr printer) lambdaText(names []string, body *Expr) string {
	params := strings.Join(names, ", ")
	if len(names) != 1 {
		params = "(" + params + ")"
	}
	text := pr.expr(body)
	if body.Tag == NLam {
		text = "(" + text + ")"
	}
	return params + " -> " + text
}

func (pr printer) mainBody(steps []*Expr) string {
	if len(steps) == 1 {
		return pr.expr(steps[0])
	}
	parts := make([]string, len(steps))
	for i, s := range steps {
		parts[i] = pr.operand(s)
	}
	return "do { " + strings.Join(parts, ", ") + " }"
}

// expr prints e with no surrounding parentheses.
func (pr printer) expr(e *Expr) string {
	text := pr.form(e)
	if e == pr.mark {
		return string(pr.open) + text + string(pr.close)
	}
	return text
}

func (pr printer) form(e *Expr) string {
	switch e.Tag {
	case NIntLit:
		return strconv.FormatInt(e.Int, 10)
	case NBoolLit:
		return strconv.FormatBool(e.Bool)
	case NStrLit:
		return quote(e.Str)
	case NVar:
		return e.Name
	case NBin:
		return pr.operand(e.Kids[0]) + " " + e.Name + " " + pr.operand(e.Kids[1])
	case NNot:
		return "not " + pr.operand(e.Kids[0])
	case NNeg:
		return "-" + pr.operand(e.Kids[0])
	case NIf:
		return "if " + pr.operand(e.Kids[0]) + " then " + pr.operand(e.Kids[1]) + " else " + pr.operand(e.Kids[2])
	case NMatchBool:
		return "match " + pr.operand(e.Kids[0]) + " { true -> " + pr.expr(e.Kids[1]) + ", false -> " + pr.expr(e.Kids[2]) + " }"
	case NRec:
		return "{ " + pr.fieldList(e) + " }"
	case NField:
		return pr.operand(e.Kids[0]) + "." + e.Name
	case NCtor:
		if len(e.Kids) == 0 {
			return e.Name
		}
		return e.Name + " { " + pr.fieldList(e) + " }"
	case NMatch:
		return pr.matchExpr(e)
	case NCall:
		return e.Name + "(" + pr.argList(e.Kids) + ")"
	case NLet:
		return "let " + e.Bind + " = " + pr.operand(e.Kids[0]) + " in " + pr.expr(e.Kids[1])
	case NOk:
		return "ok(" + pr.argList(e.Kids) + ")"
	case NFail:
		return "err(" + e.Name + " { why: " + pr.operand(e.Kids[0]) + " })"
	case NDo:
		return pr.doExpr(e)
	case NCatch:
		return pr.catchExpr(e)
	case NOut:
		return "out." + e.Name + "(" + pr.argList(e.Kids) + ")"
	case NSvc:
		return e.Name + "." + e.Bind + "(" + pr.argList(e.Kids) + ")"
	case NLam:
		return pr.lambdaText(e.Names, e.Kids[0])
	case NApply:
		return pr.operand(e.Kids[0]) + "(" + pr.argList(e.Kids[1:]) + ")"
	case NProof:
		return "proof"
	case NCapture:
		args := make([]string, 0, len(e.Kids)+1)
		for _, k := range e.Kids {
			args = append(args, pr.operand(k))
		}
		at := int(e.Int)
		args = append(args[:at], append([]string{"_"}, args[at:]...)...)
		return e.Name + "(" + strings.Join(args, ", ") + ")"
	}
	panic("gen: unknown node tag")
}

func (pr printer) matchExpr(e *Expr) string {
	arms := make([]string, len(e.Arms))
	for i, a := range e.Arms {
		pattern := a.Ctor
		if len(a.Vars) > 0 {
			parts := make([]string, len(a.Vars))
			for j, v := range a.Vars {
				parts[j] = a.Fields[j] + ": " + v
			}
			pattern += " { " + strings.Join(parts, ", ") + " }"
		}
		arms[i] = pattern + " -> " + pr.expr(a.Body)
	}
	return "match " + pr.operand(e.Kids[0]) + " { " + strings.Join(arms, ", ") + " }"
}

// catchExpr prints an Effect match: tag arms, an or-pattern of whole tags, and a rest
// arm written as a name or `_`.
func (pr printer) catchExpr(e *Expr) string {
	arms := make([]string, len(e.Arms))
	for i, a := range e.Arms {
		var pattern string
		switch {
		case a.isRest() && len(a.Vars) == 1:
			pattern = a.Vars[0]
		case a.isRest():
			pattern = "_"
		case len(a.Tags) == 1:
			pattern = a.Tags[0] + " { why: " + a.Vars[0] + " }"
		default:
			pattern = strings.Join(a.Tags, " | ")
		}
		arms[i] = pattern + " -> " + pr.expr(a.Body)
	}
	return "match " + pr.operand(e.Kids[0]) + " { " + strings.Join(arms, ", ") + " }"
}

func (pr printer) doExpr(e *Expr) string {
	parts := make([]string, len(e.Steps))
	for i, s := range e.Steps {
		parts[i] = pr.operand(s.Expr)
		if s.Bind != "" {
			parts[i] = s.Bind + " <- " + parts[i]
		}
	}
	return "do { " + strings.Join(parts, ", ") + " }"
}

func (pr printer) fieldList(e *Expr) string {
	parts := make([]string, len(e.Kids))
	for i, k := range e.Kids {
		parts[i] = e.Names[i] + ": " + pr.operand(k)
	}
	return strings.Join(parts, ", ")
}

func (pr printer) argList(kids []*Expr) string {
	parts := make([]string, len(kids))
	for i, k := range kids {
		parts[i] = pr.operand(k)
	}
	return strings.Join(parts, ", ")
}

// operand prints e where a larger expression embeds it. A compound form, a negative
// literal and a brace literal are parenthesised: the first two so no operator binds
// across them, the last because a brace after a match head would read as its arms.
func (pr printer) operand(e *Expr) string {
	switch e.Tag {
	case NIntLit:
		if e.Int < 0 {
			return "(" + pr.expr(e) + ")"
		}
	case NBin, NNot, NNeg, NIf, NMatchBool, NMatch, NLet, NDo, NCatch, NRec, NLam, NCapture:
		return "(" + pr.expr(e) + ")"
	case NCtor:
		if len(e.Kids) > 0 {
			return "(" + pr.expr(e) + ")"
		}
	}
	return pr.expr(e)
}

// quote prints a string literal with the escapes the lexer reads (P10).
func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		case '\r':
			b.WriteString(`\r`)
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
