package gen

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/inspect"
)

// generateAccepted is Generate for the mutation tests: the program it returns holds only
// the lemmas the checker accepts, because a mutant expects one named diagnostic and a
// lemma the base program is rejected for would add another. A base the checker rejects
// for any other reason is an error, as an ungenerated program is.
func generateAccepted(data []byte) (*Result, *Stats, error) {
	r, s, err := Generate(data)
	if err != nil || len(r.Program.Lemmas) == 0 {
		return r, s, err
	}
	kept, _, failed := keepAccepted(r.Program)
	if failed != nil {
		return nil, s, fmt.Errorf("the base program is rejected: %s: %s", failed.Class, failed.Detail)
	}
	r.Program = kept
	return r, s, nil
}

// withLemma adds to the hand-written program the lemma "f0(a0) == claim" under
// requires a0 >= 0, and an entry that calls it on arg.
func withLemma(claim int64, arg int64) *Program {
	p := handWritten()
	call := mk(NCall, IntT(), intVar("a0")).named("f0")
	p.Lemmas = []*Func{{
		Name: "l0", Params: []Param{{Name: "a0", Type: IntT()}}, Result: ProofT(),
		Requires: compare(">=", intVar("a0"), intLit(0)),
		Claim:    compare("==", call, intLit(claim)),
		Body:     mk(NProof, ProofT()),
	}}
	entry := &Entry{Name: "e4", Type: IntT(), Body: mkLet(IntT(), "v0", mk(NCall, ProofT(), intLit(arg)).named("l0"), intLit(0))}
	p.Entries = append(p.Entries, entry)
	p.Main = append(p.Main, observe(entry, func() string { return "v1" }))
	return p
}

// TestEvaluatorFindsAFalseClaimFalse: f0(a) is 2a+1, so the claim "f0(a0) == 7" holds
// at 3 and fails at 4. A call outside the requires clause never reaches the evaluator: the
// validator refuses it.
func TestEvaluatorFindsAFalseClaimFalse(t *testing.T) {
	cases := []struct {
		arg  int64
		want *LemmaViolation
	}{
		{3, nil},
		{4, &LemmaViolation{Lemma: "l0", What: "claims"}},
	}
	for _, c := range cases {
		p := withLemma(7, c.arg)
		if err := p.Validate(); err != nil {
			t.Fatalf("arg %d: %v\n%s", c.arg, err, p.Source())
		}
		got, err := p.LemmaViolation()
		if err != nil {
			t.Fatal(err)
		}
		if (got == nil) != (c.want == nil) || got != nil && *got != *c.want {
			t.Errorf("arg %d: violation %v, want %v", c.arg, got, c.want)
		}
	}
}

// TestOracleDropsARejectedLemma runs the whole path on a lemma the checker rejects (its
// body does not unfold f0, so the claim is unproved): the oracle drops it and the
// program is ok, not a finding.
func TestOracleDropsARejectedLemma(t *testing.T) {
	p := withLemma(7, 3)
	got, calls := check(p)
	if got.Class != classOK || calls != 0 {
		t.Fatalf("oracle says %s with %d accepted lemma calls: %s\n%s", got.Class, calls, got.Detail, p.Source())
	}
}

// TestOracleRunsAnAcceptedLemma: f0(a) unfolds to a*2+1, so the checker accepts the
// claim, the checked run holds it, and the oracle counts the call.
func TestOracleRunsAnAcceptedLemma(t *testing.T) {
	p := withLemma(0, 3)
	call := mk(NCall, IntT(), intVar("a0")).named("f0")
	p.Lemmas[0].Claim = compare("==", call, bin("+", IntT(), bin("*", IntT(), intVar("a0"), lit(2)), lit(1)))
	got, calls := check(p)
	if got.Class != classOK || calls != 1 {
		t.Fatalf("oracle says %s with %d accepted lemma calls: %s\n%s", got.Class, calls, got.Detail, p.Source())
	}
}

// TestSettleLemmas gives settleLemmas, the classification of (evaluator verdict, checked
// run), every input shape by hand. The sweep never reaches the finding classes unless the
// checker is wrong, so a silent defect here would look like a clean sweep.
func TestSettleLemmas(t *testing.T) {
	p := withLemma(7, 3)
	p.Lemmas = append(p.Lemmas, &Func{Name: "l1", Params: p.Lemmas[0].Params, Result: ProofT(), Claim: p.Lemmas[0].Claim, Body: mk(NProof, ProofT())})
	refusal := func(lemma string) outcome {
		return outcome{classSoundness, "RefinementViolation: " + lemma + ` claims f0(a0) == 7; arguments {"a0":4}`}
	}
	claimsFalse := &LemmaViolation{Lemma: "l0", What: "claims"}
	cases := []struct {
		name     string
		expected *LemmaViolation
		got      outcome
		want     string
		// detail, when set, is a text the settled detail must hold.
		detail string
	}{
		{"both say the claim holds", nil, outcome{classOK, ""}, classOK, ""},
		{"evaluator false, run refuses the same lemma", claimsFalse, refusal("l0"), classLemmaUnsound, ""},
		{"evaluator false, run passes", claimsFalse, outcome{classOK, ""}, classLemmaDisagree, ""},
		{"evaluator false, run prints other lines", claimsFalse, outcome{classMismatch, "printed"}, classLemmaDisagree, ""},
		{"evaluator true, run refuses", nil, refusal("l0"), classLemmaDisagree, ""},
		{"evaluator false, run refuses another lemma", claimsFalse, refusal("l1"), classLemmaDisagree, ""},
		{"evaluator true, run fails on a refinement that is not a lemma", nil, outcome{classSoundness, "RefinementViolation: f1 requires p0 > 0"}, classSoundness, ""},
		{"evaluator false, run fails on a refinement that is not a lemma", claimsFalse, outcome{classSoundness, "RefinementViolation: f1 requires p0 > 0"}, classSoundness, "the evaluator also finds l0 claims false"},
		{"evaluator true, run crashes elsewhere", nil, outcome{classNodeError, "TypeError"}, classNodeError, ""},
		{"evaluator false, run crashes elsewhere", claimsFalse, outcome{classNodeError, "TypeError"}, classNodeError, "the evaluator also finds l0 claims false"},
		{"evaluator false, run times out", claimsFalse, outcome{classTimeout, "no result"}, classTimeout, "the evaluator also finds l0 claims false"},
	}
	for _, c := range cases {
		got := settleLemmas(p, c.got, c.expected)
		if got.Class != c.want {
			t.Errorf("%s: class %s, want %s (%s)", c.name, got.Class, c.want, got.Detail)
		}
		if c.detail != "" && !strings.Contains(got.Detail, c.detail) {
			t.Errorf("%s: detail %q lacks %q", c.name, got.Detail, c.detail)
		}
	}
}

// TestViolationLineOnRealStderr takes node's stderr from a checked run. The emitted claim
// is edited to be false (the checker would never accept that lemma, so this stands in for
// a checker defect), and the entry that calls the lemma throws when the module loads.
func TestViolationLineOnRealStderr(t *testing.T) {
	p := withLemma(0, 3)
	p.Lemmas[0].Claim = compare("==", mk(NCall, IntT(), intVar("a0")).named("f0"), bin("+", IntT(), bin("*", IntT(), intVar("a0"), lit(2)), lit(1)))
	want, err := p.Evaluate()
	if err != nil {
		t.Fatal(err)
	}
	dir, _, failed := build(p)
	if failed != nil {
		t.Fatalf("%s: %s", failed.Class, failed.Detail)
	}
	defer os.RemoveAll(dir)
	patched := false
	files, _ := filepath.Glob(filepath.Join(dir, "*.js"))
	for _, path := range files {
		source, _ := os.ReadFile(path)
		if edited := strings.Replace(string(source), "* 2 + 0) + 1)", "* 2 + 0) + 2)", 1); edited != string(source) {
			patched = true
			os.WriteFile(path, []byte(edited), 0o644)
		}
	}
	if !patched {
		t.Fatal("the emitted claim has a form this test does not expect; update the edit")
	}
	script := filepath.Join(dir, "run.mjs")
	os.WriteFile(script, []byte(runner), 0o644)
	got := runNode(dir, script, want)
	if want := `RefinementViolation: l0 claims f0(a0) == a0 * 2 + 1; arguments {"a0":3}`; got.Class != classSoundness || got.Detail != want {
		t.Fatalf("run gave %s: %.200q", got.Class, got.Detail)
	}
	if name, ok := p.lemmaNamed(got.Detail); !ok || name != "l0" {
		t.Fatalf("lemmaNamed(%q) = %q, %v", got.Detail, name, ok)
	}
	if settled := settleLemmas(p, got, &LemmaViolation{Lemma: "l0", What: "claims"}); settled.Class != classLemmaUnsound {
		t.Fatalf("settled as %s", settled.Class)
	}
	if settled := settleLemmas(p, got, nil); settled.Class != classLemmaDisagree {
		t.Fatalf("settled as %s", settled.Class)
	}
}

// TestRejectedLemmasArePlacedByThePrintersRanges: a diagnostic on a lemma's signature
// line and one on its body line both blame the lemma; one in the function it is about,
// one in an entry that calls it, and one of the parse phase blame no lemma.
func TestRejectedLemmasArePlacedByThePrintersRanges(t *testing.T) {
	p := withLemma(7, 3)
	source, declarations := p.SourceDeclarations()
	if source != p.Source() {
		t.Fatal("SourceDeclarations printed other text than Source")
	}
	lines := map[string]Declaration{}
	for _, d := range declarations {
		lines[d.Name] = d
	}
	lemma, subject, entry := lines["l0"], lines["f0"], lines["e4"]
	at := func(phase string, line int) []inspect.Diagnostic {
		return []inspect.Diagnostic{{Phase: phase, Span: inspect.Span{Start: inspect.Position{Line: line}}}}
	}
	cases := []struct {
		name        string
		diagnostics []inspect.Diagnostic
		want        bool
	}{
		{"the lemma's signature", at(inspect.PhaseCheck, lemma.First), true},
		{"the lemma's body", at(inspect.PhaseCheck, lemma.Last), true},
		{"the function the lemma is about", at(inspect.PhaseCheck, subject.First), false},
		{"the function's body", at(inspect.PhaseCheck, subject.Last), false},
		{"an entry that calls the lemma", at(inspect.PhaseCheck, entry.Last), false},
		{"the blank line before the lemma", at(inspect.PhaseCheck, lemma.First-1), false},
		{"a parse error on the lemma's line", at(inspect.PhaseParse, lemma.First), false},
	}
	for _, c := range cases {
		got := rejectedLemmas(p, c.diagnostics)["l0"]
		if got != c.want {
			t.Errorf("%s: rejected %v, want %v (lemma lines %d-%d)", c.name, got, c.want, lemma.First, lemma.Last)
		}
	}
	lineText := strings.Split(source, "\n")
	if !strings.HasPrefix(lineText[lemma.First-1], "l0 : ") || !strings.HasPrefix(lineText[lemma.Last-1], "l0 = ") {
		t.Errorf("the lemma's range %d-%d holds %q and %q", lemma.First, lemma.Last, lineText[lemma.First-1], lineText[lemma.Last-1])
	}
}

// TestSplitFollowsTheBodyThroughALetAndAnOperator: the body is
// `let v = f1(p0) in -(if v == 1 then 3 else 4)`. The branch sits under an operator and
// reads the let's name, so the proof splits on the condition with the name replaced by
// the call: `if f1(a0) == 1`.
func TestSplitFollowsTheBodyThroughALetAndAnOperator(t *testing.T) {
	call := mk(NCall, IntT(), intVar("p0")).named("f1")
	branch := mk(NIf, IntT(), compare("==", intVar("v"), intLit(1)), intLit(3), intLit(4))
	body := mkLet(IntT(), "v", call, mk(NNeg, IntT(), branch))
	sub := map[string]*Expr{"p0": intVar("a0")}

	got := (&generator{}).split(body, sub, map[string]bool{"a0": true}, 4)

	if got.Tag != NIf {
		t.Fatalf("the proof does not split: %v", got.Tag)
	}
	want := printer{}.expr(compare("==", mk(NCall, IntT(), intVar("a0")).named("f1"), intLit(1)))
	pr := printer{}
	if pr.expr(got.Kids[0]) != want {
		t.Errorf("split on %s, want %s", pr.expr(got.Kids[0]), want)
	}
	for _, leaf := range got.Kids[1:] {
		if leaf.Tag != NProof {
			t.Errorf("a branch is %v, want proof", leaf.Tag)
		}
	}
}
