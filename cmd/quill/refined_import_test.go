package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"quill/internal/inspect"
	"strings"
	"testing"

	"quill/internal/testutil"
)

// refinedAcceptSource is the entry both refined-type tests build. The entry's
// accept takes a Natural, and accept(3) is the call that passes.
const refinedAcceptSource = "import \"a.quill\" { Natural }\n\naccept : Natural -> int\naccept = n -> n\n\nmain = ok(accept(3))\n"

// TestCheckedRunImportedRefinedType builds a module whose parameter has a refined
// type declared in another module, with the checked flag, and runs it under node.
// The entry's check must call the declaring module's predicate: a passing call
// returns, and a call the predicate refuses throws RefinementViolation whose
// message states the predicate as the declaring module wrote it.
func TestCheckedRunImportedRefinedType(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), "pub type Natural = int where n -> n >= 0\n")
	writeFixture(t, filepath.Join(src, "b.quill"), refinedAcceptSource)
	out := buildChecked(t, filepath.Join(src, "b.quill"))
	entry, err := os.ReadFile(filepath.Join(out, "b.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(entry), `import { Natural } from "./a.js";`) {
		t.Fatalf("entry does not import the declaring module's Natural:\n%s", entry)
	}
	// The predicate appears once, as the message's text. A copied check would also
	// build the Some branch, which only the declaring module's check contains.
	if strings.Contains(string(entry), "_tag: \"Some\"") || strings.Count(string(entry), "n >= 0") != 1 {
		t.Fatalf("entry copies the predicate instead of calling the import:\n%s", entry)
	}
	pass, violation := acceptUnderNode(t, out, "./b.js")
	if pass != 3 {
		t.Fatalf("accept(3) = %d, want 3", pass)
	}
	requireViolation(t, violation, "accept expects Natural (n >= 0); arguments {\"n\":-1}")
}

// TestCheckedRunLocalRefinedType is the same check for a refined type the entry
// declares itself: the message states the predicate beside the type name.
func TestCheckedRunLocalRefinedType(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), "type Natural = int where n -> n >= 0\n\naccept : Natural -> int\naccept = n -> n\n\nmain = ok(accept(3))\n")
	out := buildChecked(t, filepath.Join(src, "a.quill"))
	pass, violation := acceptUnderNode(t, out, "./a.js")
	if pass != 3 {
		t.Fatalf("accept(3) = %d, want 3", pass)
	}
	requireViolation(t, violation, "accept expects Natural (n >= 0); arguments {\"n\":-1}")
}

// writeFixture writes one source file of a test module.
func writeFixture(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// buildChecked builds entry in checked mode into a fresh directory and fails the
// test when the build refuses.
func buildChecked(t *testing.T, entry string) string {
	t.Helper()
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	if err := build(entry, inspect.Input{Runtime: runtime, Checked: true}, out); err != nil {
		t.Fatalf("checked build refused: %v", err)
	}
	return out
}

// acceptUnderNode imports module from out and calls its accept under node. It
// returns accept(3) and the message of the RefinementViolation accept(-1) throws.
// Node is skipped when it is not installed.
func acceptUnderNode(t *testing.T, out, module string) (int, string) {
	t.Helper()
	if _, err := testutil.NodeCommand(nil, "node", "--version").Output(); err != nil {
		t.Skip("node is not on the PATH; checked build runtime test needs node")
	}
	writeDriveModule(t, out)
	driver := `const { accept } = await import(` + mustJSON(t, module) + `);
const results = { pass: accept(3), violation: null };
try {
  accept(-1);
} catch (thrown) {
  results.violation = { name: thrown.name, message: thrown.message };
}
console.log(JSON.stringify(results));
`
	writeFixture(t, filepath.Join(out, "drive.mjs"), driver)
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "drive.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, stdout)
	}
	var results struct {
		Pass      int `json:"pass"`
		Violation *struct {
			Name    string `json:"name"`
			Message string `json:"message"`
		} `json:"violation"`
	}
	if err := json.Unmarshal(stdout, &results); err != nil {
		t.Fatalf("driver output %q: %v", stdout, err)
	}
	if results.Violation == nil {
		t.Fatal("accept(-1) did not throw")
	}
	if results.Violation.Name != "RefinementViolation" {
		t.Fatalf("accept(-1) threw %s, want RefinementViolation", results.Violation.Name)
	}
	return results.Pass, results.Violation.Message
}

// requireViolation checks a RefinementViolation message against the exact text.
func requireViolation(t *testing.T, message, want string) {
	t.Helper()
	if !strings.HasPrefix(message, want) {
		t.Fatalf("violation message = %q, want prefix %q", message, want)
	}
}

// TestCheckedRunMultiLineRefinedPredicate checks a predicate written across two
// lines. The message carries the text as written, line break included, so a reader
// sees the whole clause that failed.
func TestCheckedRunMultiLineRefinedPredicate(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), "type Small = int where n -> n >= 0 and\n  n < 10\n\naccept : Small -> int\naccept = n -> n\n\nmain = ok(accept(3))\n")
	out := buildChecked(t, filepath.Join(src, "a.quill"))
	pass, violation := acceptUnderNode(t, out, "./a.js")
	if pass != 3 {
		t.Fatalf("accept(3) = %d, want 3", pass)
	}
	requireViolation(t, violation, "accept expects Small (n >= 0 and\n  n < 10); arguments {\"n\":-1}")
}
