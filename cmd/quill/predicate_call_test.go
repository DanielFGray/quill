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

// evenModule declares a pure predicate that a requires clause may call.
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
	requireEmittedContains(t, out, "a.js", "a[i] === a[j]")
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
	requireEmittedContains(t, out, "a.js", "DataEqual(a[i], a[j])")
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

// TestCheckedRunRefusesEffectfulPredicateInRequires names the refusal for a function that
// returns a value but whose clause reads an Effect: it has no Effect to test the clause in,
// so the build stops and names the callee.
func TestCheckedRunRefusesEffectfulPredicateInRequires(t *testing.T) {
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), "service gate : { open: int -> bool }\n\npub half : (n: int) -> int\n  requires gate.open(n)\nhalf = n -> n\n")
	err := build(filepath.Join(src, "a.quill"), inspect.Input{Runtime: "./runtime.js", Checked: true}, t.TempDir())
	if err == nil {
		t.Fatal("checked build accepted a requires clause that calls an effectful check")
	}
	if !strings.Contains(err.Error(), "half requires reads gate.open, an Effect") {
		t.Fatalf("refusal does not name the callee:\n%v", err)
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

// buildRegressChecked builds a regress program in checked mode with each `old, new` pair
// of replacements applied to its source, so a test can export the functions the program
// leaves private. It returns the output directory.
func buildRegressChecked(t *testing.T, name string, replacements ...string) string {
	t.Helper()
	source, err := os.ReadFile(filepath.Join("..", "..", "regress", name+".quill"))
	if err != nil {
		t.Fatal(err)
	}
	src := t.TempDir()
	writeFixture(t, filepath.Join(src, "a.quill"), strings.NewReplacer(replacements...).Replace(string(source)))
	return buildChecked(t, filepath.Join(src, "a.quill"))
}

// TestCheckedRunSelectedCalleeInRequires runs a clause that calls a function selected from
// a parameter (`r.holds(a)`). The clause calls what the caller passes: a record whose
// `holds` refuses the argument makes the call throw, and one that accepts it returns.
func TestCheckedRunSelectedCalleeInRequires(t *testing.T) {
	out := buildRegressChecked(t, "lemma-call-atom-selected-accepted", "sameArgument : ", "pub sameArgument : ")
	positive := "{ holds: (n) => n > 0 }"
	if _, violation := callUnderNode(t, out, "./a.js", "sameArgument", positive, "1", "1"); violation != "" {
		t.Fatalf("sameArgument(positive, 1, 1) threw %q; want no violation", violation)
	}
	_, violation := callUnderNode(t, out, "./a.js", "sameArgument", positive, "-1", "-1")
	requireViolation(t, violation, "sameArgument requires r.holds(a) and a == b; arguments")
	_, violation = callUnderNode(t, out, "./a.js", "sameArgument", positive, "1", "2")
	requireViolation(t, violation, "sameArgument requires r.holds(a) and a == b; arguments")
}

// TestCheckedRunGenericCalleeInRequires runs a clause that calls an unconstrained
// generic function (`positive(apply(double, n))`). The call needs no dictionary, so it
// renders as any call does, and its argument decides the clause.
func TestCheckedRunGenericCalleeInRequires(t *testing.T) {
	out := buildRegressChecked(t, "precondition-generic-callee-pure-argument-accepted", "\nneeds : ", "\npub needs : ", "\nuse : ", "\npub use : ")
	if result, violation := callUnderNode(t, out, "./a.js", "needs", "1"); violation != "" || result != "1" {
		t.Fatalf("needs(1) = %s, violation %q; want 1 and no violation", result, violation)
	}
	_, violation := callUnderNode(t, out, "./a.js", "needs", "-1")
	requireViolation(t, violation, "needs requires positive(apply(double, n)); arguments {\"n\":-1}")
	_, violation = callUnderNode(t, out, "./a.js", "use", "-1", "-1")
	requireViolation(t, violation, "use requires a == b and positive(apply(double, a)); arguments {\"a\":-1,\"b\":-1}")
}

// runEffectUnderNode calls an exported Effect function under the runtime, with the given
// service map (a JavaScript expression), and reports how the Effect ended: its value as
// JSON, or the defect it died of, read as "<name>: <message>" from its JsError. The runtime
// takes a throw inside a step as a Die holding that JsError.
func runEffectUnderNode(t *testing.T, out, fn, services string, args ...string) (value, defect string) {
	t.Helper()
	if _, err := testutil.NodeCommand(nil, "node", "--version").Output(); err != nil {
		t.Skip("node is not on the PATH; checked build runtime test needs node")
	}
	runtime, err := filepath.Abs("../../runtime/js/index.js")
	if err != nil {
		t.Fatal(err)
	}
	writeDriveModule(t, out)
	driver := `import { Run } from ` + mustJSON(t, runtime) + `;
const { ` + fn + ` } = await import("./a.js");
const exit = await Run(` + fn + `(` + strings.Join(args, ", ") + `), new Map(Object.entries(` + services + `)));
const result = { value: null, defect: null };
if (exit.isSuccess()) [result.value] = exit.value();
else {
  const [cause] = exit.cause();
  result.defect = cause.isDefect() ? cause.defect()[0].name + ": " + cause.defect()[0].message : "a typed failure";
}
console.log(JSON.stringify(result));
`
	writeFixture(t, filepath.Join(out, "drive.mjs"), driver)
	stdout, err := testutil.NodeCommand(nil, "node", filepath.Join(out, "drive.mjs")).Output()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, stdout)
	}
	var result struct {
		Value  json.RawMessage `json:"value"`
		Defect string          `json:"defect"`
	}
	if err := json.Unmarshal(stdout, &result); err != nil {
		t.Fatalf("driver output %q: %v", stdout, err)
	}
	return string(result.Value), result.Defect
}

// TestCheckedRunTestsServiceClauseInsideEffect runs the three programs whose `requires`
// reads a service method. The clause is the first step of the function's Effect: building
// the Effect tests nothing, running it with a policy that denies the argument dies of a
// RefinementViolation before the body's services are read, and running it with a policy
// that allows the argument returns the body's value.
func TestCheckedRunTestsServiceClauseInsideEffect(t *testing.T) {
	const clause = "RefinementViolation: measure requires policy.isPublic(path) or policy.owns(user, path); arguments {\"user\":\"u\",\"path\":\"p\"}"
	bodyServices := `file: { readFile: () => "abc" }, count: { countChars: (s) => s.length }`
	for _, name := range []string{"fact-compose-chain", "fact-proof-chain"} {
		t.Run(name, func(t *testing.T) {
			out := buildRegressChecked(t, name, "\nmeasure : ", "\npub measure : ")
			denies := `{ policy: { isPublic: () => false, owns: () => false }, ` + bodyServices + ` }`
			if value, defect := runEffectUnderNode(t, out, "measure", denies, `"u"`, `"p"`); defect != clause {
				t.Errorf("denied: value %s, defect %q; want defect %q", value, defect, clause)
			}
			owner := `{ policy: { isPublic: () => false, owns: () => true }, ` + bodyServices + ` }`
			if value, defect := runEffectUnderNode(t, out, "measure", owner, `"u"`, `"p"`); defect != "" || value != "3" {
				t.Errorf("owner: value %s, defect %q; want 3", value, defect)
			}
		})
	}
	t.Run("fact-atom-call-demand-established-accepted", func(t *testing.T) {
		out := buildRegressChecked(t, "fact-atom-call-demand-established-accepted", "\nmeasure : ", "\npub measure : ")
		// An empty array fails the bound on the left of `and`, so the service on the right is
		// never read: the policy here throws a different error if it is.
		unread := `{ policy: { allows: () => { throw new Error("read past the bound"); } } }`
		_, defect := runEffectUnderNode(t, out, "measure", unread, "[]")
		if !strings.HasPrefix(defect, "RefinementViolation: measure requires 0 < Array.length(xs) and ") {
			t.Errorf("empty: defect %q; want a violation of the bound", defect)
		}
		denies := `{ policy: { allows: () => false } }`
		if _, defect := runEffectUnderNode(t, out, "measure", denies, "[1]"); !strings.HasPrefix(defect, "RefinementViolation: measure requires ") {
			t.Errorf("denied: defect %q; want a violation", defect)
		}
		allows := `{ policy: { allows: () => true } }`
		if value, defect := runEffectUnderNode(t, out, "measure", allows, "[1]"); defect != "" || value != "0" {
			t.Errorf("allowed: value %s, defect %q; want 0", value, defect)
		}
	})
}
