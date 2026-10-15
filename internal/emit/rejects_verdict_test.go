package emit

import (
	"strings"
	"testing"
)

// A rejects form has no checked body, so the test build writes its verdict: Succeed
// when the form passed, and Fail with the message as an ExpectFailed error when it
// did not. The braced code is written nowhere. This needs no node: the emitted text
// is the thing under test.
func TestRejectsVerdictIsEmittedAsItsEffect(t *testing.T) {
	source := `add : (left: int, right: int) -> int = (a, b) -> a + b
rejects "missing argument right" { add(1) }
rejects "anything" { add(1, 2) }
`
	module := EmitModule(checkSource(t, "app.quill", source), absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{Tests: true})
	for _, want := range []string{
		"export const $test0 = $Succeed(null);\n",
		"export const $test1 = $Fail({ _tag: \"ExpectFailed\", message: \"the code was accepted\" });\n",
	} {
		if !strings.Contains(module.JS, want) {
			t.Errorf("test build lacks %q; module:\n%s", want, module.JS)
		}
	}
}

// The braced code of a rejects form is never written, so none of its names reach
// the test build beyond the module's own declarations.
func TestRejectsBracedCodeIsNotEmitted(t *testing.T) {
	source := `add : (left: int, right: int) -> int = (a, b) -> a + b
rejects "missing argument right" { add(1) }
`
	module := EmitModule(checkSource(t, "app.quill", source), absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{Tests: true})
	if strings.Contains(module.JS, "add(1)") {
		t.Errorf("the braced code was written into the test build:\n%s", module.JS)
	}
}
