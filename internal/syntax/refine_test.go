package syntax_test

import (
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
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

// A named refinement may take a record as its base: the braced field list after
// `=` is a BracedType, not a nominal TypeDecl, when `where` follows
// (doc/grammar.md P14, P23a).
func TestRefinedDeclOverRecordParses(t *testing.T) {
	file, diagnostics := syntax.Parse("refine.quill", "type Range = { start: int, end: int } where r -> r.start < r.end")
	if len(diagnostics) != 0 {
		t.Fatalf("%v", diagnostics)
	}
	want := "refined Range={start:int|{end:int|never}} where r -> <(select(name(r),start),select(name(r),end))"
	if got := describeFile(file); got != want {
		t.Fatalf("AST = %s, want %s", got, want)
	}
	decl := file.Declarations[0].(*syntax.RefinedDecl)
	if decl.Name != "Range" || decl.Binder != "r" {
		t.Fatalf("decl = %+v", decl)
	}
	if got := types.Print(decl.Base); got != "{ end: int, start: int }" {
		t.Fatalf("base = %s, want a closed record", got)
	}
}

// A `>` or `>=` comparison inside an inline refinement that sits in a type
// argument parses as the comparison, not as the closing angle: the parser reads
// `Effect<r, e, int where p -> p > 0>` and the argument still closes at its `>`
// (doc/grammar.md section 2, inline refinements).
func TestComparisonInTypeArgumentRefinementParses(t *testing.T) {
	for source, operator := range map[string]string{
		"f : Effect<r, e, int where p -> p > 0>":  ">",
		"f : Effect<r, e, int where p -> p >= 0>": ">=",
		"f : Effect<r, e, int where p -> p < 1>":  "<",
	} {
		file, diagnostics := syntax.Parse("refine.quill", source)
		if len(diagnostics) != 0 {
			t.Fatalf("%s: %v", source, diagnostics)
		}
		app := file.Declarations[0].(*syntax.TypeSig).Type.(types.Apply)
		if len(app.Args) != 3 {
			t.Fatalf("%s: Effect has %d arguments, want 3", source, len(app.Args))
		}
		inline, inlineBase, ok := types.WhereOuter(app.Args[2])
		if !ok {
			t.Fatalf("%s: third argument is %T, want an inline refinement", source, app.Args[2])
		}
		predicate, ok := inline.Predicate.(types.PredBinary)
		if !ok || predicate.Op != operator {
			t.Fatalf("%s: predicate is %#v, want a %s comparison", source, inline.Predicate, operator)
		}
		if !types.Equal(inlineBase, types.Int) {
			t.Fatalf("%s: base = %s, want int", source, types.Print(inlineBase))
		}
	}
}

// The form that carried no comparison keeps parsing: the closing angle is still
// read as the closer when nothing follows it that can begin an operand.
func TestComparisonlessRefinementStillParses(t *testing.T) {
	file, diagnostics := syntax.Parse("refine.quill", "f : Effect<r, e, bool where b -> b => mayRead(path)>")
	if len(diagnostics) != 0 {
		t.Fatalf("the comparisonless refinement must keep parsing: %v", diagnostics)
	}
	inline := file.Declarations[0].(*syntax.TypeSig).Type.(types.Apply).Args[2]
	if got := types.Print(inline); got != "bool where b -> b => mayRead(path)" {
		t.Fatalf("inline prints as %q, want the implication", got)
	}
}

// `where` now stands in a type position for an inline refinement: a structural
// predicate-qualified type `bool where b -> b => c`, distinct from the nominal
// `type Name = T where x -> e` (design.md#refined-types-are-nominal). The parser accepts the
// form wherever a type is written and leaves validity to the checker.
func TestInlineWhereParsesInTypePosition(t *testing.T) {
	file, diagnostics := syntax.Parse("refine.quill", "f : string -> bool where b -> b => isPublic(path)")
	if len(diagnostics) != 0 {
		t.Fatalf("%v", diagnostics)
	}
	decl := file.Declarations[0].(*syntax.TypeSig)
	function, ok := decl.Type.(types.Func)
	if !ok {
		t.Fatalf("signature type is %T, want a function", decl.Type)
	}
	result := function.Result()
	inline, inlineBase, ok := types.WhereOuter(result)
	if !ok {
		t.Fatalf("result type is %T, want an inline refinement", result)
	}
	if !types.Equal(inlineBase, types.Bool) {
		t.Fatalf("inline base = %s, want bool", types.Print(inlineBase))
	}
	if inline.Binder != "b" {
		t.Fatalf("binder = %s, want b", inline.Binder)
	}
	if got := types.Print(result); got != "bool where b -> b => isPublic(path)" {
		t.Fatalf("inline prints as %q, want the result fact", got)
	}

	// A where clause in any type position parses: result type, parameter, field,
	// alias target, binding annotation.
	accepted := []string{
		"f:(int where p -> p > 0) -> int",
		"f:int -> int where p -> p > 0",
		"x:{port:int where p -> p > 0}",
		"alias Positive = int where p -> p > 0",
		"x:int where p -> p > 0",
	}
	for _, source := range accepted {
		if _, diagnostics := syntax.Parse("refine.quill", source); len(diagnostics) != 0 {
			t.Errorf("%s: inline where must parse, got %v", source, diagnostics)
		}
	}
}

// A parser is not a checker: a value that flows into a refined type without a
// check still parses. The subtyping rule belongs to the checker.
func TestParserDoesNotEnforceRefinementSubtyping(t *testing.T) {
	source := `type Port = int where p -> p >= 0
accept : Port -> int
accept = p -> p
main = ok(accept(3000))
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

// A predicate alias names a predicate over value parameters: `alias mayRead(user,
// path) = P` (design.md#predicate-aliases). It is the LowerName form of `alias`, beside the
// UpperName type alias, and its body is a predicate.
func TestPredicateAliasParses(t *testing.T) {
	file, diagnostics := syntax.Parse("alias.quill", "alias mayRead(user, path) = isPublic(path) or owns(user, path)")
	if len(diagnostics) != 0 {
		t.Fatalf("%v", diagnostics)
	}
	decl, ok := file.Declarations[0].(*syntax.PredicateAliasDecl)
	if !ok {
		t.Fatalf("declaration is %T, want PredicateAliasDecl", file.Declarations[0])
	}
	if decl.Name != "mayRead" || len(decl.Params) != 2 || decl.Params[0] != "user" || decl.Params[1] != "path" {
		t.Fatalf("decl = %+v", decl)
	}
	if got := types.PredicateString(decl.Body, nil); got != "isPublic(path) or owns(user, path)" {
		t.Fatalf("body = %q", got)
	}
}
