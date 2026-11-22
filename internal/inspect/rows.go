package inspect

import (
	"slices"
	"strings"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/types"
)

// Binding is one top-level binding. Effect is set when the binding's type is an
// Effect, or a function that returns one.
type Binding struct {
	Name     string  `json:"name"`
	Type     string  `json:"type"`
	Public   bool    `json:"public"`
	Imported bool    `json:"imported,omitempty"`
	Span     *Span   `json:"span,omitempty"`
	Effect   *Effect `json:"effect,omitempty"`
	// Runnable says a runner can run the binding by name: it is one of the program's
	// entries (design.md#run-entry).
	Runnable bool `json:"runnable,omitempty"`
}

// Effect is an Effect<R, E, A> type split into its parts. Arity is the number of
// arguments the binding takes before it yields the Effect.
type Effect struct {
	Arity int           `json:"arity"`
	A     string        `json:"a"`
	E     ErrorRow      `json:"e"`
	R     CapabilityRow `json:"r"`
}

// ErrorRow is the tags of an error union. A non-empty Tail names the row
// variable that makes the row open.
type ErrorRow struct {
	Tags []string `json:"tags"`
	Tail string   `json:"tail,omitempty"`
}

// CapabilityRow is a requirements row: the capabilities a program needs from
// its host. A non-empty Tail names the row variable that makes the row open.
type CapabilityRow struct {
	Capabilities []Capability `json:"capabilities"`
	Tail         string       `json:"tail,omitempty"`
}

// Capability is one labelled requirement. Type is the printed record; Fields is
// that record split into its members, and is empty when the label's type is not
// a record.
type Capability struct {
	Label  string  `json:"label"`
	Type   string  `json:"type"`
	Fields []Field `json:"fields"`
}

// Field is one host function of a capability. Type is the whole printed type.
// Params are the printed types of its arguments in order, and Result is the
// printed type after the last argument, so `string -> bytes` has Params
// ["string"] and Result "bytes". A field that is not a function has no Params.
type Field struct {
	Name   string   `json:"name"`
	Type   string   `json:"type"`
	Params []string `json:"params"`
	Result string   `json:"result"`
}

// printer prints a checked program's types with each module label named as the
// program's file names it.
type printer struct {
	modules types.ModuleNames
}

// bindingsOf lists the program's bindings. Span is the declaration's span, the
// same one the checked tree's binding node has; an imported binding has none.
func (p printer) bindingsOf(program *checker.Program, spans map[string]syntax.Span) []Binding {
	out := make([]Binding, 0, len(program.Bindings)+1)
	for _, b := range program.Bindings {
		out = append(out, p.bindingOf(b, spans))
	}
	if program.Main != nil {
		out = append(out, p.bindingOf(*program.Main, spans))
	}
	runnable := map[string]bool{}
	for _, entry := range program.Entries {
		runnable[entry.Name] = true
	}
	for i := range out {
		out[i].Runnable = runnable[out[i].Name]
	}
	return out
}

func (p printer) bindingOf(b checker.Binding, spans map[string]syntax.Span) Binding {
	out := Binding{Name: b.Name, Type: p.modules.Print(b.Type), Public: b.Public, Imported: b.Imported}
	if declared, ok := spans[b.Name]; ok {
		span := spanOf(declared)
		out.Span = &span
	}
	out.Effect = p.effectOf(b.Type)
	return out
}

// effectOfValue splits t when t itself is an Effect, with no arrow before it: the
// rows of a value that is an effect, as opposed to a function that returns one.
func (p printer) effectOfValue(t types.Type) *Effect {
	if e := p.effectOf(t); e != nil && e.Arity == 0 {
		return e
	}
	return nil
}

// effectOf peels a function's results, as the checker does when it finds a
// binding's requirements, and splits the Effect it ends in. Arity is the number
// of parameters the peeled functions declare, so a parameter list contributes
// every parameter it names.
func (p printer) effectOf(t types.Type) *Effect {
	arity := 0
	for {
		f, ok := t.(types.Func)
		if !ok {
			break
		}
		arity += len(f.Parameters())
		t = f.Result()
	}
	r, e, a, ok := types.EffectParts(t)
	if !ok {
		return nil
	}
	return &Effect{
		Arity: arity,
		A:     p.modules.Print(a),
		E:     *errorRow(e),
		R:     *p.capabilityRow(r),
	}
}

func errorRow(t types.Type) *ErrorRow {
	members, tail := rowMembers(t)
	out := &ErrorRow{Tags: []string{}, Tail: tail}
	for _, m := range members {
		out.Tags = append(out.Tags, m.Label)
	}
	return out
}

func (p printer) capabilityRow(t types.Type) *CapabilityRow {
	if t == nil {
		return nil
	}
	members, tail := rowMembers(t)
	out := &CapabilityRow{Capabilities: []Capability{}, Tail: tail}
	for _, m := range members {
		c := Capability{Label: m.Label, Type: p.modules.Print(m.Type), Fields: []Field{}}
		if _, ok := m.Type.(types.RecordType); ok {
			fields, _ := rowMembers(m.Type)
			for _, f := range fields {
				c.Fields = append(c.Fields, p.fieldOf(f.Label, f.Type))
			}
		}
		out.Capabilities = append(out.Capabilities, c)
	}
	return out
}

// rowMembers walks a row in label order. tail is the printed row variable that
// stands for the rest of an open row, and is empty for a closed one.
func rowMembers(t types.Type) (members []types.Entry, tail string) {
	for {
		switch r := t.(type) {
		case types.RecordType:
			t = r.Row()
		case types.RowExtend:
			members = append(members, types.Entry{Label: r.Label, Type: r.Value()})
			t = r.Tail()
		case types.RowCase:
			members = append(members, types.Entry{Label: r.Label, Type: r.Value()})
			t = r.Tail()
		case types.RowVar:
			return sortEntries(members), r.Name
		default:
			return sortEntries(members), ""
		}
	}
}

func sortEntries(m []types.Entry) []types.Entry {
	slices.SortStableFunc(m, func(a, b types.Entry) int { return strings.Compare(a.Label, b.Label) })
	return m
}

// fieldOf reports a field's declared parameter list, so every parameter is one
// entry and a parameter that is itself a function stays one parameter.
func (p printer) fieldOf(name string, t types.Type) Field {
	out := Field{Name: name, Type: p.modules.Print(t), Params: []string{}, Result: p.modules.Print(t)}
	if f, ok := t.(types.Func); ok {
		for _, parameter := range f.Parameters() {
			out.Params = append(out.Params, p.modules.Print(parameter))
		}
		out.Result = p.modules.Print(f.Result())
	}
	return out
}
