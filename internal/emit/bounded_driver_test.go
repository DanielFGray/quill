package emit

import (
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
)

// boundedSource emits a one-file program and runs a runner against it.
func boundedSource(t *testing.T, source, runner string) (string, []byte, error) {
	t.Helper()
	file, parseErrors := syntax.Parse("bounded.quill", source)
	if len(parseErrors) != 0 {
		t.Fatalf("parse errors: %v", parseErrors)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	js := Emit(program, absRuntime(t))
	out, err := runNodeOn(t, js, runner)
	return js, out, err
}

const closureCaptureSource = "pub f : (int, (int -> int)) -> int\n" +
	"pub g : (int, (int -> int)) -> int\n" +
	"let bounded f = (a, k) -> if a == 0 then k(0) else g(0, (m) -> m + a)\n" +
	"let bounded g = (a, k) -> f(a, k)\n"

// TestBoundedClosureKeepsTheParameterItCaptured covers a closure escaping the
// driver. f builds `(m) -> m + a` and hands it to g; g's jump writes the slot f's
// `a` lives in. The closure reads that slot when it runs, which is after the jump,
// so it sees the new value. The driver binds the captured parameter to a
// temporary per iteration instead, which is what keeps the value.
func TestBoundedClosureKeepsTheParameterItCaptured(t *testing.T) {
	js, out, err := boundedSource(t, closureCaptureSource,
		"import { f } from './program.mjs';\n"+
			"process.stdout.write(String(f(41, (n) => n)));\n")
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
	if string(out) != "41" {
		t.Fatalf("f(41, identity) = %q, want 41: a closure read the driver slot after the jump\n%s",
			out, js)
	}
}

// TestBoundedClosuresSurviveSwapsAndShadowing stresses the capture past its
// single fixture. Three closures escape one jump: two read the swapped
// parameters a and b, and the third binds its own parameter named a, which
// shadows the driver's. The assertion is on the public result, not on the
// temporaries that carry it.
func TestBoundedClosuresSurviveSwapsAndShadowing(t *testing.T) {
	source := "pub f : (int, int, int) -> int\n" +
		"pub g : (int, int, int, (int -> int), (int -> int), (int -> int)) -> int\n" +
		"let bounded f = (n, a, b) -> if n == 0 then 0 else g(n - 1, b, a, (m) -> m + a, (a) -> a + 1000, (m) -> m + b)\n" +
		"let bounded g = (n, a, b, c1, c2, c3) -> if n == 0 then c1(0) + c2(0) + c3(0) else f(n, a, b)\n"
	js, out, err := boundedSource(t, source,
		"import { f } from './program.mjs';\n"+
			"process.stdout.write(String(f(1, 10, 20)));\n")
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
	// c1 captures a (10), c2's own parameter shadows a (0 + 1000), c3 captures
	// b (20), after the jump swaps a and b into each other's slots.
	if string(out) != "1030" {
		t.Fatalf("f(1, 10, 20) = %q, want 1030: a closure lost its parameter across the jump\n%s",
			out, js)
	}
}

// TestBoundedClosureCarriedAcrossManyJumps runs the review's capture program,
// where each f step builds a new closure and the carried one is invoked forty
// steps later. Only capture by value returns 1: the slot the closures read has
// been overwritten forty times since.
func TestBoundedClosureCarriedAcrossManyJumps(t *testing.T) {
	source := "pub f : (int, (int -> int)) -> int\n" +
		"pub g : (int, (int -> int)) -> int\n" +
		"let bounded f = (n, cb) -> if n == 0 then cb(0) else g(n - 1, x -> n)\n" +
		"let bounded g = (n, cb) -> if n == 0 then cb(0) else f(n - 1, cb)\n"
	js, out, err := boundedSource(t, source,
		"import { f } from './program.mjs';\n"+
			"process.stdout.write(String(f(41, (n) => n)));\n")
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
	if string(out) != "1" {
		t.Fatalf("f(41, identity) = %q, want 1: a carried closure read a reused slot\n%s",
			out, js)
	}
}

const shadowedMemberSource = "pub f : int -> int\n" +
	"pub g : int -> int\n" +
	"let bounded f = (n) -> if n == 0 then 0 else g(n - 1)\n" +
	"let bounded g = (n) -> if n == 0 then let f = (x) -> 42 in f(n) else f(n - 1)\n"

// TestBoundedShadowedMemberIsNotAJump covers a local binding that shadows a group
// member inside a genuine mutual cycle. `let f = (x) -> 42 in f(n)` calls the
// LOCAL f, but the driver matched the callee by name alone and jumped to the
// member. f and g call each other, so without scope the group plans a jump;
// with scope the local call stays a call and returns 42.
func TestBoundedShadowedMemberIsNotAJump(t *testing.T) {
	js, out, err := boundedSource(t, shadowedMemberSource,
		"import { g } from './program.mjs';\n"+
			"process.stdout.write(String(g(0)));\n")
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
	if string(out) != "42" {
		t.Fatalf("g(0) = %q, want 42: a local shadowing a member became a jump to the member\n%s",
			out, js)
	}
}

// TestBoundedShadowedMemberUnderWork is the non-tail half: the local call's
// result is used, which would disqualify a member call, but a local call is
// not a group call at all.
func TestBoundedShadowedMemberUnderWork(t *testing.T) {
	source := "pub f : int -> int\n" +
		"pub g : int -> int\n" +
		"let bounded f = (n) -> if n == 0 then 0 else g(n - 1)\n" +
		"let bounded g = (n) -> if n == 0 then let f = (x) -> 42 in 1 + f(n) else f(n - 1)\n"
	js, out, err := boundedSource(t, source,
		"import { g } from './program.mjs';\n"+
			"process.stdout.write(String(g(0)));\n")
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
	if string(out) != "43" {
		t.Fatalf("g(0) = %q, want 43: a shadowed local call was mistaken for a member call\n%s",
			out, js)
	}
}

// TestBoundedAliasHiddenLocalKeepsOuterCall is the first round-5 program: a
// later local reuses the member's name, so text substitution alone points the
// alias call at the local. The driver renames the shadowing local before
// resolving aliases, so next still means the outer count at both depths.
func TestBoundedAliasHiddenLocalKeepsOuterCall(t *testing.T) {
	source := "pub count : int -> int\n" +
		"let bounded count = n -> if n == 0 then 0 else let next = count in let count = x -> 42 in next(n - 1)\n"
	for _, depth := range []struct {
		input string
		want  string
	}{
		{"1", "0"},
		{"100000", "0"},
	} {
		js, out, err := boundedSource(t, source,
			"import { count } from './program.mjs';\n"+
				"process.stdout.write(String(count("+depth.input+")));\n")
		if err != nil {
			t.Fatalf("node: %v\n%s\n%s", err, out, js)
		}
		if string(out) != depth.want {
			t.Fatalf("count(%s) = %q, want %s: the alias call reached the shadowing local\n%s",
				depth.input, out, depth.want, js)
		}
	}
}

// TestBoundedAliasHiddenMutualKeepsOuterCall is the second round-5 program: the
// same hiding inside a genuine mutual cycle. Before renaming, both locals
// emitted into one case block and the later const captured the earlier
// initializer, throwing before any call ran.
func TestBoundedAliasHiddenMutualKeepsOuterCall(t *testing.T) {
	source := "pub f : int -> int\n" +
		"pub g : int -> int\n" +
		"let bounded f = n -> if n == 0 then 0 else let next = g in let g = x -> 42 in next(n - 1)\n" +
		"let bounded g = n -> f(n)\n"
	for _, depth := range []struct {
		input string
		want  string
	}{
		{"1", "0"},
		{"100000", "0"},
	} {
		js, out, err := boundedSource(t, source,
			"import { f } from './program.mjs';\n"+
				"process.stdout.write(String(f("+depth.input+")));\n")
		if err != nil {
			t.Fatalf("node: %v\n%s\n%s", err, out, js)
		}
		if string(out) != depth.want {
			t.Fatalf("f(%s) = %q, want %s: the alias call reached the shadowing local\n%s",
				depth.input, out, depth.want, js)
		}
	}
}

// TestBoundedSelfNamedAliasKeepsOuterSemantics is the sequential same-name
// initializer: the binding's own initializer reads the outer member, never
// itself, and the local takes its new name only for later expressions.
func TestBoundedSelfNamedAliasKeepsOuterSemantics(t *testing.T) {
	source := "pub count : int -> int\n" +
		"let bounded count = n -> if n == 0 then 0 else let count = count in count(n - 1)\n"
	for _, depth := range []struct {
		input string
		want  string
	}{
		{"1", "0"},
		{"100000", "0"},
	} {
		js, out, err := boundedSource(t, source,
			"import { count } from './program.mjs';\n"+
				"process.stdout.write(String(count("+depth.input+")));\n")
		if err != nil {
			t.Fatalf("node: %v\n%s\n%s", err, out, js)
		}
		if string(out) != depth.want {
			t.Fatalf("count(%s) = %q, want %s: the self-named alias lost the outer function\n%s",
				depth.input, out, depth.want, js)
		}
	}
}

// TestBoundedSequentialSameNameInitializer is the sequential half of binding
// identity: each initializer reads the bindings before it, never its own. The
// first initializer reads the outer parameter, the second reads the local the
// first line bound. Before sequential emission the first const read itself;
// reading the outer parameter in the second line instead would loop forever.
func TestBoundedSequentialSameNameInitializer(t *testing.T) {
	source := "pub count : int -> int\n" +
		"let bounded count = n -> if n == 0 then 0 else let n = n - 1, m = n in count(m)\n"
	for _, depth := range []struct {
		input string
		want  string
	}{
		{"5", "0"},
		{"100000", "0"},
	} {
		js, out, err := boundedSource(t, source,
			"import { count } from './program.mjs';\n"+
				"process.stdout.write(String(count("+depth.input+")));\n")
		if err != nil {
			t.Fatalf("node: %v\n%s\n%s", err, out, js)
		}
		if string(out) != depth.want {
			t.Fatalf("count(%s) = %q, want %s: a sequential initializer lost its binding\n%s",
				depth.input, out, depth.want, js)
		}
	}
}

// TestBoundedDriverKeepsArmMetadata covers a rewrite that dropped it. The
// driver's parameter substitution copies every member body, and copying a
// match arm field by field dropped ElementRepresentation — so an array
// element test for a string-literal constructor fell back to a tag-field read
// and every colour matched Green. Whole-node copies keep the metadata, and
// the driver below proves Red stays Red, shallow and deep.
func TestBoundedDriverKeepsArmMetadata(t *testing.T) {
	source := "type Colour = | Red | Green\n" +
		"pub f : (Array<Colour>, int) -> int\n" +
		"pub g : (Array<Colour>, int) -> int\n" +
		"let bounded f = (xs, n) -> if n == 0 then match xs { [] -> 0, [Red, ...rest] -> 1, [Green, ...rest] -> 2 } else g(xs, n - 1)\n" +
		"let bounded g = (xs, n) -> f(xs, n)\n"
	for _, tc := range []struct {
		runner string
		want   string
	}{
		{"process.stdout.write(String(f(['Red'], 0)));", "1"},
		{"process.stdout.write(String(f(['Green'], 0)));", "2"},
		{"process.stdout.write(String(f(['Red'], 100000)));", "1"},
	} {
		js, out, err := boundedSource(t, source,
			"import { f } from './program.mjs';\n"+tc.runner+"\n")
		if err != nil {
			t.Fatalf("node: %v\n%s\n%s", err, out, js)
		}
		if string(out) != tc.want {
			t.Fatalf("got %q, want %s: the driver lost an arm's representation\n%s",
				out, tc.want, js)
		}
	}
}

// TestBoundedTransparentAliasRunsAsAJump proves a safe alias through the whole
// pipeline: the checker accepts the direct tail call through the alias, the
// planner resolves it to the member, and depth 100,000 runs in constant stack.
func TestBoundedTransparentAliasRunsAsAJump(t *testing.T) {
	source := "pub count : int -> int\n" +
		"let bounded count = n -> if n == 0 then 0 else let next = count in next(n - 1)\n"
	js, out, err := boundedSource(t, source,
		"import { count } from './program.mjs';\n"+
			"process.stdout.write(String(count(100000)));\n")
	if err != nil {
		t.Fatalf("node: %v\n%s\n%s", err, out, js)
	}
	if string(out) != "0" {
		t.Fatalf("count(100000) = %q, want 0\n%s", out, js)
	}
}

// TestBoundedCheckerAndEmitterAgree pins the two-tree contract: a group the
// checker accepts, the emitter plans. Each source is a promised mutual group
// with no diagnostics, so mutualPlan must succeed on the checked tree the
// emitter is about to write. (The converse is not required: the checker may
// reject what the planner would take, and the rejection wins.)
func TestBoundedCheckerAndEmitterAgree(t *testing.T) {
	tests := []struct {
		name   string
		source string
	}{
		{"direct tail calls", shadowedMemberSource},
		{"a non-tail local call", "pub f : int -> int\n" +
			"pub g : int -> int\n" +
			"let bounded f = (n) -> if n == 0 then 0 else g(n - 1)\n" +
			"let bounded g = (n) -> if n == 0 then let f = (x) -> 42 in 1 + f(n) else f(n - 1)\n"},
		{"a transparent alias", "pub count : int -> int\n" +
			"pub step : int -> int\n" +
			"let bounded count = n -> if n == 0 then 0 else step(n - 1)\n" +
			"let bounded step = n -> if n == 0 then 0 else let next = count in next(n - 1)\n"},
		{"a captured parameter", closureCaptureSource},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			file, parseErrors := syntax.Parse("bounded.quill", test.source)
			if len(parseErrors) != 0 {
				t.Fatalf("parse errors: %v", parseErrors)
			}
			program, diagnostics := checker.Check(file)
			if len(diagnostics) != 0 {
				t.Fatalf("the checker must accept this program: %v", diagnostics)
			}
			bindings := map[string]checker.Binding{}
			for _, binding := range program.Bindings {
				bindings[binding.Name] = binding
			}
			e := &emitter{
				locals: map[string]bool{}, topLevel: map[string]bool{},
				linear: map[string]linearPlan{}, w: newWriter(nil),
			}
			for _, group := range program.Order {
				if len(group) < 2 || !program.BoundedGroups[group[0]] {
					continue
				}
				if plan := e.mutualPlan(group, bindings); plan == nil {
					t.Fatalf("the emitter cannot plan a group the checker accepted: %v", group)
				}
			}
		})
	}
}

// TestBoundedRefusesAGroupItCannotDrive is the emitter's half of the promise. A
// promised group of several members needs the driver, because its members call each
// other and neither has a self call for the loop rewrite. When the driver cannot be
// built, emitting the members as plain calls would overflow the host stack the
// promise says cannot be reached, so the emitter refuses instead.
//
// The two cases are the ways a member stops being a plain function the driver can
// switch on: a member that is not a lambda, and a member the linear rest rewrite has
// already lifted. Both are built here rather than written as Quill, because a source
// program that reaches them is contrived, and the contract under test is the refusal.
func TestBoundedRefusesAGroupItCannotDrive(t *testing.T) {
	member := &checker.Name{Text: "g"}
	tests := []struct {
		name     string
		group    []string
		bindings map[string]checker.Binding
	}{
		{
			name:  "a member that is not a function",
			group: []string{"f", "k"},
			bindings: map[string]checker.Binding{
				"f": {Name: "f", Value: &checker.Lambda{
					Parameters: []string{"n"},
					Body:       &checker.Call{Function: member, Arguments: []checker.Expr{&checker.Name{Text: "n"}}},
				}},
				// A constant the group holds: the driver switches on members and
				// this one has no parameters to switch on.
				"k": {Name: "k", Value: &checker.Literal{Value: "42"}},
			},
		},
		{
			name:  "a member the linear rewrite already lifted",
			group: []string{"f", "g"},
			bindings: map[string]checker.Binding{
				"f": {Name: "f", Value: &checker.Lambda{
					Parameters: []string{"n"},
					Body:       &checker.Call{Function: member, Arguments: []checker.Expr{&checker.Name{Text: "n"}}},
				}},
				"g": {Name: "g", Value: &checker.Lambda{
					Parameters: []string{"n"},
					Body:       &checker.Call{Function: &checker.Name{Text: "f"}, Arguments: []checker.Expr{&checker.Name{Text: "n"}}},
				}},
			},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			e := &emitter{
				locals: map[string]bool{}, topLevel: map[string]bool{},
				linear: map[string]linearPlan{}, w: newWriter(nil),
			}
			if test.name == "a member the linear rewrite already lifted" {
				e.linear["g"] = linearPlan{}
			}
			program := &checker.Program{
				Order:         [][]string{test.group},
				BoundedGroups: map[string]bool{test.group[0]: true},
			}
			defer func() {
				recovered := recover()
				if recovered == nil {
					t.Fatal("the emitter emitted a promised group it cannot drive")
				}
				refusal, ok := recovered.(Unlowerable)
				if !ok {
					t.Fatalf("the emitter panicked with %T, want a refusal: %v", recovered, recovered)
				}
				if !strings.Contains(refusal.Error(), "bounded") {
					t.Errorf("the refusal does not name the promise: %s", refusal)
				}
			}()
			e.mutualDriver(program, test.group, test.bindings)
		})
	}
}
