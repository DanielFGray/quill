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

// A function value applied in a function a lemma reaches is a call the totality check does
// not follow, and the program counts it once however many lemmas reach the function.
func TestUnfollowedApplicationsCountFunctionValuesInReachedFunctions(t *testing.T) {
	const source = `twice : (f: int -> int, x: int) -> int
twice = (f, x) -> f(f(x))
unreached : (f: int -> int, x: int) -> int
unreached = (f, x) -> f(x)
first : (x: int) -> Proof<x == x>
first = x -> let r = twice((y) -> y, x) in proof
second : (x: int) -> Proof<x == x>
second = x -> let r = twice((y) -> y, x) in proof
`
	program, diagnostics := checkSource(t, source)
	if len(diagnostics) != 0 {
		t.Fatal(diagnostics)
	}
	var total int
	for function, count := range program.UnfollowedApplications {
		if !strings.HasSuffix(function, ":twice") {
			t.Errorf("%s counted, but no lemma reaches it", function)
		}
		total += count
	}
	if total != 2 {
		t.Fatalf("unfollowed applications = %v, want twice with 2", program.UnfollowedApplications)
	}
}
