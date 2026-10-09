package inspect

import "testing"

func TestRenderDiagnosticSourceAndCaret(t *testing.T) {
	tests := []struct {
		name       string
		diagnostic Diagnostic
		files      []SourceFile
		want       string
	}{
		{
			name:       "single line",
			diagnostic: renderDiagnostic("file.quill", 1, 5, 1, 8),
			files:      []SourceFile{{Name: "file.quill", Source: "abc def"}},
			want:       "file.quill:1:5: problem\nabc def\n    ^^^",
		},
		{
			name:       "multi-line span",
			diagnostic: renderDiagnostic("file.quill", 1, 3, 2, 2),
			files:      []SourceFile{{Name: "file.quill", Source: "abcdef\nxyz"}},
			want:       "file.quill:1:3: problem\nabcdef\n  ^^^^",
		},
		{
			name:       "tab",
			diagnostic: renderDiagnostic("file.quill", 1, 3, 1, 4),
			files:      []SourceFile{{Name: "file.quill", Source: "a\tb"}},
			want:       "file.quill:1:3: problem\na    b\n     ^",
		},
		{
			name:       "missing file",
			diagnostic: renderDiagnostic("missing.quill", 1, 2, 1, 3),
			want:       "missing.quill:1:2: problem",
		},
		{
			name:       "end of line",
			diagnostic: renderDiagnostic("file.quill", 1, 4, 1, 4),
			files:      []SourceFile{{Name: "file.quill", Source: "abc"}},
			want:       "file.quill:1:4: problem\nabc\n   ^",
		},
		{
			// Columns count runes, so the two-byte é and ö each take one column.
			name:       "multibyte runes before and inside the span",
			diagnostic: renderDiagnostic("file.quill", 1, 7, 1, 12),
			files:      []SourceFile{{Name: "file.quill", Source: "héllo wörld"}},
			want:       "file.quill:1:7: problem\nhéllo wörld\n      ^^^^^",
		},
		{
			// The end column is past the line's last rune, so the caret stops at the line.
			name:       "span ends past the end of its line",
			diagnostic: renderDiagnostic("file.quill", 1, 2, 1, 10),
			files:      []SourceFile{{Name: "file.quill", Source: "abc"}},
			want:       "file.quill:1:2: problem\nabc\n ^^",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := Render([]Diagnostic{test.diagnostic}, test.files); got != test.want {
				t.Fatalf("Render() = %q, want %q", got, test.want)
			}
		})
	}
}

func renderDiagnostic(file string, startLine, startCol, endLine, endCol int) Diagnostic {
	return Diagnostic{
		File:    file,
		Message: "problem",
		Span: Span{
			Start: Position{Line: startLine, Col: startCol},
			End:   Position{Line: endLine, Col: endCol},
		},
	}
}
