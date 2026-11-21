package types

import (
	"strings"
	"testing"
)

// named is a type that takes no arguments, which is how Quill names a type.
func named(name string) Type { return Apply{Con: NewCon(name)} }

// rowVar is a row variable at the outermost level.
func rowVar(name string) Type { return RowVar{Name: name} }

func TestPrint(t *testing.T) {
	cases := []struct {
		name string
		typ  Type
		want string
	}{
		{"primitive int", Int, "int"},
		{"primitive string", String, "string"},
		{"primitive bool", Bool, "bool"},
		{"primitive float", Float, "float"},
		{"primitive unit", Unit, "unit"},

		{"type variable", Var{Name: "a"}, "a"},
		{"variable aliases reserve existing names", Function([]Type{Var{Name: "a"}}, Function([]Type{Var{Name: "first/a"}}, Var{Name: "second/a"})), "a -> a_ -> a__"},
		{"named type", named("Io"), "Io"},

		{"empty row is never", RowEmpty{}, "never"},
		{"empty record row is never", Row(), "never"},
		{"empty record type", Record(Row()), "{}"},
		{"open record without explicit fields", Record(rowVar("r")), "{ | r }"},
		{"empty union is never", CaseRow(), "never"},
		{"row variable", rowVar("r"), "r"},

		{
			"row members print in label order",
			Row(Entry{Label: "log", Type: named("Log")}, Entry{Label: "io", Type: named("Io")}),
			"{ io: Io, log: Log }",
		},
		{
			"open row prints its tail",
			Member("io", named("Io"), rowVar("r")),
			"{ io: Io | r }",
		},
		{
			"union row prints its cases in label order",
			CaseRow("ParseError", "NoSuchFile"),
			"(NoSuchFile | ParseError)",
		},
		{
			"union row prints its tail",
			Case("ParseError", named("ParseError"), rowVar("r")),
			"(ParseError | r)",
		},
		{
			"union case prints its type arguments, not its bare label",
			Case("Array", ArrayOf(Int), Case("string", String, RowEmpty{})),
			"(Array<int> | string)",
		},

		{
			"effect over a row",
			EffectOf(Record(Row(Entry{Label: "io", Type: named("Io")})), RowEmpty{}, Int),
			"Effect<{ io: Io }, never, int>",
		},
		{
			"effect with every argument empty",
			EffectOf(Record(RowEmpty{}), RowEmpty{}, Int),
			"Effect<never, never, int>",
		},
		{
			"union type argument prints bare",
			EffectOf(Record(RowEmpty{}), CaseRow("B", "A"), Int),
			"Effect<never, A | B, int>",
		},
		{
			"one-tag row in a type argument prints bare",
			EffectOf(Record(RowEmpty{}), CaseRow("A"), Int),
			"Effect<never, A, int>",
		},
		{
			"open union type argument prints bare",
			EffectOf(Record(RowEmpty{}), Case("ParseError", named("ParseError"), rowVar("r")), Int),
			"Effect<never, ParseError | r, int>",
		},

		// The arrow is right-associative, so the result takes the rest.
		{"arrow associates to the right", Function([]Type{Int}, Function([]Type{String}, Bool)), "int -> string -> bool"},
		{"arrow in the domain is parenthesised", Function([]Type{Function([]Type{Int}, String)}, Bool), "(int -> string) -> bool"},
		{"parameter list prints in parentheses", Function([]Type{Int, String}, Bool), "(int, string) -> bool"},
		{
			"union parameter is one parameter",
			Function([]Type{CaseRow("Stop", "Go")}, named("C")),
			"(Go | Stop) -> C",
		},
		{
			"arrow argument is parenthesised",
			EffectOf(Record(RowEmpty{}), RowEmpty{}, Function([]Type{Int}, String)),
			"Effect<never, never, (int -> string)>",
		},

		{
			"nested rows",
			Row(Entry{Label: "io", Type: Row(Entry{Label: "log", Type: named("Log")})}),
			"{ io: { log: Log } }",
		},
		{
			"row entry that is an effect with a row argument",
			Row(Entry{Label: "run", Type: EffectOf(Record(Row(Entry{Label: "io", Type: named("Io")})), RowEmpty{}, Int)}),
			"{ run: Effect<{ io: Io }, never, int> }",
		},
		{
			"arrow in a row entry is parenthesised",
			Row(Entry{Label: "f", Type: Function([]Type{Int}, String)}),
			"{ f: (int -> string) }",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Print(c.typ)
			if got != c.want {
				t.Errorf("Print() = %q, want %q", got, c.want)
			}
			// Printed output must depend on the type and nothing else, so
			// printing the same type twice gives the same string. A printer that
			// walked a map would pass the check above and fail here.
			if again := Print(c.typ); again != got {
				t.Errorf("Print() twice = %q then %q", got, again)
			}
		})
	}
}

func TestPrintIgnoresMemberOrder(t *testing.T) {
	// Two rows that are the same row must print the same way, or the reader
	// cannot tell whether a difference in the output means anything.
	a := Row(Entry{Label: "log", Type: named("Log")}, Entry{Label: "io", Type: named("Io")})
	b := Row(Entry{Label: "io", Type: named("Io")}, Entry{Label: "log", Type: named("Log")})
	if !Equal(a, b) {
		t.Fatalf("rows with the same members are not equal, so their printed forms cannot be compared")
	}
	if got, want := Print(a), Print(b); got != want {
		t.Errorf("equal rows print differently: %q and %q", got, want)
	}
}

func TestPrintDeeplyNested(t *testing.T) {
	// Nesting has no limit in the representation, so the printer must not
	// impose one. Every level nests in the domain, which is the position that
	// adds parentheses, so this walks the deepest printing path as well.
	const depth = 5000
	typ := Type(String)
	for range depth {
		typ = Function([]Type{typ}, Bool)
	}

	// Each level wraps the one below it: `(string -> bool)` is the innermost
	// function, and every level above prints `(...) -> bool` because the domain
	// is a function and the codomain is not.
	want := strings.Repeat("(", depth-1) + "string -> bool" +
		strings.Repeat(") -> bool", depth-1)
	if got := Print(typ); got != want {
		t.Errorf("Print() of %d nested functions = %.60q... (len %d), want %.60q... (len %d)",
			depth, got, len(got), want, len(want))
	}
}

func TestPrintCycle(t *testing.T) {
	// No type can point at itself, because the representation is built from
	// values. A caller can still close the loop by storing a value back into the
	// argument slice it came from, and the printer has to say so and stop rather
	// than follow the loop for ever.
	cases := []struct {
		name  string
		build func() Type
		want  string
	}{
		{
			name: "arguments refer to themselves",
			build: func() Type {
				args := make([]Type, 1)
				loop := Apply{Con: NewCon("Loop"), Args: args}
				args[0] = loop
				return loop
			},
			want: "Loop<<cycle>>",
		},
		{
			name: "two applications refer to each other",
			build: func() Type {
				outer := make([]Type, 1)
				inner := make([]Type, 1)
				outer[0] = Apply{Con: NewCon("A"), Args: inner}
				inner[0] = Apply{Con: NewCon("B"), Args: outer}
				return Apply{Con: NewCon("Loop"), Args: outer}
			},
			want: "Loop<A<B<<cycle>>>>",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Print(c.build()); got != c.want {
				t.Errorf("Print() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestPrintRepeatsSharedArguments(t *testing.T) {
	// The same arguments under two applications is a type that appears twice,
	// not a loop, and the printer must show it twice.
	args := []Type{Record(RowEmpty{}), RowEmpty{}, Int}
	typ := Function(
		[]Type{Apply{Con: Effect, Args: args}},
		Apply{Con: Effect, Args: args},
	)
	if got, want := Print(typ), "Effect<never, never, int> -> Effect<never, never, int>"; got != want {
		t.Errorf("Print() = %q, want %q", got, want)
	}
}

// TestPrintRepeatsASharedFunction checks that one function type used as both the
// domain and the codomain prints twice. A type that appears twice is not a loop,
// and a printer that called it one would report a cycle where the type has none.
// The codomain takes no parentheses, which is the arrow's own rule.
func TestPrintRepeatsASharedFunction(t *testing.T) {
	shared := Function([]Type{Int}, String)
	typ := Function([]Type{shared}, shared)
	if got, want := Print(typ), "(int -> string) -> int -> string"; got != want {
		t.Errorf("Print() = %q, want %q", got, want)
	}
}

// A module label prints under the namespace the printing file imports it under,
// and otherwise as the PascalCase of its file's base name
// (design.md#r-is-written-as-a-union). A label with no path is no module.
func TestModuleNamesNameAModuleByNamespaceOrBaseName(t *testing.T) {
	names := ModuleNames{"lib/resource-module-tally.quill": "Tally"}
	cases := []struct {
		names ModuleNames
		label string
		want  string
	}{
		{names, "lib/resource-module-tally.quill", "Tally"},
		{nil, "lib/resource-module-tally.quill", "ResourceModuleTally"},
		{names, "quill/test_clock", "TestClock"},
		{nil, "quill/clock", "Clock"},
		{nil, "posts/store.quill.md", "Store"},
		{nil, "store.quill", "Store"},
		{nil, "store.quill.md", "Store"},
	}
	for _, c := range cases {
		if got, ok := c.names.Module(c.label); !ok || got != c.want {
			t.Errorf("Module(%q) = %q, %v; want %q", c.label, got, ok, c.want)
		}
	}
	if _, ok := names.Module("count"); ok {
		t.Error("a service label printed as a module")
	}
}
