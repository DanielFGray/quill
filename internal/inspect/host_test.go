package inspect

import (
	"encoding/json"
	"strings"
	"testing"
)

const envProgram = `import "quill/prelude"
import "quill/env" as Env

main = do {
  token <- Env.get("TOKEN"),
  ok(Option.isSome(token))
}
`

// The host a caller sets is the host the checker uses, whether the caller builds an Input
// in Go or sends the JSON the playground sends. quill/env needs a server host (S29).
func TestTheHostACallerSetsIsTheHostChecked(t *testing.T) {
	files := []SourceFile{{Name: "main.quill", Source: envProgram}}

	var fromJSON Input
	if err := json.Unmarshal([]byte(`{"host":"browser"}`), &fromJSON); err != nil {
		t.Fatal(err)
	}
	fromJSON.Files = files

	for name, tc := range map[string]struct {
		in       Input
		rejected bool
	}{
		"left out is a server host": {Input{Files: files}, false},
		"browser in Go":             {Input{Files: files, Host: "browser"}, true},
		"browser in JSON":           {fromJSON, true},
	} {
		t.Run(name, func(t *testing.T) {
			diagnostics := Compile(tc.in).Diagnostics
			if got := len(diagnostics) > 0; got != tc.rejected {
				t.Fatalf("rejected = %t, want %t: %+v", got, tc.rejected, diagnostics)
			}
			if tc.rejected && !strings.Contains(diagnostics[0].Message, "S29") {
				t.Errorf("diagnostic = %q, want S29", diagnostics[0].Message)
			}
		})
	}
}
