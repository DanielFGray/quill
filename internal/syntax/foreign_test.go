package syntax_test

import (
	"strings"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// A foreign block is read as written. Every member form is a declaration the
// parser keeps whole, so this test reads what it kept rather than what it
// inferred.
func TestForeignDeclarationIsRead(t *testing.T) {
	file, diagnostics := syntax.Parse("foreign.quill", `
import foreign js "date-fns" {
  type Date,
  type Table<a>,
  format : (Date, string) -> string as "formatISO",
  method stamp : Date -> Date,
  property epochMillis : Date -> int,
  effect fork : Effect<r, e, a> -> Effect<r, never, a>,
  default parse : string -> Date,
  cosh : float -> float
}
import foreign js global { pi : float as "Math.PI" }
main = ok(())
`)
	if len(diagnostics) != 0 {
		t.Fatalf("parse errors: %v", diagnostics)
	}
	var blocks []*syntax.ForeignDecl
	for _, declaration := range file.Declarations {
		if block, ok := declaration.(*syntax.ForeignDecl); ok {
			blocks = append(blocks, block)
		}
	}
	if len(blocks) != 2 {
		t.Fatalf("read %d foreign declarations, want 2", len(blocks))
	}
	library := blocks[0]
	if library.Host != "js" || library.Global || library.Path != "date-fns" {
		t.Fatalf("first block read as host %q global %v path %q", library.Host, library.Global, library.Path)
	}
	want := []struct {
		kind   syntax.ForeignKind
		name   string
		jsName string
		arity  int
		typed  string
	}{
		{syntax.ForeignType, "Date", "", 0, ""},
		{syntax.ForeignType, "Table", "", 1, ""},
		{syntax.ForeignValue, "format", "formatISO", 0, "(Date, string) -> string"},
		{syntax.ForeignMethod, "stamp", "", 0, "Date -> Date"},
		{syntax.ForeignProperty, "epochMillis", "", 0, "Date -> int"},
		{syntax.ForeignEffect, "fork", "", 0, "Effect<r, e, a> -> Effect<r, never, a>"},
		{syntax.ForeignDefault, "parse", "", 0, "string -> Date"},
		{syntax.ForeignValue, "cosh", "", 0, "float -> float"},
	}
	if len(library.Members) != len(want) {
		t.Fatalf("read %d members, want %d: %+v", len(library.Members), len(want), library.Members)
	}
	for i, member := range library.Members {
		got := want[i]
		if member.Kind != got.kind || member.Name != got.name || member.JSName != got.jsName {
			t.Errorf("member %d read as %+v, want kind %v name %q js name %q", i, member, got.kind, got.name, got.jsName)
		}
		if len(member.Params) != got.arity {
			t.Errorf("member %s read with %d parameters, want %d", member.Name, len(member.Params), got.arity)
		}
		if printed := types.Print(member.Type); got.typed != "" && printed != got.typed {
			t.Errorf("member %s has type %s, want %s", member.Name, printed, got.typed)
		}
		if member.Kind == syntax.ForeignType && member.Type != nil {
			t.Errorf("a type member carries a value type %s", types.Print(member.Type))
		}
	}
	global := blocks[1]
	if !global.Global || global.Path != "" || global.Host != "js" {
		t.Fatalf("second block read as host %q global %v path %q", global.Host, global.Global, global.Path)
	}
}

// Two members of one block are two scopes, so the same spelling in each is two
// variables. A shared scope would make one member's name and another's the same
// variable and the checker would report a kind conflict between them.
func TestForeignMembersDoNotShareTypeVariables(t *testing.T) {
	file, diagnostics := syntax.Parse("scopes.quill", `
import foreign js global {
  first : Effect<r, e, a> -> a,
  second : Effect<r, never, r> -> r
}
main = ok(())
`)
	if len(diagnostics) != 0 {
		t.Fatalf("parse errors: %v", diagnostics)
	}
	var block *syntax.ForeignDecl
	for _, declaration := range file.Declarations {
		if candidate, ok := declaration.(*syntax.ForeignDecl); ok {
			block = candidate
		}
	}
	if block == nil || len(block.Members) != 2 {
		t.Fatalf("read %+v, want two members", block)
	}
	first, second := variables(block.Members[0].Type), variables(block.Members[1].Type)
	if len(first) == 0 || len(second) == 0 {
		t.Fatalf("a member signature names no variables: %s and %s", types.Print(block.Members[0].Type), types.Print(block.Members[1].Type))
	}
	if first[0] == second[0] {
		t.Fatalf("the two members share their first type variable: %s", first[0])
	}
}

// A file with a semantic error still parses: the foreign block is kept whole and
// the error belongs to the checker. Each source here is refused by the checker,
// and none of them is a syntax error.
func TestForeignBlockWithSemanticErrorsStillParses(t *testing.T) {
	sources := []string{
		// An unknown type name in a signature: S11.
		"import foreign js global { parse : Moment -> string }\nmain = ok(())",
		// A callback that can fail in a typed way: S19.
		"import foreign js global { onData : (bytes -> Effect<{}, (ParseError), unit>) -> Effect<{}, never, unit> }\nerror ParseError { }\nmain = ok(())",
		// A method with no receiver: S20.
		"import foreign js global { type Date, method stamp : Date }\nmain = ok(())",
		// A host the compiler does not know: S21.
		"import foreign jsx global { cosh : float -> float }\nmain = ok(())",
		// Two members of one name: S7.
		"import foreign js global { cosh : float -> float, cosh : float -> float }\nmain = ok(())",
	}
	for _, source := range sources {
		file, diagnostics := syntax.Parse("semantic.quill", source)
		if len(diagnostics) != 0 {
			t.Errorf("a file with a semantic error did not parse: %v\n%s", diagnostics, source)
			continue
		}
		found := false
		for _, declaration := range file.Declarations {
			if _, ok := declaration.(*syntax.ForeignDecl); ok {
				found = true
			}
		}
		if !found {
			t.Errorf("the foreign declaration was dropped from a file that parsed:\n%s", source)
		}
	}
}

// An ordinary module import still cannot carry pub; only P19d foreign blocks may
// (design.md#foreign-export). The production corpus already proves pub foreign parses.
func TestOrdinaryImportCannotBeMarkedPub(t *testing.T) {
	_, diagnostics := syntax.Parse("import.quill", `pub import "lib.quill" { value }`)
	if len(diagnostics) == 0 {
		t.Fatal("pub on an ordinary import was accepted")
	}
	if !strings.Contains(diagnostics[0].Message, "import cannot be marked pub") {
		t.Fatalf("diagnostic = %q, want import cannot be marked pub", diagnostics[0].Message)
	}
}

// The grammar says what a foreign block is, and the parser must not read more than
// it says. Each case is a shape the grammar cannot derive.
func TestForeignDeclarationRejectsWhatTheGrammarCannotDerive(t *testing.T) {
	cases := []struct {
		name   string
		source string
	}{
		{"no host", "import foreign \"pkg\" { f : int }\n"},
		{"a module import through foreign", "import foreign global { f : int }\n"},
		{"no target", "import foreign js { f : int }\n"},
		{"an unknown target word", "import foreign js everywhere { f : int }\n"},
		{"a marker with no name", "import foreign js global { method : int }\n"},
		{"a name with no type", "import foreign js global { format }\n"},
		{"an alias with no name", "import foreign js global { f : int as }\n"},
		{"a type with no name", "import foreign js global { type }\n"},
		{"a lower-case type member", "import foreign js global { type date }\n"},
		{"no brace list", "import foreign js global\n"},
		{"an unclosed block", "import foreign js global { f : int\n"},
		{"a marker on a type member", "import foreign js global { method type Date }\n"},
		{"a marker in a runtime block", "import runtime { effect f : int }\n"},
		{"a method in a runtime block", "import runtime { method f : int -> int }\n"},
		{"an assume in a runtime block", "import runtime { assume f : int }\n"},
		{"a host on a runtime block", "import runtime js { f : int }\n"},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, diagnostics := syntax.Parse("bad.quill", test.source); len(diagnostics) == 0 {
				t.Fatalf("the parser accepted %q", strings.TrimSpace(test.source))
			}
		})
	}
}

// variables lists the type variables a written type names, in the order they
// appear, so two members can be compared without printing their whole shape.
func variables(t types.Type) []string {
	var out []string
	var walk func(types.Type)
	walk = func(t types.Type) {
		switch x := t.(type) {
		case types.Var:
			out = append(out, x.Name)
		case types.RowVar:
			out = append(out, x.Name)
		case types.Apply:
			for _, arg := range x.Args {
				walk(arg)
			}
		case types.ApplyVar:
			for _, arg := range x.Args {
				walk(arg)
			}
		case types.Func:
			for _, parameter := range x.Parameters() {
				walk(parameter)
			}
			walk(x.Result())
		case types.RecordType:
			walk(x.Row())
		case types.RowExtend:
			walk(x.Value())
			walk(x.Tail())
		case types.RowCase:
			walk(x.Value())
			walk(x.Tail())
		}
	}
	walk(t)
	return out
}

// A runtime block binds the compiler's runtime: its members are functions and
// opaque types, and a pub block exports them like a foreign one does.
func TestRuntimeBlockIsRead(t *testing.T) {
	file, diagnostics := syntax.Parse("runtime.quill", `
pub import runtime {
  type Scope,
  closeScope : (Scope, Exit<a>) -> Effect<{}, never, unit> as "ScopeClose"
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a runtime block was refused: %v", diagnostics)
	}
	block, ok := file.Declarations[0].(*syntax.ForeignDecl)
	if !ok || !block.Runtime || !block.Public || block.Host != syntax.JSHost || block.Path != "" || block.Global {
		t.Fatalf("block = %+v, want a public runtime block on the js host with no target", file.Declarations[0])
	}
	if got := block.Members[0].Kind; got != syntax.ForeignType {
		t.Errorf("Scope has kind %v, want ForeignType", got)
	}
	if member := block.Members[1]; member.Kind != syntax.ForeignEffect || member.JSName != "ScopeClose" {
		t.Errorf("closeScope = %+v, want a ForeignEffect bound to ScopeClose", member)
	}
}
