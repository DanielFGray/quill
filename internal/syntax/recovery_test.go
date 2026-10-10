package syntax_test

import (
	"testing"

	"quill/internal/syntax"
)

// A declaration that fails at its first token leaves the rest of its block for
// recovery to skip. The swapped `=` and name below put the failure on the line
// with the match, so the arm pattern `N { v: v }` looks like a declaration head
// to a recovery that ignores brackets. The file has one error, at the swap.
func TestRecoverySkipsTheBlockAnErrorLeftOpen(t *testing.T) {
	source := `type T = | E | N { v: int }
get : (t: T) -> int
get = t -> match t { E -> 0, N { v: v } -> v }
getIsOther : (t: T) -> int
= getIsOther t ->
  match t {
    E -> 1,
    N { v: v } -> v
  }
other = 2
`
	_, diagnostics := syntax.Parse("swap.quill", source)
	if len(diagnostics) != 1 {
		for _, d := range diagnostics {
			t.Errorf("diagnostic at %d:%d: %s", d.Token.Span.Start.Line, d.Token.Span.Start.Column, d.Message)
		}
		t.Fatalf("want exactly one diagnostic, got %d", len(diagnostics))
	}
	if line := diagnostics[0].Token.Span.Start.Line; line != 5 {
		t.Fatalf("diagnostic at line %d, want the swapped line 5", line)
	}
}

// A failed attempt that starts mid-line continues the declaration before it, so
// recovery must measure columns from that declaration. Each source below has one
// error, on the edited line, followed by a let chain at column 3. The chain must
// not restart as declarations: the file has one diagnostic.
func TestRecoveryMeasuresColumnsFromTheDeclarationBeforeAMidLineError(t *testing.T) {
	cases := []struct {
		name   string
		source string
		line   int
	}{
		{
			name: "deleted parenthesis in the parameters",
			source: `pub f = a, b) ->
  let x = g(a) in
  let y = h(b) in
  proof

pub g = 1
`,
			line: 1,
		},
		{
			name: "deleted let in the body",
			source: `pub f = (a) ->
  whole = g(a) in
  let x = g(a) in
  proof

pub g = 1
`,
			line: 2,
		},
		{
			// The declaration ends early at `y`. The indented `let` lines are not
			// declarations: they are the rest of the body, so recovery must skip them.
			name: "indented let lines after an early end",
			source: `f = x -> y
  let x = 1 in
  let z = 2 in
  z

g = 3
`,
			line: 2,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, diagnostics := syntax.Parse("chain.quill", c.source)
			if len(diagnostics) != 1 {
				for _, d := range diagnostics {
					t.Errorf("diagnostic at %d:%d: %s", d.Token.Span.Start.Line, d.Token.Span.Start.Column, d.Message)
				}
				t.Fatalf("want exactly one diagnostic, got %d", len(diagnostics))
			}
			if line := diagnostics[0].Token.Span.Start.Line; line != c.line {
				t.Fatalf("diagnostic at line %d, want the edited line %d", line, c.line)
			}
		})
	}
}
