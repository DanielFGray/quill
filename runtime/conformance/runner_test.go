package conformance

import (
	"bytes"
	"encoding/json"
	"os"
	"quill/internal/testutil"
	"testing"
)

// The Go test gate drives the JavaScript corpus runner, which checks each case
// against its literal expected result.
func TestJavaScriptRunnerChecksTheCorpus(t *testing.T) {
	corpus, err := os.ReadFile("cases.json")
	if err != nil {
		t.Fatal(err)
	}
	command := testutil.NodeCommand(nil, "node", "runner.js")
	command.Stdin = bytes.NewReader(corpus)
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("JavaScript corpus runner failed: %v\n%s", err, output)
	}
	var input struct {
		Cases []json.RawMessage `json:"cases"`
	}
	if err := json.Unmarshal(corpus, &input); err != nil {
		t.Fatal(err)
	}
	var report struct {
		Results []json.RawMessage `json:"results"`
	}
	if err := json.Unmarshal(output, &report); err != nil {
		t.Fatalf("JavaScript corpus runner did not return a result report: %v\n%s", err, output)
	}
	if len(report.Results) != len(input.Cases) {
		t.Fatalf("JavaScript corpus runner returned %d results for %d cases", len(report.Results), len(input.Cases))
	}
}
