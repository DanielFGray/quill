package inspect

import (
	"strings"
	"testing"
)

// A checked type names a module as the file that holds it imports the module, so
// the playground's binding list reads as the source does
// (design.md#r-is-written-as-a-union).
func TestCheckedTypesNameAModuleByItsNamespace(t *testing.T) {
	r := Compile(Input{Runtime: "./rt.js", Files: []SourceFile{
		{Name: "app.quill", Source: `import "./resource-module-tally.quill" as Tally
once : unit -> Effect<Tally, never, int>
once = u -> Tally.next(())
main = do {
  n <- once(()),
  ok(())
}
`},
		{Name: "resource-module-tally.quill", Source: `cell <- ok(Ref.new(0))
pub next : unit -> Effect<never, never, int>
pub next = u -> ok(Ref.get(cell))
`},
	}})
	if len(r.Diagnostics) != 0 {
		t.Fatalf("diagnostics: %+v", r.Diagnostics)
	}
	for _, b := range r.Files[0].Bindings {
		if b.Name == "once" {
			if !strings.Contains(b.Type, "Tally") || strings.Contains(b.Type, "ResourceModuleTally") {
				t.Fatalf("once : %s, want its R named Tally", b.Type)
			}
			return
		}
	}
	t.Fatalf("no binding once in %+v", r.Files[0].Bindings)
}
