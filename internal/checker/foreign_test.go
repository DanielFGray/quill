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
  effect fork : Effect<r, e, a> -> Effect<r, never, a>,
  default parse : string -> Date,
  cosh : float -> float as "Math.cosh"
}
stamped : Date = stamp(parse("2026-01-01"))
main = ok(epochMillis(stamped))
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a foreign block with every member form was rejected: %v", diagnostics)
	}
	byName := map[string]ForeignBinding{}
	for _, binding := range program.Foreign {
		byName[binding.Name] = binding
	}
	// Every core member reaches the program, and the file's own seven are the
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
	if len(program.Foreign) != len(core)+7 {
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
		{"fork", syntax.ForeignEffect, "date-fns", "", "Effect<r, e, a> -> Effect<r, never, a>"},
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
// and an open row in Effect's R or E stays open at each use. One declaration of fork
// used at two requirements rows and two error rows is the case that proves it: a
// monomorphic binding could satisfy neither pair.
func TestForeignDeclarationIsGeneralisedAtEachUse(t *testing.T) {
	program, diagnostics := checkSource(t, `
import foreign js global {
  effect fork : Effect<r, e, a> -> Effect<r, never, a>
}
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
  n <- fork(readLeft),
  s <- fork(readRight),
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
func TestForeignMembersHaveSeparateTypeVariableScopes(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global {
  first : Effect<r, e, a> -> a,
  second : Effect<{}, never, e> -> e
}
main = ok(1)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("two members reusing a spelling for two kinds were rejected: %v", diagnostics)
	}
}

// S19: a function JavaScript calls cannot leave a typed error. It is checked both
// where a signature promises it and where a call hands it over, because the two
// are promises made by different authors.
func TestForeignCallbackErrorBoundary(t *testing.T) {
	cases := []struct {
		name   string
		source string
		reject bool
	}{
		{"a declared callback with a typed error", `
import foreign js global { onData : (bytes -> Effect<{}, (ParseError), unit>) -> Effect<{}, never, unit> }
error ParseError { }
main = ok(())`, true},
		{"a declared callback with an open error row", `
import foreign js global { onData : (bytes -> Effect<{}, e, unit>) -> Effect<{}, never, unit> }
main = ok(())`, true},
		{"a declared callback that cannot fail", `
import foreign js global { onData : (bytes -> Effect<{}, never, unit>) -> Effect<{}, never, unit> }
main = ok(())`, false},
		{"a member whose own result is an Effect with a typed error", `
import foreign js global { readFile : string -> Effect<{}, (JsError), bytes> }
contents = readFile("x")
main = ok(())`, false},
		{"a member whose own result carries a typed error after two parameters", `
import foreign js global { lookup : (string, int) -> Effect<{}, (ParseError), bytes> }
contents = lookup("a", 1)
error ParseError { }
main = ok(())`, false},
		{"a callback that follows another parameter", `
import foreign js global { pair : (int, (int -> Effect<{}, (ParseError), int>)) -> Effect<{}, never, int> }
error ParseError { }
main = ok(())`, true},
		{"a callback nested inside the member's own result", `
import foreign js global { rebuild : int -> { cb: int -> Effect<{}, (ParseError), int> } }
error ParseError { }
main = ok(())`, true},
		{"a callback argument with a typed error", `
import foreign js global { pair : (int, (int -> Effect<{}, never, int>)) -> Effect<{}, never, int> }
error ParseError { }
main = pair(1, n -> err(ParseError { }))`, true},
		{"a callback argument that cannot fail", `
import foreign js global { pair : (int, (int -> Effect<{}, never, int>)) -> Effect<{}, never, int> }
main = pair(1, n -> ok(n))`, false},
		{"a member that takes a plain value", `
import foreign js global { log : string -> Effect<{}, never, unit> }
main = log("hello")`, false},
		{"an effect member's callback with a typed error", `
import foreign js global { effect forEach : (Array<a>, (a -> Effect<r, e, b>)) -> Effect<r, e, Array<b>> }
main = ok(())`, false},
		{"an effect member called with a failing callback", `
import foreign js global { effect forEach : (Array<a>, (a -> Effect<r, e, b>)) -> Effect<r, e, Array<b>> }
error ItemFailed { index: int }
step : int -> Effect<{}, (ItemFailed), int> = item -> err(ItemFailed { index: item })
main = match forEach([1], step) {
  ItemFailed { index: i } -> ok(i)
}`, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			if test.reject {
				if !hasDiagnosticContaining(diagnostics, "S19") {
					t.Fatalf("a typed error crossing into JavaScript was accepted: %v", diagnostics)
				}
				return
			}
			if len(diagnostics) != 0 {
				t.Fatalf("a callback that cannot fail was refused: %v", diagnostics)
			}
		})
	}
}

func TestForeignResultCannotEmbedEffectReturningFunction(t *testing.T) {
	for _, member := range []string{
		`getHandler : int -> { cb: int -> Effect<{}, never, unit> }`,
		`effect getHandler : int -> Effect<{}, never, { cb: int -> Effect<{}, never, unit> }>`,
	} {
		t.Run(member, func(t *testing.T) {
			_, diagnostics := checkSource(t, `
import foreign js global {
  `+member+`
}
main = ok(())
`)
			if !hasDiagnosticContaining(diagnostics, "getHandler") || !hasDiagnosticContaining(diagnostics, "result-embedded function") || !hasDiagnosticContaining(diagnostics, "cannot return Effect") {
				t.Fatalf("an Effect-returning function embedded in getHandler's result was not refused by the result rule: %v", diagnostics)
			}
		})
	}
}

// S25: a member whose own result is itself a function returning Effect is refused
// exactly as a function nested in that result is. The boundary adapts only the
// member's own result, so a returned function crosses as a plain host function that
// cannot deliver a runtime Effect value. A returned function that ends in a plain
// value still crosses, because its result needs no adaptation.
func TestForeignResultThatIsAFunctionReturningEffectIsRefused(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global {
  getHandler : int -> (int -> Effect<{}, never, int>)
}
main = ok(())
`)
	if !hasDiagnosticContaining(diagnostics, "getHandler") || !hasDiagnosticContaining(diagnostics, "S25") {
		t.Fatalf("a member returning an Effect-returning function was accepted: %v", diagnostics)
	}

	_, diagnostics = checkSource(t, `
import foreign js global {
  getHandler : int -> (int -> int)
}
main = ok(())
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a member returning a plain function was refused: %v", diagnostics)
	}
}

// A refused argument still consumes its parameter. If it did not, the NEXT argument
// would be unified against the refused one's parameter, and one mistake would report
// itself twice and bind types the program never wrote.
func TestRefusedCallbackStillConsumesItsParameter(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global {
  both : ((int -> Effect<{}, never, int>), (string -> Effect<{}, never, string>)) -> Effect<{}, never, int>
}
error ParseError { line: int }
main = both(n -> err(ParseError { line: n }), text -> ok(text))
`)
	if len(diagnostics) != 1 {
		t.Fatalf("want exactly one diagnostic for one refused callback, got %d: %v", len(diagnostics), diagnostics)
	}
	if !hasDiagnosticContaining(diagnostics, "S19") {
		t.Fatalf("the diagnostic is not S19: %v", diagnostics)
	}
}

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
import runtime { Sleep : int -> Effect<{}, never, unit> }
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

// S22: registering an Effect-valued callback is an effect, so only a member that
// PERFORMS has somewhere to register it. The cases are the four shapes that decide
// it: pure against performing, plain member against `effect` member, a callback
// among the parameters, and a function the member RETURNS (which is a value Quill
// holds, so it is not the hazard).
func TestPureMemberCannotTakeAnEffectCallback(t *testing.T) {
	cases := []struct {
		name   string
		source string
		reject bool
	}{
		{"a plain member with a value result", `
import foreign js global { onData : (int -> Effect<{}, never, unit>) -> int }
main = ok(onData(n -> ok(0)))`, true},
		{"a plain member with no Effect at all in its result", `
import foreign js global { add : int -> int }
main = ok(add(1))`, false},
		{"a plain member that performs", `
import foreign js global { onData : (int -> Effect<{}, never, unit>) -> Effect<{}, never, int> }
main = onData(n -> ok(()))`, false},
		{"a callback behind another parameter", `
import foreign js global { pair : int -> (int -> Effect<{}, never, int>) -> int }
main = ok(pair(1, n -> ok(n)))`, true},
		{"an effect member with a value result", `
import foreign js global { effect onData : (int -> Effect<r, e, unit>) -> Effect<r, e, int> }
main = onData(n -> ok(()))`, false},
		{"a method that performs", `
import foreign js global { type Socket, method onData : Socket -> (int -> Effect<{}, never, unit>) -> Effect<{}, never, int> }
main = ok(0)`, false},
		{"a pure function the member returns", `
import foreign js global { makeWatcher : int -> Effect<{}, never, unit> }
main = ok(makeWatcher)`, false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			if test.reject {
				if !hasDiagnosticContaining(diagnostics, "S22") {
					t.Fatalf("a pure member taking an Effect callback was accepted: %v", diagnostics)
				}
				return
			}
			if len(diagnostics) != 0 {
				t.Fatalf("a member that can register the callback was refused: %v", diagnostics)
			}
		})
	}
}

// The declared error row a member promises is READABLE, which is what lets
// emission apply design.md#js-error literally: P26 leaves a row-variable hole per union it
// reads and the union loop fills it in, so a binding recorded before that loop
// carries a hole where the author wrote a case. These are the four rows design.md#js-error has
// to tell apart, and each one is a different boundary behaviour.
func TestDeclaredErrorRowIsReadableAfterTheUnionLoop(t *testing.T) {
	program, diagnostics := checkSource(t, `
error Oops { why: string }
import foreign js global {
  typed : int -> Effect<{}, (JsError), string>,
  other : int -> Effect<{}, (Oops), string>,
  mixed : int -> Effect<{}, (Oops | JsError), string>,
  openE : int -> Effect<{}, e, string>,
  closed : int -> Effect<{}, never, string>
}
main = ok(0)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("one declaration per shape of error row was rejected: %v", diagnostics)
	}
	printed := map[string]string{}
	for _, binding := range program.Foreign {
		printed[binding.Name] = types.Print(binding.Type)
	}
	// A bare name in an error position is the CLOSED case the author wrote, not a row
	// variable: only the two the author named as variables stay variables. A row
	// prints in the unifier's order, so a two-case row is checked below by its cases
	// rather than by its text.
	for name, want := range map[string]string{
		"typed":  "int -> Effect<{}, JsError, string>",
		"other":  "int -> Effect<{}, Oops, string>",
		"openE":  "int -> Effect<{}, e, string>",
		"closed": "int -> Effect<{}, never, string>",
	} {
		if got := printed[name]; got != want {
			t.Errorf("%s is recorded as %s, want %s", name, got, want)
		}
	}
	// And the row each one carries is the promise itself, so HoldsCase can read it.
	byName := map[string]types.Type{}
	for _, binding := range program.Foreign {
		byName[binding.Name] = binding.Type
	}
	for name, wantTyped := range map[string]bool{"typed": true, "mixed": true, "other": false, "openE": false, "closed": false} {
		_, errorRow, _, isEffect := types.EffectParts(DeclaredResult(byName[name]))
		if !isEffect {
			t.Fatalf("%s has no Effect result", name)
		}
		if got := HoldsCase(errorRow, "JsError"); got != wantTyped {
			t.Errorf("%s holds JsError = %v, want %v", name, got, wantTyped)
		}
	}
}

// S23: an Option crosses only as the member's own result, or as the value of an
// Effect result. Everywhere else the boundary has no conversion, and a declaration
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
		{"an Option under an Effect result", "find : string -> Effect<{}, never, Option<string>>", false},
		{"no Option at all", "add : int -> int", false},
		{"an Option parameter", "unwrap : Option<int> -> int", true},
		{"an Option inside a record parameter", "rebuild : int -> { name: Option<string> }", true},
		{"an Option inside an array parameter", "each : Array<Option<int>> -> int", true},
		{"a nested Option result", "twice : string -> Option<Option<int>>", true},
		{"an Option in a callback parameter", "onData : (int -> Effect<{}, never, Option<int>>) -> Effect<{}, never, int>", true},
		{"an Option under an effect member's result", "effect lift : Option<int> -> Effect<r, e, Option<int>>", true},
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
