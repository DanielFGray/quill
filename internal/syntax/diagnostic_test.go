package syntax_test

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

func TestDiagnosticErrorPrintsRelatedBlock(t *testing.T) {
	_, diagnostics := syntax.Parse("unclosed-call.quill", "f = id(1\ng = 2\n")
	if len(diagnostics) == 0 {
		t.Fatal("parse succeeded without the closing parenthesis")
	}
	want := "unclosed-call.quill:1:9: expected P41 Args, found \"g\" (LowerName): use ) here\n" +
		"f = id(1\n" +
		"        ^\n" +
		"unclosed-call.quill:1:7: this ( is never closed\n" +
		"f = id(1\n" +
		"      ^"
	if got := diagnostics[0].Error(); got != want {
		t.Errorf("Error() =\n%s\nwant\n%s", got, want)
	}
}

func TestDiagnosticErrorWithoutRelatedPrintsOneBlock(t *testing.T) {
	_, diagnostics := syntax.Parse("same-line.quill", "f = id(1 2)\n")
	if len(diagnostics) == 0 {
		t.Fatal("parse succeeded without the comma")
	}
	got := diagnostics[0].Error()
	if n := strings.Count(got, "\n"); n != 2 {
		t.Errorf("Error() has %d newlines, want 2 (message, source line, caret):\n%s", n, got)
	}
}
