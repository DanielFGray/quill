package syntax_test

import (
	"slices"
	"strings"
	"testing"

	"quill/internal/syntax"
)

func TestLexOperatorsAndComments(t *testing.T) {
	for _, c := range []struct {
		source string
		want   []syntax.Kind
		texts  []string
	}{
		{"-> * / % + - ++ == != < <= > >=", []syntax.Kind{syntax.Arrow, syntax.Star, syntax.Slash, syntax.Percent, syntax.Plus, syntax.Minus, syntax.Concat, syntax.Equal, syntax.NotEqual, syntax.Less, syntax.LessEqual, syntax.Greater, syntax.GreaterEqual, syntax.EOF}, []string{"->", "*", "/", "%", "+", "-", "++", "==", "!=", "<", "<=", ">", ">=", ""}},
		{"a--b\nc - -d", []syntax.Kind{syntax.LowerName, syntax.LowerName, syntax.Minus, syntax.Minus, syntax.LowerName, syntax.EOF}, []string{"a", "c", "-", "-", "d", ""}},
		{"1 2.0 3.x", []syntax.Kind{syntax.IntLit, syntax.FloatLit, syntax.IntLit, syntax.Dot, syntax.LowerName, syntax.EOF}, []string{"1", "2.0", "3", ".", "x", ""}},
		{"... . . .", []syntax.Kind{syntax.Ellipsis, syntax.Dot, syntax.Dot, syntax.Dot, syntax.EOF}, []string{"...", ".", ".", ".", ""}},
	} {
		tokens, diagnostics := syntax.Lex("lex.quill", c.source)
		if len(diagnostics) != 0 {
			t.Fatal(diagnostics)
		}
		var kinds []syntax.Kind
		var texts []string
		for _, token := range tokens {
			kinds = append(kinds, token.Kind)
			texts = append(texts, token.Text)
		}
		if !slices.Equal(kinds, c.want) || !slices.Equal(texts, c.texts) {
			t.Fatalf("%q: kinds=%v texts=%v", c.source, kinds, texts)
		}
	}
}

func TestLexVocabularyAndLocations(t *testing.T) {
	source := "service type error main do provide match true false Effect never int string bool float unit bytes foreign\nλ = 1"
	tokens, diagnostics := syntax.Lex("names.quill", source)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	want := []syntax.Kind{syntax.Service, syntax.Type, syntax.Error, syntax.Main, syntax.Do, syntax.Provide, syntax.Match, syntax.True, syntax.False, syntax.Effect, syntax.Never, syntax.Int, syntax.String, syntax.Bool, syntax.Float, syntax.Unit, syntax.Bytes, syntax.LowerName, syntax.LowerName, syntax.Assign, syntax.IntLit, syntax.EOF}
	var got []syntax.Kind
	for _, token := range tokens {
		got = append(got, token.Kind)
	}
	if !slices.Equal(got, want) {
		t.Fatalf("kinds=%v", got)
	}
	if tokens[19].Span.Start.Line != 2 || tokens[19].Span.Start.Column != 3 || tokens[19].Text != "=" {
		t.Fatalf("rune column=%+v", tokens[19])
	}
}

func TestLocatedDiagnosticsAndRecovery(t *testing.T) {
	for _, c := range []struct {
		source, production, token string
		line, column              int
	}{
		{`x="open`, "P6 StringLit", `"open`, 1, 3},
		{"x=do{ok(1)", "P35 DoBlock", "", 1, 11},
		{"x=1+", "P44 Atom", "", 1, 5},
		{"x=main", "P44 Atom", "main", 1, 3},
		{`x="bad\q"`, "P10 Escape", `\q`, 1, 7},
		// A body that is no predicate is pointed at where it starts.
		{"alias go(x) = f(y -> y)", "P14i PredicateAlias", "f", 1, 15},
		{"service s : { m: int -> int requires f(y -> y) }", "P20 FunctionType", "f", 1, 38},
	} {
		_, diagnostics := syntax.Parse("bad.quill", c.source)
		if len(diagnostics) != 1 {
			t.Fatalf("%q: count=%d, want 1: %v", c.source, len(diagnostics), diagnostics)
		}
		d := diagnostics[0]
		if d.Production != c.production || d.Token.Text != c.token || d.Token.Span.Start.Line != c.line || d.Token.Span.Start.Column != c.column {
			t.Fatalf("%q: diagnostic=%+v", c.source, d)
		}
		if !strings.Contains(d.Error(), "bad.quill:") || d.SourceLine != c.source {
			t.Fatalf("diagnostic lost source/location: %s", d.Error())
		}
	}
	source := "a=+\nb=)\nc=main\ngood=1"
	file, diagnostics := syntax.Parse("three.quill", source)
	if len(diagnostics) != 3 {
		t.Fatalf("got %d errors, want 3: %v", len(diagnostics), diagnostics)
	}
	for i, d := range diagnostics {
		if d.Token.Span.Start.Line != i+1 {
			t.Fatalf("error %d at line %d", i, d.Token.Span.Start.Line)
		}
	}
	if got := describeFile(file); got != "value good=int(1)" {
		t.Fatalf("recovery = %s", got)
	}
	long := strings.Repeat("a", 100000)
	_, diagnostics = syntax.Parse("long.quill", "x="+long+" +")
	if len(diagnostics) != 1 || diagnostics[0].SourceLine != "x="+long+" +" || !strings.Contains(diagnostics[0].Error(), long) {
		t.Fatal("a diagnostic did not preserve the whole source line")
	}
}
