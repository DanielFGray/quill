package checker

import "testing"

func TestMatchPatternCoverageAcrossForms(t *testing.T) {
	tests := []struct {
		name, source, diagnostic string
	}{
		{"nested constructor fields are checked", `type Choice = | Pair {left: bool, right: bool} | Empty
value = match Pair {left: true, right: false} { Pair {left: true} -> 1, Pair {left: false} -> 2, Empty -> 3 }`, ""},
		{"nested constructor field coverage", `type Choice = | Pair {left: bool, right: bool} | Empty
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
	_, diagnostics = checkSource(t, `type Choice = | Pair {left: bool, right: bool} | Empty
value = match Pair {left: true, right: false} { Pair {left: true, right: false} -> 1, Pair {left: false} -> 2, Empty -> 4 }`)
	if !checkDiagHas(diagnostics, "missing Pair {left: true, right: true}") {
		t.Fatalf("nested constructor miss should name its fields, got %v", diagnostics)
	}
}

func TestOrPatternBindingsMustAgree(t *testing.T) {
	_, diagnostics := checkSource(t, `type Choice = | Left {value: int} | Right {other: int}
value = match Left {value: 1} { Left {value: x} | Right {other: y} -> x }`)
	if !checkDiagHas(diagnostics, "same names") {
		t.Fatalf("want inconsistent or-pattern binding diagnostic, got %v", diagnostics)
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

func TestEffectMatchCatchAllAndPartialTagRules(t *testing.T) {
	_, diagnostics := checkSource(t, `error Stop {message: string}
work : Effect<{}, (Stop), int> = err(Stop {message: "stop"})
main = match work { _ -> ok(0) }`)
	if len(diagnostics) != 0 {
		t.Fatalf("effect catch-all should consume its remaining row: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `error Stop {message: string}
work : Effect<{}, (Stop), int> = err(Stop {message: "stop"})
main = match work { Stop {message: "stop"} -> ok(0), _ -> ok(1) }`)
	if !checkDiagHas(diagnostics, "cannot test part") {
		t.Fatalf("want partial error-tag refusal, got %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `error Stop {message: string}
work : Effect<{}, (Stop), int> = err(Stop {message: "stop"})
main = match work { Stop {message: message} if true -> ok(0), _ -> ok(1) }`)
	if !checkDiagHas(diagnostics, "Effect matches do not allow guards") {
		t.Fatalf("want effect guard refusal, got %v", diagnostics)
	}
}
