package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

// The precondition a binding with no signature inferred is part of its type, so a pub
// binding carries it to the module that imports it (design.md#protocol-facts).
func TestInferredPreconditionTravelsWithAPubBinding(t *testing.T) {
	tests := []struct {
		name, call string
		want       string
	}{
		{name: "a zero divisor is rejected at the importer's call", call: "f(1, 0)", want: "f requires 0 != 0"},
		{name: "a divisor with no proof is rejected at the importer's call", call: "f(1, n)", want: "f requires n != 0"},
		{name: "a nonzero divisor is accepted at the importer's call", call: "f(1, 2)"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			lib := parseModule(t, "lib.quill", "pub f = (a, b) -> a / b\n")
			app := parseModule(t, "app.quill", "import \"lib.quill\" { f }\nmain = ok(0)\nuse : int -> int\nuse = n -> "+test.call+"\n")
			_, diagnostics := CheckAll([]*syntax.File{lib, app})
			if test.want == "" {
				if len(diagnostics) != 0 {
					t.Fatalf("diagnostics: %v", diagnostics)
				}
				return
			}
			if !hasDiagnosticContaining(diagnostics, test.want) {
				t.Fatalf("want a diagnostic containing %q, got %v", test.want, diagnostics)
			}
			for _, d := range diagnostics {
				if strings.Contains(d.Message, "lib.quill") {
					t.Fatalf("the demand was reported in the library, not the call: %v", d)
				}
			}
		})
	}
}
