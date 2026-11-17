package types

import (
	"strings"
	"testing"
)

func TestQualifiedTypeKeepsPredicatesSeparateFromUnificationType(t *testing.T) {
	argument := Var{Name: "a", Level: 1}
	qualified := Qualified{
		Predicates: []Predicate{{Protocol: "Functor", Args: []Type{Apply{Con: NewCon("Option"), Args: []Type{argument}}}}},
		Type:       Function([]Type{argument}, argument),
	}
	if got := Print(qualified.Type); got != "a -> a" {
		t.Fatalf("qualified type = %q", got)
	}
	if len(qualified.Predicates) != 1 || qualified.Predicates[0].Protocol != "Functor" {
		t.Fatalf("qualified predicates = %#v", qualified.Predicates)
	}
}

func TestFunctionArityIsIdentityButParameterNamesAreNot(t *testing.T) {
	a, b := Var{Name: "a"}, Var{Name: "b"}
	unnamed := Function([]Type{a, b}, Int)
	named := NamedFunction([]Type{a, b}, []string{"left", "right"}, Int)
	if !Equal(unnamed, named) {
		t.Fatal("parameter names changed function type identity")
	}
	if Equal(unnamed, Function([]Type{a}, Function([]Type{b}, Int))) {
		t.Fatal("one two-parameter function equals a function returning a function")
	}
}

func TestSubstituteQualifiedKeepsPredicateAndTypeVariableLinked(t *testing.T) {
	parameter := Var{Name: "f", Level: 1}
	argument := Var{Name: "a", Level: 1}
	scheme := Qualified{
		Predicates: []Predicate{{Protocol: "Functor", Args: []Type{ApplyVar{Head: parameter, Args: []Type{argument}}}}},
		Type:       Function([]Type{argument}, ApplyVar{Head: parameter, Args: []Type{argument}}),
	}
	array := Apply{Con: NewCon("Array")}
	got := New().SubstituteQualified(scheme, map[string]Type{"f": array})
	if printed := Print(got.Type); printed != "a -> Array<a>" {
		t.Fatalf("substituted type = %q", printed)
	}
	if printed := Print(got.Predicates[0].Args[0]); printed != "Array<a>" {
		t.Fatalf("substituted predicate = %q", printed)
	}
}

func TestInstantiateQualifiedSharesFreshVariablesAcrossPredicateAndType(t *testing.T) {
	parameter := Var{Name: "a", Level: 1}
	scheme := Qualified{
		Predicates: []Predicate{{Protocol: "Eq", Args: []Type{parameter}}},
		Type:       Function([]Type{parameter}, parameter),
	}
	instance := New().InstantiateQualified(scheme)
	function := instance.Type.(Func)
	if !Equal(function.Parameters()[0], instance.Predicates[0].Args[0]) || !Equal(function.Parameters()[0], function.Result()) {
		t.Fatalf("qualified instantiation split shared variable: %#v", instance)
	}
}

func TestKindOfRetainsHigherKindFromTypeApplication(t *testing.T) {
	unifier := New()
	constructor := Var{Name: "f", Level: 1}
	argument := Var{Name: "a", Level: 1}
	if _, err := unifier.KindOf(ApplyVar{Head: constructor, Args: []Type{argument}}); err != nil {
		t.Fatal(err)
	}
	if got := unifier.KindOfVariable(constructor); !strings.Contains(got, " -> ") {
		t.Fatalf("kind of applied constructor = %q, want a constructor kind", got)
	}
}

func TestRecordTypeHasValueKindWhileItsShapeHasRowKind(t *testing.T) {
	row := Row(Entry{Label: "x", Type: Int})
	value := Record(row)
	rowKind, err := New().KindOf(row)
	if err != nil {
		t.Fatal(err)
	}
	valueKind, err := New().KindOf(value)
	if err != nil {
		t.Fatal(err)
	}
	if rowKind != "Row" || valueKind != "*" {
		t.Fatalf("shape kind = %q and record kind = %q, want Row and *", rowKind, valueKind)
	}
	if Equal(row, value) || Print(row) != Print(value) {
		t.Fatalf("record value must be distinct internally but retain brace printing: row=%s value=%s", Print(row), Print(value))
	}
	other := Record(Row(Entry{Label: "y", Type: String}, Entry{Label: "x", Type: Int}))
	if err := New().Unify(value, other); err == nil {
		t.Fatal("records with different fields unified")
	}
}

func TestEqual(t *testing.T) {
	rows := Row(Entry{Label: "io", Type: named("Io")}, Entry{Label: "log", Type: named("Log")})
	rowsOtherOrder := Row(Entry{Label: "log", Type: named("Log")}, Entry{Label: "io", Type: named("Io")})
	rowsReorderedByHand := Member("log", named("Log"), Member("io", named("Io"), RowEmpty{}))

	cases := []struct {
		name string
		a, b Type
		want bool
	}{
		{"same primitive", Int, Int, true},
		{"different primitives", Int, String, false},
		{"primitive is not an application", Int, named("int"), false},
		{"same declaration", Apply{Con: Con{Module: "a.quill", Name: "Pair"}}, Apply{Con: Con{Module: "a.quill", Name: "Pair"}}, true},
		{"same name in different modules", Apply{Con: Con{Module: "a.quill", Name: "Pair"}}, Apply{Con: Con{Module: "b.quill", Name: "Pair"}}, false},
		{"unresolved name differs from a declaration", Apply{Con: NewCon("Pair")}, Apply{Con: Con{Module: "a.quill", Name: "Pair"}}, false},

		{"same type variable", Var{Name: "a"}, Var{Name: "a"}, true},
		{"different type variables", Var{Name: "a"}, Var{Name: "b"}, false},
		{"different levels", Var{Name: "a", Level: 0}, Var{Name: "a", Level: 1}, false},

		{"never is never", RowEmpty{}, RowEmpty{}, true},
		{"never is not a row variable", RowEmpty{}, RowVar{Name: "r"}, false},
		{"row variable is not a type variable", RowVar{Name: "a"}, Var{Name: "a"}, false},
		{"empty union is never", CaseRow(), RowEmpty{}, true},
		{"empty record is never", Row(), RowEmpty{}, true},

		{"row ignores member order", rows, rowsOtherOrder, true},
		{"row ignores how it was built", rows, rowsReorderedByHand, true},
		{
			"row with a different label",
			rows,
			Row(Entry{Label: "io", Type: named("Io")}, Entry{Label: "net", Type: named("Log")}),
			false,
		},
		{
			"row with a different member type",
			rows,
			Row(Entry{Label: "io", Type: named("Io")}, Entry{Label: "log", Type: named("Trace")}),
			false,
		},
		{
			"row with an extra member",
			rows,
			Row(Entry{Label: "io", Type: named("Io")}, Entry{Label: "log", Type: named("Log")}, Entry{Label: "net", Type: named("Net")}),
			false,
		},
		{
			"closed row is not an open row",
			rows,
			Member("io", named("Io"), Member("log", named("Log"), RowVar{Name: "r"})),
			false,
		},
		{
			"open rows with the same tail",
			Member("io", named("Io"), RowVar{Name: "r"}),
			Member("io", named("Io"), RowVar{Name: "r"}),
			true,
		},
		{
			"open rows with different tails",
			Member("io", named("Io"), RowVar{Name: "r"}),
			Member("io", named("Io"), RowVar{Name: "s"}),
			false,
		},
		{
			"union row is not a record row",
			CaseRow("io"),
			Row(Entry{Label: "io", Type: named("io")}),
			false,
		},

		{"same named type", named("Io"), named("Io"), true},
		{"different named types", named("Io"), named("Log"), false},
		{
			"same application",
			EffectOf(Record(RowEmpty{}), RowEmpty{}, Int),
			EffectOf(Record(RowEmpty{}), RowEmpty{}, Int),
			true,
		},
		{
			"different argument",
			EffectOf(Record(RowEmpty{}), RowEmpty{}, Int),
			EffectOf(Record(RowEmpty{}), RowEmpty{}, String),
			false,
		},
		{
			"different arity",
			Apply{Con: Effect, Args: []Type{RowEmpty{}, RowEmpty{}}},
			EffectOf(Record(RowEmpty{}), RowEmpty{}, Int),
			false,
		},

		{
			"same function",
			Function([]Type{Int}, String),
			Function([]Type{Int}, String),
			true,
		},
		{
			"function domain and codomain are not interchangeable",
			Function([]Type{Int}, String),
			Function([]Type{String}, Int),
			false,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Equal(c.a, c.b); got != c.want {
				t.Errorf("Equal() = %v, want %v", got, c.want)
			}
			// Equality that answered yes in one direction and no in the other
			// would be worse than either answer on its own.
			if got := Equal(c.b, c.a); got != c.want {
				t.Errorf("Equal() with the arguments swapped = %v, want %v", got, c.want)
			}
		})
	}
}

// TestUnionDerivesCaseTypes pins the rule that lets a union print its labels and
// lose nothing: a case's type is the named type its label names.
func TestUnionDerivesCaseTypes(t *testing.T) {
	want := Case("ParseError", named("ParseError"), Case("NoSuchFile", named("NoSuchFile"), RowEmpty{}))
	if got := CaseRow("ParseError", "NoSuchFile"); !Equal(got, want) {
		t.Errorf("CaseRow() = %s, want %s", Print(got), Print(want))
	}
}

func TestRepresentableRowsRemainReadable(t *testing.T) {
	cycle := Member("io", named("Io"), RowEmpty{})
	cycle.parts[1] = cycle
	otherCycle := Member("io", named("Io"), RowEmpty{})
	otherCycle.parts[1] = otherCycle
	for _, c := range []struct {
		row  Type
		want string
	}{
		{RowExtend{}, "{ : <unknown> }"},
		{RowCase{}, "(<unknown>)"},
		{cycle, "{ io: Io | <cycle> }"},
		{Member("x", Int, Member("x", Bool, RowEmpty{})), "{ x: int, x: bool }"},
	} {
		if got := Print(c.row); got != c.want {
			t.Fatalf("Print = %q, want %q", got, c.want)
		}
		if !Equal(c.row, c.row) {
			t.Fatalf("a representable row is not equal to itself: %s", c.want)
		}
	}
	if !Equal(cycle, otherCycle) {
		t.Fatal("equal cyclic rows were not equal")
	}
	if Equal(cycle, Member("log", named("Log"), RowEmpty{})) {
		t.Fatal("different cyclic and closed rows were equal")
	}
}

// TestEffectParams pins what Effect says about its three arguments. It is the
// claim the rest of the system depends on, so it is data a test reads rather
// than a comment a reader trusts.
func TestEffectParams(t *testing.T) {
	want := []Param{
		{Name: "R", Variance: Contravariant, Record: true},
		{Name: "E", Variance: Covariant, Row: true},
		{Name: "A", Variance: Covariant, Row: false},
	}
	if len(Effect.Params) != len(want) {
		t.Fatalf("Effect has %d params, want %d", len(Effect.Params), len(want))
	}
	for i, p := range want {
		if Effect.Params[i] != p {
			t.Errorf("Effect.Params[%d] = %+v, want %+v", i, Effect.Params[i], p)
		}
	}
}

func TestIsRow(t *testing.T) {
	cases := []struct {
		name string
		typ  Type
		want bool
	}{
		{"empty row", RowEmpty{}, true},
		{"row variable", RowVar{Name: "r"}, true},
		{"record row", Row(Entry{Label: "io", Type: named("Io")}), true},
		{"union row", CaseRow("ParseError"), true},
		{"primitive", Int, false},
		{"type variable", Var{Name: "a"}, false},
		{"application", EffectOf(Record(RowEmpty{}), RowEmpty{}, Int), false},
		{"function", Function([]Type{Int}, String), false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsRow(c.typ); got != c.want {
				t.Errorf("IsRow(%s) = %v, want %v", Print(c.typ), got, c.want)
			}
		})
	}
}

// CaseRow builds a closed row of cases from their names, each case standing for
// the named type. No cases is the empty row, which is `never`.
func CaseRow(cases ...string) Type {
	row := Type(RowEmpty{})
	for i := len(cases) - 1; i >= 0; i-- {
		row = Case(cases[i], Apply{Con: NewCon(cases[i])}, row)
	}
	return row
}
