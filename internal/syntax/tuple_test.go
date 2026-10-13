package syntax_test

import (
	"strings"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// TestTupleValuesParses two- and three-element tuples in value position.
func TestTupleValuesParse(t *testing.T) {
	file, diagnostics := syntax.Parse("tuple.quill", "x = (1, 2)\ny = (1, 2, 3)")
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	x := file.Declarations[0].(*syntax.ValueDecl).Body.(*syntax.Tuple)
	if len(x.Elements) != 2 {
		t.Fatalf("two-tuple has %d elements, want 2", len(x.Elements))
	}
	y := file.Declarations[1].(*syntax.ValueDecl).Body.(*syntax.Tuple)
	if len(y.Elements) != 3 {
		t.Fatalf("three-tuple has %d elements, want 3", len(y.Elements))
	}
}

// TestTupleTypeParses reads `(int, string)` as a tuple type, not a function.
func TestTupleTypeParses(t *testing.T) {
	file, diagnostics := syntax.Parse("tuple.quill", "x : (int, string)")
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	typ := file.Declarations[0].(*syntax.TypeSig).Type
	elements, isTuple := types.TupleElements(typ)
	if !isTuple || len(elements) != 2 {
		t.Fatalf("type = %s, want a two-element tuple", types.Print(typ))
	}
	if got := types.Print(typ); got != "(int, string)" {
		t.Fatalf("printed type = %s, want (int, string)", got)
	}
}

// TestTuplePatternParses reads `(p, q)` as a tuple pattern.
func TestTuplePatternParses(t *testing.T) {
	file, diagnostics := syntax.Parse("tuple.quill", "x = match a { (p, q) -> p }")
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	pattern := file.Declarations[0].(*syntax.ValueDecl).Body.(*syntax.MatchExpr).Arms[0].Pattern
	if pattern.Kind != syntax.TuplePattern || len(pattern.Elements) != 2 {
		t.Fatalf("pattern kind = %d with %d elements, want a two-element tuple pattern", pattern.Kind, len(pattern.Elements))
	}
}

// TestLambdaBeatsTuple pins the lookahead: `(a, b) -> e` is a two-parameter
// lambda, and `(a, b)` without an arrow is a tuple (design.md#tuples).
func TestLambdaBeatsTuple(t *testing.T) {
	file, diagnostics := syntax.Parse("tuple.quill", "f = (a, b) -> a\ng = (a, b)")
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	if lambda, ok := file.Declarations[0].(*syntax.ValueDecl).Body.(*syntax.Lambda); !ok || len(lambda.Parameters) != 2 {
		t.Fatalf("`(a, b) -> a` is %T, want a two-parameter lambda", file.Declarations[0].(*syntax.ValueDecl).Body)
	}
	if tuple, ok := file.Declarations[1].(*syntax.ValueDecl).Body.(*syntax.Tuple); !ok || len(tuple.Elements) != 2 {
		t.Fatalf("`(a, b)` is %T, want a two-element tuple", file.Declarations[1].(*syntax.ValueDecl).Body)
	}
}

// TestTupleArityFourRefused refuses a fourth element in a value, type, and
// pattern, with the message that says to use a record.
func TestTupleArityFourRefused(t *testing.T) {
	for _, source := range []string{
		"x = (1, 2, 3, 4)",
		"x : (int, int, int, int)",
		"x = match a { (a, b, c, d) -> a }",
	} {
		_, diagnostics := syntax.Parse("tuple.quill", source)
		if len(diagnostics) == 0 {
			t.Fatalf("%q accepted, want refused", source)
		}
		if !strings.Contains(diagnostics[0].Message, "tuples have at most three elements") {
			t.Fatalf("%q: message = %q, want the arity message", source, diagnostics[0].Message)
		}
	}
}

func TestUnclosedTupleTypeReportsAtItsOpening(t *testing.T) {
	source := "x : (int, string,\n  bool,\n  next : (int, string)"
	_, diagnostics := syntax.Parse("tuple.quill", source)
	if len(diagnostics) == 0 {
		t.Fatal("unclosed tuple type parsed, want a diagnostic")
	}
	if got := diagnostics[0].Production; got != "P23b TupleType" {
		t.Fatalf("production = %q, want P23b TupleType", got)
	}
	if got := diagnostics[0].Token.Span.Start.Line; got != 1 {
		t.Fatalf("diagnostic line = %d, want tuple opening line 1", got)
	}
}

func TestTupleOnInvalidPredicateReportsAtTheRange(t *testing.T) {
	source := "alias check(user, path) = user .. (user, path)\nnext = true"
	_, diagnostics := syntax.Parse("tuple.quill", source)
	if len(diagnostics) == 0 {
		t.Fatal("range is not a predicate alias body, want a diagnostic")
	}
	if got := diagnostics[0].Production; got != "P14i PredicateAlias" {
		t.Fatalf("production = %q, want P14i PredicateAlias", got)
	}
	if got := diagnostics[0].Token.Span.Start.Line; got != 1 {
		t.Fatalf("diagnostic line = %d, want range line 1", got)
	}
}

// TestParenthesisedStaysParenthesised pins that `(x)` and `()` keep their old
// meaning: a parenthesised expression and unit.
func TestParenthesisedStaysParenthesised(t *testing.T) {
	file, diagnostics := syntax.Parse("tuple.quill", "x = (1)\ny = ()")
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	if _, ok := file.Declarations[0].(*syntax.ValueDecl).Body.(*syntax.Tuple); ok {
		t.Fatalf("`(1)` parsed as a tuple, want a parenthesised literal")
	}
	if lit, ok := file.Declarations[1].(*syntax.ValueDecl).Body.(*syntax.Literal); !ok || lit.Kind != syntax.Unit {
		t.Fatalf("`()` parsed as %T, want unit", file.Declarations[1].(*syntax.ValueDecl).Body)
	}
}
