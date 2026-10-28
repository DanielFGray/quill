package gen

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// outService is the declaration of the one service the programs use to print.
const outService = "service out : { putInt: int -> unit, putBool: bool -> unit, putStr: string -> unit }"

// outRow is the requirement row of an effect that prints.
const outRow = "{ out: { putInt: int -> unit, putBool: bool -> unit, putStr: string -> unit } }"

// Source prints the program as Quill source. It is the only place that turns a tree
// into text. Every compound operand is parenthesised, so the printed program does not
// depend on operator precedence: the precedence rules are not under test here.
func (p *Program) Source() string { return printer{}.program(p) }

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
type printer struct {
	mark        *Expr
	open, close rune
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
	b.WriteString("error " + ErrTag + " { why: string }\n")
	b.WriteString(outService + "\n")
	for _, d := range p.Datas {
		b.WriteString("\n" + dataDecl(d) + "\n")
	}
	for _, f := range p.Funcs {
		b.WriteString("\n" + f.Name + " : " + f.signature() + "\n")
		b.WriteString(f.Name + " = " + pr.lambda(f) + "\n")
	}
	for _, e := range p.Entries {
		b.WriteString("\n" + e.Name + " : " + e.Type.String() + "\n")
		b.WriteString(e.Name + " = " + pr.expr(e.Body) + "\n")
	}
	b.WriteString("\nmain : " + effectType(outRow, EffT("", UnitT())) + " = " + pr.mainBody(p.Main) + "\n")
	return b.String()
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

func (f *Func) signature() string {
	result := f.Result.String()
	if f.Out {
		result = effectType(outRow, f.Result)
	}
	if len(f.Params) == 1 {
		return f.Params[0].Type.String() + " -> " + result
	}
	types := make([]string, len(f.Params))
	for i, p := range f.Params {
		types[i] = p.Type.String()
	}
	return "(" + strings.Join(types, ", ") + ") -> " + result
}

func (pr printer) lambda(f *Func) string {
	names := make([]string, len(f.Params))
	for i, p := range f.Params {
		names[i] = p.Name
	}
	params := strings.Join(names, ", ")
	if len(names) > 1 {
		params = "(" + params + ")"
	}
	return params + " -> " + pr.expr(f.Body)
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
		return "match " + pr.operand(e.Kids[0]) + " { " + e.Name + " { why: " + e.Bind + " } -> " + pr.expr(e.Kids[1]) + " }"
	case NOut:
		return "out." + e.Name + "(" + pr.argList(e.Kids) + ")"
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
	case NBin, NNot, NNeg, NIf, NMatchBool, NMatch, NLet, NDo, NCatch, NRec:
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
