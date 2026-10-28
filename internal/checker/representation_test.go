package checker

import (
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// A type's representation is decided once for the whole declaration, so a module that
// imports one nullary constructor of a mixed type still sees the tagged object.
func TestConstructorNodesCarryTheirTypesRepresentation(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
pub type Color = Red | Green
pub type Maybe = Nothing | Just { value: int }
pub error Clash { why: string, code: int }
pub type Pairing = Pair { second: int, first: int }
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { Red, Nothing, Just, Clash, Pair }
red = Red
nothing = Nothing
just = Just { value: 1 }
clash = Clash { code: 2, why: "w" }
pair = Pair { first: 1, second: 2 }
type Tone = Dim | Lit
pick : Tone -> int
pick = c -> match c { Dim -> 0, Lit -> 1 }
`)
	programs, diags := CheckAll([]*syntax.File{lib, app})
	if len(diags) != 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	values := map[string]Expr{}
	for _, b := range programs["app.quill"].Bindings {
		values[b.Name] = b.Value
	}
	want := map[string]types.Representation{"red": types.StringLiteral, "nothing": types.TaggedObject}
	for name, repr := range want {
		if got := values[name].(*Name).Representation; got != repr {
			t.Errorf("%s: representation %v, want %v", name, got, repr)
		}
	}
	for name, repr := range map[string]types.Representation{"just": types.TaggedObject, "clash": types.TaggedObject, "pair": types.PlainObject} {
		if got := values[name].(*Construct).Representation; got != repr {
			t.Errorf("%s: representation %v, want %v", name, got, repr)
		}
	}
	for name, order := range map[string][]string{"clash": {"why", "code"}, "pair": {"second", "first"}} {
		var got []string
		for _, f := range values[name].(*Construct).Fields {
			got = append(got, f.Label)
		}
		if len(got) != len(order) || got[0] != order[0] || got[1] != order[1] {
			t.Errorf("%s: fields %v, want declaration order %v", name, got, order)
		}
	}
	pick := values["pick"].(*Lambda).Body.(*Match)
	if got := pick.Arms[0].ElementRepresentation[&pick.Arms[0].Pattern]; got != types.StringLiteral {
		t.Errorf("match on Tone: representation %v, want types.StringLiteral", got)
	}
}

func TestRecordTypeImportBringsItsTypeAndConstructor(t *testing.T) {
	lib := parseModule(t, "record-lib.quill", "pub type V4<a> = { x: a }")
	app := parseModule(t, "record-app.quill", `
import "record-lib.quill" { V4 }
point : V4<float>
point = V4 { x: 1.0 }
read = point.x
`)
	programs, diagnostics := CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	bindings := map[string]Expr{}
	for _, binding := range programs["record-app.quill"].Bindings {
		bindings[binding.Name] = binding.Value
	}
	if got := bindings["point"].(*Construct).Representation; got != types.PlainObject {
		t.Fatalf("imported V4 representation = %v, want types.PlainObject", got)
	}
}
