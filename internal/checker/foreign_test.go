package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// Every member form of P19d binds a name, and the name's type is the one written.
func TestForeignMembersBindTheirWrittenTypes(t *testing.T) {
	program, diagnostics := checkSource(t, `
import foreign js "date-fns" {
  type Date,
  format : (Date, string) -> string,
  method stamp : Date -> Date,
  property epochMillis : Date -> int,
  default parse : string -> Date,
  cosh : float -> float as "Math.cosh"
}
stamped : Date
stamped <- sync(() -> stamp(parse("2026-01-01")))
main = ok(epochMillis(stamped))
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a foreign block with every member form was rejected: %v", diagnostics)
	}
	byName := map[string]ForeignBinding{}
	for _, binding := range program.Foreign {
		byName[binding.Name] = binding
	}
	// Every core member reaches the program, and the file's own six are the
	// only others. The core's members are counted where they are declared rather
	// than written down here, so a core that grows does not leave this stale.
	core := map[string]bool{}
	for _, declaration := range syntax.Core() {
		block, isBlock := declaration.(*syntax.ForeignDecl)
		if !isBlock {
			continue
		}
		for _, member := range block.Members {
			core[member.Name] = true
		}
	}
	for name := range core {
		if _, found := byName[name]; !found {
			t.Errorf("core foreign declaration %s is missing from the program", name)
		}
	}
	if len(program.Foreign) != len(core)+6 {
		t.Fatalf("program records %d foreign members, want the core and date-fns declarations: %+v", len(program.Foreign), program.Foreign)
	}
	for _, want := range []struct {
		name    string
		kind    syntax.ForeignKind
		module  string
		jsName  string
		printed string
	}{
		{"format", syntax.ForeignValue, "date-fns", "", "(Date, string) -> string"},
		{"stamp", syntax.ForeignMethod, "date-fns", "", "Date -> Date"},
		{"epochMillis", syntax.ForeignProperty, "date-fns", "", "Date -> int"},
		{"parse", syntax.ForeignDefault, "date-fns", "", "string -> Date"},
		{"cosh", syntax.ForeignValue, "date-fns", "Math.cosh", "float -> float"},
	} {
		got, found := byName[want.name]
		if !found {
			t.Fatalf("%s is not recorded for emission: %+v", want.name, program.Foreign)
		}
		if got.Kind != want.kind || got.Module != want.module || got.JSName != want.jsName {
			t.Errorf("%s recorded as %+v, want kind %v module %q js name %q", want.name, got, want.kind, want.module, want.jsName)
		}
		if printed := types.Print(got.Type); printed != want.printed {
			t.Errorf("%s has type %s, want %s", want.name, printed, want.printed)
		}
	}
	if date := byName["Date"]; date.Kind != syntax.ForeignType || len(date.Params) != 0 {
		t.Errorf("Date recorded as %+v, want a type with no parameters", date)
	}
}

// A global import reads from the global object, so it carries no package. That one
// fact is the whole difference, and emission reads it rather than a second flag.
func TestGlobalForeignImportCarriesNoModule(t *testing.T) {
	program, diagnostics := checkSource(t, `
import foreign js global { cosh : float -> float as "Math.cosh" }
main = ok(cosh(0.5))
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a global foreign import was rejected: %v", diagnostics)
	}
	core := 0
	for _, declaration := range syntax.Core() {
		if block, isBlock := declaration.(*syntax.ForeignDecl); isBlock {
			core += len(block.Members)
		}
	}
	if len(program.Foreign) != core+1 {
		t.Fatalf("program records %d members, want the core declarations and global cosh: %+v", len(program.Foreign), program.Foreign)
	}
	byName := map[string]ForeignBinding{}
	for _, binding := range program.Foreign {
		byName[binding.Name] = binding
	}
	global := byName["cosh"]
	if global.Name != "cosh" || global.Module != "" || global.JSName != "Math.cosh" {
		t.Fatalf("global member recorded as %+v", global)
	}
	if unknown := byName["Unknown"]; unknown.Name != "Unknown" || unknown.Module != "" {
		t.Fatalf("the prelude's Unknown recorded as %+v", unknown)
	}
}

// A member signature's free type variables are generalised as a declaration's are,
// and an open row in Effect's R or E stays open at each use. One declaration of forkIn,
// in the runtime block of quill/resource, used at two requirements rows and two error rows is the case that proves it: a
// monomorphic binding could satisfy neither pair.
func TestForeignDeclarationIsGeneralisedAtEachUse(t *testing.T) {
	program, diagnostics := checkSource(t, `
import "quill/resource" { newScope, forkIn }
service io : { read: string -> int }
service net : { fetch: string -> int }
error ReadFailed { }
error FetchFailed { }
readLeft : Effect<{ io: { read: string -> int } }, (ReadFailed), int> = do {
  n <- io.read("a"),
  err(ReadFailed { })
}
readRight : Effect<{ net: { fetch: string -> int } }, (FetchFailed), string> = do {
  n <- net.fetch("b"),
  err(FetchFailed { })
}
main = do {
  scope <- newScope(()),
  n <- forkIn(readLeft, scope),
  s <- forkIn(readRight, scope),
  ok(s)
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("one open-row declaration used at two types was rejected: %v", diagnostics)
	}
	if program.Main == nil {
		t.Fatal("main has no binding")
	}
	requirements, errorRow, _, ok := types.EffectParts(program.Main.Type)
	if !ok {
		t.Fatalf("main is %s, want an Effect", types.Print(program.Main.Type))
	}
	record, isRecord := requirements.(types.RecordType)
	if !isRecord {
		t.Fatalf("main requires %s, want a record", types.Print(requirements))
	}
	for _, label := range []string{"io", "net"} {
		if !RowHasLabel(record.Row(), label) {
			t.Errorf("main lost the %s requirement: %s", label, types.Print(requirements))
		}
	}
	if !types.Equal(errorRow, types.RowEmpty{}) {
		t.Errorf("main's forked results still carry %s", types.Print(errorRow))
	}
}

// Two members of one block are two scopes: the same spelling in each is two
// variables, so a name that means a type in one and a row in the other is not a
// kind conflict.
// S20: a method or a property is read through a receiver, so its type has to be a
// function whose domain is that receiver.
func TestForeignMethodNeedsAReceiver(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global { type Date, method stamp : Date }
main = ok(())
`)
	if !hasDiagnosticContaining(diagnostics, "S20") {
		t.Fatalf("a method with no receiver was accepted: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
import foreign js global { type Date, property epochMillis : Date -> int }
main = ok(())
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a property with a receiver was rejected: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
import foreign js global { type Date, property epochMillis : Date }
main = ok(())
`)
	if !hasDiagnosticContaining(diagnostics, "S20") {
		t.Fatalf("a property with no receiver was accepted: %v", diagnostics)
	}
}

// S11 on a foreign signature is the S11 everywhere else: a name the file does not
// declare is a name the compiler cannot type-check.
func TestForeignSignatureRejectsAnUndeclaredType(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global { parse : Moment -> string }
main = ok(())
`)
	if !hasDiagnosticContaining(diagnostics, "S11") {
		t.Fatalf("an undeclared type in a foreign signature was accepted: %v", diagnostics)
	}
}

// S7 is one flat namespace: a foreign member's name is declared like any other, so
// two declarations of it are a duplicate.
func TestForeignMemberNameIsDeclared(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global { cosh : float -> float }
cosh = x -> x
main = ok(cosh(1.0))
`)
	if !hasDiagnostic(diagnostics, "cosh", "S7") {
		t.Fatalf("a foreign member and a value of the same name were accepted: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
import foreign js global { cosh : float -> float }
import foreign js global { cosh : float -> float }
main = ok(())
`)
	if !hasDiagnostic(diagnostics, "cosh", "S7") {
		t.Fatalf("the same foreign member in two blocks was accepted: %v", diagnostics)
	}
}

// The prelude's Unknown is in scope through the same P19d path a program's own
// foreign types are, so a member signature can name it and a file that declares it
// is a duplicate like any other name.
func TestPreludeUnknownIsDeclared(t *testing.T) {
	if _, diagnostics := checkSource(t, `
import foreign js global { read : string -> Unknown }
main = ok(())
`); len(diagnostics) != 0 {
		t.Fatalf("a member signature naming Unknown was rejected: %v", diagnostics)
	}
	_, diagnostics := checkSource(t, "type Unknown = A | B\nmain = ok(A)")
	if !hasDiagnostic(diagnostics, "Unknown", "S7") {
		t.Fatalf("declaring Unknown was not a duplicate: %v", diagnostics)
	}
}

// S21: a foreign declaration names its host, and js is the only one. The parser
// reads any name, so this is a checker error and the members still bind: one
// mistake is one diagnostic, not an unbound name at every use.
func TestForeignHostIsCheckedNotParsed(t *testing.T) {
	program, diagnostics := checkSource(t, `
import foreign jsx global { cosh : float -> float as "Math.cosh" }
main = ok(cosh(1.0))
`)
	if !hasDiagnosticContaining(diagnostics, "S21") {
		t.Fatalf("an unknown foreign host was accepted: %v", diagnostics)
	}
	byName := map[string]ForeignBinding{}
	for _, binding := range program.Foreign {
		byName[binding.Name] = binding
	}
	if got := byName["cosh"]; got.Host != "jsx" {
		t.Fatalf("cosh recorded with host %q, want jsx", got.Host)
	}
	if _, diagnostics := checkSource(t, `
import foreign js global { cosh : float -> float as "Math.cosh" }
main = ok(cosh(1.0))
`); len(diagnostics) != 0 {
		t.Fatalf("the js host was refused: %v", diagnostics)
	}
}

// S28: the runtime's exports bind only through an `import runtime` block in a module
// the compiler owns. A disk copy of a standard library file is an ordinary module, so
// it cannot bind them, and no foreign block can name the runtime as a package.
func TestRuntimeBlockIsLegalOnlyInCompilerOwnedModules(t *testing.T) {
	const block = `
import runtime { Sleep : int -> Effect<never, never, unit> }
main = Sleep(1)
`
	check := func(name, source string) []Diagnostic {
		t.Helper()
		file, parseErrors := syntax.Parse(name, source)
		if len(parseErrors) > 0 {
			t.Fatalf("parse errors: %v", parseErrors)
		}
		_, diagnostics := Check(file)
		return diagnostics
	}
	if diagnostics := check("quill/clock", block); len(diagnostics) != 0 {
		t.Fatalf("a runtime block in a compiler-owned module was refused: %v", diagnostics)
	}
	if diagnostics := check("user.quill", block); !hasDiagnosticContaining(diagnostics, "S28") {
		t.Fatalf("a runtime block in a user module was accepted: %v", diagnostics)
	}
	copied, ok := syntax.BuiltinSource("quill/clock")
	if !ok {
		t.Fatal("quill/clock is not embedded")
	}
	if diagnostics := check("stdlib/clock.quill", copied); !hasDiagnosticContaining(diagnostics, "S28") {
		t.Fatalf("a disk copy of a standard library file bound the runtime: %v", diagnostics)
	}
	if diagnostics := check("user.quill", "import foreign js \"quill/runtime\" { Sleep : int -> int }\nmain = ok(1)\n"); !hasDiagnosticContaining(diagnostics, "S28") {
		t.Fatalf("a foreign block bound quill/runtime: %v", diagnostics)
	}
}

// S23: an Option crosses only as the member's own result, or as the value of a
// Promise result. Everywhere else the boundary has no conversion, and a declaration
// that needs one is refused rather than emitted as a lie. The count is what makes
// a nested Option<Option<a>> refuse too, which is the reason design.md#nullable-option keeps Option
// tagged.
func TestOptionCrossesOnlyAsTheResult(t *testing.T) {
	cases := []struct {
		name   string
		sig    string
		reject bool
	}{
		{"a plain Option result", "find : string -> Option<string>", false},
		{"an Option under a Promise result", "find : string -> Promise<Option<string>>", false},
		{"no Option at all", "add : int -> int", false},
		{"an Option parameter", "unwrap : Option<int> -> int", true},
		{"an Option inside a record parameter", "rebuild : int -> { name: Option<string> }", true},
		{"an Option inside an array parameter", "each : Array<Option<int>> -> int", true},
		{"a nested Option result", "twice : string -> Option<Option<int>>", true},
		{"an Option in a callback result", "onData : (int -> Option<int>) -> int", true},
		{"an Option under a Promise parameter", "send : Promise<Option<int>> -> int", true},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, "import \"quill/prelude\"\nimport foreign js global { "+test.sig+" }\nmain = ok(0)")
			if test.reject {
				if !hasDiagnosticContaining(diagnostics, "S23") {
					t.Fatalf("an Option the boundary cannot convert was accepted: %v", diagnostics)
				}
				return
			}
			if len(diagnostics) != 0 {
				t.Fatalf("an Option the boundary converts was refused: %v", diagnostics)
			}
		})
	}
}

func hasDiagnosticContaining(diagnostics []Diagnostic, part string) bool {
	for _, d := range diagnostics {
		if strings.Contains(d.Message, part) {
			return true
		}
	}
	return false
}

// F1: a host member describes a JavaScript value, so its type holds no Effect at any
// position: a result, a parameter, a callback, a record field or a returned function.
// A runtime member and a core member are the compiler's own and keep theirs.
func TestHostMemberTypeHoldsNoEffect(t *testing.T) {
	cases := []struct {
		name   string
		sig    string
		reject bool
	}{
		{"a plain result", "log : string -> unit", false},
		{"a Promise result", "load : string -> Promise<string>", false},
		{"a plain callback", "onData : (int -> unit) -> unit", false},
		{"an Effect result", "read : string -> Effect<never, never, string>", true},
		{"an Effect with a typed error", "read : string -> Effect<never, (JsError), string>", true},
		{"an Effect callback", "onData : (int -> Effect<never, never, unit>) -> unit", true},
		{"an Effect in a record the member returns", "getHandler : int -> { cb: int -> Effect<never, never, unit> }", true},
		{"an Effect returned as a function", "getHandler : int -> (int -> Effect<never, never, int>)", true},
		{"an Effect under a Promise", "load : string -> Promise<Effect<never, never, int>>", true},
		{"an Effect in a method", "method clear : (Context, int) -> Effect<never, never, unit>", true},
		{"a bare type variable result", "identity : a -> a", true},
		{"a bare type variable after two parameters", "pick : (a, int) -> a", true},
		{"a type variable inside a Promise", "box : a -> Promise<a>", false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, "import foreign js global { type Context, "+test.sig+" }\nmain = ok(0)")
			if test.reject {
				if !hasDiagnosticContaining(diagnostics, "F1") {
					t.Fatalf("a host member holding an Effect was accepted: %v", diagnostics)
				}
				return
			}
			if len(diagnostics) != 0 {
				t.Fatalf("a host member holding no Effect was refused: %v", diagnostics)
			}
		})
	}
}

// F1 sees through a type the author names: a record type whose field holds an Effect
// is as much an Effect in a host member's type as one written inline.
func TestHostMemberNamedTypeHoldsNoEffect(t *testing.T) {
	for _, declaration := range []string{
		"type Runner = { run: Effect<never, never, int> }",
		"type Runner = Wrap { run: Effect<never, never, int> }",
	} {
		_, diagnostics := checkSource(t, declaration+"\nimport foreign js global { make : int -> Runner }\nmain = ok(0)")
		if !hasDiagnosticContaining(diagnostics, "F1") {
			t.Errorf("%s: a host member returning a named type holding an Effect was accepted: %v", declaration, diagnostics)
		}
	}
}

// F2 and F3: a host call that returns unit stands only inside the thunk of sync or
// trySync, and one that returns a Promise only inside the thunk of promise or
// tryPromise. The thunk is a position, not a type: a lambda nested in the thunk runs
// when someone calls it, so it is outside.
func TestHostCallStandsInItsEntryForm(t *testing.T) {
	const block = `
import foreign js global {
  log : string -> unit,
  now : unit -> float,
  load : string -> Promise<string>,
  pi : float,
  twice : string -> (string -> unit)
}
`
	cases := []struct {
		name   string
		source string
		reject string
	}{
		{"a unit call in sync", "main = sync(() -> log(\"a\"))", ""},
		{"a unit call in trySync", "main = match trySync(() -> log(\"a\")) { JsError { message: m } -> ok(()) }", ""},
		{"a Promise call in promise", "main = promise(() -> load(\"a\"))", ""},
		{"a Promise call in tryPromise", "main = match tryPromise(() -> load(\"a\")) { JsError { message: m } -> ok(m) }", ""},
		{"a value call outside any form", "x = now()\nmain = ok(x)", ""},
		{"a read outside any form", "main = ok(pi)", ""},
		{"a unit call in a nested entry form", "main = sync(() -> sync(() -> log(\"a\")))", ""},
		{"a unit call outside any form", "f = x -> log(x)\nmain = ok(0)", "F3"},
		{"a unit call in a Promise thunk", "main = promise(() -> log(\"a\"))", "F3"},
		{"a unit call in a lambda nested in the thunk", "main = sync(() -> [1].map(n -> log(\"a\")))", "F3"},
		{"a Promise call outside any form", "f = x -> load(x)\nmain = ok(0)", "F2"},
		{"a Promise call in sync", "main = sync(() -> load(\"a\"))", "F2"},
		{"a unit member bound to a local", "main = sync(() -> ok(0))\nf = log\n", "F3"},
		{"a unit member passed as an argument", "main = ok([1].map(log))", "F3"},
		{"a Promise member bound to a local", "g = load\nmain = ok(0)", "F2"},
		{"a curried unit member bound to a local", "h = twice(\"a\")\nmain = ok(0)", "F3"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, block+test.source)
			if test.reject != "" {
				if !hasDiagnosticContaining(diagnostics, test.reject) {
					t.Fatalf("want %s, got %v", test.reject, diagnostics)
				}
				return
			}
			if hasDiagnosticContaining(diagnostics, "F2") || hasDiagnosticContaining(diagnostics, "F3") {
				t.Fatalf("a host call in its entry form was refused: %v", diagnostics)
			}
		})
	}
}

// A name is a foreign member only when the declaration it means is one. Another module's
// own `ok`, `acquireRelease` and `expect` shadow the core's foreign members of those
// names, so to an importer they are Quill code: a lemma follows the body, a result fact
// is known, and a let stacksafe caller gets the unmarked-callee error. A member of
// another module's `pub import foreign` block reaches the importer as a Quill value too,
// because an import does not carry the foreign member, so it gets the same error.
func TestImportedShadowOfACoreForeignMemberIsQuillCode(t *testing.T) {
	lib := parseModule(t, "shadow-lib.quill", `
pub let rec ok : (n: int) -> int = n -> if n <= 0 then 0 else ok(n - 1)
pub acquireRelease : (n: int) -> int where r -> r > 0
acquireRelease = n -> if n > 0 then n else 1
pub expect : (f: int -> int) -> int
expect = f -> f(1)
pub import foreign js "host-kit" {
  on : (int -> int) -> int
}
`)
	app := parseModule(t, "shadow-app.quill", `
import "shadow-lib.quill" { ok, acquireRelease, expect, on }
steady : (n: int) -> Proof<ok(n) == ok(n)>
steady = n -> proof
need : (n: int) -> int requires n > 0
need = n -> n
use : (m: int) -> int
use = m -> need(acquireRelease(m))
let stacksafe leaf = n -> if n <= 0 then 0 else leaf(n - 1)
let stacksafe quill = n -> if n <= 0 then 0 else (let u = expect(leaf) in quill(n - 1))
let stacksafe host = n -> if n <= 0 then 0 else (let u = on(leaf) in host(n - 1))
`)
	_, diagnostics := CheckAll([]*syntax.File{lib, app})
	want := []string{"to `expect`, which is not let stacksafe", "to `on`, which is not let stacksafe"}
	if len(diagnostics) != len(want) {
		t.Fatalf("want the unmarked-callee error for expect(leaf) and on(leaf) only, got %v", diagnostics)
	}
	for i, d := range diagnostics {
		if !strings.Contains(d.Message, want[i]) {
			t.Errorf("diagnostic %d = %q, want it to say %q", i, d.Message, want[i])
		}
	}
}
