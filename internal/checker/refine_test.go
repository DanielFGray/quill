package checker

import (
	"fmt"
	"testing"

	"quill/internal/types"
)

// A refined value is its base at run time, so it flows into the base freely; a
// bare base value does not flow into the refined type. These are the two halves
// of design.md#no-silent-casts's subtyping rule.
func TestRefinedValueFlowsIntoItsBase(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

accept : Port -> int
accept = p -> p

double : int -> int
double = n -> n + n

main = do {
  x <- succeed(80),
  match Port.check(x) {
    Some { value: p } -> succeed(double(p)),
    None -> succeed(0)
  }
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a refined value must flow into its base: %v", diagnostics)
	}
}

func TestOutOfRangeValueRejectedIntoRefinedType(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

accept : Port -> int
accept = p -> p

main = succeed(accept(70000))
`)
	if len(diagnostics) == 0 {
		t.Fatal("an out-of-range int must not flow into a refined Port")
	}
	if !hasDiagnostic(diagnostics, "call", "Port needs p >= 0 and p < 65536") {
		t.Fatalf("want the refinement diagnostic, got %v", diagnostics)
	}
}

// The decider proves a refined predicate of a closed value, so a literal inside
// the range flows into Port without a check (design.md#refinement-decider).
func TestInRangeLiteralEnteringRefinedType(t *testing.T) {
	for _, literal := range []string{"0", "80", "3000", "65535", "40 + 40"} {
		_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

accept : Port -> int
accept = p -> p

main = succeed(accept(`+literal+`))
`)
		if len(diagnostics) != 0 {
			t.Errorf("accept(%s) must be decided in range, got %v", literal, diagnostics)
		}
	}
}

// A predicate the decider cannot fold still demands the check: the value is not
// a closed expression, so Unknown is the existing rejection.
func TestNonClosedValueStillNeedsCheck(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

accept : Port -> int
accept = p -> p

useIt : int -> int
useIt = n -> accept(n)

main = succeed(useIt(80))
`)
	if len(diagnostics) == 0 {
		t.Fatal("a variable value must not flow into a refined Port without proof")
	}
	if !hasDiagnostic(diagnostics, "call", "Port needs p >= 0 and p < 65536") {
		t.Fatalf("want the refinement diagnostic, got %v", diagnostics)
	}
}

func TestRefinedParameterProvesAnotherRange(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Small = int where s -> s >= 0 and s < 10
type Port = int where p -> p >= 0 and p < 65536

accept : Port -> int
accept = p -> p

use : Small -> int
use = s -> accept(s)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a bounded refined parameter must prove Port: %v", diagnostics)
	}
}

func TestRangeFoldIndexProvesInterval(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Index = int where i -> i >= 0 and i < 5
accept : Index -> int
accept = i -> i

sum = Seq.fold(0..5, 0, (acc, i) -> acc + accept(i))
`)
	if len(diagnostics) != 0 {
		t.Fatalf("the 0..5 fold index must prove 0 <= i < 5: %v", diagnostics)
	}
}

func TestArrayAtIndexProvedByLengthFold(t *testing.T) {
	_, diagnostics := checkSource(t, `
sum : Array<int> -> int
sum = xs -> Seq.fold(0..Array.length(xs), 0, (acc, i) -> acc + Array.at(xs, i))
`)
	if len(diagnostics) != 0 {
		t.Fatalf("the length fold must prove Array.at's index: %v", diagnostics)
	}
}

func TestArrayAtRejectsUnprovedIndexWithBound(t *testing.T) {
	_, diagnostics := checkSource(t, `
read : (xs: Array<int>, i: int) -> int
read = (xs, i) -> Array.at(xs, i)
`)
	if !hasDiagnostic(diagnostics, "call", "Array.at requires 0 <= i and i < Array.length(xs), which is not known here") {
		t.Fatalf("an unproved index must name i and its required bound: %v", diagnostics)
	}
}

// An alias of Array.at inherits the precondition because it is part of the
// function type (design.md#preconditions): a call through the alias with an
// out-of-bounds index is refused at the inner call.
func TestArrayAtPreconditionSurvivesAliasing(t *testing.T) {
	_, diagnostics := checkSource(t, `
get = Array.at
read = xs -> get(xs, -1)
`)
	if !hasDiagnostic(diagnostics, "call", "get requires 0 <= -1 and -1 < Array.length(xs), which is not known here") {
		t.Fatalf("an aliased out-of-bounds index must be refused at the inner call: %v", diagnostics)
	}
}

// The same alias admits an index the decider proves, so the precondition travels
// with the alias rather than with the direct Array.at spelling.
func TestArrayAtAliasProvedByLengthFold(t *testing.T) {
	_, diagnostics := checkSource(t, `
get = Array.at
sum : Array<int> -> int
sum = xs -> Seq.fold(0..Array.length(xs), 0, (acc, i) -> acc + get(xs, i))
`)
	if len(diagnostics) != 0 {
		t.Fatalf("an alias must admit a proven index: %v", diagnostics)
	}
}

func TestRequiresChecksArgumentsAndBranchFacts(t *testing.T) {
	accepted := []string{
		`consume : (x: int) -> Effect<{}, never, unit> requires x > 0
consume = x -> succeed(())
result = consume(3)`,
		`consume : (x: int) -> Effect<{}, never, unit> requires x > 0
consume = x -> succeed(())
run = x -> if x > 0 then consume(x) else succeed(())`,
	}
	for _, source := range accepted {
		_, diagnostics := checkSource(t, source)
		if len(diagnostics) != 0 {
			t.Errorf("a proven requires predicate must be accepted: %v", diagnostics)
		}
	}

	_, diagnostics := checkSource(t, `consume : (x: int) -> Effect<{}, never, unit> requires x > 0
consume = x -> succeed(())
run = y -> consume(y)`)
	if !hasDiagnostic(diagnostics, "call", "consume requires y > 0, which is not known here") {
		t.Fatalf("an unproved demand must name the callee and substituted predicate: %v", diagnostics)
	}
}

func TestServiceMemberRequiresUsesBranchFacts(t *testing.T) {
	_, diagnostics := checkSource(t, `service file : { readFile: (path: string) -> string requires path != "" }
read = path -> if path != "" then do { value <- file.readFile(path), succeed(value) } else succeed("empty")`)
	if len(diagnostics) != 0 {
		t.Fatalf("a service member demand must be discharged inside its guard: %v", diagnostics)
	}
}

func TestBranchBoundsBelongToTheirBinding(t *testing.T) {
	_, diagnostics := checkSource(t, `consume : (n: int) -> Effect<{}, never, unit> requires n > 0
consume = n -> succeed(())
run = x -> if x > 0 then (x -> consume(x))(-1) else succeed(())`)
	if !hasDiagnostic(diagnostics, "call", "consume requires x > 0, which is not known here") {
		t.Fatalf("a shadowing lambda must not inherit the outer interval: %v", diagnostics)
	}

	_, diagnostics = checkSource(t, `consume : (n: int) -> Effect<{}, never, unit> requires n > 0
consume = n -> succeed(())
run = x -> if x > 0 then consume(x) else succeed(())`)
	if len(diagnostics) != 0 {
		t.Fatalf("the guarded use of the same binding must stay accepted: %v", diagnostics)
	}
}

// Running a check and testing it by `if` narrows the binding to a result fact,
// and a `requires` naming the same check is discharged by same-atom entailment
// (design.md#narrowing, design.md#implication). The three forms pin the tracer's acceptance:
// guarded compiles, a missing check rejects with the demand, and a bound but
// untested check names the binding (TARGET.md variants 1 and 3).
func TestCheckFactNarrowsAndDischarges(t *testing.T) {
	guarded := `
service file : { readFile: (path: string) -> string requires isPublic(path) }
isPublic : string -> Effect<{}, never, bool>
isPublic = path -> succeed(true)
read = path -> do {
  ok <- isPublic(path),
  if ok then do { value <- file.readFile(path), succeed(value) } else succeed("denied")
}
main = do { text <- read("a.txt"), succeed(text) }
`
	_, diagnostics := checkSource(t, guarded)
	if len(diagnostics) != 0 {
		t.Fatalf("the guarded check must discharge the requires: %v", diagnostics)
	}

	unguarded := `
service file : { readFile: (path: string) -> string requires isPublic(path) }
isPublic : string -> Effect<{}, never, bool>
isPublic = path -> succeed(true)
read = path -> do { value <- file.readFile(path), succeed(value) }
main = do { text <- read("a.txt"), succeed(text) }
`
	_, diagnostics = checkSource(t, unguarded)
	if !hasDiagnostic(diagnostics, "call", "readFile requires isPublic(path), which is not known here") {
		t.Fatalf("a missing check must name the demand, got %v", diagnostics)
	}

	boundUntested := `
service file : { readFile: (path: string) -> string requires isPublic(path) }
isPublic : string -> Effect<{}, never, bool>
isPublic = path -> succeed(true)
read = path -> do { ok <- isPublic(path), file.readFile(path) }
main = do { text <- read("a.txt"), succeed(text) }
`
	_, diagnostics = checkSource(t, boundUntested)
	if !hasDiagnostic(diagnostics, "call", "ok is true only if it holds, but nothing here tests ok") {
		t.Fatalf("a bound but untested check must name ok, got %v", diagnostics)
	}
}

// The fact a check establishes belongs to the bindings it names, not to their
// spelling: a shadowing lambda parameter must not inherit an outer argument's
// fact (design.md#implication).
func TestCheckFactDoesNotLeakToShadowedArgument(t *testing.T) {
	_, diagnostics := checkSource(t, `
service file : { readFile: (path: string) -> string requires isPublic(path) }
isPublic : string -> Effect<{}, never, bool>
isPublic = path -> succeed(true)
read = path -> do {
  ok <- isPublic(path),
  if ok then (path -> file.readFile(path))("other") else succeed("")
}
main = do { text <- read("a.txt"), succeed(text) }
`)
	if !hasDiagnostic(diagnostics, "call", "readFile requires isPublic(path), which is not known here") {
		t.Fatalf("a shadowed path must not reuse the outer fact: %v", diagnostics)
	}
}

// A closed value enters a refined type only when its predicate holds under
// JavaScript Number arithmetic (design.md#numbers-and-conditions).
func TestRefinementProofUsesBinary64(t *testing.T) {
	tests := []struct {
		what    string
		pred    string
		value   string
		wantErr bool
	}{
		// (2^53-1 + 2) rounds to 2^53, then - (2^53-1) leaves 1: a proof of
		// p == 2 is false at run time and must be refused.
		{"precision loss proves a false equality", "p == 2", "(9007199254740991 + 2) - 9007199254740991", true},
		{"precision loss proves the true equality", "p == 1", "(9007199254740991 + 2) - 9007199254740991", false},
		// 2^63-1 + 1 stays positive as a JavaScript Number, though int64 wraps
		// to negative: a proof of p < 0 is false and must be refused.
		{"int64 overflow proves a false sign", "p < 0", "9223372036854775807 + 1", true},
		{"int64 overflow proves the true sign", "p > 0", "9223372036854775807 + 1", false},
	}
	for _, test := range tests {
		source := fmt.Sprintf("type T = int where p -> %s\nx : T\nx = %s\n", test.pred, test.value)
		_, diagnostics := checkSource(t, source)
		if test.wantErr {
			if len(diagnostics) == 0 {
				t.Errorf("%s: the value %s must be refused, but it was admitted", test.what, test.value)
				continue
			}
			if !hasDiagnostic(diagnostics, "x", "T needs "+test.pred) {
				t.Errorf("%s: want the refinement diagnostic, got %v", test.what, diagnostics)
			}
		} else if len(diagnostics) != 0 {
			t.Errorf("%s: the value %s must be admitted, got %v", test.what, test.value, diagnostics)
		}
	}
}

// Two refined types over the same base are different declarations: a value of
// one does not flow into the other.
func TestDistinctRefinedTypesDoNotFlowIntoEachOther(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Low = int where p -> p >= 0
type High = int where p -> p <= 100

useHigh : High -> int
useHigh = p -> p

main = do {
  x <- succeed(80),
  match Low.check(x) {
    Some { value: p } -> succeed(useHigh(p)),
    None -> succeed(0)
  }
}
`)
	if len(diagnostics) == 0 {
		t.Fatal("a Low value must not flow into a High parameter")
	}
	if !hasDiagnostic(diagnostics, "call", "High needs p <= 100") {
		t.Fatalf("want the refinement diagnostic naming High, got %v", diagnostics)
	}
}

// The predicate must be bool: a non-bool predicate is rejected.
func TestRefinedPredicateMustBeBool(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Bad = int where p -> p + 1
`)
	if len(diagnostics) == 0 {
		t.Fatal("a non-bool refinement predicate must be rejected")
	}
	if !hasDiagnostic(diagnostics, "p", "must be bool") {
		t.Fatalf("want the predicate type diagnostic, got %v", diagnostics)
	}
}

// A refined parameter runs as its base inside an operator: `p + 1` with
// p : Port is int arithmetic, so the one-line binding below checks (design.md#refined-types-are-nominal).
func TestRefinedOperandWidensInOperators(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

next : Port -> int = p -> p + 1
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a refined operand must widen to its base: %v", diagnostics)
	}
}

// A bare base value in a refined branch is refused, even when the other branch
// is checked. The two branches join without direction, so the if is int, and
// int meets the Port result at the lambda body: the diagnostic names the whole
// if, which is neither a name nor a literal, as `this value`.
func TestUncheckableBranchRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

pick : (bool, Port) -> Port
pick = (b, p) -> if b then p else 70000
`)
	if len(diagnostics) == 0 {
		t.Fatal("an int branch into a Port result must be refused")
	}
	if !hasDiagnostic(diagnostics, "result", "this value is int, and Port needs p >= 0 and p < 65536. Check it: Port.check(n) returns Option<Port>.") {
		t.Fatalf("want the value-naming diagnostic, got %v", diagnostics)
	}
}

// Two checked branches keep the refinement: the if has type Port.
func TestRefinedBranchesAccepted(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

choose : (bool, Port, Port) -> Port
choose = (b, p, q) -> if b then p else q
`)
	if len(diagnostics) != 0 {
		t.Fatalf("two Port branches must keep the refinement: %v", diagnostics)
	}
}

// A constructor field of refined type refuses a bare base value.
func TestConstructorFieldRefusedWithoutCheck(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

type Conf = | MkConf { port: Port }

bad : Conf = MkConf { port: 70000 }
`)
	if len(diagnostics) == 0 {
		t.Fatal("an int constructor field into a Port field must be refused")
	}
	if !hasDiagnostic(diagnostics, "port", "Port needs p >= 0 and p < 65536") {
		t.Fatalf("want the refinement diagnostic, got %v", diagnostics)
	}
	if !hasDiagnostic(diagnostics, "port", "70000 is int, and Port needs p >= 0 and p < 65536. Check it: Port.check(70000) returns Option<Port>.") {
		t.Fatalf("want the value-naming diagnostic, got %v", diagnostics)
	}
}

// An array literal of bare base values is not an array of the refinement, and
// a refinement inside a type argument is invariant (design.md#refined-types-are-nominal).
func TestArrayElementRefusedWithoutCheck(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

ports : Array<Port> = [70000]
`)
	if len(diagnostics) == 0 {
		t.Fatal("an int element into Array<Port> must be refused")
	}
}

func TestRefinedArraysAreInvariant(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

one : Array<Port> = []
xs : Array<int> = one
`)
	if len(diagnostics) == 0 {
		t.Fatal("Array<Port> must not flow into Array<int>")
	}
}

// The checked value of Port.check flows into a Port parameter.
func TestMatchOnCheckAccepted(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

accept : Port -> int
accept = p -> p

main = succeed(match Port.check(80) {
  Some { value: p } -> accept(p),
  None -> 0
})
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a checked Port must flow into a Port parameter: %v", diagnostics)
	}
}

// Siblings join without direction: the order of array elements never decides
// the verdict. A mixed array is Array<int> either way round; two Ports keep
// the refinement.
func TestArrayElementsJoinSymmetrically(t *testing.T) {
	program, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

forward : Port -> Array<int>
forward = p -> [p, 1]

backward : Port -> Array<int>
backward = p -> [1, p]

both : (Port, Port) -> Array<Port>
both = (p, q) -> [p, q]
`)
	if len(diagnostics) != 0 {
		t.Fatalf("sibling elements must join the same type in any order: %v", diagnostics)
	}
	want := map[string]string{
		"forward":  "Port -> Array<int>",
		"backward": "Port -> Array<int>",
		"both":     "(Port, Port) -> Array<Port>",
	}
	for _, binding := range program.Bindings {
		wantType, ok := want[binding.Name]
		if !ok {
			continue
		}
		if got := types.Print(binding.Type); got != wantType {
			t.Fatalf("%s : %s, want %s", binding.Name, got, wantType)
		}
		delete(want, binding.Name)
	}
	for name := range want {
		t.Fatalf("no binding for %s", name)
	}
}

// Siblings join without direction: an if with one refined and one bare branch
// is int whichever branch comes first.
func TestIfBranchesJoinSymmetrically(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

first : (bool, Port) -> int
first = (b, p) -> if b then p else 70000

second : (bool, Port) -> int
second = (b, p) -> if b then 70000 else p
`)
	if len(diagnostics) != 0 {
		t.Fatalf("sibling branches must join the same type in any order: %v", diagnostics)
	}
}

// The join is int in both branch orders, so the reversed pick is refused at
// the Port result exactly like the original order.
func TestReversedPickRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

pick : (bool, Port) -> Port
pick = (b, p) -> if b then 70000 else p
`)
	if len(diagnostics) == 0 {
		t.Fatal("an int branch into a Port result must be refused in either order")
	}
	if !hasDiagnostic(diagnostics, "result", "this value is int, and Port needs p >= 0 and p < 65536. Check it: Port.check(n) returns Option<Port>.") {
		t.Fatalf("want the value-naming diagnostic, got %v", diagnostics)
	}
}

// Match arms join without direction: Port then int is int in both arm orders,
// and a Port result refuses the joined int.
func TestMatchArmsJoinSymmetrically(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

first : (bool, Port) -> int
first = (b, p) -> match b {
  true -> p,
  false -> 0
}

second : (bool, Port) -> int
second = (b, p) -> match b {
  false -> 0,
  true -> p
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("sibling arms must join the same type in any order: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

refused : (bool, Port) -> Port
refused = (b, p) -> match b {
  true -> p,
  false -> 0
}
`)
	if len(diagnostics) == 0 {
		t.Fatal("joined int arms into a Port result must be refused")
	}
	if !hasDiagnostic(diagnostics, "result", "this value is int, and Port needs p >= 0 and p < 65536. Check it: Port.check(n) returns Option<Port>.") {
		t.Fatalf("want the value-naming diagnostic, got %v", diagnostics)
	}
}

// The canRead/measure/report chain (design.md#implication, design.md#result-facts): a predicate alias
// names the reading rule, canRead declares a result fact that implies it, and
// measure's `requires` is met by canRead's known result. The alias expands at
// the demand and in the result fact.
func TestComposedFactsChainTypechecks(t *testing.T) {
	_, diagnostics := checkSource(t, composedFactsPrelude+`
canRead : (user: string, path: string) -> Effect<PolicyRows, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  public <- policy.isPublic(path),
  if public then succeed(true) else policy.owns(user, path)
}

measure : (user: string, path: string) -> Effect<ReadRows, never, int> requires mayRead(user, path)
measure = (user, path) -> do {
  text <- file.readFile(user, path),
  count.countChars(text)
}

report = (user, path) -> do {
  ok <- canRead(user, path),
  if ok then measure(user, path) else fail(Denied { user: user, path: path })
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("the canRead/measure/report chain must typecheck: %v", diagnostics)
	}
}

// A declared result fact is held on every tail path (design.md#result-facts): a branch that
// returns succeed(true) establishes nothing, so the else-branch is rejected
// (TARGET.md variant 4).
func TestResultFactHeldOnEveryTailPath(t *testing.T) {
	_, diagnostics := checkSource(t, composedFactsPrelude+`
canRead : (user: string, path: string) -> Effect<PolicyRows, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  public <- policy.isPublic(path),
  if public then succeed(true) else succeed(true)
}
`)
	if !hasDiagnostic(diagnostics, "canRead", "canRead's result must imply mayRead") {
		t.Fatalf("want the result-fact diagnostic, got %v", diagnostics)
	}
}

// A check for one user does not meet a demand for another (design.md#implication): the
// result fact canRead("ana", path) implies mayRead("ana", path), and the demand
// names "bo" (TARGET.md variant 2).
func TestResultFactImplicationNamesDifferingUser(t *testing.T) {
	_, diagnostics := checkSource(t, composedFactsPrelude+`
canRead : (user: string, path: string) -> Effect<PolicyRows, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  public <- policy.isPublic(path),
  if public then succeed(true) else policy.owns(user, path)
}

measure : (user: string, path: string) -> Effect<ReadRows, never, int> requires mayRead(user, path)
measure = (user, path) -> do {
  text <- file.readFile(user, path),
  count.countChars(text)
}

report = (path) -> do {
  ok <- canRead("ana", path),
  if ok then measure("bo", path) else fail(Denied { user: "ana", path: path })
}
`)
	if !hasDiagnostic(diagnostics, "call", "The users differ.") {
		t.Fatalf("want the differing-user diagnostic, got %v", diagnostics)
	}
}

// composedFactsPrelude is the shared service surface of the compose-and-imply
// slice: the policy and file services, the mayRead alias, and the row aliases.
const composedFactsPrelude = `
error Denied { user: string, path: string }

service policy : {
  isPublic: (path: string) -> bool,
  owns: (user: string, path: string) -> bool
}

alias mayRead(user, path) = policy.isPublic(path) or policy.owns(user, path)

service file : { readFile: (user: string, path: string) -> string requires mayRead(user, path) }
service count : { countChars: string -> int }

alias PolicyRows = { policy: { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool } }
alias ReadRows = { file: { readFile: (user: string, path: string) -> string requires mayRead(user, path) }, count: { countChars: string -> int } }
`
