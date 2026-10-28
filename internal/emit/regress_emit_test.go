package emit

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

// Every REJECTED regress file with phase emit parses and checks, and the emitter
// refuses it with its declared diagnostic at a source position, not at :0:0.
func TestRegressCorpusEmitRefusals(t *testing.T) {
	decls, err := syntax.LoadRegressRefused("../../regress", syntax.RegressEmit)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, decl := range decls {
		seen++
		t.Run(decl.ID, func(t *testing.T) {
			defer func() {
				refusal, ok := recover().(Unlowerable)
				if !ok {
					t.Fatal("emit accepted a file that declares phase emit")
				}
				if !strings.Contains(refusal.Error(), decl.Diagnostic) {
					t.Fatalf("want a refusal containing %q, got %q", decl.Diagnostic, refusal.Error())
				}
				if refusal.Span.Start.Line == 0 {
					t.Fatalf("the refusal has no source position: %+v", refusal.Span)
				}
			}()
			emitSource(t, decl.Source)
		})
	}
	if seen == 0 {
		t.Fatal("regress corpus has no REJECTED file with phase emit")
	}
}
