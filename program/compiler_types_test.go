package program_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/emit"
	"quill/internal/syntax"
)

// TestCompilerTypesSourcesParseAndCheck pins every Quill file under
// compiler/types/: parse clean, check clean. Without this, the port is prose.
func TestCompilerTypesSourcesParseAndCheck(t *testing.T) {
	paths, err := filepath.Glob("compiler/types/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no program/compiler/types/*.quill files; the port is missing")
	}
	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Base(path)
		file, parseErrors := syntax.Parse(name, string(source))
		if len(parseErrors) != 0 {
			var b strings.Builder
			for _, d := range parseErrors {
				b.WriteString(d.Error())
				b.WriteByte('\n')
			}
			t.Fatalf("%s: parse %d diagnostics:\n%s", name, len(parseErrors), b.String())
		}
		_, checkErrors := checker.Check(file)
		if len(checkErrors) != 0 {
			var b strings.Builder
			for _, d := range checkErrors {
				b.WriteString(d.Error())
				b.WriteByte('\n')
			}
			t.Fatalf("%s: check %d diagnostics:\n%s", name, len(checkErrors), b.String())
		}
	}
}

// TestCompilerTypesRunCases runs run_cases.quill through the typegen path
// (parse → check → emit → node) and asserts the oracle fields, including the
// rollback negative control.
//
// Negative means for rollback: run_cases.quill sets rollbackCleared only when
// the Effect unify fails AND both ?a and e resolve to themselves afterwards.
// This test requires rollbackCleared == true. If rollback left a binding,
// rollbackCleared is false and this test FAILS. controlBound == true is the
// positive control that the same error-row pair does bind when R is empty —
// without it, a vacuous "always unbound" unifier could pass rollbackCleared.
func TestCompilerTypesRunCases(t *testing.T) {
	got := runQuillMain(t, "compiler/types/run_cases.quill")
	t.Logf("OUTPUT: %s", mustJSON(t, got))

	required := []string{
		"equalPrim", "equalRowOrder", "printInt", "printCycle",
		"unifyVar", "controlBound", "rollbackCleared", "sharedOk",
	}
	for _, key := range required {
		if got[key] != true {
			t.Errorf("%s = %#v, want true", key, got[key])
		}
	}

	t.Run("rollback_negative_control", func(t *testing.T) {
		if got["controlBound"] != true {
			t.Fatal("positive control failed: error-row alone must bind; without this, rollbackCleared is vacuous")
		}
		if got["rollbackCleared"] != true {
			// Arranged so a non-clearing rollback cannot pass: Quill computes
			// rollbackCleared from post-failure Resolve; false means a binding
			// survived; this assertion then fails the suite.
			t.Fatal("rollback did not clear bindings after Effect R mismatch (rollbackCleared=false)")
		}
	})
}

func runQuillMain(t *testing.T, rel string) map[string]any {
	t.Helper()
	source, err := os.ReadFile(rel)
	if err != nil {
		t.Fatal(err)
	}
	file, parseErrors := syntax.Parse(filepath.Base(rel), string(source))
	if len(parseErrors) != 0 {
		t.Fatalf("parse: %v", parseErrors)
	}
	program, checkErrors := checker.Check(file)
	if len(checkErrors) != 0 {
		t.Fatalf("check: %v", checkErrors)
	}
	runtime, err := filepath.Abs("../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	js := emit.Emit(program, runtime)
	dir := t.TempDir()
	mod := filepath.Join(dir, "program.mjs")
	if err := os.WriteFile(mod, []byte(js), 0o600); err != nil {
		t.Fatal(err)
	}
	runner := filepath.Join(dir, "run.mjs")
	if err := os.WriteFile(runner, []byte(`import { run } from './program.mjs';
const exit = run();
const [value, ok] = exit.value();
if (!ok) process.exit(1);
process.stdout.write(JSON.stringify(value));
`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", runner).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("json: %v\n%s", err, out)
	}
	return got
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
