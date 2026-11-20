package gen

import (
	"slices"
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
	KFun
	// KProof is the type of a lemma call and of a lemma body: evidence of a claim. The
	// generator keeps the claim on the lemma, not in the type, so every Proof is equal.
	KProof
)

// Type is the generator's own type grammar. It has no relation to the compiler's
// types: two Types are equal when Equal says so, by structure. A function value has
// the type KFun: Args are its parameter types and Elem its result. A function type
// is never the success type of an effect, the type of a do step's bound name, a
// service member's result, or the type of an entry, because nothing prints it.
type Type struct {
	Kind Kind
	// Name is the declaration name of a Data type.
	Name string
	// Errs is the error row of an Eff: the tags it may fail with, sorted, no
	// repeats. An empty row is `never`.
	Errs []string
	// Reqs is the requirement row of an Eff: the names of the services (out among
	// them) the effect may use, sorted, no repeats. Empty is `{}`.
	Reqs []string
	// Fields are the fields of a Rec, sorted by name.
	Fields []Field
	// Args are the parameter types of a Fun.
	Args []Type
	// Elem is the success type of an Eff, or the result type of a Fun.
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

// ProofT is the type a lemma returns.
func ProofT() Type { return Type{Kind: KProof} }

func DataT(name string) Type { return Type{Kind: KData, Name: name} }

// FunT is the type of a function value from args to result.
func FunT(args []Type, result Type) Type {
	return Type{Kind: KFun, Args: slices.Clone(args), Elem: &result}
}

// EffT is Effect<never, err, elem>: it requires nothing. Needing adds the requirement row.
func EffT(errs []string, elem Type) Type {
	return Type{Kind: KEff, Errs: tagSet(errs...), Elem: &elem}
}

// tagSet returns the sorted, repeat-free set of tags.
// Needing returns the effect type t with the requirement row reqs.
func (t Type) Needing(reqs ...string) Type {
	t.Reqs = tagSet(reqs...)
	return t
}

func tagSet(tags ...string) []string {
	set := append([]string(nil), tags...)
	sort.Strings(set)
	return slices.Compact(set)
}

func hasTag(set []string, tag string) bool { return slices.Contains(set, tag) }

// subsetOf reports whether every tag of a is in b.
func subsetOf(a, b []string) bool {
	for _, tag := range a {
		if !hasTag(b, tag) {
			return false
		}
	}
	return true
}

func unionTags(a, b []string) []string { return tagSet(append(slices.Clone(a), b...)...) }

func minusTags(a, b []string) []string {
	var out []string
	for _, tag := range a {
		if !hasTag(b, tag) {
			out = append(out, tag)
		}
	}
	return out
}

// fits reports whether a value of type have may stand where want is required. An
// effect fits when it fails with no tag and needs no service the wanted rows lack, and
// has the same success type; every other type fits only when equal.
func fits(have, want Type) bool {
	if have.Kind == KEff && want.Kind == KEff {
		return Equal(*have.Elem, *want.Elem) && subsetOf(have.Errs, want.Errs) && subsetOf(have.Reqs, want.Reqs)
	}
	return Equal(have, want)
}

// rowsFit reports whether the effect have uses no tag and no service the effect want
// lacks, whatever either one's success type. A do step that runs have needs this
// alone, because the block discards or binds the step's own success.
func rowsFit(have, want Type) bool {
	return subsetOf(have.Errs, want.Errs) && subsetOf(have.Reqs, want.Reqs)
}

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
	t.Args = slices.Clone(t.Args)
	for i := range t.Args {
		t.Args[i] = chosen(t.Args[i])
	}
	if t.Elem != nil {
		elem := chosen(*t.Elem)
		t.Elem = &elem
	}
	return t
}

// RefinedIntT is the type a refined parameter has inside its function: int, tagged with
// the refined type. Equal tells it from int, so the generator's rules that pick a
// variable of type int never pick it; it stands only as a call argument, an operand or
// the value of an int record field (refine.go, expr.go), the points where a refined
// value flows to int (design.md#refined-types-are-nominal).
func RefinedIntT(name string) Type { return Type{Kind: KInt, Name: name} }

// Equal is structural equality. It ignores Chosen.
func Equal(a, b Type) bool {
	if a.Kind != b.Kind || a.Name != b.Name || !slices.Equal(a.Errs, b.Errs) || !slices.Equal(a.Reqs, b.Reqs) || len(a.Fields) != len(b.Fields) || len(a.Args) != len(b.Args) {
		return false
	}
	for i := range a.Args {
		if !Equal(a.Args[i], b.Args[i]) {
			return false
		}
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
		if len(t.Reqs) == 0 {
			return effectType("never", t)
		}
		return effectType("{ "+strings.Join(t.Reqs, ", ")+" }", t)
	case KFun:
		return funType(t, Type.String)
	case KProof:
		return "Proof"
	}
	panic("gen: unknown type kind")
}

// funType prints a function type, always parenthesised so it can stand as a
// parameter, a result or a field; show prints each part.
func funType(t Type, show func(Type) string) string {
	args := make([]string, len(t.Args))
	for i, a := range t.Args {
		args[i] = show(a)
	}
	params := strings.Join(args, ", ")
	if len(args) > 1 {
		params = "(" + params + ")"
	}
	return "(" + params + " -> " + show(*t.Elem) + ")"
}

// effectType prints an Eff type with the given requirement row.
func effectType(requirement string, t Type) string {
	errors := "never"
	if len(t.Errs) > 0 {
		errors = "(" + strings.Join(t.Errs, " | ") + ")"
	}
	return "Effect<" + requirement + ", " + errors + ", " + t.Elem.String() + ">"
}

// isSimple reports whether t can be the type of a value a program prints: an Eff,
// the unit type and a function are not, and so cannot be a success type, a member
// result or an entry.
func isSimple(t Type) bool {
	return t.Kind != KEff && t.Kind != KUnit && t.Kind != KFun && t.Kind != KProof
}

// isValue reports whether t can be the type of a parameter or a let-bound name: a
// simple type or a function type.
func isValue(t Type) bool { return isSimple(t) || t.Kind == KFun }

// pure reports whether a function type returns a value that is not an effect. Its
// result type is then fixed by the lambda's body alone, which is what a position the
// checker has to infer needs.
func (t Type) pure() bool { return t.Kind == KFun && t.Elem.Kind != KEff }
