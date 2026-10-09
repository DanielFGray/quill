package syntax_test

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

func TestLiterateSourceBlanksMarkdownAndFenceMarkers(t *testing.T) {
	source := "Title\r\n```text\r\nignored = 1\r\n```\r\n```quill\r\nx = 1\r\n````\r\nTail\r\n"
	tokens, diagnostics := syntax.Lex("doc.quill.md", source)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	var names []string
	for _, token := range tokens {
		if token.Kind == syntax.LowerName {
			names = append(names, token.Text)
		}
	}
	if strings.Join(names, ",") != "x" {
		t.Fatalf("lower names are %v, want only x", names)
	}
	for _, token := range tokens {
		if token.Kind == syntax.LowerName && token.Text == "x" {
			if token.Span.Start.Line != 6 || token.Span.Start.Column != 1 {
				t.Fatalf("x starts at %d:%d, want 6:1", token.Span.Start.Line, token.Span.Start.Column)
			}
		}
	}
}

func TestLiterateFenceMatchingAndUnclosedDiagnostic(t *testing.T) {
	cases := []struct {
		name, source string
		wantNames    string
		wantError    bool
	}{
		{"long opener accepts longer closer", "````quill  \na = 1\n`````\n", "a", false},
		{"other info string is prose", "```go\na = 1\n```\n", "", false},
		{"capitalized info string is prose", "```Quill\na = 1\n```\n", "", false},
		{"quill title is prose", "```quill title=x\na = 1\n```\n", "", false},
		{"bare fence is prose", "```\na = 1\n```\n", "", false},
		{"short closer does not close", "````quill\na = 1\n```\n", "a", true},
		{"indented quill fence", "  ```quill\na = 1\n  ``` \t\n", "a", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tokens, diagnostics := syntax.Lex("x.quill.md", c.source)
			var names []string
			for _, token := range tokens {
				if token.Kind == syntax.LowerName {
					names = append(names, token.Text)
				}
			}
			if strings.Join(names, ",") != c.wantNames {
				t.Fatalf("lower names are %v, want %q", names, c.wantNames)
			}
			if (len(diagnostics) != 0) != c.wantError {
				t.Fatalf("diagnostics: %v", diagnostics)
			}
			if c.wantError && (diagnostics[0].Token.Span.Start.Line != 1 || !strings.Contains(diagnostics[0].Message, "never closed")) {
				t.Fatalf("unclosed diagnostic: %v", diagnostics[0])
			}
		})
	}
}

func TestLiterateFenceOpenersInsideMarkdownBlocksStayProse(t *testing.T) {
	cases := []struct {
		name, source string
	}{
		{"backtick fence", "````text\n```quill\nhidden = 1\n````\n```quill\nshown = 1\n```\n"},
		{"tilde fence", "~~~text\n```quill\nhidden = 1\n~~~\n```quill\nshown = 1\n```\n"},
		{"HTML comment", "<!--\n```quill\nhidden = 1\n-->\n```quill\nshown = 1\n```\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			file, diagnostics := syntax.Parse("blocks.quill.md", c.source)
			if len(diagnostics) != 0 {
				t.Fatalf("diagnostics: %v", diagnostics)
			}
			if len(file.Declarations) != 1 {
				t.Fatalf("got %d declarations, want only shown", len(file.Declarations))
			}
			binding, ok := file.Declarations[0].(*syntax.ValueDecl)
			if !ok || binding.Name != "shown" {
				t.Fatalf("declaration is %#v, want shown", file.Declarations[0])
			}
		})
	}
}

func TestLiterateSourceBlanksInitialBOM(t *testing.T) {
	source := "\xef\xbb\xbf```quill\nx = 1\n```\n"
	file, diagnostics := syntax.Parse("bom.quill.md", source)
	if len(diagnostics) != 0 || len(file.Declarations) != 1 {
		t.Fatalf("got %d declarations and diagnostics %v", len(file.Declarations), diagnostics)
	}
}

func TestUnclosedLiterateFenceDiagnosticShowsOriginalLine(t *testing.T) {
	source := "# Title\n  ```quill\nx = 1\n"
	_, diagnostics := syntax.Parse("open.quill.md", source)
	if len(diagnostics) != 1 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	diagnostic := diagnostics[0]
	if got := diagnostic.Token.Span.Start; got.Line != 2 || got.Column != 3 {
		t.Fatalf("diagnostic at %d:%d, want 2:3", got.Line, got.Column)
	}
	if diagnostic.SourceLine != "  ```quill" {
		t.Fatalf("snippet is %q, want original opening line", diagnostic.SourceLine)
	}
}

func TestLiterateSourcePreservesLengthOffsetsAndCRLF(t *testing.T) {
	source := "Heading\r\n```quill\r\nx = 1\r\n```\r\n"
	tokens, diagnostics := syntax.Lex("x.quill.md", source)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if tokens[0].Span.Start.Offset != strings.Index(source, "x =") || tokens[0].Span.Start.Line != 3 {
		t.Fatalf("first token starts at %+v", tokens[0].Span.Start)
	}
	for _, token := range tokens {
		if token.Kind == syntax.EOF && token.Span.Start.Offset != len(source) {
			t.Fatalf("EOF offset is %d, want %d", token.Span.Start.Offset, len(source))
		}
	}
}

func TestLiterateParseKeepsMarkdownLocation(t *testing.T) {
	source := "# Example\n\n```quill\nvalue = @\n```\n"
	_, diagnostics := syntax.Parse("example.quill.md", source)
	if len(diagnostics) == 0 {
		t.Fatal("expected a syntax diagnostic")
	}
	if got := diagnostics[0].Token.Span.Start; got.Line != 4 || got.Column != 9 {
		t.Fatalf("diagnostic starts at %d:%d, want 4:9", got.Line, got.Column)
	}
}
