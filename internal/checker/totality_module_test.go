package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

// A lemma in one module reaches the functions of the module it imports, so a function
// there that does not terminate is reported against the lemma, in the lemma's module.
func TestLemmaTotalityReachesImportedFunctions(t *testing.T) {
	lib := func(body string) *syntax.File {
		return parseModule(t, "total-lib.quill", "pub let rec walk : (n: int) -> int = n -> "+body+"\n")
	}
	app := func() *syntax.File {
		return parseModule(t, "total-app.quill", `
import "total-lib.quill" { walk }
steady : (n: int) -> Proof<walk(n) == walk(n)>
steady = n -> proof
`)
	}

	_, diagnostics := CheckAll([]*syntax.File{lib("walk(n) + 1"), app()})
	var found []Diagnostic
	for _, d := range diagnostics {
		if strings.Contains(d.Message, "does not terminate") {
			found = append(found, d)
		}
	}
	if len(found) != 1 || found[0].File != "total-app.quill" || !strings.Contains(found[0].Message, "lemma `steady` reaches `walk` of module total-lib.quill") {
		t.Fatalf("want one termination diagnostic on the lemma in total-app.quill, got %v", diagnostics)
	}

	_, diagnostics = CheckAll([]*syntax.File{lib("if n <= 0 then 0 else walk(n - 1)"), app()})
	if len(diagnostics) != 0 {
		t.Fatalf("a terminating imported function must be accepted, got %v", diagnostics)
	}
}
