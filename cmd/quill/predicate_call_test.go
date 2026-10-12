package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quill/internal/testutil"
)

// evenModule declares a pure, total predicate that a requires clause may call. The
// predicate recurses on n - 2, which the checker verifies as terminating.
const evenModule = "pub even : (n: int) -> bool\neven = n -> n == 0 or (n >= 2 and even(n - 2))\n"

// TestCheckedRunLocalPredicateInRequires builds a requires clause that calls a
// predicate declared in the same module. A call the caller's own requires proves
// passes, and a call the predicate refuses throws RefinementViolation whose message
// shows the clause as written.
func TestCheckedRunLocalPredicateInRequires(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), evenModule+"\npub half : (n: int) -> int\n  requires even(n)\nhalf = n -> n\n\npub outer : (n: int) -> int\n  requires even(n)\nouter = n -> half(n)\n")
	out := buildChecked(t, filepath.Join(src, "a.quill"))
	requireEvenOuterOutcomes(t, out, "./a.js")
}

// TestCheckedRunImportedPredicateInRequires is the same check for a predicate the
// module imports: the emitted module imports the predicate's JavaScript from its
// declaring module, and the message shows the clause.
func TestCheckedRunImportedPredicateInRequires(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), evenModule)
	writeFixture(t, filepath.Join(src, "b.quill"), "import \"a.quill\" { even }\n\npub half : (n: int) -> int\n  requires even(n)\nhalf = n -> n\n\npub outer : (n: int) -> int\n  requires even(n)\nouter = n -> half(n)\n")
	out := buildChecked(t, filepath.Join(src, "b.quill"))
	entry, err := os.ReadFile(filepath.Join(out, "b.js"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(entry), `import { even } from "./a.js";`) {
		t.Fatalf("entry does not import the predicate from its declaring module:\n%s", entry)
	}
	requireEvenOuterOutcomes(t, out, "./b.js")
}

// TestCheckedRunReservedWordPredicateInRequires names a predicate with a JavaScript
// reserved word. The module body renames the function, and the clause must call it
// under the same name.
func TestCheckedRunReservedWordPredicateInRequires(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), "static : (n: int) -> bool\nstatic = n -> n >= 0\n\npub half : (n: int) -> int\n  requires static(n)\nhalf = n -> n\n\npub outer : (n: int) -> int\n  requires static(n)\nouter = n -> half(n)\n")
	out := buildChecked(t, filepath.Join(src, "a.quill"))
	result, violation := callUnderNode(t, out, "./a.js", "outer", "2")
	if violation != "" || result != "2" {
		t.Fatalf("outer(2) = %s, violation %q; want 2 and no violation", result, violation)
	}
	_, violation = callUnderNode(t, out, "./a.js", "outer", "-1")
	requireViolation(t, violation, "outer requires static(n); arguments {\"n\":-1}")
}

func TestCheckedRunImportedReservedWordPredicateInRequires(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), "pub static : (n: int) -> bool\nstatic = n -> n >= 0\n")
	writeFixture(t, filepath.Join(src, "b.quill"), "import \"a.quill\" { static }\n\npub half : (n: int) -> int\n  requires static(n)\nhalf = n -> n\n\npub outer : (n: int) -> int\n  requires static(n)\nouter = n -> half(n)\n")
	out := buildChecked(t, filepath.Join(src, "b.quill"))
	result, violation := callUnderNode(t, out, "./b.js", "outer", "2")
	if violation != "" || result != "2" {
		t.Fatalf("outer(2) = %s, violation %q; want 2 and no violation", result, violation)
	}
	_, violation = callUnderNode(t, out, "./b.js", "outer", "-1")
	requireViolation(t, violation, "outer requires static(n); arguments {\"n\":-1}")
}

// TestCheckedRunDataEqualityInRequires compares two record parameters with ==. The
// clause must compare their contents, so two equal records pass. A === comparison
// would compare identity and refuse them.
func TestCheckedRunDataEqualityInRequires(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), "type P = { x: int }\n\npub half : (p: P, q: P) -> int\n  requires p == q\nhalf = (p, q) -> p.x\n\npub outer : (p: P, q: P) -> int\n  requires p == q\nouter = (p, q) -> half(p, q)\n")
	out := buildChecked(t, filepath.Join(src, "a.quill"))
	result, violation := callUnderNode(t, out, "./a.js", "outer", "{ x: 1 }", "{ x: 1 }")
	if violation != "" || result != "1" {
		t.Fatalf("outer({x: 1}, {x: 1}) = %s, violation %q; want 1 and no violation", result, violation)
	}
	_, violation = callUnderNode(t, out, "./a.js", "outer", "{ x: 1 }", "{ x: 2 }")
	requireViolation(t, violation, "outer requires p == q; arguments {\"p\":{\"x\":1},\"q\":{\"x\":2}}")
}

// TestCheckedRunIntArrayElementEqualityInRequires compares two elements of an int
// array. The checker types each element as int, so the clause uses ===: two equal
// elements pass, and two unequal ones throw.
func TestCheckedRunIntArrayElementEqualityInRequires(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), arrayElementsModule("a: Array<int>", "a, i, j"))
	out := buildChecked(t, filepath.Join(src, "a.quill"))
	requireEmittedContains(t, out, "a.js", "(a)[i] === (a)[j]")
	result, violation := callUnderNode(t, out, "./a.js", "outer", "[1, 2, 1]", "0", "2")
	if violation != "" || result != "0" {
		t.Fatalf("outer([1, 2, 1], 0, 2) = %s, violation %q; want 0 and no violation", result, violation)
	}
	_, violation = callUnderNode(t, out, "./a.js", "outer", "[1, 2, 3]", "0", "2")
	requireViolation(t, violation, "outer requires ")
}

// TestCheckedRunRecordArrayElementEqualityInRequires compares two elements of a
// record array. The clause must compare their contents, as DataEqual does.
func TestCheckedRunRecordArrayElementEqualityInRequires(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), "type P = { x: int }\n\n"+arrayElementsModule("a: Array<P>", "a, i, j"))
	out := buildChecked(t, filepath.Join(src, "a.quill"))
	requireEmittedContains(t, out, "a.js", "DataEqual((a)[i], (a)[j])")
	result, violation := callUnderNode(t, out, "./a.js", "outer", "[{ x: 1 }, { x: 2 }, { x: 1 }]", "0", "2")
	if violation != "" || result != "0" {
		t.Fatalf("outer([{x: 1}, {x: 2}, {x: 1}], 0, 2) = %s, violation %q; want 0 and no violation", result, violation)
	}
	_, violation = callUnderNode(t, out, "./a.js", "outer", "[{ x: 1 }, { x: 2 }, { x: 3 }]", "0", "2")
	requireViolation(t, violation, "outer requires ")
}

// requireEmittedContains fails unless the built module out/file holds want.
func requireEmittedContains(t *testing.T, out, file, want string) {
	t.Helper()
	emitted, err := os.ReadFile(filepath.Join(out, file))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(emitted), want) {
		t.Fatalf("%s does not hold %q:\n%s", file, want, emitted)
	}
}

// arrayElementsModule declares pick and outer over an array of element type. Both
// require the indices to be in bounds and their elements to be equal, so outer's
// own requires proves pick's.
func arrayElementsModule(parameter, arguments string) string {
	clause := "0 <= i and i < Array.length(a) and 0 <= j and j < Array.length(a) and Array.at(a, i) == Array.at(a, j)"
	return "pick : (" + parameter + ", i: int, j: int) -> int\n  requires " + clause + "\npick = (" + arguments + ") -> i\n\n" +
		"pub outer : (" + parameter + ", i: int, j: int) -> int\n  requires " + clause + "\nouter = (" + arguments + ") -> pick(a, i, j)\n"
}

// TestCheckedRunRefusesUnverifiedPredicateInRequires names the refusal for a callee
// the checker does not verify: its termination check fails, so the clause cannot be
// checked at run time and the build stops, naming the callee.
func TestCheckedRunRefusesUnverifiedPredicateInRequires(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), "spin : (n: int) -> bool\nspin = n -> spin(n + 1)\n\npub half : (n: int) -> int\n  requires spin(n)\nhalf = n -> n\n\npub outer : (n: int) -> int\n  requires spin(n)\nouter = n -> half(n)\n")
	err := build(filepath.Join(src, "a.quill"), "./runtime.js", t.TempDir(), true, false)
	if err == nil {
		t.Fatal("checked build accepted a requires clause that calls an unverified predicate")
	}
	if !strings.Contains(err.Error(), "half requires calls spin, which the checker does not verify as pure and total") {
		t.Fatalf("refusal does not name spin and the reason:\n%v", err)
	}
}

// requireEvenOuterOutcomes calls outer with an argument the predicate accepts, which
// returns it, and with one it refuses, which throws a violation that shows the clause.
func requireEvenOuterOutcomes(t *testing.T, out, module string) {
	t.Helper()
	result, violation := callUnderNode(t, out, module, "outer", "2")
	if violation != "" || result != "2" {
		t.Fatalf("outer(2) = %s, violation %q; want 2 and no violation", result, violation)
	}
	_, violation = callUnderNode(t, out, module, "outer", "1")
	requireViolation(t, violation, "outer requires even(n); arguments {\"n\":1}")
}

// callUnderNode imports module from out and calls fn with args, which are JavaScript
// literals, under node. It returns the result as JSON, or the message of the
// RefinementViolation the call throws.
func callUnderNode(t *testing.T, out, module, fn string, args ...string) (string, string) {
	t.Helper()
	if _, err := testutil.NodeCommand(nil, "node", "--version").Output(); err != nil {
		t.Skip("node is not on the PATH; checked build runtime test needs node")
	}
	writeDriveModule(t, out)
	driver := `const { ` + fn + ` } = await import(` + mustJSON(t, module) + `);
const results = { value: null, violation: null };
try {
  results.value = ` + fn + `(` + strings.Join(args, ", ") + `);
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
		Value     json.RawMessage `json:"value"`
		Violation *struct {
			Name    string `json:"name"`
			Message string `json:"message"`
		} `json:"violation"`
	}
	if err := json.Unmarshal(stdout, &results); err != nil {
		t.Fatalf("driver output %q: %v", stdout, err)
	}
	if results.Violation == nil {
		return string(results.Value), ""
	}
	if results.Violation.Name != "RefinementViolation" {
		t.Fatalf("%s threw %s, want RefinementViolation", fn, results.Violation.Name)
	}
	return "", results.Violation.Message
}
