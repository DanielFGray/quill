package gen

import (
	"sort"
	"strings"
)

// Kind names the shape of a Type.
type Kind uint8

const (
	KInt Kind = iota
	KBool
	KStr
	KUnit
	KRec
	KData
	KEff
)

// ErrTag is the one typed error the generated programs declare and raise.
const ErrTag = "Boom"

// Type is the generator's own type grammar. It has no relation to the compiler's
// types: two Types are equal when Equal says so, by structure. A function is not
// a Type, because generated functions are only called by name and are never values.
type Type struct {
	Kind Kind
	// Name is the declaration name of a Data type.
	Name string
	// Err is the error tag an Eff may fail with; "" is the empty row (never).
	Err string
	// Fields are the fields of a Rec, sorted by name.
	Fields []Field
	// Elem is the success type of an Eff.
	Elem *Type
	// Chosen marks a type that only the generator picked, for a position the language
	// leaves open: a let value, the unread field of a record a field is read from, a
	// do step whose result is bound. Nothing in the language ties such a type to a use,
	// so a program with another type there can still be well typed. Equal ignores it.
	Chosen bool
}

// Field is one named field of a record type or a constructor.
type Field struct {
	Name string
	Type Type
}

func IntT() Type  { return Type{Kind: KInt} }
func BoolT() Type { return Type{Kind: KBool} }
func StrT() Type  { return Type{Kind: KStr} }
func UnitT() Type { return Type{Kind: KUnit} }

func DataT(name string) Type { return Type{Kind: KData, Name: name} }

// EffT is Effect<{}, err, elem>. The requirement row is not part of the type: only
// the show functions require a service, and their declaration says so.
func EffT(err string, elem Type) Type { return Type{Kind: KEff, Err: err, Elem: &elem} }

// RecT builds a record type with its fields in canonical order.
func RecT(fields ...Field) Type {
	sorted := append([]Field(nil), fields...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	return Type{Kind: KRec, Fields: sorted}
}

// chosen returns t with Chosen set throughout, so every type derived from it (a field,
// an element) is chosen too.
func chosen(t Type) Type {
	t.Chosen = true
	t.Fields = append([]Field(nil), t.Fields...)
	for i := range t.Fields {
		t.Fields[i].Type = chosen(t.Fields[i].Type)
	}
	if t.Elem != nil {
		elem := chosen(*t.Elem)
		t.Elem = &elem
	}
	return t
}

// Equal is structural equality. It ignores Chosen.
func Equal(a, b Type) bool {
	if a.Kind != b.Kind || a.Name != b.Name || a.Err != b.Err || len(a.Fields) != len(b.Fields) {
		return false
	}
	for i := range a.Fields {
		if a.Fields[i].Name != b.Fields[i].Name || !Equal(a.Fields[i].Type, b.Fields[i].Type) {
			return false
		}
	}
	if (a.Elem == nil) != (b.Elem == nil) {
		return false
	}
	return a.Elem == nil || Equal(*a.Elem, *b.Elem)
}

// String prints the type in Quill syntax.
func (t Type) String() string {
	switch t.Kind {
	case KInt:
		return "int"
	case KBool:
		return "bool"
	case KStr:
		return "string"
	case KUnit:
		return "unit"
	case KData:
		return t.Name
	case KRec:
		parts := make([]string, len(t.Fields))
		for i, f := range t.Fields {
			parts[i] = f.Name + ": " + f.Type.String()
		}
		return "{ " + strings.Join(parts, ", ") + " }"
	case KEff:
		return effectType("{}", t)
	}
	panic("gen: unknown type kind")
}

// effectType prints an Eff type with the given requirement row.
func effectType(requirement string, t Type) string {
	errors := "never"
	if t.Err != "" {
		errors = "(" + t.Err + ")"
	}
	return "Effect<" + requirement + ", " + errors + ", " + t.Elem.String() + ">"
}

// isSimple reports whether t can be a parameter, a field or a binding: every kind
// except an Eff and the unit type.
func isSimple(t Type) bool { return t.Kind != KEff && t.Kind != KUnit }
