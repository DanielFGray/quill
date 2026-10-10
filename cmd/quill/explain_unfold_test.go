package main

import (
	"bytes"
	"strings"
	"testing"

	"quill/internal/checker"
)

// explainUnfold checks one file with the unfold trace on and returns the trace.
func explainUnfold(t *testing.T, path string) string {
	t.Helper()
	var trace bytes.Buffer
	results, err := checkWithConfig([]string{path}, checker.Config{ExplainUnfold: &trace})
	if err != nil {
		t.Fatal(err)
	}
	if len(allDiagnostics(results)) == 0 {
		t.Fatalf("%s: want a rejected file", path)
	}
	return trace.String()
}

func requireLines(t *testing.T, trace string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(trace, line) {
			t.Errorf("trace lacks %q:\n%s", line, trace)
		}
	}
}

// A chain of calls longer than the round limit stops at the round cap.
func TestExplainUnfoldReportsTheRoundCap(t *testing.T) {
	trace := explainUnfold(t, "../../regress/lemma-unfold-round-cap-rejected.quill")
	requireLines(t, trace,
		"== demand: (f5(n@",
		"(not proved)",
		"made at: ",
		"lemma-unfold-round-cap-rejected.quill:23:30",
		"round 4:",
		": f2(n@",
		"steps spent: 4 of 128",
		"cap hit: round cap reached (4 rounds)",
		"facts at the final entailment (4):",
		"(f5(n@",
	)
}

// A demand the facts do not entail, with budget to spare, reports no cap.
func TestExplainUnfoldReportsAFailureWithoutACap(t *testing.T) {
	trace := explainUnfold(t, "../../regress/lemma-float-equality-signed-zero-rejected.quill")
	requireLines(t, trace,
		"== demand: (positive(a@",
		"(not proved)",
		"lemma-float-equality-signed-zero-rejected.quill:13:37",
		"step 1: positive(",
		": unfolded",
		"steps spent: 2 of 128",
		"cap hit: no",
		"facts at the final entailment (3):",
	)
	if strings.Contains(trace, "cap hit: round") || strings.Contains(trace, "cap hit: step") {
		t.Errorf("trace reports a cap:\n%s", trace)
	}
}

// Independent checks in one process send traces only to the writer in their Config.
func TestExplainUnfoldWritersArePerCheck(t *testing.T) {
	var first, second bytes.Buffer
	if _, err := checkWithConfig([]string{"../../regress/lemma-unfold-round-cap-rejected.quill"}, checker.Config{ExplainUnfold: &first}); err != nil {
		t.Fatal(err)
	}
	if _, err := checkWithConfig([]string{"../../regress/lemma-float-equality-signed-zero-rejected.quill"}, checker.Config{ExplainUnfold: &second}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(first.String(), "round cap reached") || strings.Contains(first.String(), "positive(") {
		t.Fatalf("first trace contains the wrong check's output:\n%s", first.String())
	}
	if !strings.Contains(second.String(), "positive(") || strings.Contains(second.String(), "round cap reached") {
		t.Fatalf("second trace contains the wrong check's output:\n%s", second.String())
	}
	firstBefore, secondBefore := first.String(), second.String()
	if _, err := check([]string{"../../regress/lemma-unfold-round-cap-rejected.quill"}); err != nil {
		t.Fatal(err)
	}
	if first.String() != firstBefore || second.String() != secondBefore {
		t.Fatal("a check with the zero Config wrote to a prior check's trace writer")
	}
}
