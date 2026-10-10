package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

// A call to an imported function whose requires is unmet is reported in the
// calling module: the file, the position and the text are the call's own. The
// requires is read from the defining module, so the diagnostic must not quote
// the defining module's offsets against the calling module's source.
func TestImportedRequiresUnmetAtCallReportsInCallerFile(t *testing.T) {
	lib := parseModule(t, "span-lib.quill", `
pub shift : (n: int) -> int
  requires 0 <= n
shift = n -> n
`)
	const call = "shift(0 - 1)"
	appSource := "import \"span-lib.quill\" { shift }\nresult = " + call + "\n"
	app := parseModule(t, "span-app.quill", appSource)
	_, diagnostics := CheckAll([]*syntax.File{lib, app})

	var found []Diagnostic
	for _, d := range diagnostics {
		if strings.Contains(d.Message, "shift requires") {
			found = append(found, d)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one unmet-requires diagnostic at the call, got %v", diagnostics)
	}
	d := found[0]
	if d.File != "span-app.quill" {
		t.Fatalf("diagnostic file = %q, want the calling module span-app.quill", d.File)
	}
	start := strings.Index(appSource, call)
	if d.Span.Start.Offset != start || d.Span.End.Offset != start+len(call) {
		t.Fatalf("diagnostic span is [%d,%d), want the call [%d,%d)", d.Span.Start.Offset, d.Span.End.Offset, start, start+len(call))
	}
	if d.Span.Start.File != "span-app.quill" {
		t.Fatalf("span names file %q, want span-app.quill", d.Span.Start.File)
	}
	if !strings.Contains(d.Message, "(declared at span-lib.quill:3:12)") {
		t.Fatalf("message %q does not name the requires in span-lib.quill", d.Message)
	}
}
