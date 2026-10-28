package gen

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// This file is the generator's side of oracle O4. It declares types that derive
// Decode and Encode, builds values of them, and writes the JSON each value must
// encode to. The expected JSON comes from the rules in design.md (derived and
// automatic protocols) applied to this file's own type model; it reads nothing from
// internal/emit, so a wrong encoding in the emitter cannot also be the expectation.
//
// The rules, as the generator applies them:
//   - A record is an object with one key per field.
//   - A union is an object with `_tag` beside its payload fields.
//   - A type with one constructor is a plain object with no `_tag` (design.md,
//     "A type with one constructor ... emits as a plain object with no _tag").
//   - A union of several constructors that all have no fields is the constructor name
//     as a string. The derive entry is silent on this case; the emitter does it, and
//     the expectation records it as a rule so a change in it is seen.
//   - An Option field is no key for None, and the inner value's encoding for Some.
//   - An array is an array of its elements' encodings.
//
// Option appears only as a field, never as an array element or nested in another
// Option, because the rules say what a missing key means and nothing about a hole.

// WKind names the shape of a wire type.
type WKind uint8

const (
	WInt WKind = iota
	WStr
	WBool
	WFloat
	WArray
	WOption
	WRecord
	WNamed
)

// WType is a type a derived declaration writes in a field.
type WType struct {
	Kind WKind
	// Name is the declaration a WNamed refers to.
	Name string
	// Elem is the element of an array or the payload of an option.
	Elem *WType
	// Fields are the fields of an inline record.
	Fields []WField
}

// WField is a named field.
type WField struct {
	Name string
	Type WType
}

// WDecl is a declaration with `derive (Decode, Encode)`: a record when Record is
// set, else a union of Ctors.
type WDecl struct {
	Name   string
	Record []WField
	Ctors  []WCtor
}

// WCtor is one constructor of a union.
type WCtor struct {
	Name   string
	Fields []WField
}

// enumeration reports whether every constructor of the union has no field.
func (d WDecl) enumeration() bool {
	for _, c := range d.Ctors {
		if len(c.Fields) > 0 {
			return false
		}
	}
	return d.Record == nil
}

// WValue is a value of a wire type. Which fields it uses follows the type.
type WValue struct {
	Int   int64
	Str   string
	Bool  bool
	Float float64
	// Some is whether an option holds a payload, which is Elems[0].
	Some bool
	// Ctor is the constructor of a union value.
	Ctor string
	// Vals are the field values of a record or constructor, in declaration order.
	Vals []WValue
	// Elems are an array's elements, or an option's payload.
	Elems []WValue
}

// WMutation is expected JSON with one edit, and the path Decode must name when it
// rejects it.
type WMutation struct {
	Kind string `json:"kind"`
	JSON string `json:"json"`
	Path string `json:"path"`
}

// WSample is one value of a declaration, with the JSON it must encode to and the
// edited JSON Decode must reject.
type WSample struct {
	Decl      int
	Value     WValue
	Expected  string
	Mutations []WMutation
}

// Wire is the set of derived declarations and the samples O4 checks.
type Wire struct {
	Decls   []WDecl
	Samples []WSample
}

func (w *Wire) decl(name string) *WDecl {
	for i := range w.Decls {
		if w.Decls[i].Name == name {
			return &w.Decls[i]
		}
	}
	panic("gen: no wire declaration " + name)
}

// wire declares the derived types and builds the samples. It runs after the rest of
// the program, so a short input leaves the earlier choices as they were.
func (g *generator) wire() {
	w := &Wire{}
	for i := g.src.Pick(3) + 1; i > 0; i-- {
		w.Decls = append(w.Decls, WDecl{Name: fmt.Sprintf("W%d", len(w.Decls))})
	}
	// Every name is declared before any body is written, so a field can name a later
	// type and two types can refer to each other.
	for i := range w.Decls {
		w.Decls[i] = g.wireDecl(w, w.Decls[i].Name)
	}
	for i, d := range w.Decls {
		for n := g.src.Pick(2) + 1; n > 0; n-- {
			v := g.wireNamedValue(w, d.Name, 3)
			s := WSample{Decl: i, Value: v}
			expected, sites := w.encode(WType{Kind: WNamed, Name: d.Name}, v, nil)
			s.Expected = marshal(expected)
			s.Mutations = g.wireMutations(expected, sites)
			w.Samples = append(w.Samples, s)
		}
	}
	g.p.Wire = w
	g.fire("wire")
}

func (g *generator) wireDecl(w *Wire, name string) WDecl {
	d := WDecl{Name: name}
	if g.src.Pick(2) == 0 {
		g.fire("wire.record")
		d.Record = g.wireFields(w, d.Name, 2, false, false)
		return d
	}
	g.fire("wire.union")
	// The first constructor is a base: no field of the declaring type except under
	// an array or option, so a value of the type is finite.
	for i := g.src.Pick(3) + 1; i > 0; i-- {
		c := WCtor{Name: fmt.Sprintf("%sC%d", d.Name, len(d.Ctors))}
		if g.src.Pick(4) != 0 {
			c.Fields = g.wireFields(w, d.Name, 2, len(d.Ctors) > 0, false)
		}
		d.Ctors = append(d.Ctors, c)
	}
	return d
}

// wireFieldNames include words a printer or an emitter could mistake for syntax.
// `constructor` is a member every object inherits, which derived Decode must not read
// as a value. Successive fields of one record take successive names,
// so no record repeats one.
var wireFieldNames = []string{"a", "type", "items", "fn", "label", "value", "next", "constructor"}

// wireFields makes one to three fields. direct says a field may hold the declaring
// type itself; guarded says the fields sit under an array or option.
func (g *generator) wireFields(w *Wire, self string, depth int, direct, guarded bool) []WField {
	var fields []WField
	start := g.src.Pick(len(wireFieldNames))
	for i := g.src.Pick(3) + 1; i > 0; i-- {
		fields = append(fields, WField{Name: wireFieldNames[(start+len(fields))%len(wireFieldNames)], Type: g.wireType(w, self, depth, direct, guarded, true)})
	}
	return fields
}

// wireType picks a field type. optionOK is false in an array element and inside an
// option. A field names an earlier type directly, since a value then needs only values
// of earlier types. It names itself only where direct is set, and a later type only
// where guarded is set: under an array or option a value can end the recursion with an
// empty array or a None.
func (g *generator) wireType(w *Wire, self string, depth int, direct, guarded, optionOK bool) WType {
	type option func() WType
	options := []option{
		func() WType { return WType{Kind: WInt} },
		func() WType { return WType{Kind: WStr} },
		func() WType { return WType{Kind: WBool} },
		func() WType { return WType{Kind: WFloat} },
	}
	if depth > 0 {
		options = append(options,
			func() WType {
				g.fire("wire.array")
				elem := g.wireType(w, self, depth-1, true, true, false)
				return WType{Kind: WArray, Elem: &elem}
			},
			func() WType {
				g.fire("wire.inline")
				return WType{Kind: WRecord, Fields: g.wireFields(w, self, depth-1, direct, guarded)}
			})
		if optionOK {
			options = append(options, func() WType {
				g.fire("wire.option")
				elem := g.wireType(w, self, depth-1, true, true, false)
				return WType{Kind: WOption, Elem: &elem}
			})
		}
	}
	for _, d := range w.Decls {
		if d.Name == self || !guarded && !wireBefore(w, d.Name, self) {
			continue
		}
		options = append(options, func() WType { g.fire("wire.named"); return WType{Kind: WNamed, Name: d.Name} })
	}
	if direct {
		options = append(options, func() WType { g.fire("wire.self"); return WType{Kind: WNamed, Name: self} })
	}
	return options[g.src.Pick(len(options))]()
}

// wireNamedValue builds a value of the declaration name. At depth 0 an array is empty,
// an option is None, and a union takes a constructor that holds no value of its own
// type, so the value is finite.
func (g *generator) wireNamedValue(w *Wire, name string, depth int) WValue {
	d := w.decl(name)
	if d.Record != nil {
		return WValue{Vals: g.wireFieldValues(w, d.Record, depth)}
	}
	ctors := d.Ctors
	if depth <= 0 {
		ctors = ctors[:1]
	}
	c := ctors[g.src.Pick(len(ctors))]
	return WValue{Ctor: c.Name, Vals: g.wireFieldValues(w, c.Fields, depth)}
}

func (g *generator) wireFieldValues(w *Wire, fields []WField, depth int) []WValue {
	vals := make([]WValue, len(fields))
	for i, f := range fields {
		vals[i] = g.wireValue(w, f.Type, depth-1)
	}
	return vals
}

func (g *generator) wireValue(w *Wire, t WType, depth int) WValue {
	switch t.Kind {
	case WInt:
		return WValue{Int: int64(g.src.Pick(21)) - 10}
	case WStr:
		return WValue{Str: g.text()}
	case WBool:
		return WValue{Bool: g.src.Pick(2) == 1}
	case WFloat:
		// Half-integers print and encode the same in every number format.
		return WValue{Float: float64(g.src.Pick(11)-5) + 0.5}
	case WArray:
		n := 0
		if depth > 0 {
			n = g.src.Pick(3)
		}
		v := WValue{}
		for ; n > 0; n-- {
			v.Elems = append(v.Elems, g.wireValue(w, *t.Elem, depth-1))
		}
		return v
	case WOption:
		if depth <= 0 || g.src.Pick(3) == 0 {
			return WValue{}
		}
		return WValue{Some: true, Elems: []WValue{g.wireValue(w, *t.Elem, depth-1)}}
	case WRecord:
		return WValue{Vals: g.wireFieldValues(w, t.Fields, depth)}
	}
	return g.wireNamedValue(w, t.Name, depth)
}

// wireSite is a place in the expected JSON where an edit makes Decode fail.
type wireSite struct {
	kind string
	path []any
}

// encode writes the JSON value v of type t must have, and lists the places the JSON can
// be edited at. An option that is None yields nil with ok false from the caller's
// view: the caller leaves the key out.
func (w *Wire) encode(t WType, v WValue, path []any) (any, []wireSite) {
	var sites []wireSite
	leaf := func(kind string, x any) (any, []wireSite) {
		return x, []wireSite{{kind, path}}
	}
	switch t.Kind {
	case WInt:
		return leaf("wrong-type", v.Int)
	case WStr:
		return leaf("wrong-type", v.Str)
	case WBool:
		return leaf("wrong-type", v.Bool)
	case WFloat:
		return leaf("wrong-type", v.Float)
	case WArray:
		out := []any{}
		for i, e := range v.Elems {
			j, s := w.encode(*t.Elem, e, appendPath(path, i))
			out = append(out, j)
			sites = append(sites, s...)
		}
		return out, sites
	case WOption:
		// The caller dropped the key for None; for Some the payload is the value.
		return w.encode(*t.Elem, v.Elems[0], path)
	case WRecord:
		return w.object(t.Fields, v.Vals, nil, path)
	}
	d := w.decl(t.Name)
	if d.Record != nil {
		return w.object(d.Record, v.Vals, nil, path)
	}
	if d.enumeration() && len(d.Ctors) > 1 {
		return leaf("wrong-tag", v.Ctor)
	}
	var ctor WCtor
	for _, c := range d.Ctors {
		if c.Name == v.Ctor {
			ctor = c
		}
	}
	if len(d.Ctors) == 1 {
		return w.object(ctor.Fields, v.Vals, nil, path)
	}
	obj, s := w.object(ctor.Fields, v.Vals, map[string]any{"_tag": v.Ctor}, path)
	return obj, append(s, wireSite{"wrong-tag", path})
}

// object encodes fields into a map, leaving out the key of an option that is None. A
// field that is present and not an option can be removed to make Decode fail.
func (w *Wire) object(fields []WField, vals []WValue, into map[string]any, path []any) (any, []wireSite) {
	if into == nil {
		into = map[string]any{}
	}
	var sites []wireSite
	for i, f := range fields {
		if f.Type.Kind == WOption && !vals[i].Some {
			continue
		}
		here := appendPath(path, f.Name)
		j, s := w.encode(f.Type, vals[i], here)
		into[f.Name] = j
		sites = append(sites, s...)
		if f.Type.Kind != WOption {
			sites = append(sites, wireSite{"missing-field", here})
		}
	}
	return into, sites
}

func appendPath(path []any, step any) []any {
	return append(append([]any(nil), path...), step)
}

// wireMutations edits the expected JSON at up to three of its sites.
func (g *generator) wireMutations(expected any, sites []wireSite) []WMutation {
	out := []WMutation{}
	for n := 0; n < 3 && len(sites) > 0; n++ {
		site := sites[g.src.Pick(len(sites))]
		edited, ok := edit(clone(expected), site)
		if !ok {
			continue
		}
		out = append(out, WMutation{Kind: site.kind, JSON: marshal(edited), Path: dollarPath(site.path)})
		g.fire("wire.mutation")
	}
	return out
}

// edit applies the site's edit to the JSON tree and returns the new tree.
func edit(root any, s wireSite) (any, bool) {
	if len(s.path) == 0 {
		return replacement(root, s.kind)
	}
	parent := root
	for _, step := range s.path[:len(s.path)-1] {
		parent = child(parent, step)
	}
	last := s.path[len(s.path)-1]
	switch p := parent.(type) {
	case map[string]any:
		key := last.(string)
		if s.kind == "missing-field" {
			delete(p, key)
			return root, true
		}
		r, ok := replacement(p[key], s.kind)
		p[key] = r
		return root, ok
	case []any:
		r, ok := replacement(p[last.(int)], s.kind)
		p[last.(int)] = r
		return root, ok
	}
	return root, false
}

func child(parent any, step any) any {
	if m, ok := parent.(map[string]any); ok {
		return m[step.(string)]
	}
	return parent.([]any)[step.(int)]
}

// replacement is the value that breaks a leaf or a union's tag: another JSON type, or
// a tag no constructor has.
func replacement(old any, kind string) (any, bool) {
	switch {
	case kind == "wrong-tag":
		if m, ok := old.(map[string]any); ok {
			m["_tag"] = "Nope"
			return m, true
		}
		return "Nope", true
	case kind != "wrong-type":
		return old, false
	}
	switch old.(type) {
	case string:
		return int64(7), true
	}
	return "x", true
}

// dollarPath writes a path the way a decode failure names it: `$.a.b[0]`.
func dollarPath(path []any) string {
	var b strings.Builder
	b.WriteString("$")
	for _, step := range path {
		if i, ok := step.(int); ok {
			b.WriteString("[" + strconv.Itoa(i) + "]")
		} else {
			b.WriteString("." + step.(string))
		}
	}
	return b.String()
}

func marshal(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic("gen: " + err.Error())
	}
	return string(b)
}

// clone copies a JSON tree through its text, which is the form it is stored in.
func clone(v any) any {
	var out any
	if err := json.Unmarshal([]byte(marshal(v)), &out); err != nil {
		panic("gen: " + err.Error())
	}
	return out
}

// Printing: declarations, the sample values, and the functions O4 calls.

// source prints the wire declarations, samples and the functions that encode and
// decode them. Every function is pub so a test can call it from JavaScript.
func (w *Wire) source() string {
	var b strings.Builder
	for _, d := range w.Decls {
		b.WriteString("\n" + w.declText(d) + " derive (Decode, Encode)\n")
	}
	decoded := map[int]bool{}
	for i, s := range w.Samples {
		name := w.Decls[s.Decl].Name
		fmt.Fprintf(&b, "\npub ws%d : %s\nws%d = %s\n", i, name, i, w.value(WType{Kind: WNamed, Name: name}, s.Value))
		fmt.Fprintf(&b, "pub wenc%d : unit -> Unknown\nwenc%d = u -> Encode.encode(ws%d)\n", i, i, i)
		fmt.Fprintf(&b, "pub wsame%d : Unknown -> bool\nwsame%d = u -> match Decode.decode(u) { Ok { value } -> value == ws%d, Err { cause } -> false }\n", i, i, i)
		if !decoded[s.Decl] {
			decoded[s.Decl] = true
			fmt.Fprintf(&b, "pub wdec%d : Unknown -> Result<DecodeError, %s>\nwdec%d = u -> Decode.decode(u)\n", s.Decl, name, s.Decl)
		}
	}
	return b.String()
}

func (w *Wire) declText(d WDecl) string {
	if d.Record != nil {
		return "type " + d.Name + " = " + fieldTypes(d.Record)
	}
	ctors := make([]string, len(d.Ctors))
	for i, c := range d.Ctors {
		ctors[i] = c.Name
		if len(c.Fields) > 0 {
			ctors[i] += " " + fieldTypes(c.Fields)
		}
	}
	return "type " + d.Name + " = | " + strings.Join(ctors, " | ")
}

func fieldTypes(fields []WField) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = f.Name + ": " + f.Type.String()
	}
	return "{ " + strings.Join(parts, ", ") + " }"
}

func (t WType) String() string {
	switch t.Kind {
	case WInt:
		return "int"
	case WStr:
		return "string"
	case WBool:
		return "bool"
	case WFloat:
		return "float"
	case WArray:
		return "Array<" + t.Elem.String() + ">"
	case WOption:
		return "Option<" + t.Elem.String() + ">"
	case WRecord:
		return fieldTypes(t.Fields)
	}
	return t.Name
}

// value prints v, a value of t, as a Quill expression.
func (w *Wire) value(t WType, v WValue) string {
	switch t.Kind {
	case WInt:
		return negative(strconv.FormatInt(v.Int, 10))
	case WStr:
		return quote(v.Str)
	case WBool:
		return strconv.FormatBool(v.Bool)
	case WFloat:
		return negative(strconv.FormatFloat(v.Float, 'f', 1, 64))
	case WArray:
		parts := make([]string, len(v.Elems))
		for i, e := range v.Elems {
			parts[i] = w.value(*t.Elem, e)
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case WOption:
		if !v.Some {
			return "None"
		}
		return "Some { value: " + w.value(*t.Elem, v.Elems[0]) + " }"
	case WRecord:
		return w.fieldValues("", t.Fields, v.Vals)
	}
	d := w.decl(t.Name)
	if d.Record != nil {
		return w.fieldValues(d.Name+" ", d.Record, v.Vals)
	}
	for _, c := range d.Ctors {
		if c.Name == v.Ctor {
			if len(c.Fields) == 0 {
				return c.Name
			}
			return w.fieldValues(c.Name+" ", c.Fields, v.Vals)
		}
	}
	panic("gen: no constructor " + v.Ctor)
}

func (w *Wire) fieldValues(head string, fields []WField, vals []WValue) string {
	parts := make([]string, len(fields))
	for i, f := range fields {
		parts[i] = f.Name + ": " + w.value(f.Type, vals[i])
	}
	return head + "{ " + strings.Join(parts, ", ") + " }"
}

// negative parenthesises a negative number so no operator binds across it.
func negative(s string) string {
	if strings.HasPrefix(s, "-") {
		return "(" + s + ")"
	}
	return s
}

// wireBefore reports whether the declaration named a comes before the one named b.
func wireBefore(w *Wire, a, b string) bool {
	for _, d := range w.Decls {
		if d.Name == a {
			return d.Name != b
		}
		if d.Name == b {
			return false
		}
	}
	return false
}
