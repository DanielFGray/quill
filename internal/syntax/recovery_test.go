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
