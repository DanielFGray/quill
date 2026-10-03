package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

func parseModule(t *testing.T, name, source string) *syntax.File {
	t.Helper()
	file, diags := syntax.Parse(name, source)
	if len(diags) != 0 {
		t.Fatalf("parse %s: %v", name, diags)
	}
	return file
}

func TestImportComposesPublicRow(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
foreign readFile : string -> { file: { readFile: string -> bytes } }
pub load = path -> readFile(path)
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { load }
main = do {
  load("in.txt")
}
`)
	programs, diags := CheckAll([]*syntax.File{lib, app})
	if len(diags) != 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	libProg := programs["lib.quill"]
	appProg := programs["app.quill"]
	if libProg == nil || appProg == nil {
		t.Fatalf("missing programs: %v", programs)
	}
	if !RowHasLabel(libProg.PublicRow, "file") {
		t.Fatalf("lib PublicRow missing file: %s", types.Print(libProg.PublicRow))
	}
	if !RowHasLabel(appProg.Requirements, "file") {
		t.Fatalf("app Requirements missing file from import: %s", types.Print(appProg.Requirements))
	}
}

func TestPrivateCapabilityDoesNotReachImporter(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
foreign readFile : string -> { file: { readFile: string -> bytes } }
foreign writeLog : string -> { log: { writeLog: string -> unit } }
pub load = path -> readFile(path)
secret = msg -> writeLog(msg)
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { load }
main = do {
  load("in.txt")
}
`)
	programs, diags := CheckAll([]*syntax.File{lib, app})
	if len(diags) != 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	libProg := programs["lib.quill"]
	appProg := programs["app.quill"]
	if !RowHasLabel(libProg.PublicRow, "file") {
		t.Fatalf("lib PublicRow missing file: %s", types.Print(libProg.PublicRow))
	}
	if RowHasLabel(libProg.PublicRow, "log") {
		t.Fatalf("lib PublicRow must not include private log: %s", types.Print(libProg.PublicRow))
	}
	if RowHasLabel(appProg.Requirements, "log") {
		t.Fatalf("importer Requirements must not include private log: %s", types.Print(appProg.Requirements))
	}
	if !RowHasLabel(appProg.Requirements, "file") {
		t.Fatalf("importer Requirements must still include file: %s", types.Print(appProg.Requirements))
	}
}

func TestImportCycleRejected(t *testing.T) {
	a := parseModule(t, "a.quill", `
import "b.quill" { y }
pub x = 1
`)
	b := parseModule(t, "b.quill", `
import "a.quill" { x }
pub y = 1
`)
	_, diags := CheckAll([]*syntax.File{a, b})
	found := false
	for _, d := range diags {
		if strings.Contains(d.Message, "S14") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected S14 cycle diagnostic, got %v", diags)
	}
}

func TestImportRequiresPub(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
hidden = 1
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { hidden }
x = hidden
`)
	_, diags := CheckAll([]*syntax.File{lib, app})
	found := false
	for _, d := range diags {
		if strings.Contains(d.Message, "S15") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected S15 diagnostic, got %v", diags)
	}
}

func TestFileWithoutImportsStillChecks(t *testing.T) {
	file := parseModule(t, "solo.quill", `x = 1`)
	program, diags := Check(file)
	if len(diags) != 0 {
		t.Fatalf("diagnostics: %v", diags)
	}
	if program == nil || len(program.Bindings) != 1 {
		t.Fatalf("unexpected program: %#v", program)
	}
}

func TestPublicProtocolAndImplementationCrossModule(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
pub protocol Functor<f> { map: (a -> b) -> f<a> -> f<b> }
pub type Box<a> = | MkBox{ value: a }
implement Functor<Box> { map = f -> xs -> xs }
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { Functor, Box, MkBox }
id = x -> x
mapped = x -> Functor.map(id, x)
concrete = Functor.map(id, MkBox{value: 1})
`)
	programs, diagnostics := CheckAll([]*syntax.File{lib, app})
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	for _, binding := range programs["app.quill"].Bindings {
		if binding.Name == "mapped" && (len(binding.Dictionaries) != 1 || binding.Dictionaries[0].Protocol != "Functor") {
			t.Fatalf("imported protocol constraint = %#v", binding.Dictionaries)
		}
		if binding.Name == "concrete" && len(binding.Dictionaries) != 0 {
			t.Fatalf("imported implementation was not resolved: %#v", binding.Dictionaries)
		}
	}
}

func TestProtocolImplementationOrphanAndGlobalCoherence(t *testing.T) {
	protocol := parseModule(t, "protocol.quill", `
pub protocol Functor<f> { map: (a -> b) -> f<a> -> f<b> }
`)
	typesModule := parseModule(t, "types.quill", `
pub type Box<a> = | MkBox{ value: a }
`)
	instance := func(path string) *syntax.File {
		return parseModule(t, path, `
import "protocol.quill" { Functor }
import "types.quill" { Box, MkBox }
implement Functor<Box> { map = f -> xs -> xs }
`)
	}
	_, diagnostics := CheckAll([]*syntax.File{protocol, typesModule, instance("one.quill"), instance("two.quill")})
	coherence, orphan := false, false
	for _, diagnostic := range diagnostics {
		coherence = coherence || strings.Contains(diagnostic.Message, "duplicate implementation")
		orphan = orphan || strings.Contains(diagnostic.Message, "orphan implementation")
	}
	if !coherence || !orphan {
		t.Fatalf("want global coherence and orphan diagnostics, got %v", diagnostics)
	}
}
