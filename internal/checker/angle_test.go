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
//
// knownUnreadable holds the printed types that parse but read back as something
// else, each keyed to the filed defect: P26 reads a parenthesised function type
// and a union row as a union. Every other type must be an exact fixed point,
// and an entry that starts round-tripping fails the test, so fixing the defect
// removes its entry.
var knownUnreadable = map[string]string{
	"bytes -> Effect<int, never, { stat: { sizeOf: (bytes -> int) } }>":                                                                                              "ts-fe4b76",
	"Effect<int, never, { file: { readFile: (string -> bytes) }, stat: { sizeOf: (bytes -> int) } }>":                                                                "ts-fe4b76",
	"Effect<(int -> string), never, { count: { countChars: (string -> int) }, io: { getName: (unit -> string) }, render: { describe: (string -> int -> string) } }>": "ts-fe4b76",
	"Effect<string, (NoSuchFile), { file: { readFile: (string -> string) } }>":                                                                                       "ts-fe4b76",
	"Effect<unit, never, { file: { readFile: (string -> string) }, out: { printLine: (string -> unit) } }>":                                                          "ts-fe4b76",
	"Effect<unit, never, { out: { printLine: (string -> unit) } }>":                                                                                                  "ts-fe4b76",
	"Effect<unit, (Stop), { out: { printLine: (string -> unit) } }>":                                                                                                 "ts-fe4b76",
	"string -> Effect<bytes, never, { file: { readFile: (string -> bytes) } }>":                                                                                      "ts-fe4b76",
	"string -> Effect<int, never, { count: { countChars: (string -> int) } }>":                                                                                       "ts-fe4b76",
	"string -> Effect<int, never, { file: { readFile: (string -> bytes) }, stat: { sizeOf: (bytes -> int) } }>":                                                      "ts-fe4b76",
	"string -> Effect<string, never, { file: { readFile: (string -> string) } }>":                                                                                    "ts-fe4b76",
	"string -> Effect<string, (NoSuchFile | ParseError), { file: { readFile: (string -> string) } }>":                                                                "ts-fe4b76",
	"string -> Effect<Text, (NoSuchFile | ParseError), never>":                                                                                                       "ts-fe4b76",
	"string -> Effect<unit, never, { out: { printLine: (string -> unit) } }>":                                                                                        "ts-fe4b76",
	"string -> int -> Effect<(int -> string), never, { render: { describe: (string -> int -> string) } }>":                                                           "ts-fe4b76",
	"unit -> Effect<string, never, { io: { getName: (unit -> string) } }>":                                                                                           "ts-fe4b76",
}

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
			again := types.Print(signature.Type)
			defect, known := knownUnreadable[text]
			switch {
			case known && again == text:
				t.Errorf("%s now reads back as itself; remove its knownUnreadable entry (%s)", text, defect)
			case !known && again != text:
				t.Errorf("%s: %s printed %q, parsed back as %q", base, binding.Name, text, again)
			}
		}
	}
	if len(seen) == 0 {
		t.Fatal("no binding type was printed")
	}
	for text := range knownUnreadable {
		if !seen[text] {
			t.Errorf("knownUnreadable has %q, which no example prints", text)
		}
	}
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
