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
service file : { readFile: string -> bytes } host
pub load = path -> file.readFile(path)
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
service file : { readFile: string -> bytes } host
service log : { writeLog: string -> unit } host
pub load = path -> file.readFile(path)
secret = msg -> log.writeLog(msg)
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

// An imported scrutinee type is still checked for coverage (S1). The cases of a
// type the importing module only has a name for are the constructors it imported,
// and an Array's are lengths, so an Array match on an imported binding is decided
// the same way a local one is.
func TestMatchOnAnImportedScrutineeIsStillCheckedForCoverage(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
pub describe : Array<int> -> string = xs -> match xs {
  [] -> "empty",
  [x, ...rest] -> "some"
}
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { describe }
pub say : Array<int> -> string = xs -> match xs {
  [] -> "empty",
  [x, ...rest] -> "some"
}
main = do {
  answered <- succeed(describe([1])),
  own <- succeed(say([1])),
  succeed(answered ++ own)
}
`)
	if _, diags := CheckAll([]*syntax.File{lib, app}); len(diags) != 0 {
		t.Fatalf("an exhaustive array match across modules was refused: %v", diags)
	}
	thin := parseModule(t, "thin.quill", `
import "lib.quill" { describe }
pub say : Array<int> -> string = xs -> match xs {
  [x] -> "one"
}
`)
	_, diags := CheckAll([]*syntax.File{lib, thin})
	found := false
	for _, d := range diags {
		if strings.Contains(d.Message, "non-exhaustive match") {
			found = true
		}
	}
	if !found {
		t.Fatalf("an array match over an imported binding skipped the coverage rule: %v", diags)
	}
}

// A match on an ADT from another module is decided from the member list the
// export carried, because a constructor is not importable as a value the checker
// can enumerate yet (S16). The cases have to be found there, or an imported match
// is read as covering nothing.
func TestMatchOnAnImportedADTReadsItsCasesFromTheExport(t *testing.T) {
	lib := parseModule(t, "lib.quill", `
pub type Maybe<a> = | Nothing | Just { value: a }
`)
	app := parseModule(t, "app.quill", `
import "lib.quill" { Maybe, Nothing, Just }
say : Maybe<int> -> string = m -> match m {
  Nothing -> "n"
}
`)
	_, diags := CheckAll([]*syntax.File{lib, app})
	found := false
	for _, d := range diags {
		if strings.Contains(d.Message, "non-exhaustive match: missing Just") {
			found = true
		}
	}
	if !found {
		t.Fatalf("an imported ADT match was read as covering both constructors: %v", diags)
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
