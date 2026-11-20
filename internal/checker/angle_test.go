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
	files, err := filepath.Glob("../../testdata/*.quill")
	if err != nil {
		t.Fatal(err)
	}
	files = append(files, "../../regress/effect-open-row-combinator.quill")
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
		"Effect<never, (Stop), unit>",
	}
	for _, source := range cases {
		parsed, diagnostics := syntax.Parse("roundtrip.quill", "error Stop {}\nalias X = "+source)
		if len(diagnostics) != 0 {
			t.Errorf("%s does not parse: %v", source, diagnostics)
			continue
		}
		signature := parsed.Declarations[1].(*syntax.AliasDecl)
		checker := newChecker(parsed.Name)
		_, checkDiagnostics := checker.check(parsed)
		if len(checkDiagnostics) != 0 {
			t.Errorf("%s does not check: %v", source, checkDiagnostics)
			continue
		}
		switch source {
		case cases[0]:
			record, ok := checker.u.Resolve(signature.Target).(types.RecordType)
			if !ok {
				t.Errorf("record type parsed as %T", checker.u.Resolve(signature.Target))
				continue
			}
			outer := record.Row().(types.RowExtend)
			surface, ok := outer.Value().(types.RecordType)
			if !ok {
				t.Errorf("file field parsed as %T", outer.Value())
				continue
			}
			inner := surface.Row().(types.RowExtend)
			if _, ok := inner.Value().(types.Func); !ok {
				t.Errorf("readFile field parsed as %T, want a function", inner.Value())
			}
		case cases[1]:
			function, ok := checker.u.Resolve(signature.Target).(types.Func)
			if !ok {
				t.Errorf("higher-order type parsed as %T", checker.u.Resolve(signature.Target))
				continue
			}
			if _, ok := function.Parameters()[0].(types.Func); !ok {
				t.Errorf("higher-order function domain parsed as %T", function.Parameters()[0])
			}
		case cases[2]:
			_, errorRow, _, ok := types.EffectParts(checker.u.Resolve(signature.Target))
			if !ok {
				t.Errorf("Effect row sample parsed as %T", checker.u.Resolve(signature.Target))
				continue
			}
			row, ok := checker.u.Resolve(errorRow).(types.RowCase)
			if !ok || row.Label != "Stop" {
				t.Errorf("(Stop) parsed as %T, want the Stop error row", checker.u.Resolve(errorRow))
			}
		}
		printed := types.Print(checker.u.Resolve(signature.Target))
		again, diagnostics := syntax.Parse("roundtrip.quill", "error Stop {}\nalias X = "+printed)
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
		second := types.Print(againChecker.u.Resolve(again.Declarations[1].(*syntax.AliasDecl).Target))
		if second != printed {
			t.Errorf("%q printed as %q then %q", source, printed, second)
		}
	}
	t.Logf("3 explicit parenthesized type forms covered")
}

func TestEmptyConstructorNameIsAvailable(t *testing.T) {
	_, diagnostics := checkSource(t, "type Mine = Empty")
	if len(diagnostics) != 0 {
		t.Fatalf("a former prelude constructor name was reserved: %v", diagnostics)
	}
}

// A file without the prelude import has no Option, so it may declare its own.
func TestOptionDeclaredWithoutPreludeImport(t *testing.T) {
	_, diagnostics := checkSource(t, "type Option<a> = Missing\ntype Mine = | None")
	if len(diagnostics) != 0 {
		t.Fatalf("declaring Option and None without the prelude was rejected: %v", diagnostics)
	}
}

// A local declaration wins over the brace-less prelude import (design.md#import-all).
func TestOptionDeclaredBesidePreludeImport(t *testing.T) {
	_, diagnostics := checkSource(t, "import \"quill/prelude\"\ntype Option<a> = Missing")
	if len(diagnostics) != 0 {
		t.Fatalf("declaring Option beside the prelude import was rejected: %v", diagnostics)
	}
}

func TestArrayFoldTypes(t *testing.T) {
	_, diagnostics := checkSource(t, `
ints : Array<int> = [1]
total : int = Array.fold(ints, 0, (a, x) -> a + x)
shown : string = Array.fold(ints, "", (a, x) -> a ++ "!")
first : Array<int> -> int
first = xs -> match xs { [] -> 0, [h, ...rest] -> h }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("fold at two accumulator types, or a match over Array, was rejected: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
ints : Array<int> = [1]
bad = Array.fold(ints, "", (a, x) -> a ++ x)
`)
	if len(diagnostics) == 0 {
		t.Fatal("folding a string append over Array<int> was accepted")
	}
	_, diagnostics = checkSource(t, `
x : Array<int> = ["no"]
`)
	if len(diagnostics) == 0 {
		t.Fatal("a string element in Array<int> was accepted")
	}
	_, diagnostics = checkSource(t, `
first : Array<int> -> int
first = xs -> match xs { [h, ...rest] -> h }
`)
	if !checkDiagHas(diagnostics, "non-exhaustive match: missing []") {
		t.Fatalf("a match missing the empty array was accepted: %v", diagnostics)
	}
}

func TestOptionMethodTypes(t *testing.T) {
	_, diagnostics := checkSource(t, `
import "quill/prelude"
fallback : int = Option.getOrElse(None, 0)
mapped : Option<int> = Option.map(Some { value: 2 }, x -> x + 1)
chained : Option<int> = Option.andThen(Some { value: 3 }, x -> Some { value: x })
opened : Option<int> -> int
opened = opt -> match opt { None -> 0, Some { value: v } -> v }
`)
	if len(diagnostics) != 0 {
		t.Fatalf("Option methods, or a match over Option, were rejected: %v", diagnostics)
	}
	_, diagnostics = checkSource(t, `
import "quill/prelude"
bad = Option.getOrElse(Some { value: 1 }, "no")
`)
	if len(diagnostics) == 0 {
		t.Fatal("getOrElse with a string fallback for Option<int> was accepted")
	}
	_, diagnostics = checkSource(t, `
import "quill/prelude"
bad = Option.map(Some { value: 1 }, x -> x ++ "!")
`)
	if len(diagnostics) == 0 {
		t.Fatal("mapping a string append over Option<int> was accepted")
	}
	_, diagnostics = checkSource(t, `
import "quill/prelude"
opened : Option<int> -> int
opened = opt -> match opt { Some { value: v } -> v }
`)
	if !hasDiagnostic(diagnostics, "None", "non-exhaustive") {
		t.Fatalf("a match missing None was accepted: %v", diagnostics)
	}
}
