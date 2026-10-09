package syntax_test

import (
	"testing"

	"quill/internal/syntax"
)

// A test declaration is read as its name and body. The word `test` is read as
// the declaration only when a string follows it, so a value named test still
// parses as a value (P17e, grammar section 19).
func TestTestDeclarationReadsNameAndBody(t *testing.T) {
	file, diagnostics := syntax.Parse("tests.quill", `test "alerts post" = ok(1)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if len(file.Declarations) != 1 {
		t.Fatalf("got %d declarations, want 1", len(file.Declarations))
	}
	decl, ok := file.Declarations[0].(*syntax.TestDecl)
	if !ok {
		t.Fatalf("got %T, want *syntax.TestDecl", file.Declarations[0])
	}
	if decl.Name != "alerts post" {
		t.Errorf("name is %q, want %q", decl.Name, "alerts post")
	}
	if decl.Body == nil {
		t.Errorf("body is nil")
	}
}

// The name is a string, so the escapes a string literal allows are read in it.
func TestTestNameReadsEscapes(t *testing.T) {
	file, diagnostics := syntax.Parse("tests.quill", `test "say \"hi\"" = ok(1)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if got := file.Declarations[0].(*syntax.TestDecl).Name; got != `say "hi"` {
		t.Errorf("name is %q, want %q", got, `say "hi"`)
	}
}

// Two tests and a value between them: each declaration ends where the next begins.
func TestTestDeclarationsEndAtTheNextDeclaration(t *testing.T) {
	file, diagnostics := syntax.Parse("tests.quill", `test "first" = ok(1)
double = (n) -> n + n
test "second" = ok(2)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if len(file.Declarations) != 3 {
		t.Fatalf("got %d declarations, want 3", len(file.Declarations))
	}
	for i, want := range []string{"first", "", "second"} {
		decl, isTest := file.Declarations[i].(*syntax.TestDecl)
		if want == "" {
			if isTest {
				t.Errorf("declaration %d is a test, want a value", i)
			}
			continue
		}
		if !isTest || decl.Name != want {
			t.Errorf("declaration %d is %T, want test %q", i, file.Declarations[i], want)
		}
	}
}

// `test` is an ordinary name when no string follows it.
func TestWordTestIsStillAValueName(t *testing.T) {
	file, diagnostics := syntax.Parse("values.quill", `test = ok(1)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if _, isTest := file.Declarations[0].(*syntax.TestDecl); isTest {
		t.Fatal("`test = ok(1)` parsed as a test declaration")
	}
}

// A test is not exported, so it cannot carry pub (P17e).
func TestPubTestIsRefused(t *testing.T) {
	_, diagnostics := syntax.Parse("tests.quill", `pub test "x" = ok(1)
`)
	if len(diagnostics) == 0 {
		t.Fatal("pub test was accepted")
	}
}
