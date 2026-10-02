package checker

import (
	"os"
	"path/filepath"
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// A printed type is source: pasting Print(t) after a colon parses, and printing
// what it parsed gives the same text. One spelling, both directions.
func TestPrintedTypesParseBack(t *testing.T) {
	files, err := filepath.Glob("../../examples/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, path := range files {
		base := filepath.Base(path)
		if base == "g-rejected.quill" || base == "h-non-exhaustive-match.quill" {
			continue
		}
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		file, parseErrors := syntax.Parse(path, string(source))
		if len(parseErrors) > 0 {
			t.Fatalf("%s: %v", base, parseErrors)
		}
		program, _ := Check(file)
		bindings := program.Bindings
		if program.Main != nil {
			bindings = append(bindings[:len(bindings):len(bindings)], *program.Main)
		}
		for _, binding := range bindings {
			text := types.Print(binding.Type)
			if seen[text] {
				continue
			}
			seen[text] = true
			parsed, diagnostics := syntax.Parse("roundtrip.quill", "x : "+text)
			if len(diagnostics) != 0 {
				t.Errorf("%s: %s : %s does not parse: %v", base, binding.Name, text, diagnostics)
				continue
			}
			signature, ok := parsed.Declarations[0].(*syntax.TypeSig)
			if !ok {
				t.Errorf("%s: %s parsed as %T, want a signature", base, text, parsed.Declarations[0])
				continue
			}
			checker := newChecker(parsed.Name)
			checker.check(parsed)
			again := types.Print(checker.u.Resolve(signature.Type))
			if again != text {
				t.Errorf("%s: %s printed %q, parsed back as %q", base, binding.Name, text, again)
			}
		}
	}
	if len(seen) == 0 {
		t.Fatal("no binding type was printed")
	}
	t.Logf("%d distinct printed types covered from examples", len(seen))
}

func TestParenthesizedTypeRoundTrips(t *testing.T) {
	cases := []string{
		"{ file: { readFile: (string -> bytes) } }",
		"(int -> int) -> int",
		"Effect<unit, (Stop), never>",
	}
	for _, source := range cases {
		parsed, diagnostics := syntax.Parse("roundtrip.quill", "error Stop {}\nx : "+source)
		if len(diagnostics) != 0 {
			t.Errorf("%s does not parse: %v", source, diagnostics)
			continue
		}
		signature := parsed.Declarations[1].(*syntax.TypeSig)
		checker := newChecker(parsed.Name)
		_, checkDiagnostics := checker.check(parsed)
		if len(checkDiagnostics) != 0 {
			t.Errorf("%s does not check: %v", source, checkDiagnostics)
			continue
		}
		switch source {
		case cases[0]:
			outer, ok := checker.u.Resolve(signature.Type).(types.RowExtend)
			if !ok {
				t.Errorf("record type parsed as %T", checker.u.Resolve(signature.Type))
				continue
			}
			inner, ok := outer.Value().(types.RowExtend)
			if !ok {
				t.Errorf("file field parsed as %T", outer.Value())
				continue
			}
			if _, ok := inner.Value().(types.Func); !ok {
				t.Errorf("readFile field parsed as %T, want a function", inner.Value())
			}
		case cases[1]:
			function, ok := checker.u.Resolve(signature.Type).(types.Func)
			if !ok {
				t.Errorf("higher-order type parsed as %T", checker.u.Resolve(signature.Type))
				continue
			}
			if _, ok := function.Domain().(types.Func); !ok {
				t.Errorf("higher-order function domain parsed as %T", function.Domain())
			}
		case cases[2]:
			application, ok := checker.u.Resolve(signature.Type).(types.Apply)
			if !ok || len(application.Args) != 3 {
				t.Errorf("Effect row sample parsed as %T", checker.u.Resolve(signature.Type))
				continue
			}
			row, ok := checker.u.Resolve(application.Args[1]).(types.RowCase)
			if !ok || row.Label != "Stop" {
				t.Errorf("(Stop) parsed as %T, want the Stop error row", checker.u.Resolve(application.Args[1]))
			}
		}
		printed := types.Print(checker.u.Resolve(signature.Type))
		again, diagnostics := syntax.Parse("roundtrip.quill", "error Stop {}\nx : "+printed)
		if len(diagnostics) != 0 {
			t.Errorf("printed %q does not parse: %v", printed, diagnostics)
			continue
		}
		againChecker := newChecker(again.Name)
		_, checkDiagnostics = againChecker.check(again)
		if len(checkDiagnostics) != 0 {
			t.Errorf("printed %q does not check: %v", printed, checkDiagnostics)
			continue
		}
		second := types.Print(againChecker.u.Resolve(again.Declarations[1].(*syntax.TypeSig).Type))
		if second != printed {
			t.Errorf("%q printed as %q then %q", source, printed, second)
		}
	}
	t.Logf("3 explicit parenthesized type forms covered")
}

func TestListIsReserved(t *testing.T) {
	_, diagnostics := checkSource(t, "type List<a> = | Empty")
	if !hasDiagnostic(diagnostics, "List", "S7") {
		t.Fatalf("declaring List was not a duplicate: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, "type Mine = | Nil")
	if !hasDiagnostic(diagnostics, "Nil", "S7") {
		t.Fatalf("declaring Nil was not a duplicate: %v", diagnostics)
	}
}

func TestListFoldTypes(t *testing.T) {
	_, diagnostics := checkSource(t, `
ints : List<int> = Cons { head: 1, tail: Nil }
total : int = List.fold(a -> x -> a + x, 0, ints)
shown : string = List.fold(a -> x -> a ++ "!", "", ints)
first : List<int> -> int
first = xs -> match xs { Nil -> 0, Cons { head: h } -> h }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("fold at two accumulator types, or a match over List, was rejected: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
ints : List<int> = Cons { head: 1, tail: Nil }
bad = List.fold(a -> x -> a ++ x, "", ints)
`)
	if len(diagnostics) == 0 {
		t.Fatal("folding a string append over List<int> was accepted")
	}
	_, diagnostics = checkSource(t, `
x : List<int> = Cons { head: "no", tail: Nil }
`)
	if len(diagnostics) == 0 {
		t.Fatal("a string head in List<int> was accepted")
	}
	_, diagnostics = checkSource(t, `
first : List<int> -> int
first = xs -> match xs { Cons { head: h } -> h }
`)
	if !hasDiagnostic(diagnostics, "Nil", "non-exhaustive") {
		t.Fatalf("a match missing Nil was accepted: %v", diagnostics)
	}
}
