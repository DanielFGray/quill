package emit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const lemmaSource = `small : (n: int) -> Proof<n + 0 == n>
small = n -> proof

pub weaken : (n: int, big: Proof<n > 100>) -> Proof<n > 99>
weaken = (n, big) -> proof

pub good : (n: int) -> int
good = n -> let p = small(n) in n

main = ok(good(3))
`

// runLemmaDriver builds lemmaSource and runs driver, a module body that imports the program's
// exports, and returns what it prints.
func runLemmaDriver(t *testing.T, checked bool, driver string) string {
	t.Helper()
	js := EmitModule(checkSource(t, "app.quill", lemmaSource), absRuntime(t), Origin{Name: "app.quill", Source: lemmaSource}, Options{Checked: checked}).JS
	dir := foreignDir(t, js)
	if err := os.WriteFile(filepath.Join(dir, "run.mjs"), []byte(driver), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := runNode(t, dir)
	if err != nil {
		t.Fatalf("node: %v\n%s\nmodule:\n%s", err, out, js)
	}
	return out
}

const lemmaDriver = `import * as program from "./program.mjs";
try {
  process.stdout.write("good " + program.good(3) + "; ");
  program.weaken(%s, undefined);
  process.stdout.write("weaken returned");
} catch (error) {
  process.stdout.write(error.name + ": " + error.message);
}`

// A checked build tests a lemma's claim, with the parameters bound to the arguments, where the
// lemma returns (design.md#lemmas item 6).
func TestCheckedRunTestsALemmaClaim(t *testing.T) {
	// weaken's hypothesis (a Proof parameter) holds nothing for the driver, which is outside
	// the guarantee conditions; it stands in for a checker bug that accepted a false claim.
	holds := runLemmaDriver(t, true, strings.Replace(lemmaDriver, "%s", "200", 1))
	if want := "good 3; weaken returned"; holds != want {
		t.Errorf("claim holds: printed %q, want %q", holds, want)
	}
	fails := runLemmaDriver(t, true, strings.Replace(lemmaDriver, "%s", "0", 1))
	if want := `good 3; RefinementViolation: weaken claims n > 99; arguments {"n":0}`; fails != want {
		t.Errorf("claim fails: printed %q, want %q", fails, want)
	}
}

// A default build trusts the lemma and emits no test of its claim.
func TestDefaultBuildEmitsNoLemmaTest(t *testing.T) {
	js := EmitModule(checkSource(t, "app.quill", lemmaSource), absRuntime(t), Origin{Name: "app.quill", Source: lemmaSource}, Options{}).JS
	if strings.Contains(js, "RefinementViolation") || strings.Contains(js, "claims") {
		t.Errorf("a default build tests a lemma:\n%s", js)
	}
	out := runLemmaDriver(t, false, strings.Replace(lemmaDriver, "%s", "0", 1))
	if want := "good 3; weaken returned"; out != want {
		t.Errorf("default build printed %q, want %q", out, want)
	}
}
