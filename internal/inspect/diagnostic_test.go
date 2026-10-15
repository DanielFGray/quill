package inspect

import (
	"encoding/json"
	"strings"
	"testing"

	"quill/internal/syntax"
)

func TestParseDiagnosticEmitsRelatedOnlyWhenSet(t *testing.T) {
	_, unclosed := syntax.Parse("unclosed-call.quill", "f = id(1\ng = 2\n")
	if len(unclosed) == 0 {
		t.Fatal("parse succeeded without the closing parenthesis")
	}
	data, err := json.Marshal(parseDiagnostic(unclosed[0]))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"related":{"span":{"start":{"line":1,"col":7,"offset":6}`) {
		t.Errorf("JSON lacks the related opener: %s", data)
	}

	_, sameLine := syntax.Parse("same-line.quill", "f = id(1 2)\n")
	if len(sameLine) == 0 {
		t.Fatal("parse succeeded without the comma")
	}
	data, err = json.Marshal(parseDiagnostic(sameLine[0]))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "related") {
		t.Errorf("JSON has a related key without a related location: %s", data)
	}
}
