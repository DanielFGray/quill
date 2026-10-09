package syntax_test

import (
	"testing"

	"quill/internal/syntax"
)

// A rejects declaration is read as its diagnostic string and its braced body (P17f,
// grammar section 20). The body ends at the closing brace, so the next declaration
// starts after it.
func TestRejectsDeclarationReadsDiagnosticAndBody(t *testing.T) {
	file, diagnostics := syntax.Parse("rejects.quill", `rejects "mayRead" { file.readFile("ann", "notes.txt") }
after = 1
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if len(file.Declarations) != 2 {
		t.Fatalf("got %d declarations, want 2", len(file.Declarations))
	}
	decl, ok := file.Declarations[0].(*syntax.RejectsDecl)
	if !ok {
		t.Fatalf("got %T, want *syntax.RejectsDecl", file.Declarations[0])
	}
	if decl.Diagnostic != "mayRead" {
		t.Errorf("diagnostic is %q, want %q", decl.Diagnostic, "mayRead")
	}
	if decl.Body == nil {
		t.Errorf("body is nil")
	}
}

// The diagnostic is a string, so the escapes a string literal allows are read in it.
func TestRejectsDiagnosticReadsEscapes(t *testing.T) {
	file, diagnostics := syntax.Parse("rejects.quill", `rejects "say \"hi\"" { 1 }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if got := file.Declarations[0].(*syntax.RejectsDecl).Diagnostic; got != `say "hi"` {
		t.Errorf("diagnostic is %q, want %q", got, `say "hi"`)
	}
}

// `rejects` is an ordinary name when no string follows it.
func TestWordRejectsIsStillAValueName(t *testing.T) {
	file, diagnostics := syntax.Parse("values.quill", `rejects = 1
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if _, isRejects := file.Declarations[0].(*syntax.RejectsDecl); isRejects {
		t.Fatal("`rejects = 1` parsed as a rejects declaration")
	}
}

// A rejects form binds no name, so it cannot carry pub (P17f).
func TestPubRejectsIsRefused(t *testing.T) {
	_, diagnostics := syntax.Parse("rejects.quill", `pub rejects "x" { 1 }
`)
	if len(diagnostics) == 0 {
		t.Fatal("pub rejects was accepted")
	}
}

// `rejects` is a name wherever no string follows it, so a value named rejects can
// be read in an expression.
func TestRejectsIsAValueNameInAnExpression(t *testing.T) {
	file, diagnostics := syntax.Parse("values.quill", `rejects = 1
x = rejects + 1
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if len(file.Declarations) != 2 {
		t.Fatalf("got %d declarations, want 2", len(file.Declarations))
	}
	if _, isValue := file.Declarations[1].(*syntax.ValueDecl); !isValue {
		t.Fatalf("x = rejects + 1 parsed as %T, want a value", file.Declarations[1])
	}
}

// A type signature names `rejects` the same way it names any value: the colon
// after the word makes it a TypeSig, not a rejects form.
func TestRejectsDeclaresANameWithAType(t *testing.T) {
	file, diagnostics := syntax.Parse("values.quill", `rejects : int
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	sig, ok := file.Declarations[0].(*syntax.TypeSig)
	if !ok {
		t.Fatalf("got %T, want *syntax.TypeSig", file.Declarations[0])
	}
	if sig.Name != "rejects" {
		t.Errorf("signature names %q, want rejects", sig.Name)
	}
}

// The braces are required: a rejects form without them is a syntax error, not a
// value named rejects followed by a string.
func TestRejectsWithoutBracesIsRefused(t *testing.T) {
	_, diagnostics := syntax.Parse("rejects.quill", `rejects "x" = 1
`)
	if len(diagnostics) == 0 {
		t.Fatal("rejects without braces was accepted")
	}
}
