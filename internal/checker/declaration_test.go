package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

func TestConstructorDeclarationsAcrossModules(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
pub alias Wrapped<a> = Pair<a>
pub pair : Pair<int> = Pair { value: 1 }
pub type Pair<a> = { value: a }
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { Wrapped, pair }
pub copy : Wrapped<int> = pair
pub type Pair<a> = { value: a }
pub local : Pair<int> = Pair { value: 2 }
`)
	programs, diagnostics := CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	var imported, local types.Type
	for _, binding := range programs["app.quill"].Bindings {
		switch binding.Name {
		case "copy":
			imported = binding.Type
		case "local":
			local = binding.Type
		}
	}
	for name, value := range map[string]types.Type{"lib.quill": imported, "app.quill": local} {
		application, ok := value.(types.Apply)
		if !ok || application.Con.Module != name || application.Con.Name != "Pair" {
			t.Fatalf("%s Pair has type %#v", name, value)
		}
		if len(application.Args) != 1 || !types.Equal(application.Args[0], types.Int) {
			t.Fatalf("%s Pair lost its type argument: %#v", name, application)
		}
	}
	if err := types.New().Unify(imported, local); err == nil {
		t.Fatal("Pair declarations in different modules unified")
	}
}

func TestImportedValueCannotBecomeALocalTypeOfTheSameName(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
pub type Pair = { value: int }
pub pair = Pair { value: 1 }
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { pair }
type Pair = { value: int }
bad : Pair = pair
`)
	_, diagnostics := CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, "two different types are both named Pair") || diagnostics[0].Name != "bad" {
		t.Fatalf("expected a declaration mismatch for bad, got %v", diagnostics)
	}
}

func TestImportedAliasDoesNotFormALocalAliasCycle(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
type Pair = { value: int }
pub alias Wrapped = Pair
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { Wrapped }
alias Pair = Wrapped
main = ok(0)
`)
	_, diagnostics := CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatalf("a resolved imported type formed a local alias cycle: %v", diagnostics)
	}
}

func TestWrittenTypesResolveBeforeForwardDeclarations(t *testing.T) {
	file := parseModule(t, "forward.quill", `
import "quill/prelude"
alias Wrapped = Pair
import foreign js global { make : unit -> Wrapped }
service sink : { send: Pair -> unit }
type Pair = { value: int }
pair <- sync(() -> make(()))
items : Array<Pair>
items <- ok([pair])
optional : Option<Pair>
optional <- ok(Some { value: pair })
main = sink.send(pair)
`)
	program, diagnostics := Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	check := func(label string, typ types.Type, module, name string) {
		t.Helper()
		application, ok := typ.(types.Apply)
		if !ok || application.Con.Module != module || application.Con.Name != name {
			t.Fatalf("%s has type %#v, want %s.%s", label, typ, module, name)
		}
	}
	if len(program.BuildSteps) != 3 {
		t.Fatalf("checker returned %d build steps, want pair, items and optional", len(program.BuildSteps))
	}
	for _, step := range program.BuildSteps {
		_, _, value, _ := types.EffectParts(step.Type)
		switch step.Name {
		case "pair":
			check(step.Name, value, "forward.quill", "Pair")
		case "items":
			check(step.Name, value, coreModule, "Array")
		case "optional":
			check(step.Name, value, PreludeOptionDeclID.Module, PreludeOptionDeclID.Name)
		}
	}
	check("foreign result", DeclaredResult(program.Foreign[len(program.Foreign)-1].Type), "forward.quill", "Pair")
	check("main", program.Main.Type, coreModule, "Effect")
}

func TestImportedAliasRetainsForeignResultFields(t *testing.T) {
	for _, test := range []struct {
		name, declarations, diagnostic string
	}{
		{"proof", "type Pair = { fact: Proof<true> }", "a foreign function cannot produce a fact"},
		{"refinement", "type Port = int where p -> p >= 0\ntype Pair = { port: Port }", "a foreign member cannot return a refined value"},
	} {
		t.Run(test.name, func(t *testing.T) {
			lib := parseModule(t, "lib.quill", test.declarations+"\npub alias Wrapped = Pair")
			app := parseModule(t, "app.quill", `
import "lib.quill" { Wrapped }
type Pair = { value: int }
import foreign js global { make : unit -> Wrapped }
main = ok(0)
`)
			_, diagnostics := CheckAll([]*syntax.File{lib, app})
			if len(diagnostics) != 1 || !strings.Contains(diagnostics[0].Message, test.diagnostic) {
				t.Fatalf("expected the foreign result diagnostic, got %v", diagnostics)
			}
		})
	}
}
