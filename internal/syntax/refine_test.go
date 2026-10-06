package syntax_test

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

// A refined type is declared as the right side of a named type declaration:
// `type Port = int where p -> p >= 0 and p < 65536`. The base is a simple type,
// the binder names the value the predicate reads, and the predicate is an
// ordinary expression held in the AST for the checker (design.md#no-silent-casts).
func TestRefinedDeclParses(t *testing.T) {
	file, diagnostics := syntax.Parse("refine.quill", "type Port = int where p -> p >= 0 and p < 65536")
	if len(diagnostics) != 0 {
		t.Fatalf("%v", diagnostics)
	}
	want := "refined Port=int where p -> and(>=(name(p),int(0)),<(name(p),int(65536)))"
	if got := describeFile(file); got != want {
		t.Fatalf("AST = %s, want %s", got, want)
	}
	decl := file.Declarations[0].(*syntax.RefinedDecl)
	if decl.Name != "Port" || decl.Binder != "p" {
		t.Fatalf("decl = %+v", decl)
	}
	if decl.Predicate == nil {
		t.Fatal("the predicate must reach the checker in the AST, not as source text")
	}
}

// `where` stands only on the right side of a named `type` declaration: an inline
// refinement has no value that can enter it before the decider and facts slices,
// so one is refused wherever else a type is written.
func TestWhereRejectedOutsideTypeDeclarations(t *testing.T) {
	cases := []string{
		"f:(int where p -> p > 0) -> int",
		"f:int -> int where p -> p > 0",
		"x:{port:int where p -> p > 0}",
		"alias Positive = int where p -> p > 0",
		"x:int where p -> p > 0",
	}
	for _, source := range cases {
		_, diagnostics := syntax.Parse("refine.quill", source)
		if len(diagnostics) == 0 {
			t.Fatalf("%s: inline where must be refused", source)
		}
		found := false
		for _, d := range diagnostics {
			if strings.Contains(d.Message, "where stands only on the right side of a named type declaration") {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s: want the where-only-in-declarations diagnostic, got %v", source, diagnostics)
		}
	}
}

// A parser is not a checker: a value that flows into a refined type without a
// check still parses. The subtyping rule belongs to the checker.
func TestParserDoesNotEnforceRefinementSubtyping(t *testing.T) {
	source := `type Port = int where p -> p >= 0
accept : Port -> int
accept = p -> p
main = succeed(accept(3000))
`
	if _, diagnostics := syntax.Parse("refine.quill", source); len(diagnostics) != 0 {
		t.Fatalf("the parser must not enforce the refinement rule: %v", diagnostics)
	}
}

// `not` is looser than comparison and tighter than `and` (design.md#fact-atoms): `not a == b`
// is `not (a == b)`, while `not a and b` is `(not a) and b`.
func TestNotBindsLooserThanComparison(t *testing.T) {
	file, diagnostics := syntax.Parse("refine.quill", "x = not a == b")
	if len(diagnostics) != 0 {
		t.Fatalf("%v", diagnostics)
	}
	if got := describeFile(file); got != "value x=not(==(name(a),name(b)))" {
		t.Fatalf("AST = %s", got)
	}
	file, diagnostics = syntax.Parse("refine.quill", "x = not a and b")
	if len(diagnostics) != 0 {
		t.Fatalf("%v", diagnostics)
	}
	if got := describeFile(file); got != "value x=and(not(name(a)),name(b))" {
		t.Fatalf("AST = %s", got)
	}
}
