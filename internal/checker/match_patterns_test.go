package checker

import (
	"testing"

	"quill/internal/types"
)

func TestMatchPatternCoverageAcrossForms(t *testing.T) {
	tests := []struct {
		name, source, diagnostic string
	}{
		{"nested constructor fields are checked", `type Choice = Pair {left: bool, right: bool} | Empty
value = match Pair {left: true, right: false} { Pair {left: true} -> 1, Pair {left: false} -> 2, Empty -> 3 }`, ""},
		{"nested constructor field coverage", `type Choice = Pair {left: bool, right: bool} | Empty
value = match Pair {left: true, right: false} { Pair {left: true, right: _} -> 1, Pair {left: false, right: _} -> 2, Empty -> 3 }`, ""},
		{"array nested literal coverage", `value = match [[true]] { [[true]] -> 1, [[false]] -> 2, [[_, _]] -> 3, [[], _] -> 4, [_, []] -> 5 }`, "non-exhaustive match"},
		{"guard does not cover", `value = match true { true if true -> 1, false -> 0 }`, "non-exhaustive match"},
		{"literal domain stays open", `value = match 4 { 4 -> 1, 5 -> 2 }`, "non-exhaustive match"},
		{"or pattern is exhaustive", `value = match true { true | false -> 1 }`, ""},
		{"signed zero is one literal", `value = f -> match f { 0.0 -> 1, -0.0 -> 2, _ -> 3 }`, "unreachable arm"},
		{"string literals stay open", `value = match "x" { "x" -> 1, "y" -> 2 }`, "non-exhaustive match"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			if test.diagnostic == "" {
				if len(diagnostics) != 0 {
					t.Fatalf("unexpected diagnostics: %v", diagnostics)
				}
				return
			}
			if !checkDiagHas(diagnostics, test.diagnostic) {
				t.Fatalf("want %q in diagnostics, got %v", test.diagnostic, diagnostics)
			}
		})
	}
	_, diagnostics := checkSource(t, `value = match 4 { 4 -> 1 }`)
	if !checkDiagHas(diagnostics, "missing _") {
		t.Fatalf("open literal domain should name a wildcard witness, got %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `type Choice = Pair {left: bool, right: bool} | Empty
value = match Pair {left: true, right: false} { Pair {left: true, right: false} -> 1, Pair {left: false} -> 2, Empty -> 4 }`)
	if !checkDiagHas(diagnostics, "missing Pair {left: true, right: true}") {
		t.Fatalf("nested constructor miss should name its fields, got %v", diagnostics)
	}
}

func TestMatchArmRecordsNestedConstructorRepresentations(t *testing.T) {
	program, diagnostics := checkSource(t, `
type PatternFactMaybe = PatternFactNo | PatternFactYes { value: int }
type PatternFactBox = PatternFactBoxValue { item: PatternFactMaybe }
value = match PatternFactBoxValue { item: PatternFactYes { value: 7 } } {
  PatternFactBoxValue { item: PatternFactYes { value: n } } -> n,
  PatternFactBoxValue { item: PatternFactNo } -> 0
}
`)
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
	var match *Match
	for _, binding := range program.Bindings {
		if binding.Name == "value" {
			match, _ = binding.Value.(*Match)
			break
		}
	}
	if match == nil {
		t.Fatal("checked value binding does not contain a match")
	}
	arm := match.Arms[0]
	root := &match.Arms[0].Pattern
	nested := arm.Pattern.Fields[0].Pattern
	if got := arm.ElementRepresentation[root]; got != types.PlainObject {
		t.Fatalf("outer constructor representation = %v, want types.PlainObject", got)
	}
	if got, ok := arm.ElementRepresentation[nested]; !ok || got != types.TaggedObject {
		t.Fatalf("nested constructor representation = %v, present %v; want types.TaggedObject", got, ok)
	}
}

func TestMatchArmCarriesGuardExpression(t *testing.T) {
	program, diagnostics := checkSource(t, `value = match 5 { n if n > 0 -> n, _ -> 0 }`)
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
	var match *Match
	for _, binding := range program.Bindings {
		if binding.Name == "value" {
			match, _ = binding.Value.(*Match)
			break
		}
	}
	if match == nil {
		t.Fatal("checked value binding does not contain a match")
	}
	if match.Arms[0].Guard == nil {
		t.Fatal("guarded arm carries no guard expression")
	}
	if match.Arms[1].Guard != nil {
		t.Fatal("unguarded arm carries a guard expression")
	}
}

func TestOrPatternBindingsMustAgree(t *testing.T) {
	_, diagnostics := checkSource(t, `type Choice = Left {value: int} | Right {other: int}
value = match Left {value: 1} { Left {value: x} | Right {other: y} -> x }`)
	if !checkDiagHas(diagnostics, "same names") {
		t.Fatalf("want inconsistent or-pattern binding diagnostic, got %v", diagnostics)
	}
}

func TestOrPatternAlternativesCarryRepresentation(t *testing.T) {
	program, diagnostics := checkSource(t, `
type Choice = Left { value: int } | Right { other: int }
value = match Left { value: 7 } { Left { value: x } | Right { other: x } -> x }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
	var match *Match
	for _, binding := range program.Bindings {
		if binding.Name == "value" {
			match, _ = binding.Value.(*Match)
			break
		}
	}
	if match == nil {
		t.Fatal("checked value binding does not contain a match")
	}
	arm := match.Arms[0]
	for i := range arm.Pattern.Alternatives {
		if got := arm.ElementRepresentation[&arm.Pattern.Alternatives[i]]; got != types.TaggedObject {
			t.Fatalf("or-pattern alternative %d representation = %v, want types.TaggedObject", i, got)
		}
	}
}

func TestMatchGuardSeesPatternBindingsAndMustBeBool(t *testing.T) {
	_, diagnostics := checkSource(t, `value = match 1 { x if x == 1 -> x, _ -> 0 }`)
	if len(diagnostics) != 0 {
		t.Fatalf("guard should see x: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `value = match 1 { x if x -> x, _ -> 0 }`)
	if !checkDiagHas(diagnostics, "match guard") {
		t.Fatalf("want bool guard diagnostic, got %v", diagnostics)
	}
}

func TestMatchGuardMustBePure(t *testing.T) {
	_, diagnostics := checkSource(t, `import foreign js global { io : unit -> Effect<never, never, unit> as "io" }
use : int -> int
use = x -> match x { value if io() == ok(()) -> 1, _ -> 0 }`)
	if !checkDiagHas(diagnostics, "a match guard must be pure") {
		t.Fatalf("want the impure-guard diagnostic, got %v", diagnostics)
	}
}

func TestMatchArmFactsDischargePatternDemands(t *testing.T) {
	tests := []struct {
		name, source string
	}{
		{"integer literal", `needsOne : (x: int) -> unit requires x == 1
needsOne = x -> ()
use = x -> match x { 1 -> needsOne(x), _ -> () }`},
		{"float literal uses IEEE equality", `needsZero : (x: float) -> unit requires x == 0.0
needsZero = x -> ()
use = x -> match x { 0.0 -> needsZero(x), _ -> () }`},
		{"nested constructor field", `type PatternFactMaybe = PatternFactNo | PatternFactYes { value: int }
type PatternFactBox = PatternFactBoxValue { item: PatternFactMaybe }
needsYes : (box: PatternFactBox, n: int) -> unit requires box.item == PatternFactYes { value: n }
needsYes = (box, n) -> ()
use = box -> match box { PatternFactBoxValue { item: PatternFactYes { value: n } } -> needsYes(box, n), _ -> () }`},
		{"array fixed index", `import "quill/prelude"
needsFirst : (xs: Array<int>, first: int) -> unit requires Array.get(xs, 0) == Some { value: first }
needsFirst = (xs, first) -> ()
use = xs -> match xs { [first, ...rest] -> needsFirst(xs, first), [] -> () }`},
		{"or-pattern disjunction", `needsPositive : (x: int) -> unit requires x >= 1
needsPositive = x -> ()
use = x -> match x { 1 | 2 -> needsPositive(x), _ -> () }`},
		{"pure guard", `needsPositive : (x: int) -> unit requires x > 0
needsPositive = x -> ()
use = x -> match x { value if value > 0 -> needsPositive(value), _ -> () }`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			if len(diagnostics) != 0 {
				t.Fatalf("pattern facts should discharge the demand: %v", diagnostics)
			}
		})
	}
}

func TestMatchArmFactsDoNotOverPromise(t *testing.T) {
	tests := []struct {
		name, source, want string
	}{
		{"fact is scoped to its arm", `needsOne : (x: int) -> unit requires x == 1
needsOne = x -> ()
use = x -> match x { 1 -> needsOne(x), _ -> needsOne(x) }`, "requires x == 1"},
		{"or-pattern is a disjunction, not a conjunction", `needsOne : (x: int) -> unit requires x == 1
needsOne = x -> ()
use = x -> match x { 1 | 2 -> needsOne(x), _ -> () }`, "requires x == 1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, diagnostics := checkSource(t, test.source)
			if len(diagnostics) == 0 {
				t.Fatalf("the arm's facts must not discharge the demand here")
			}
			if !checkDiagHas(diagnostics, test.want) {
				t.Fatalf("want the unknown-fact diagnostic, got %v", diagnostics)
			}
		})
	}
}

func TestEffectMatchCatchAllAndPartialTagRules(t *testing.T) {
	_, diagnostics := checkSource(t, `error Stop {message: string}
work : Effect<never, (Stop), int> = err(Stop {message: "stop"})
main = match work { _ -> ok(0) }`)
	if len(diagnostics) != 0 {
		t.Fatalf("effect catch-all should consume its remaining row: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `error Stop {message: string}
work : Effect<never, (Stop), int> = err(Stop {message: "stop"})
main = match work { Stop {message: "stop"} -> ok(0), _ -> ok(1) }`)
	if !checkDiagHas(diagnostics, "cannot test part") {
		t.Fatalf("want partial error-tag refusal, got %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `error Stop {message: string}
work : Effect<never, (Stop), int> = err(Stop {message: "stop"})
main = match work { Stop {message: message} if true -> ok(0), _ -> ok(1) }`)
	if !checkDiagHas(diagnostics, "Effect matches do not allow guards") {
		t.Fatalf("want effect guard refusal, got %v", diagnostics)
	}
}
