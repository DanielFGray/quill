package emit

import (
	"strings"
	"testing"

	"quill/internal/types"
)

// outline is the visitor the walk is pinned with. It prints the structure a derived
// body is written from, so each golden string fixes the order and the nesting the walk
// gives, without an encoder to read.
type outline struct{}

func (outline) Primitive(t types.Type) string { return types.Print(t) }

func (outline) Record(fields []Field[string]) string { return "{" + joinFields(fields) + "}" }

func (outline) Union(constructors []Constructor[string]) string {
	parts := make([]string, len(constructors))
	for i, constructor := range constructors {
		parts[i] = constructor.Name + "{" + joinFields(constructor.Fields) + "}"
	}
	return strings.Join(parts, " | ")
}

func (outline) Array(element string) string { return "[" + element + "]" }

func (outline) Option(element string) string { return "option<" + element + ">" }

func (outline) Refinement(t types.Type, base string) string {
	if refined, _, ok := types.NamedOuter(t); ok {
		return "refined " + refined.Name + "(" + base + ")"
	}
	return "inline(" + base + ")"
}

func (outline) Named(t types.Type) string { return "named " + types.Print(t) }

func joinFields(fields []Field[string]) string {
	parts := make([]string, len(fields))
	for i, field := range fields {
		parts[i] = field.Name + ": " + field.Value
	}
	return strings.Join(parts, ", ")
}

// preludeOption is the Option constructor as a checked type carries it: the prelude's
// declaration identity, with its parameter.
func preludeOption(element types.Type) types.Type {
	con := types.Con{Module: types.PreludeModule, Name: "Option", Params: []types.Param{{Name: "a"}}}
	return types.Apply{Con: con, Args: []types.Type{element}}
}

func TestWalkOutlinesEachShape(t *testing.T) {
	inner := types.Apply{Con: types.NewCon("Inner")}
	circle := types.Record(types.Member("radius", types.Float, types.RowEmpty{}))
	cases := []struct {
		name string
		typ  types.Type
		want string
	}{
		{"primitive", types.Int, "int"},
		{"record keeps field order", types.Record(types.Member("x", types.Int, types.Member("tags", types.ArrayOf(types.String), types.RowEmpty{}))),
			"{x: int, tags: [string]}"},
		{"union keeps constructor order, and a bare constructor has no payload",
			types.Case("Circle", circle, types.Case("Empty", types.Record(types.RowEmpty{}), types.RowEmpty{})),
			"Circle{radius: float} | Empty{}"},
		{"option", preludeOption(types.Int), "option<int>"},
		{"option of an array", preludeOption(types.ArrayOf(types.Bool)), "option<[bool]>"},
		{"named type is a reference", types.ArrayOf(inner), "[named Inner]"},
		{"inline refinement", types.InlineWhere(types.Int, "p", types.PredBool{Value: true}), "inline(int)"},
		{"named refinement", types.Refine(types.Int, "Port", ""), "refined Port(int)"},
		{"record nests a union", types.Record(types.Member("shape", types.Case("On", types.Record(types.RowEmpty{}), types.RowEmpty{}), types.RowEmpty{})),
			"{shape: On{}}"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Walk[string](c.typ, outline{}); got != c.want {
				t.Fatalf("outline = %q, want %q", got, c.want)
			}
		})
	}
}

// The walk does not unfold a declared type, so a recursive declaration is finite: its
// field is a reference to the type itself.
func TestWalkDoesNotUnfoldAReferencedType(t *testing.T) {
	self := types.Apply{Con: types.NewCon("List")}
	got := Walk[string](types.Record(types.Member("tail", preludeOption(self), types.RowEmpty{})), outline{})
	if want := "{tail: option<named List>}"; got != want {
		t.Fatalf("outline = %q, want %q", got, want)
	}
}

// A type the checker never lets a derived protocol reach is a defect, so the walk panics
// with a message that names the type, instead of writing a body for it.
func TestWalkPanicsOnAShapeNoDerivedProtocolWrites(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("walk accepted a function")
		}
	}()
	Walk[string](types.Function([]types.Type{types.Int}, types.Int), outline{})
}
