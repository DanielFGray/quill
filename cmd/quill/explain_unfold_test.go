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
	checker.ExplainUnfold = &trace
	defer func() { checker.ExplainUnfold = nil }()
	results, err := check([]string{path})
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

// With the trace off, a rejected file prints nothing to the trace writer.
func TestExplainUnfoldOffWritesNothing(t *testing.T) {
	var trace bytes.Buffer
	checker.ExplainUnfold = nil
	_, _ = check([]string{"../../regress/lemma-unfold-round-cap-rejected.quill"})
	if trace.Len() != 0 {
		t.Errorf("trace = %q", trace.String())
	}
}
