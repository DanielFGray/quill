package syntax_test

import (
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// The five derivations of the angle-bracket amendment, each as an assertion.
func TestAngleBracketDerivations(t *testing.T) {
	annotation := func(t *testing.T, source string) types.Type {
		t.Helper()
		file, diagnostics := syntax.Parse("angle.quill", source)
		if len(diagnostics) != 0 {
			t.Fatalf("%q: %v", source, diagnostics)
		}
		return file.Declarations[len(file.Declarations)-1].(*syntax.TypeSig).Type
	}
	rejected := func(t *testing.T, source string) {
		t.Helper()
		if _, diagnostics := syntax.Parse("angle.quill", source); len(diagnostics) == 0 {
			t.Fatalf("%q parsed", source)
		}
	}

	t.Run("an application derives with angles and not with squares", func(t *testing.T) {
		if got := types.Print(annotation(t, "x : Effect<int, string, {}>")); got != "Effect<int, string, never>" {
			t.Fatalf("got %s", got)
		}
		rejected(t, "x : Effect[int, string, {}]")
	})
	t.Run("nested applications close with no space between the angles", func(t *testing.T) {
		got := annotation(t, "x : Effect<Ref<int>, never, {}>").(types.Apply)
		if inner, ok := got.Args[0].(types.Apply); !ok || inner.Con.Name != "Ref" {
			t.Fatalf("first argument is %T, want Ref applied", got.Args[0])
		}
		deep := annotation(t, "x : List<List<List<int>>>")
		if got := types.Print(deep); got != "List<List<List<int>>>" {
			t.Fatalf("got %s", got)
		}
	})
	t.Run("a type is never read as a comparison", func(t *testing.T) {
		file, diagnostics := syntax.Parse("angle.quill", "x : Ref<int>\nx = Ref.new(1)")
		if len(diagnostics) != 0 {
			t.Fatal(diagnostics)
		}
		if _, ok := file.Declarations[0].(*syntax.TypeSig); !ok {
			t.Fatalf("got %T, want a signature", file.Declarations[0])
		}
	})
	t.Run("a comparison in an expression is still one", func(t *testing.T) {
		for source, operator := range map[string]syntax.Kind{
			"x = a < b": syntax.Less, "x = a > b": syntax.Greater,
			"x = a <= b": syntax.LessEqual, "x = a >= b": syntax.GreaterEqual,
			"x : Ref<int> = a >= b": syntax.GreaterEqual,
		} {
			file, diagnostics := syntax.Parse("angle.quill", source)
			if len(diagnostics) != 0 {
				t.Fatalf("%q: %v", source, diagnostics)
			}
			binary, ok := file.Declarations[0].(*syntax.ValueDecl).Body.(*syntax.Binary)
			if !ok || binary.Operator != operator {
				t.Fatalf("%q did not parse as a %v comparison: %T", source, operator, file.Declarations[0].(*syntax.ValueDecl).Body)
			}
		}
	})
	t.Run("a closing angle may abut the equals sign", func(t *testing.T) {
		for _, source := range []string{
			"type T<a>= | Nil",
			"x : Ref<int>= Ref.new(1)",
			"x : Ref<Ref<int>>= Ref.new(Ref.new(1))",
			"let rec f : Effect<int, never, {}>= succeed(1)",
		} {
			file, diagnostics := syntax.Parse("angle.quill", source)
			if len(diagnostics) != 0 {
				t.Fatalf("%q: %v", source, diagnostics)
			}
			if len(file.Declarations) != 1 {
				t.Fatalf("%q read as %d declarations", source, len(file.Declarations))
			}
		}
	})
	t.Run("the list production does not collide with either", func(t *testing.T) {
		if got := types.Print(annotation(t, "x : List<int> -> List<List<string>>")); got != "List<int> -> List<List<string>>" {
			t.Fatalf("got %s", got)
		}
		file, diagnostics := syntax.Parse("angle.quill", "x : List<int> = Cons { head: 1 < 2, tail: Nil }")
		if len(diagnostics) != 0 {
			t.Fatalf("%v", diagnostics)
		}
		if len(file.Declarations) != 1 {
			t.Fatalf("read as %d declarations", len(file.Declarations))
		}
	})
}

// A split `>=` is undone when the parser backtracks over it, so a re-read sees
// the original token.
func TestSplitAngleSurvivesBacktracking(t *testing.T) {
	source := "x : Ref<int>= match a >= b { true -> Ref.new(1), false -> Ref.new(2) }"
	file, diagnostics := syntax.Parse("angle.quill", source)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	if len(file.Declarations) != 1 {
		t.Fatalf("read as %d declarations", len(file.Declarations))
	}
}
