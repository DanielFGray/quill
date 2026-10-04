package emit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// TestArityHelpersAreRareInTheCorpus measures how much of the corpus goes
// through an arity helper, the only construct D40b.2 adds. A low count means the
// helpers are a rare path and their per-call cost cannot matter much.
func TestArityHelpersAreRareInTheCorpus(t *testing.T) {
	dirs := []string{"../../examples", "../../regress", "../../program/compiler/types"}
	var paths []string
	for _, dir := range dirs {
		matches, err := filepath.Glob(filepath.Join(dir, "*.quill"))
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, matches...)
	}
	sort.Strings(paths)
	applyN := regexp.MustCompile(`\b(apply1|apply2|apply3|apply4|applyN)\(`)
	saturated := regexp.MustCompile(`\bFlatMap\(`)
	var modules, checked, withHelper int
	var helperCalls, saturatedCalls int
	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, parseErrors := syntax.Parse(path, string(source))
		if len(parseErrors) != 0 {
			continue
		}
		program, diagnostics := checker.Check(file)
		if len(diagnostics) != 0 {
			continue
		}
		modules++
		js := Emit(program, absRuntime(t))
		helper := len(applyN.FindAllString(js, -1)) - importedArityHelpers(js)
		if helper < 0 {
			helper = 0
		}
		if helper > 0 {
			withHelper++
		}
		helperCalls += helper
		saturatedCalls += len(saturated.FindAllString(js, -1)) - 1
		checked++
	}
	fmt.Printf("CORPUS modules=%d checked=%d withHelper=%d helperCalls=%d flatMapCalls=%d\n",
		modules, checked, withHelper, helperCalls, saturatedCalls)
	t.Logf("unknown calls through the arity helper: %d across %d modules (%d use it)",
		helperCalls, checked, withHelper)
	if helperCalls > saturatedCalls {
		t.Errorf("the arity helper is used more than the runtime's own steps, which the design does not expect")
	}
	_ = strings.TrimSpace
}

// importedArityHelpers counts the arity helpers the module's import line
// names, so a call count excludes the import itself.
func importedArityHelpers(js string) int {
	count := 0
	for _, line := range strings.Split(js, "\n") {
		if !strings.HasPrefix(line, "import {") || !strings.Contains(line, "emitter.js") {
			continue
		}
		names := strings.SplitN(line, "{ ", 2)
		if len(names) < 2 {
			continue
		}
		for _, name := range strings.Split(strings.SplitN(names[1], "}", 2)[0], ",") {
			if strings.HasPrefix(strings.TrimSpace(name), "apply") {
				count++
			}
		}
	}
	return count
}

// TestApplyNCallsMeasureArityAtRunTime pins what applyN is for: a call through
// a function value whose definition the emitter cannot see, where the source's
// curried application may meet a definition of a different arity. The fast path
// is the length test; the slow path applies one argument group at a time.
func TestApplyNCallsMeasureArityAtRunTime(t *testing.T) {
	program := checkSource(t, "arity-helper.quill", `
service out : { printLine: string -> unit } host
higher = a -> b -> c -> a + b + c
partly = higher(1)
main = do {
  out.printLine("before"),
  two <- succeed(partly(2)(3)),
  one <- succeed(higher(10)(20)(30)),
  succeed(two + one)
}
`)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "program.mjs"), []byte(Emit(program, absRuntime(t))), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	script := `import { run } from "./program.mjs";
const lines = [];
const [value, ok] = (await run(new Map([["out", { printLine(s) { lines.push(s); return null; } }]]))).value();
if (!ok) throw new Error("program failed");
process.stdout.write(JSON.stringify([value, lines]));`
	if err := os.WriteFile(runner, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if want := `[66,["before"]]`; strings.TrimSpace(string(out)) != want {
		t.Fatalf("result = %s, want %s", strings.TrimSpace(string(out)), want)
	}
}
