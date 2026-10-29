package syntax

import "testing"

func TestFactDeclaration(t *testing.T) {
	file, diagnostics := Parse("a.quill", "pub fact canSee(who, post) = post.n > 0\nfact isOwnerOf(who, org)\nfact = 1\n")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	withBody, bodiless := file.Declarations[0].(*FactDecl), file.Declarations[1].(*FactDecl)
	if !withBody.Public || withBody.Body == nil || len(withBody.Params) != 2 {
		t.Fatalf("canSee = %+v", withBody)
	}
	if bodiless.Public || bodiless.Body != nil || bodiless.Name != "isOwnerOf" {
		t.Fatalf("isOwnerOf = %+v", bodiless)
	}
	if withBody.Span.Start.Column != 1 {
		t.Fatalf("pub fact span starts at column %d, want 1", withBody.Span.Start.Column)
	}
	if value, ok := file.Declarations[2].(*ValueDecl); !ok || value.Name != "fact" {
		t.Fatalf("a value named fact parsed as %T", file.Declarations[2])
	}
}

func TestFactBodyMustBeAPredicate(t *testing.T) {
	if _, diagnostics := Parse("a.quill", "fact f(x) = 1..2\n"); len(diagnostics) == 0 {
		t.Fatal("want a parse diagnostic")
	}
}
