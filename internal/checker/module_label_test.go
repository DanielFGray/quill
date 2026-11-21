package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

// Two modules whose files share a base name print under one name when the file
// imports neither under a namespace of its own, so the diagnostic names both paths,
// as the file would import them (design.md#r-is-written-as-a-union). Here main
// imports a/store.quill as Store, and the type of X.later holds b/store.quill,
// which main does not import, so it prints by its base name, Store, too.
func TestModulesThatPrintUnderOneNameAreNamedByPath(t *testing.T) {
	store := "cell <- sync(() -> Ref.new(1))\npub take : unit -> Effect<never, never, int>\npub take = u -> ok(Ref.get(cell))\n"
	files := []*syntax.File{
		parseModule(t, "a/store.quill", store),
		parseModule(t, "b/store.quill", store),
		parseModule(t, "x.quill", `import "./b/store.quill" as BStore
pub later : unit -> Effect<BStore, never, int>
pub later = u -> BStore.take(())
`),
		parseModule(t, "main.quill", `import "./a/store.quill" as Store
import "./x.quill" as X
bad : unit -> Effect<Store, never, int>
bad = u -> X.later(())
main = ok(())
`),
	}
	_, diagnostics := CheckAll(files)
	if len(diagnostics) != 1 {
		t.Fatalf("diagnostics = %v, want the one mismatch of bad", diagnostics)
	}
	want := `expected Store; found Store; Store names both "./a/store.quill" and "./b/store.quill"`
	if !strings.Contains(diagnostics[0].Message, want) {
		t.Fatalf("message = %q, want it to contain %q", diagnostics[0].Message, want)
	}
}
