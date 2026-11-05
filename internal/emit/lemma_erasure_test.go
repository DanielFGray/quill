package emit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const erasureSource = `small : (n: int) -> Proof<n + 0 == n>
small = n -> proof

pub exported : (n: int) -> Proof<n + 0 == n>
exported = n -> proof

pub quiet : (n: int) -> int
quiet = n -> let p = small(n) in n

pub loud : (n: int) -> int
loud = n -> let p = small(n + 1000000) in n
`

// A default build calls no lemma and keeps an argument that is not a name or a literal; a checked
// build keeps the call (design.md#lemmas item 7).
func TestDefaultBuildErasesLemmaCalls(t *testing.T) {
	origin := Origin{Name: "app.quill", Source: erasureSource}
	def := EmitModule(checkSource(t, "app.quill", erasureSource), absRuntime(t), origin, Options{}).JS
	if strings.Contains(def, "small(") {
		t.Errorf("a default build calls a lemma:\n%s", def)
	}
	if !strings.Contains(def, "n + 1000000") {
		t.Errorf("a default build dropped the evaluation of a computed argument:\n%s", def)
	}
	checked := EmitModule(checkSource(t, "app.quill", erasureSource), absRuntime(t), origin, Options{Checked: true}).JS
	if !strings.Contains(checked, "small(") {
		t.Errorf("a checked build erased a lemma call:\n%s", checked)
	}
}

// An argument that does not return stops the run, erased call or not: under -check-int, n * n
// leaves the safe-integer range and throws.
func TestErasedLemmaCallStillEvaluatesItsArgument(t *testing.T) {
	source := `small : (n: int) -> Proof<n + 0 == n>
small = n -> proof

pub stops : (n: int) -> int
stops = n -> let p = small(n * n) in n
`
	js := EmitModule(checkSource(t, "app.quill", source), absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{CheckInt: true}).JS
	dir := foreignDir(t, js)
	driver := `import * as program from "./program.mjs";
try { process.stdout.write("returned " + program.stops(100000000)); } catch (error) { process.stdout.write("threw"); }`
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runNode(t, dir)
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, js)
	}
	if out != "threw" {
		t.Errorf("printed %q, want %q\nmodule:\n%s", out, "threw", js)
	}
}

// Only what the checker accepts as a lemma is erased. viaLet has a
// Proof-returning function type but a value that is not a lambda, so the checker does not
// total-check it and its call stays; mk returns a function, so it is not a lemma and its call stays.
func TestNonLambdaProofFunctionCallIsNotErased(t *testing.T) {
	source := `mk : unit -> ((n: int) -> Proof<n + 0 == n>)
mk = u -> (n) -> proof

viaLet : (n: int) -> Proof<n + 0 == n>
viaLet = mk(())

pub use : (n: int) -> int
use = n -> let p = viaLet(n) in n
`
	js := EmitModule(checkSource(t, "app.quill", source), absRuntime(t), Origin{Name: "app.quill", Source: source}, Options{}).JS
	if !strings.Contains(js, "viaLet(n)") {
		t.Errorf("a default build erased the call of a binding the checker does not total-check:\n%s", js)
	}
	// mk returns a function, so it is an ordinary function and mk(()) is not a lemma call.
	if strings.Contains(js, "viaLet = null") || !strings.Contains(js, "mk(null)") {
		t.Errorf("a default build erased a call of a function that returns a function:\n%s", js)
	}
}
