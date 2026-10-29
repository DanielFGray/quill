package syntax

import "testing"

func TestAssumeMarksASignature(t *testing.T) {
	file, diagnostics := Parse("a.quill", "assume f : int -> int\nf = x -> x\npub assume g : int -> int\ng = x -> x\n")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	plain, public := file.Declarations[0].(*TypeSig), file.Declarations[2].(*TypeSig)
	if !plain.Assume || plain.Public || plain.Name != "f" {
		t.Fatalf("assume f = %+v", plain)
	}
	if !public.Assume || !public.Public || public.Span.Start.Column != 1 {
		t.Fatalf("pub assume g = %+v, span starts at column %d", public, public.Span.Start.Column)
	}
}

func TestAssumeStaysAName(t *testing.T) {
	file, diagnostics := Parse("a.quill", "assume = 1\nx = assume(2, p)\n")
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if value, ok := file.Declarations[0].(*ValueDecl); !ok || value.Name != "assume" {
		t.Fatalf("a value named assume parsed as %T", file.Declarations[0])
	}
	if value, ok := file.Declarations[1].(*ValueDecl); !ok || value.Body.(*Call) == nil {
		t.Fatalf("assume(2, p) parsed as %T", file.Declarations[1])
	}
}

func TestAssumeWithoutSignatureIsRefused(t *testing.T) {
	if _, diagnostics := Parse("a.quill", "assume f : int -> int = x -> x\n"); len(diagnostics) == 0 {
		t.Fatal("want a parse diagnostic: assume stands before a signature")
	}
}

func TestAssumeMarksAForeignMember(t *testing.T) {
	source := "import foreign js global { assume size : string -> int, assume : int -> int, plain : int -> int }\n"
	file, diagnostics := Parse("a.quill", source)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	members := file.Declarations[0].(*ForeignDecl).Members
	if !members[0].Assume || members[0].Name != "size" {
		t.Fatalf("assume size = %+v", members[0])
	}
	if members[1].Assume || members[1].Name != "assume" {
		t.Fatalf("a member named assume = %+v", members[1])
	}
	if members[2].Assume {
		t.Fatalf("plain = %+v", members[2])
	}
}
