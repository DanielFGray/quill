package pureforest_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

// Saved forests must retain their parents when a later branch adds a link.
// The deep chain also exercises the actual parent walk, without a recursive
// input builder that exhausts the JavaScript stack before the walk starts.
func TestPureForestPersistence(t *testing.T) {
	source, err := os.ReadFile("pure_forest.quill")
	if err != nil {
		t.Fatal(err)
	}
	library, err := os.ReadFile("types.quill")
	if err != nil {
		t.Fatal(err)
	}
	prototype, err := os.ReadFile("pure_unifier.quill")
	if err != nil {
		t.Fatal(err)
	}
	source = append(append(append(append(library, '\n'), prototype...), '\n'), source...)
	source = append(source, []byte(`
type ForestResult = | ForestResultValue {
  saved: int, left: int, right: int, untouched: int, overwritten: int, deep: int
}
let rec chain = (remaining, links) ->
  if remaining <= 0 then links
  else chain(remaining - 1, pJoin(links, remaining - 1, remaining))
saved = pJoin(PNoLinks, 0, 1)
left = pJoin(saved, 1, 2)
right = pJoin(saved, 1, 3)
overwritten = pJoin(saved, 0, 4)
main = ok(ForestResultValue {
  saved: pRoot(saved, 0, 2),
  left: pRoot(left, 0, 3),
  right: pRoot(right, 0, 3),
  untouched: pParent(left, 8),
  overwritten: pParent(overwritten, 0),
  deep: pRoot(chain(20000, PNoLinks), 0, 20000)
})
`)...)
	file, diagnostics := syntax.Parse("pure_forest.quill", string(source))
	if len(diagnostics) != 0 {
		t.Fatalf("parse: %v", diagnostics)
	}
	program, checkDiagnostics := checker.Check(file)
	if len(checkDiagnostics) != 0 {
		t.Fatalf("check: %v", checkDiagnostics)
	}
	runtime, err := filepath.Abs("../../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "forest.mjs"), []byte(emit.Emit(program, runtime)), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import {run} from './forest.mjs';
const exit = await run();
const [value, ok] = exit.value();
if (!ok) process.exit(1);
console.log(JSON.stringify(value));
`), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	start := time.Now()
	out, err := exec.CommandContext(ctx, "node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	for name, want := range map[string]float64{
		"saved": 1, "left": 2, "right": 3, "untouched": 8, "overwritten": 4, "deep": 20000,
	} {
		if got[name] != want {
			t.Errorf("%s = %v, want %v", name, got[name], want)
		}
	}
	t.Logf("pure linked forest: depth=20000, Node wall=%s; this is not the unifier oracle", time.Since(start))
}
