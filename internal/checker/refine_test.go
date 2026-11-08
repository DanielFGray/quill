package checker

import (
	"fmt"
	"strings"
	"testing"

	"quill/internal/types"
)

// A refined value is its base at run time, so it flows into the base freely; a
// bare base value does not flow into the refined type. These are the two halves
// of design.md#no-silent-casts's subtyping rule.
func TestRefinedValueFlowsIntoItsBase(t *testing.T) {
	_, diagnostics := checkSource(t, `
import "quill/prelude"
type Port = int where p -> p >= 0 and p < 65536

accept : Port -> int
accept = p -> p

double : int -> int
double = n -> n + n

main = do {
  x <- ok(80),
  match Port.check(x) {
    Some { value: p } -> ok(double(p)),
    None -> ok(0)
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

main = ok(accept(70000))
`)
	if len(diagnostics) == 0 {
		t.Fatal("an out-of-range int must not flow into a refined Port")
	}
	if !hasDiagnostic(diagnostics, "call", "Port needs p >= 0 and p < 65536") {
		t.Fatalf("want the refinement diagnostic, got %v", diagnostics)
	}
}

// An inline result refinement is checked against the returned value, then its
// predicate follows the bound value into a later precondition (design.md#result-facts).
func TestValueResultRefinementChecksAndFlows(t *testing.T) {
	_, diagnostics := checkSource(t, `
floorZero : (n: int) -> int where result -> result >= 0
floorZero = n -> if n >= 0 then n else 0

nonnegative : (n: int) -> unit requires n >= 0
nonnegative = n -> ()

main = { let result = floorZero(1); ok(nonnegative(result)) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("the checked result fact must satisfy the later demand: %v", diagnostics)
	}
}

func TestResultGuaranteeChecksAndFlows(t *testing.T) {
	_, diagnostics := checkSource(t, `
floorZero : (n: int) -> int where result -> result >= 0
floorZero = n -> if n >= 0 then n else 0

nonnegative : (n: int) -> unit requires n >= 0
nonnegative = n -> ()

main = { let result = floorZero(1); ok(nonnegative(result)) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a result refinement must check the result and flow to later demands: %v", diagnostics)
	}
}

func TestResultGuaranteeRetainsParameterIdentity(t *testing.T) {
	_, diagnostics := checkSource(t, `
atLeastInput : (n: int) -> int where result -> result >= n
atLeastInput = n -> n

atLeast : (n: int, bound: int) -> unit requires n >= bound
atLeast = (n, bound) -> ()

main = ok(atLeast(atLeastInput(10), 10))
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a result refinement must retain parameter identities: %v", diagnostics)
	}
}

func TestRecordResultGuaranteeFollowsCheckedFieldIntoCaller(t *testing.T) {
	_, diagnostics := checkSource(t, `
box : (n: int) -> { value: int } where result -> result.value >= 0 requires n >= 0
box = n -> { value: n }

nonnegative : (n: int) -> unit requires n >= 0
nonnegative = n -> ()

main = { let boxed = box(2); ok(nonnegative(boxed.value)) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a checked record result must establish its field guarantee: %v", diagnostics)
	}
}

func TestFalseRecordResultGuaranteeRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
box : (n: int) -> { value: int } where result -> result.value >= 0
box = n -> { value: -1 }
main = ok(())
`)
	if len(diagnostics) == 0 {
		t.Fatal("a false field guarantee on a record result must be rejected")
	}
}

func TestFalseResultGuaranteeRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
positive : (n: int) -> int where result -> result >= 0
positive = n -> n - 1
main = ok(())
`)
	if !hasDiagnostic(diagnostics, "positive", "positive's result must imply result >= 0") {
		t.Fatalf("want the false result guarantee rejected, got %v", diagnostics)
	}
}

func TestFalseEffectResultGuaranteeRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
bad : (ignored: unit) -> Effect<{}, never, int where result -> result >= 0>
bad = ignored -> ok(-1)
main = ok(())
`)
	if len(diagnostics) == 0 {
		t.Fatal("a false guarantee on an Effect success value must be rejected")
	}
}

func TestEffectResultGuaranteeStillRequiresAnEffectResult(t *testing.T) {
	_, diagnostics := checkSource(t, `
invalid : (ignored: unit) -> Effect<{}, never, int where result -> result >= 0>
invalid = ignored -> 0
main = ok(())
`)
	if len(diagnostics) == 0 {
		t.Fatal("an Effect contract must reject a pure result")
	}
}

func TestEffectResultGuaranteeFlowsOnlyAfterSuccessfulBind(t *testing.T) {
	_, diagnostics := checkSource(t, `
count : (n: int) -> Effect<{}, never, int where result -> result >= 0>
count = n -> ok(if n >= 0 then n else 0)
zero : (ignored: unit) -> Effect<{}, never, int where result -> result >= 0>
zero = ignored -> ok(0)

nonnegative : (n: int) -> unit requires n >= 0
nonnegative = n -> ()

main = {
  value <- count(-1);
  let pending = count(-2);
  deferredValue <- pending;
  zeroValue <- zero(());
  let zeroChecked = nonnegative(zeroValue);
  let deferredChecked = nonnegative(deferredValue);
  ok(nonnegative(value))
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a checked Effect result must establish its fact after bind: %v", diagnostics)
	}
}

func TestFalseValueResultRefinementRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
positive : (n: int) -> int where result -> result >= 0
positive = n -> n - 1
main = ok(())
`)
	if !hasDiagnostic(diagnostics, "positive", "positive's result must imply result >= 0") {
		t.Fatalf("want the false result guarantee rejected, got %v", diagnostics)
	}
}

func TestRecursiveFalseValueResultRefinementRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
bad : (n: int) -> int where result -> result >= 0
bad = n -> if n == 0 then -1 else bad(n)
main = ok(())
`)
	if !hasDiagnostic(diagnostics, "bad", "bad's result must imply result >= 0") {
		t.Fatalf("a recursive call must not excuse a false successful return: %v", diagnostics)
	}
}

func TestValueResultRefinementKeepsParameterIdentityAcrossShadowing(t *testing.T) {
	_, diagnostics := checkSource(t, `
atLeastInput : (n: int) -> int where result -> result >= n
atLeastInput = n -> { let n = 0; n }
main = ok(())
`)
	if !hasDiagnostic(diagnostics, "atLeastInput", "atLeastInput's result must imply result >= n") {
		t.Fatalf("a shadowed local must not replace the parameter in the result guarantee: %v", diagnostics)
	}
}

func TestForeignRefinedResultIsRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global {
  hostNumber : unit -> int where result -> result >= 0
}
nonnegative : (n: int) -> unit requires n >= 0
nonnegative = n -> ()
main = {
  let readNumber = hostNumber;
  let value = readNumber(());
  ok(nonnegative(value))
}
`)
	if !hasDiagnosticContaining(diagnostics, "a foreign member cannot return a refined value that Quill has not checked") {
		t.Fatalf("a foreign result predicate must be refused at its declaration: %v", diagnostics)
	}
}

func TestForeignDirectRefinedResultIsRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global {
  hostNumber : unit -> int where result -> result >= 0
}
nonnegative : (n: int) -> unit requires n >= 0
nonnegative = n -> ()
main = ok(nonnegative(hostNumber(())))
`)
	if !hasDiagnosticContaining(diagnostics, "a foreign member cannot return a refined value that Quill has not checked") {
		t.Fatalf("a direct foreign result predicate must be refused at its declaration: %v", diagnostics)
	}
}

func TestFunctionParameterResultRefinementDoesNotCreateAFact(t *testing.T) {
	_, diagnostics := checkSource(t, `
nonnegative : (n: int) -> unit requires n >= 0
nonnegative = n -> ()
use : (f: (n: int) -> int where result -> result >= 0) -> unit
use = f -> nonnegative(f(1))
main = ok(())
`)
	if !hasDiagnosticContaining(diagnostics, "nonnegative requires f(1) >= 0, which is not known here") {
		t.Fatalf("a function parameter's result type must not establish a fact: %v", diagnostics)
	}
}

func TestForeignBooleanResultImplicationIsRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
import foreign js global {
  accepts : (n: int) -> bool where result -> result => n >= 0
}
main = ok(())
`)
	if !hasDiagnosticContaining(diagnostics, "a foreign member cannot return a refined value that Quill has not checked") {
		t.Fatalf("a foreign boolean cannot claim a conditional result fact: %v", diagnostics)
	}
}

func TestForeignNamedRefinedResultIsRejected(t *testing.T) {
	_, diagnostics := checkSource(t, `
type Natural = int where n -> n >= 0
import foreign js global {
  natural : unit -> Natural
}
main = ok(())
`)
	if !hasDiagnosticContaining(diagnostics, "a foreign member cannot return a refined value that Quill has not checked") {
		t.Fatalf("a foreign result cannot bypass a named refinement: %v", diagnostics)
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

main = ok(accept(`+literal+`))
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

main = ok(useIt(80))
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
	if !hasDiagnostic(diagnostics, "call", "get requires 0 <= -1 and -1 < Array.length(xs), of which 0 <= -1 is not known here") {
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
consume = x -> ok(())
result = consume(3)`,
		`consume : (x: int) -> Effect<{}, never, unit> requires x > 0
consume = x -> ok(())
run = x -> if x > 0 then consume(x) else ok(())`,
	}
	for _, source := range accepted {
		_, diagnostics := checkSource(t, source)
		if len(diagnostics) != 0 {
			t.Errorf("a proven requires predicate must be accepted: %v", diagnostics)
		}
	}

	_, diagnostics := checkSource(t, `consume : (x: int) -> Effect<{}, never, unit> requires x > 0
consume = x -> ok(())
run = y -> consume(y)`)
	if !hasDiagnostic(diagnostics, "call", "consume requires y > 0, which is not known here") {
		t.Fatalf("an unproved demand must name the callee and substituted predicate: %v", diagnostics)
	}
}

func TestServiceMemberRequiresUsesBranchFacts(t *testing.T) {
	_, diagnostics := checkSource(t, `service file : { readFile: (path: string) -> string requires path != "" }
read = path -> if path != "" then do { value <- file.readFile(path), ok(value) } else ok("empty")`)
	if len(diagnostics) != 0 {
		t.Fatalf("a service member demand must be discharged inside its guard: %v", diagnostics)
	}
}

func TestBranchBoundsBelongToTheirBinding(t *testing.T) {
	_, diagnostics := checkSource(t, `consume : (n: int) -> Effect<{}, never, unit> requires n > 0
consume = n -> ok(())
run = x -> if x > 0 then (x -> consume(x))(-1) else ok(())`)
	if !hasDiagnostic(diagnostics, "call", "consume requires x > 0, which is not known here") {
		t.Fatalf("a shadowing lambda must not inherit the outer interval: %v", diagnostics)
	}

	_, diagnostics = checkSource(t, `consume : (n: int) -> Effect<{}, never, unit> requires n > 0
consume = n -> ok(())
run = x -> if x > 0 then consume(x) else ok(())`)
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
isPublic = path -> ok(true)
read = path -> do {
  public <- isPublic(path),
  if public then do { value <- file.readFile(path), ok(value) } else ok("denied")
}
main = do { text <- read("a.txt"), ok(text) }
`
	_, diagnostics := checkSource(t, guarded)
	if len(diagnostics) != 0 {
		t.Fatalf("the guarded check must discharge the requires: %v", diagnostics)
	}

	unguarded := `
service file : { readFile: (path: string) -> string requires isPublic(path) }
isPublic : string -> Effect<{}, never, bool>
isPublic = path -> ok(true)
read = path -> do { value <- file.readFile(path), ok(value) }
main = do { text <- read("a.txt"), ok(text) }
`
	_, diagnostics = checkSource(t, unguarded)
	if !hasDiagnostic(diagnostics, "call", "readFile requires isPublic(path), which is not known here") {
		t.Fatalf("a missing check must name the demand, got %v", diagnostics)
	}

	boundUntested := `
service file : { readFile: (path: string) -> string requires isPublic(path) }
isPublic : string -> Effect<{}, never, bool>
isPublic = path -> ok(true)
read = path -> do { ok <- isPublic(path), file.readFile(path) }
main = do { text <- read("a.txt"), ok(text) }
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
isPublic = path -> ok(true)
read = path -> do {
  public <- isPublic(path),
  if public then (path -> file.readFile(path))("other") else ok("")
}
main = do { text <- read("a.txt"), ok(text) }
`)
	if !hasDiagnostic(diagnostics, "call", "readFile requires isPublic(path), which is not known here") {
		t.Fatalf("a shadowed path must not reuse the outer fact: %v", diagnostics)
	}
}

// The decider folds a closed float expression in binary64, as the emitted code
// runs it, so it proves what is true of that value and nothing a rounding
// would break (design.md#numbers-and-conditions).
func TestFloatRefinementProofIsConservative(t *testing.T) {
	tests := []struct {
		what   string
		pred   string
		value  string
		proved bool
	}{
		// These expressions round in binary64. The proof reads the value the
		// program computes: 1.0 for the first pair, and 2^63 for the second.
		{"rounding cannot prove false equality", "p == 2.0", "(9007199254740991.0 + 2.0) - 9007199254740991.0", false},
		{"rounding proves the true equality", "p == 1.0", "(9007199254740991.0 + 2.0) - 9007199254740991.0", true},
		{"float cannot prove false sign", "p < 0.0", "9223372036854775807.0 + 1.0", false},
		{"float proves the true sign", "p > 0.0", "9223372036854775807.0 + 1.0", true},
	}
	for _, test := range tests {
		source := fmt.Sprintf("type T = float where p -> %s\nx : T\nx = %s\n", test.pred, test.value)
		_, diagnostics := checkSource(t, source)
		if refused := hasDiagnostic(diagnostics, "x", "T needs "+test.pred); refused == test.proved {
			t.Errorf("%s: proved %v, got %v", test.what, test.proved, diagnostics)
		}
	}
}

// Two refined types over the same base are different declarations: a value of
// one does not flow into the other.
func TestDistinctRefinedTypesDoNotFlowIntoEachOther(t *testing.T) {
	_, diagnostics := checkSource(t, `
import "quill/prelude"
type Low = int where p -> p >= 0
type High = int where p -> p <= 100

useHigh : High -> int
useHigh = p -> p

main = do {
  x <- ok(80),
  match Low.check(x) {
    Some { value: p } -> ok(useHigh(p)),
    None -> ok(0)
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

type Conf = MkConf { port: Port }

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
import "quill/prelude"
type Port = int where p -> p >= 0 and p < 65536

accept : Port -> int
accept = p -> p

main = ok(match Port.check(80) {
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

// Match arms join without direction: Port then int is int in both arm orders.
// A Port result refuses the joined int when the int arm is not provably a Port,
// and accepts it when the arm is: the sibling edge is guarded by the decider
// (subtype-inference section 3.3), where the join used to be the base.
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

refused : (bool, Port, int) -> Port
refused = (b, p, n) -> match b {
  true -> p,
  false -> n
}
`)
	if len(diagnostics) == 0 {
		t.Fatal("joined int arms into a Port result must be refused")
	}
	if !hasDiagnostic(diagnostics, "result", "this value is int, and Port needs p >= 0 and p < 65536. Check it: Port.check(n) returns Option<Port>.") {
		t.Fatalf("want the value-naming diagnostic, got %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
type Port = int where p -> p >= 0 and p < 65536

proved : (bool, Port) -> Port
proved = (b, p) -> match b {
  true -> p,
  false -> 0
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("an arm the decider proves is a Port must join as one: %v", diagnostics)
	}
}

// The canRead/measure/report chain (design.md#implication, design.md#result-facts): a predicate alias
// names the reading rule, canRead declares a result fact that implies it, and
// measure's `requires` is met by canRead's known result. The alias expands at
// the demand and in the result fact.
func TestComposedFactsChainTypechecks(t *testing.T) {
	_, diagnostics := checkSource(t, composedFactsPrelude+`
canRead : (user: string, path: string) -> Effect<{ policy: { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool } | r }, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  public <- policy.isPublic(path),
  if public then ok(true) else policy.owns(user, path)
}

measure : (user: string, path: string) -> Effect<{ file: { readFile: (user: string, path: string) -> string requires mayRead(user, path) }, count: { countChars: string -> int } | r }, never, int> requires mayRead(user, path)
measure = (user, path) -> do {
  text <- file.readFile(user, path),
  count.countChars(text)
}

report = (user, path) -> do {
  ok <- canRead(user, path),
  if ok then measure(user, path) else err(Denied { user: user, path: path })
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("the canRead/measure/report chain must typecheck: %v", diagnostics)
	}
}

// A declared result fact is held on every tail path (design.md#result-facts): a branch that
// returns ok(true) establishes nothing, so the else-branch is rejected
// (TARGET.md variant 4).
func TestResultFactHeldOnEveryTailPath(t *testing.T) {
	_, diagnostics := checkSource(t, composedFactsPrelude+`
canRead : (user: string, path: string) -> Effect<{ policy: { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool } | r }, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  public <- policy.isPublic(path),
  if public then ok(true) else ok(true)
}
`)
	if !hasDiagnostic(diagnostics, "canRead", "canRead's result must imply mayRead") {
		t.Fatalf("want the result-fact diagnostic, got %v", diagnostics)
	}
}

// A failing result-fact leaf inside `else do { ...; ok(...) }` is one cause: report
// it once at that return, not again at the enclosing else and not twice on the
// same span (inferDo used to re-check the last step after the loop; inferIf
// re-checked compounds that already check their own tails).
func TestResultFactTailReportsOnceInsideElseDo(t *testing.T) {
	_, diagnostics := checkSource(t, `
error Denied { user: string, post: string }

service db : {
  isPublic: (post: string) -> bool,
  authorOf: (post: string) -> string
}

alias mayRead(user, post) = db.isPublic(post) or db.authorOf(post) == user

canRead : (user: string, post: string) -> Effect<{ db: { isPublic: (post: string) -> bool, authorOf: (post: string) -> string } | r }, never, bool where b -> b => mayRead(user, post)>
canRead = (user, post) -> do {
  public <- db.isPublic(post),
  if public then ok(true) else do {
    author <- db.authorOf(post),
    ok(author == user)
  }
}
`)
	count := 0
	for _, d := range diagnostics {
		if strings.Contains(d.Message, "canRead's result must imply mayRead") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("want one result-fact diagnostic for the nested else-do leaf, got %d: %v", count, diagnostics)
	}
}

// A check for one user does not meet a demand for another (design.md#implication): the
// result fact canRead("ana", path) implies mayRead("ana", path), and the demand
// names "bo" (TARGET.md variant 2).
func TestResultFactImplicationNamesDifferingUser(t *testing.T) {
	_, diagnostics := checkSource(t, composedFactsPrelude+`
canRead : (user: string, path: string) -> Effect<{ policy: { isPublic: (path: string) -> bool, owns: (user: string, path: string) -> bool } | r }, never, bool where b -> b => mayRead(user, path)>
canRead = (user, path) -> do {
  public <- policy.isPublic(path),
  if public then ok(true) else policy.owns(user, path)
}

measure : (user: string, path: string) -> Effect<{ file: { readFile: (user: string, path: string) -> string requires mayRead(user, path) }, count: { countChars: string -> int } | r }, never, int> requires mayRead(user, path)
measure = (user, path) -> do {
  text <- file.readFile(user, path),
  count.countChars(text)
}

report = (path) -> do {
  ok <- canRead("ana", path),
  if ok then measure("bo", path) else err(Denied { user: "ana", path: path })
}
`)
	if !hasDiagnostic(diagnostics, "call", "The users differ.") {
		t.Fatalf("want the differing-user diagnostic, got %v", diagnostics)
	}
}

// A bool bound from ok(true) keeps its inline refinement for narrowing, and
// widens to bool where the value meets a plain record field inside an Effect
// success across if branches (design.md#refinement-types, design.md#narrowing).
func TestBoundBoolWidensInEffectRecordField(t *testing.T) {
	_, diagnostics := checkSource(t, `
import "quill/prelude"

f : bool -> Effect<{}, never, { b: bool }>
f = c -> if c then do { v <- ok(true), ok({ b: v }) } else ok({ b: false })

main = f(true)
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a bound bool must widen in a record field of an Effect success: %v", diagnostics)
	}
}

// A bool bound from ok(false) widens to bool as a match scrutinee so true/false
// arms type-check, while the binding keeps its fact for narrowing
// (design.md#refinement-types, design.md#narrowing).
func TestBoundBoolWidensAsMatchScrutinee(t *testing.T) {
	_, diagnostics := checkSource(t, `
import "quill/prelude"

h : Effect<{}, never, string>
h = do { v <- ok(false), match v { true -> ok("a"), false -> ok("b") } }

main = h
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a bound bool must widen as a match scrutinee: %v", diagnostics)
	}
}

// A bound bool kept as an inline refinement widens inside an array element and
// a tuple element where a plain bool is expected (design.md#refinement-types).
func TestBoundBoolWidensInArrayAndTupleElement(t *testing.T) {
	_, diagnostics := checkSource(t, `
import "quill/prelude"

asArray : Effect<{}, never, Array<bool>>
asArray = do { v <- ok(true), ok([v, false]) }

asTuple : Effect<{}, never, (bool, int)>
asTuple = do { v <- ok(false), ok((v, 1)) }

main = do { a <- asArray, t <- asTuple, ok((a, t)) }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("a bound bool must widen in array and tuple elements: %v", diagnostics)
	}
}

// Matching a check result on true makes the same facts known as `if v`
// (design.md#narrowing); the false arm does not get them.
func TestBoundBoolMatchTrueArmEstablishesFact(t *testing.T) {
	trueArm := `
import "quill/prelude"
service file : { readFile: (path: string) -> string requires isPublic(path) }
isPublic : string -> Effect<{}, never, bool>
isPublic = path -> ok(true)
read = path -> do {
  public <- isPublic(path),
  match public {
    true -> file.readFile(path),
    false -> ok("denied")
  }
}
main = do { text <- read("a.txt"), ok(text) }
`
	_, diagnostics := checkSource(t, trueArm)
	if len(diagnostics) != 0 {
		t.Fatalf("the true match arm must establish the check fact: %v", diagnostics)
	}

	falseArm := `
import "quill/prelude"
service file : { readFile: (path: string) -> string requires isPublic(path) }
isPublic : string -> Effect<{}, never, bool>
isPublic = path -> ok(true)
read = path -> do {
  public <- isPublic(path),
  match public {
    true -> ok("ok"),
    false -> file.readFile(path)
  }
}
main = do { text <- read("a.txt"), ok(text) }
`
	_, diagnostics = checkSource(t, falseArm)
	if !hasDiagnostic(diagnostics, "call", "readFile requires isPublic(path)") || !hasDiagnostic(diagnostics, "call", "nothing here tests public") {
		t.Fatalf("the false match arm must not establish the check fact, got %v", diagnostics)
	}
}

// Ref and Map are invariant: a refined bool inside them must not widen to plain
// bool (design.md#refined-types-are-nominal).
func TestBoundBoolDoesNotWidenInsideRefOrMap(t *testing.T) {
	_, diagnostics := checkSource(t, `
import "quill/prelude"
accept : Ref<bool> -> Effect<{}, never, unit>
accept = w -> ok(())
main = do {
  v <- ok(true),
  accept(Ref.new(v))
}
`)
	if !hasDiagnostic(diagnostics, "call", "an inline refinement does not unify with bool") {
		t.Fatalf("Ref must not widen a refined bool cell, got %v", diagnostics)
	}

	_, diagnostics = checkSource(t, `
import "quill/prelude"
accept : Map<int, bool> -> Effect<{}, never, unit>
accept = m -> ok(())
main = do {
  v <- ok(true),
  {
    let m = Map.new(());
    Map.set(m, 0, v);
    accept(m)
  }
}
`)
	if !hasDiagnostic(diagnostics, "call", "an inline refinement does not unify with bool") {
		t.Fatalf("Map must not widen a refined bool value, got %v", diagnostics)
	}
}

// composedFactsPrelude provides the shared service surface and mayRead alias
// for tests that add ensure, canRead, and measure signatures.
const composedFactsPrelude = `
error Denied { user: string, path: string }

service policy : {
  isPublic: (path: string) -> bool,
  owns: (user: string, path: string) -> bool
}

alias mayRead(user, path) = policy.isPublic(path) or policy.owns(user, path)

service file : { readFile: (user: string, path: string) -> string requires mayRead(user, path) }
service count : { countChars: string -> int }

`

// An inline refinement in a literal part is met by implication, as it is for a
// whole value: the part meets it when its value, with the facts known there,
// implies the predicate (design.md#refined-types-are-nominal).
func TestInlineRefinementInLiteralPartIsCheckedByImplication(t *testing.T) {
	accepted := map[string]string{
		"record":           "f : (x: int) -> { b: bool where b -> b => x > 0 }\nf = x -> { b: x > 0 }\n",
		"record, stronger": "f : (x: int) -> { b: bool where b -> b => x > 0 }\nf = x -> { b: x > 1 }\n",
		"record, guarded":  "f : (x: int) -> { b: bool where b -> b => x > 0 }\nf = x -> if x > 0 then { b: true } else { b: false }\n",
		"tuple":            "f : (x: int) -> (bool where b -> b => x > 0, int)\nf = x -> (x > 0, 1)\n",
		"array":            "f : (x: int) -> Array<bool where b -> b => x > 0>\nf = x -> [x > 0, false]\n",
		"whole value":      "f : (x: int) -> bool where b -> b => x > 0\nf = x -> x > 0\n",
		"false branch":     "f : (x: int) -> bool where b -> b => x > 0\nf = x -> if x > 0 then true else false\n",
	}
	for name, source := range accepted {
		t.Run("accepts "+name, func(t *testing.T) {
			if _, diagnostics := checkSource(t, source); len(diagnostics) != 0 {
				t.Fatalf("a part that implies the predicate was refused: %v", diagnostics)
			}
		})
	}
	rejected := map[string]string{
		"record":      "f : (x: int) -> { b: bool where b -> b => x > 0 }\nf = x -> { b: x >= 0 }\n",
		"record true": "f : (x: int) -> { b: bool where b -> b => x > 0 }\nf = x -> { b: true }\n",
		"tuple":       "f : (x: int) -> (bool where b -> b => x > 0, int)\nf = x -> (x >= 0, 1)\n",
		"array":       "f : (x: int) -> Array<bool where b -> b => x > 0>\nf = x -> [x > 0, true]\n",
		"whole value": "f : (x: int) -> bool where b -> b => x > 0\nf = x -> x >= 0\n",
	}
	for name, source := range rejected {
		t.Run("rejects "+name, func(t *testing.T) {
			if _, diagnostics := checkSource(t, source); len(diagnostics) == 0 {
				t.Fatal("a part that does not imply the predicate was accepted")
			}
		})
	}
}
