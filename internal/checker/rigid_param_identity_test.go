package checker

import (
	"testing"

	"quill/internal/syntax"
)

// Two modules each declare Box<a>. Rigid parameters are keyed by DeclarationID
// (module and name). Importing only MkBox still seeds the parent's typeParams, so
// instantiateConstructor freshens lib's parameter independently of the local Box.
func TestRigidParamsKeyedByDeclarationID(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
pub type Box<a> = MkBox { value: a }
`)
	app := parseModule(t, "app.quill", `
import "lib.quill"
type Box<a> = LocalBox { value: a }
nested = LocalBox { value: MkBox { value: 1 } }
other = MkBox { value: "s" }
`)
	_, diagnostics := CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
}

func TestImportedConstructorSeedsParentTypeParams(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
pub type Box<a> = MkBox { value: a }
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { MkBox }
a = MkBox { value: 1 }
b = MkBox { value: "s" }
`)
	_, diagnostics := CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
}

// Two modules each declare alias Cell<a>. Alias parameters use the same
// rigidParamName(DeclarationID, param) scheme as nominal types; the old
// rigid/alias/<bare name>/<param> path is gone.
func TestAliasRigidParamsKeyedByDeclarationID(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
pub alias Cell<a> = { value: a }
pub libCell : a -> Cell<a>
libCell = x -> { value: x }
`)
	app := parseModule(t, "app.quill", `
import "lib.quill"
alias Cell<a> = { value: a }
fromLib = libCell(1)
fromApp : Cell<string> = { value: "s" }
pair = (fromLib, fromApp)
`)
	_, diagnostics := CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
}
