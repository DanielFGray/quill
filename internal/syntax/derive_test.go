package syntax_test

import (
	"strings"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// A derive clause lowers to one implementation per protocol, placed right after
// its declaration, with the declaration's own head and a context for each parameter.
func TestDeriveClauseLowersToImplementationPerProtocol(t *testing.T) {
	file, diagnostics := syntax.Parse("box.quill", "type Box<a> = | Box { value: a } derive (Decode, Encode)")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if len(file.Declarations) != 3 {
		t.Fatalf("the file has %d declarations, want the type and two implementations", len(file.Declarations))
	}
	declared := file.Declarations[0].(*syntax.TypeDecl)
	field := declared.Constructors[0].Fields[0].Type
	for i, protocol := range []string{"Decode", "Encode"} {
		derived, ok := file.Declarations[i+1].(*syntax.ImplementDecl)
		if !ok {
			t.Fatalf("declaration %d is %T, want an implementation", i+1, file.Declarations[i+1])
		}
		if derived.Protocol != protocol || derived.DerivedFrom != declared || len(derived.Methods) != 0 {
			t.Fatalf("implementation %d is %s derived from %p with %d methods, want %s derived from the type with none",
				i, derived.Protocol, derived.DerivedFrom, len(derived.Methods), protocol)
		}
		head, ok := derived.Args[0].(types.Apply)
		if !ok || head.Con.Name != "Box" || len(head.Args) != 1 || head.Args[0] != field {
			t.Fatalf("the head is %s, want Box applied to the declared parameter", types.Print(derived.Args[0]))
		}
		if len(derived.Context) != 1 || derived.Context[0].Protocol != protocol || derived.Context[0].Args[0] != field {
			t.Fatalf("the context is %v, want %s over the declared parameter", derived.Context, protocol)
		}
	}
}

func TestDeriveClauseFollowsRecordAndAllowsTrailingComma(t *testing.T) {
	file, diagnostics := syntax.Parse("point.quill", "type Point = { x: int, y: int } derive (Decode,)")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if len(file.Declarations) != 2 {
		t.Fatalf("the file has %d declarations, want the record and one implementation", len(file.Declarations))
	}
	if derived := file.Declarations[1].(*syntax.ImplementDecl); derived.Protocol != "Decode" || derived.Span.Start.Offset >= derived.Span.End.Offset {
		t.Fatalf("the implementation is %s with span %v", derived.Protocol, derived.Span)
	}
}

// `derive` is a LowerName everywhere but this clause, so a declaration that
// begins with the word is still a declaration.
func TestDeriveWordIsAValueNameWithoutParenthesis(t *testing.T) {
	file, diagnostics := syntax.Parse("value.quill", "type Flag = | On | Off\nderive = 1")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if len(file.Declarations) != 2 {
		t.Fatalf("the file has %d declarations, want the type and the value", len(file.Declarations))
	}
	if _, ok := file.Declarations[1].(*syntax.ValueDecl); !ok {
		t.Fatalf("the second declaration is %T, want a value", file.Declarations[1])
	}
}

func TestDeriveClauseRejectsEmptyList(t *testing.T) {
	_, diagnostics := syntax.Parse("empty.quill", "type Flag = | On derive ()")
	if len(diagnostics) == 0 {
		t.Fatal("an empty derive list parsed")
	}
	if !parseDiagnosticsMention(diagnostics, "P14j") {
		t.Fatalf("want a P14j diagnostic, got %v", diagnostics)
	}
}

func parseDiagnosticsMention(diagnostics []syntax.Diagnostic, production string) bool {
	for _, d := range diagnostics {
		if strings.Contains(d.Error(), production) {
			return true
		}
	}
	return false
}
