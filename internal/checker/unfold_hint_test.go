package checker

import (
	"strings"
	"testing"
)

func diagnosticText(diags []Diagnostic) string {
	var text strings.Builder
	for _, d := range diags {
		text.WriteString(d.Message + "\n")
	}
	return text.String()
}

// A call unfolds in a match arm after it failed to unfold outside it, where the
// scrutinee is unknown. The failed attempt leaves no hint: the diagnostic names the
// recursive calls on the field, which never unfold, and not the call that did.
func TestUnfoldHintOmitsCallsThatUnfolded(t *testing.T) {
	_, diags := checkSource(t, `
type Chain = End | Link { next: Chain }

let rec twinA : (c: Chain) -> int = c -> match c {
  End -> 0,
  Link { next } -> (twinA(next) + 5) + twinA(next)
}

let rec twinB : (c: Chain) -> int = c -> match c {
  End -> 0,
  Link { next } -> twinB(next) + (twinB(next) + 6)
}

let rec twinsDiffer : (c: Chain) -> Proof<twinA(c) == twinB(c)>
  = c -> match c {
  End -> proof,
  Link { next } -> let rest = twinsDiffer(next) in proof
}
`)
	text := diagnosticText(diags)
	if !strings.Contains(text, "this proof must establish") {
		t.Fatalf("want the claim rejected, got %q", text)
	}
	if strings.Contains(text, "cannot unfold twinA(c)") || strings.Contains(text, "cannot unfold twinB(c)") {
		t.Errorf("twinA(c) and twinB(c) unfold in the arm, so neither is named as stuck: %q", text)
	}
	if !strings.Contains(text, "cannot unfold twinA(next)") {
		t.Errorf("twinA(next) never unfolds and must stay named: %q", text)
	}
}

// A call the run never unfolds keeps its hint.
func TestUnfoldHintNamesCallsThatStayFolded(t *testing.T) {
	_, diags := checkSource(t, `
type Chain = End | Link { next: Chain }

five : (c: Chain) -> int
five = c -> match c { End -> 0, Link { next } -> 5 }

stuck : (c: Chain) -> Proof<five(c) == 0>
stuck = c -> proof
`)
	text := diagnosticText(diags)
	if !strings.Contains(text, "cannot unfold five(c): a match scrutinee is not a known constructor") {
		t.Errorf("want the stuck call named, got %q", text)
	}
}
