package inspect

import (
	"slices"
	"strings"

	"quill/internal/checker"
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
}

// Effect is an Effect<A, E, R> type split into its parts. Arity is the number of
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

// Field is one host function of a capability. Arity is the number of arrows in
// its type, so a field of type `string -> bytes` has arity 1.
type Field struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Arity int    `json:"arity"`
}

func bindingsOf(program *checker.Program) []Binding {
	out := make([]Binding, 0, len(program.Bindings)+1)
	for _, b := range program.Bindings {
		out = append(out, bindingOf(b))
	}
	if program.Main != nil {
		out = append(out, bindingOf(*program.Main))
	}
	return out
}

func bindingOf(b checker.Binding) Binding {
	out := Binding{Name: b.Name, Type: types.Print(b.Type), Public: b.Public, Imported: b.Imported}
	if b.Value != nil {
		span := spanOf(b.Value.Info().Span)
		out.Span = &span
	}
	out.Effect = effectOf(b.Type)
	return out
}

// effectOf peels arrows, as the checker does when it finds a binding's
// requirements, and splits the Effect it ends in.
func effectOf(t types.Type) *Effect {
	arity := 0
	for {
		f, ok := t.(types.Func)
		if !ok {
			break
		}
		t = f.Codomain()
		arity++
	}
	a, ok := t.(types.Apply)
	if !ok || a.Con.Name != "Effect" || len(a.Args) != 3 {
		return nil
	}
	return &Effect{
		Arity: arity,
		A:     types.Print(a.Args[0]),
		E:     *errorRow(a.Args[1]),
		R:     *capabilityRow(a.Args[2]),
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

func capabilityRow(t types.Type) *CapabilityRow {
	if t == nil {
		return nil
	}
	members, tail := rowMembers(t)
	out := &CapabilityRow{Capabilities: []Capability{}, Tail: tail}
	for _, m := range members {
		c := Capability{Label: m.Label, Type: types.Print(m.Type), Fields: []Field{}}
		if _, ok := m.Type.(types.RowExtend); ok {
			fields, _ := rowMembers(m.Type)
			for _, f := range fields {
				c.Fields = append(c.Fields, Field{Name: f.Label, Type: types.Print(f.Type), Arity: arity(f.Type)})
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

func arity(t types.Type) int {
	n := 0
	for {
		f, ok := t.(types.Func)
		if !ok {
			return n
		}
		t = f.Codomain()
		n++
	}
}
