package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

const opaqueLibrary = `
pub type UserId = { value: string }
pub opaque type Viewer = { id: UserId, session: string }
pub signIn : UserId -> Viewer
pub signIn = id -> Viewer { id, session: "s" }
pub sessionOf : Viewer -> string
pub sessionOf = v -> v.session
`

func checkOpaque(t *testing.T, app string) []Diagnostic {
	t.Helper()
	lib := parseModule(t, "schema.quill", opaqueLibrary)
	user := parseModule(t, "posts.quill", "import \"schema.quill\" { Viewer, UserId, signIn, sessionOf }\n"+app)
	_, diagnostics := CheckAll([]*syntax.File{lib, user})
	return diagnostics
}

func TestOpaqueTypeIsUsableWhereItIsNotBuiltOrRead(t *testing.T) {
	diagnostics := checkOpaque(t, `
keep : Viewer -> string
keep = v -> sessionOf(v)
build : UserId -> Viewer
build = id -> signIn(id)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
}

func TestOpaqueTypeRefusesUseOutsideItsModule(t *testing.T) {
	cases := map[string]string{
		"construction":    "forge : UserId -> Viewer\nforge = id -> Viewer { id, session: \"x\" }",
		"field access":    "peek : Viewer -> UserId\npeek = v -> v.id",
		"match pattern":   "peek : Viewer -> UserId\npeek = v -> match v { Viewer { id: i } -> i }",
		"constructor ref": "forge = Viewer",
	}
	for name, source := range cases {
		t.Run(name, func(t *testing.T) {
			diagnostics := checkOpaque(t, source)
			if len(diagnostics) == 0 {
				t.Fatal("want a diagnostic, got none")
			}
			if !strings.Contains(diagnostics[0].Message, "Viewer is opaque: only schema builds or reads it") {
				t.Fatalf("diagnostic = %q", diagnostics[0].Message)
			}
		})
	}
}

// A function that asks for a record with a field would otherwise read the hidden
// fields through the record view of a single-constructor type.
func TestOpaqueTypeIsNotAStructuralRecordElsewhere(t *testing.T) {
	diagnostics := checkOpaque(t, "peek : { id: UserId } -> UserId\npeek = r -> r.id\nuse : Viewer -> UserId\nuse = v -> peek(v)")
	if len(diagnostics) == 0 {
		t.Fatal("want a diagnostic, got none")
	}
}

func TestOpaqueTypeIsUsableInItsOwnModule(t *testing.T) {
	lib := parseModule(t, "schema.quill", opaqueLibrary+`
peek : Viewer -> string
peek = v -> match v { Viewer { id: i } -> i.value }
`)
	if _, diagnostics := CheckAll([]*syntax.File{lib}); len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
}

func TestOpaqueRefusesRefinedBase(t *testing.T) {
	if _, diagnostics := syntax.Parse("a.quill", "opaque type Port = int where p -> p >= 0\n"); len(diagnostics) == 0 {
		t.Fatal("want a parse diagnostic")
	}
}
