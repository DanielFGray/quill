package syntax

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"

	"quill/internal/types"
)

// This file is the canonical form of a parsed module: the one text a second
// implementation of the lexer and parser is compared against. doc/syntax-dump.md
// states the form; this file builds it.
//
// A Go node is written as an object whose fields follow the Go struct's field
// order in ast.go, so a new AST field appears in the dump without a change here.
// The fields that are not syntax (inference variables, checker output, the
// source text) are skipped in canonicalSkips, and the two back-references are
// rewritten in canonicalNode.

// Member is one key and value of an Object.
type Member struct {
	Key   string
	Value any
}

// Object is a JSON object whose members keep the order they were written in.
type Object []Member

// CanonicalModule is the canonical form of one parsed module: its tokens, its
// tree and the diagnostics the lexer and parser reported. The caller supplies
// all three because the tree of a literate file is parsed from masked text and
// the loader holds it already.
func CanonicalModule(file *File, tokens []Token, diagnostics []Diagnostic) Object {
	c := &canonizer{holes: map[string]int{}}
	toks := make([]any, len(tokens))
	for i, token := range tokens {
		toks[i] = c.token(token)
	}
	diags := make([]any, len(diagnostics))
	for i, diagnostic := range diagnostics {
		diags[i] = c.diagnostic(diagnostic)
	}
	return Object{
		{"tokens", toks},
		{"tree", c.value(reflect.ValueOf(file))},
		{"diagnostics", diags},
	}
}

const inlineWidth = 160

// RenderCanonical writes a canonical value as JSON: two-space indentation, with
// an object or array kept on one line when it fits in 160 columns. The output
// ends in a newline.
func RenderCanonical(value any) []byte {
	var out bytes.Buffer
	renderCanonical(&out, value, 0)
	out.WriteByte('\n')
	return out.Bytes()
}

type canonizer struct {
	// holes numbers the inference variables the parser made for omitted types, in
	// the order the dump meets them. Their names carry a parser counter that is
	// not part of the language, so the ordinal stands in for them.
	holes map[string]int
}

// canonicalSkips are the fields left out of the dump, by "Struct.Field".
var canonicalSkips = map[string]bool{
	// The module's text is the module's file; the dump holds its tree.
	"File.Source": true,
	// The module entry beside the tree names the module, relative to the entry.
	"File.Name": true,
	// A derived implementation is also listed among the file's declarations,
	// where the dump keeps it once.
	"TypeDecl.Derives": true,
	// Inference variables: the parser creates one per node for the checker.
	"Binding.Type": true,
	// Filled by the checker after resolution.
	"Pattern.Tests": true,
}

var (
	typeOfType      = reflect.TypeFor[types.Type]()
	typeOfPredicate = reflect.TypeFor[types.PredicateExpr]()
	typeOfSpan      = reflect.TypeFor[Span]()
	typeOfPosition  = reflect.TypeFor[Position]()
	typeOfKind      = reflect.TypeFor[Kind]()
	typeOfExprInfo  = reflect.TypeFor[ExprInfo]()
)

func (c *canonizer) value(v reflect.Value) any {
	switch v.Type() {
	case typeOfType:
		if v.IsNil() {
			return nil
		}
		return c.canonicalType(v.Interface().(types.Type))
	case typeOfPredicate:
		if v.IsNil() {
			return nil
		}
		return c.predicate(v.Interface().(types.PredicateExpr))
	case typeOfSpan:
		return c.span(v.Interface().(Span))
	case typeOfPosition:
		return position(v.Interface().(Position))
	case typeOfKind:
		return kindName(Kind(v.Uint()))
	}
	switch v.Kind() {
	case reflect.Interface, reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		return c.value(v.Elem())
	case reflect.Struct:
		return c.node(v)
	case reflect.Slice:
		items := make([]any, v.Len())
		for i := range items {
			items[i] = c.value(v.Index(i))
		}
		return items
	case reflect.String:
		return v.String()
	case reflect.Bool:
		return v.Bool()
	case reflect.Int, reflect.Int64:
		return v.Int()
	case reflect.Uint8:
		return enumName(v.Type(), v.Uint())
	}
	panic(fmt.Sprintf("canonical form: no rule for %s", v.Type()))
}

// node writes a struct as an object: "node" names the Go type, and the fields
// follow in declaration order. An embedded ExprInfo contributes its span only.
func (c *canonizer) node(v reflect.Value) any {
	t := v.Type()
	object := Object{{"node", t.Name()}}
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() || canonicalSkips[t.Name()+"."+field.Name] {
			continue
		}
		if field.Type == typeOfExprInfo {
			object = append(object, Member{"span", c.span(v.Field(i).Interface().(ExprInfo).Span)})
			continue
		}
		if t.Name() == "ImplementDecl" && field.Name == "DerivedFrom" {
			// Back-reference to the type declaration; its name identifies it.
			var from any
			if declaration := v.Field(i).Interface().(*TypeDecl); declaration != nil {
				from = declaration.Name
			}
			object = append(object, Member{field.Name, from})
			continue
		}
		object = append(object, Member{field.Name, c.value(v.Field(i))})
	}
	return object
}

func (c *canonizer) token(token Token) Object {
	return Object{{"kind", kindName(token.Kind)}, {"text", token.Text}, {"span", c.span(token.Span)}}
}

func (c *canonizer) diagnostic(d Diagnostic) Object {
	object := Object{
		{"production", d.Production},
		{"message", d.Message},
		{"token", c.token(d.Token)},
	}
	if d.Related != nil {
		object = append(object, Member{"related", Object{{"message", d.Related.Message}, {"token", c.token(d.Related.Token)}}})
	} else {
		object = append(object, Member{"related", nil})
	}
	return object
}

// span and position drop the file name: a dump names each module once.
func (c *canonizer) span(s Span) Object {
	return Object{{"start", position(s.Start)}, {"end", position(s.End)}}
}

func position(p Position) Object {
	return Object{{"line", p.Line}, {"col", p.Column}, {"offset", p.Offset}}
}

func typesSpan(s types.Span) Object {
	pos := func(p types.Pos) Object { return Object{{"line", p.Line}, {"col", p.Column}, {"offset", p.Offset}} }
	return Object{{"start", pos(s.Start)}, {"end", pos(s.End)}}
}

var (
	kindNamesOnce sync.Once
	kindNames     map[Kind]string
)

// kindName is the spelling Kind.String gives, without its linear search.
func kindName(k Kind) string {
	kindNamesOnce.Do(func() {
		kindNames = map[Kind]string{EOF: EOF.String(), Invalid: Invalid.String(), LowerName: "LowerName",
			UpperName: "UpperName", IntLit: "IntLit", FloatLit: "FloatLit", StringLit: "StringLit", Discard: "_"}
		for text, kind := range vocabulary {
			kindNames[kind] = text
		}
	})
	return kindNames[k]
}

func enumName(t reflect.Type, n uint64) string {
	var names []string
	switch t.Name() {
	case "ForeignKind":
		names = []string{"Value", "Method", "Property", "Effect", "Default", "Type"}
	case "PatternKind":
		names = []string{"Constructor", "Array", "Variable", "Rest", "Literal", "Wildcard", "Or", "Tuple", "Typed"}
	case "StepKind":
		names = []string{"Effect", "Value", "Discard"}
	case "Promise":
		names = []string{"None", "Bounded", "Stacksafe"}
	case "Variance":
		names = []string{"Invariant", "Covariant", "Contravariant"}
	default:
		panic(fmt.Sprintf("canonical form: no names for enum %s", t))
	}
	return names[n]
}

// canonicalType writes a types.Type. The types package keeps its fields private,
// so each variant is written out here.
func (c *canonizer) canonicalType(t types.Type) any {
	node := func(name string, members ...Member) Object { return append(Object{{"node", name}}, members...) }
	list := func(ts []types.Type) []any {
		out := make([]any, len(ts))
		for i, t := range ts {
			out[i] = c.canonicalType(t)
		}
		return out
	}
	switch t := t.(type) {
	case types.Primitive:
		for _, p := range []types.Type{types.Int, types.String, types.Bool, types.Float, types.Unit} {
			if t == p {
				return node("Primitive", Member{"name", primitiveName(p)})
			}
		}
	case types.Var:
		return c.variable("Var", t.Name, nil)
	case types.RowVar:
		lacks := make([]any, len(t.Lacks))
		for i, label := range t.Lacks {
			lacks[i] = label
		}
		return c.variable("RowVar", t.Name, lacks)
	case types.RowEmpty:
		return node("RowEmpty")
	case types.RowExtend:
		return node("RowExtend", Member{"label", t.Label}, Member{"variance", enumName(reflect.TypeOf(t.Variance), uint64(t.Variance))},
			Member{"value", c.canonicalType(t.Value())}, Member{"tail", c.canonicalType(t.Tail())})
	case types.RowCase:
		return node("RowCase", Member{"label", t.Label}, Member{"variance", enumName(reflect.TypeOf(t.Variance), uint64(t.Variance))},
			Member{"value", c.canonicalType(t.Value())}, Member{"tail", c.canonicalType(t.Tail())})
	case types.RecordType:
		return node("RecordType", Member{"row", c.canonicalType(t.Row())})
	case types.UnionType:
		return node("UnionType", Member{"row", c.canonicalType(t.Row())})
	case types.Func:
		names := make([]any, len(t.ParameterNames()))
		for i, name := range t.ParameterNames() {
			names[i] = name
		}
		var precondition any
		if p := t.Precondition(); p != nil {
			params := make([]any, len(p.Params))
			for i, name := range p.Params {
				params[i] = name
			}
			precondition = Object{{"params", params}, {"predicate", c.predicate(p.Predicate)}}
		}
		return node("Func", Member{"params", list(t.Parameters())}, Member{"names", names},
			Member{"result", c.canonicalType(t.Result())}, Member{"precondition", precondition})
	case types.Apply:
		return node("Apply", Member{"con", c.value(reflect.ValueOf(t.Con))}, Member{"args", list(t.Args)})
	case types.Slotted:
		members := make([]any, t.Len())
		for i := range members {
			switch q := t.At(i).(type) {
			case types.Named:
				members[i] = Object{{"kind", "Named"}, {"name", q.Name}, {"module", q.Module}}
			case types.Where:
				members[i] = Object{{"kind", "Where"}, {"binder", q.Binder}, {"predicate", c.predicate(q.Predicate)}}
			case types.QVar:
				members[i] = Object{{"kind", "QVar"}, {"id", int(q)}}
			}
		}
		return node("Slotted", Member{"members", members}, Member{"base", c.canonicalType(t.Shape())})
	case types.ApplyVar:
		return node("ApplyVar", Member{"head", c.variable("Var", t.Head.Name, nil)}, Member{"args", list(t.Args)})
	}
	panic(fmt.Sprintf("canonical form: no rule for type %T", t))
}

// variable writes a type variable. The parser names a hole for an omitted type
// "<file>/term/<n>" and a written variable "<file>/annotation/<scope>/<name>";
// the dump keeps the written name and numbers each hole by first appearance.
func (c *canonizer) variable(node, name string, lacks []any) Object {
	if strings.Contains(name, "/term/") {
		index, seen := c.holes[name]
		if !seen {
			index = len(c.holes)
			c.holes[name] = index
		}
		return Object{{"node", "Hole"}, {"index", index}, {"row", node == "RowVar"}, {"lacks", orEmpty(lacks)}}
	}
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	object := Object{{"node", node}, {"name", name}}
	if node == "RowVar" {
		object = append(object, Member{"lacks", orEmpty(lacks)})
	}
	return object
}

func orEmpty(items []any) []any {
	if items == nil {
		return []any{}
	}
	return items
}

// predicate writes a precondition predicate. ArgTypes, Constraint and Dictionary
// are filled by the checker, so the dump leaves them out.
func (c *canonizer) predicate(p types.PredicateExpr) any {
	node := func(name string, at types.Span, members ...Member) Object {
		return append(append(Object{{"node", name}}, members...), Member{"at", typesSpan(at)})
	}
	list := func(ps []types.PredicateExpr) []any {
		out := make([]any, len(ps))
		for i, p := range ps {
			out[i] = c.predicate(p)
		}
		return out
	}
	switch p := p.(type) {
	case types.PredName:
		return node("PredName", p.At, Member{"name", p.Name}, Member{"id", p.ID})
	case types.PredInt:
		return node("PredInt", p.At, Member{"text", p.Text})
	case types.PredString:
		return node("PredString", p.At, Member{"text", p.Text})
	case types.PredFloat:
		return node("PredFloat", p.At, Member{"text", p.Text})
	case types.PredBool:
		return node("PredBool", p.At, Member{"value", p.Value})
	case types.PredUnit:
		return node("PredUnit", p.At)
	case types.PredRecord:
		fields := make([]any, len(p.Fields))
		for i, f := range p.Fields {
			fields[i] = Object{{"name", f.Name}, {"value", c.predicate(f.Value)}}
		}
		return node("PredRecord", p.At, Member{"constructor", p.Constructor}, Member{"fields", fields})
	case types.PredArray:
		return node("PredArray", p.At, Member{"elements", list(p.Elements)})
	case types.PredUnary:
		return node("PredUnary", p.At, Member{"op", p.Op}, Member{"operand", c.predicate(p.Operand)})
	case types.PredBinary:
		return node("PredBinary", p.At, Member{"op", p.Op}, Member{"left", c.predicate(p.Left)}, Member{"right", c.predicate(p.Right)})
	case types.PredSelect:
		return node("PredSelect", p.At, Member{"value", c.predicate(p.Value)}, Member{"field", p.Field})
	case types.PredCall:
		return node("PredCall", p.At, Member{"function", c.predicate(p.Function)}, Member{"arguments", list(p.Arguments)})
	case types.PredImplies:
		return node("PredImplies", p.At, Member{"left", c.predicate(p.Left)}, Member{"right", c.predicate(p.Right)})
	}
	panic(fmt.Sprintf("canonical form: no rule for predicate %T", p))
}

func renderCanonical(out *bytes.Buffer, value any, depth int) {
	var flat strings.Builder
	if writeFlat(&flat, value) {
		out.WriteString(flat.String())
		return
	}
	indent := strings.Repeat("  ", depth+1)
	closing := strings.Repeat("  ", depth)
	switch v := value.(type) {
	case Object:
		out.WriteString("{\n")
		for i, m := range v {
			out.WriteString(indent + jsonString(m.Key) + ": ")
			renderCanonical(out, m.Value, depth+1)
			if i < len(v)-1 {
				out.WriteByte(',')
			}
			out.WriteByte('\n')
		}
		out.WriteString(closing + "}")
	case []any:
		out.WriteString("[\n")
		for i, item := range v {
			out.WriteString(indent)
			renderCanonical(out, item, depth+1)
			if i < len(v)-1 {
				out.WriteByte(',')
			}
			out.WriteByte('\n')
		}
		out.WriteString(closing + "]")
	}
}

// writeFlat writes a value on one line and reports whether it fit in
// inlineWidth columns. A container that does not fit stops at the first
// child that does not fit.
func writeFlat(out *strings.Builder, value any) bool {
	switch v := value.(type) {
	case nil:
		out.WriteString("null")
	case string:
		out.WriteString(jsonString(v))
	case bool:
		fmt.Fprint(out, v)
	case int:
		fmt.Fprint(out, v)
	case int64:
		fmt.Fprint(out, v)
	case Object:
		out.WriteByte('{')
		for i, m := range v {
			if i > 0 {
				out.WriteString(", ")
			}
			out.WriteString(jsonString(m.Key) + ": ")
			if !writeFlat(out, m.Value) {
				return false
			}
		}
		out.WriteByte('}')
	case []any:
		out.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				out.WriteString(", ")
			}
			if !writeFlat(out, item) {
				return false
			}
		}
		out.WriteByte(']')
	default:
		panic(fmt.Sprintf("canonical form: cannot render %T", value))
	}
	return out.Len() <= inlineWidth || isScalar(value)
}

func isScalar(value any) bool {
	switch value.(type) {
	case Object, []any:
		return false
	}
	return true
}

// jsonString quotes s as a JSON string. Text that is not valid UTF-8 becomes
// U+FFFD, which is what encoding/json does.
func jsonString(s string) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	_ = encoder.Encode(s)
	return strings.TrimSuffix(out.String(), "\n")
}

func primitiveName(p types.Type) string {
	switch p {
	case types.Int:
		return "int"
	case types.String:
		return "string"
	case types.Bool:
		return "bool"
	case types.Float:
		return "float"
	}
	return "unit"
}
