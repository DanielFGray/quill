package syntax

import "testing"

func TestOpaqueTypeDeclaration(t *testing.T) {
	file, diagnostics := Parse("a.quill", "pub opaque type A = { n: int }\nopaque type B = | X | Y\nopaque = 1\n")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	a, b := file.Declarations[0].(*TypeDecl), file.Declarations[1].(*TypeDecl)
	if !a.Opaque || !a.Public || !b.Opaque || b.Public {
		t.Fatalf("A = %+v, B = %+v", a, b)
	}
	if a.Span.Start.Column != 1 || b.Span.Start.Column != 1 {
		t.Fatalf("spans start at columns %d and %d, want 1 and 1", a.Span.Start.Column, b.Span.Start.Column)
	}
	if value, ok := file.Declarations[2].(*ValueDecl); !ok || value.Name != "opaque" {
		t.Fatalf("a value named opaque parsed as %T", file.Declarations[2])
	}
}
