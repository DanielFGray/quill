package checker

import (
	"strings"
	"testing"

	"quill/internal/syntax"
)

const factLibrary = `
pub fact seen(who, post) = post > who
pub fact owns(who, org)
fact hidden(who)
`

func checkFacts(t *testing.T, app string) []Diagnostic {
	t.Helper()
	lib := parseModule(t, "schema.quill", factLibrary)
	user := parseModule(t, "app.quill", app)
	_, diagnostics := CheckAll([]*syntax.File{lib, user})
	return diagnostics
}

func TestImportedFactIsUsableInASignature(t *testing.T) {
	diagnostics := checkFacts(t, `import "schema.quill" { seen, owns }
view : (who: int, post: int) -> int requires seen(who, post) and owns(who, post)
view = (who, post) -> who
`)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
}

func TestFactNotMarkedPubIsNotImported(t *testing.T) {
	diagnostics := checkFacts(t, "import \"schema.quill\" { hidden }\n")
	if len(diagnostics) == 0 || !strings.Contains(diagnostics[0].Message, "not pub") {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
}

func TestBodilessFactTakesItsDeclaredNumberOfArguments(t *testing.T) {
	diagnostics := checkFacts(t, `import "schema.quill" { owns }
view : (who: int) -> int requires owns(who)
view = who -> who
`)
	if len(diagnostics) == 0 || !strings.Contains(diagnostics[0].Message, "missing argument 2") {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
}
