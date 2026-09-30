package types

import "testing"

func TestEqual(t *testing.T) {
	rows := Record(Entry{Label: "io", Type: named("Io")}, Entry{Label: "log", Type: named("Log")})
	rowsOtherOrder := Record(Entry{Label: "log", Type: named("Log")}, Entry{Label: "io", Type: named("Io")})
	rowsReorderedByHand := Member("log", named("Log"), Member("io", named("Io"), RowEmpty{}))

	cases := []struct {
		name string
		a, b Type
		want bool
	}{
		{"same primitive", Int, Int, true},
		{"different primitives", Int, String, false},
		{"primitive is not an application", Int, named("int"), false},

		{"same type variable", Var{Name: "a"}, Var{Name: "a"}, true},
		{"different type variables", Var{Name: "a"}, Var{Name: "b"}, false},
		{"different levels", Var{Name: "a", Level: 0}, Var{Name: "a", Level: 1}, false},

		{"never is never", RowEmpty{}, RowEmpty{}, true},
		{"never is not a row variable", RowEmpty{}, RowVar{Name: "r"}, false},
		{"row variable is not a type variable", RowVar{Name: "a"}, Var{Name: "a"}, false},
		{"empty union is never", Union(), RowEmpty{}, true},
		{"empty record is never", Record(), RowEmpty{}, true},

		{"row ignores member order", rows, rowsOtherOrder, true},
		{"row ignores how it was built", rows, rowsReorderedByHand, true},
		{
			"row with a different label",
			rows,
			Record(Entry{Label: "io", Type: named("Io")}, Entry{Label: "net", Type: named("Log")}),
			false,
		},
		{
			"row with a different member type",
			rows,
			Record(Entry{Label: "io", Type: named("Io")}, Entry{Label: "log", Type: named("Trace")}),
			false,
		},
		{
			"row with an extra member",
			rows,
			Record(Entry{Label: "io", Type: named("Io")}, Entry{Label: "log", Type: named("Log")}, Entry{Label: "net", Type: named("Net")}),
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
			Union("io"),
			Record(Entry{Label: "io", Type: named("io")}),
			false,
		},

		{"same named type", named("Io"), named("Io"), true},
		{"different named types", named("Io"), named("Log"), false},
		{
			"same application",
			Apply{Con: Effect, Args: []Type{Int, RowEmpty{}, RowEmpty{}}},
			Apply{Con: Effect, Args: []Type{Int, RowEmpty{}, RowEmpty{}}},
			true,
		},
		{
			"different argument",
			Apply{Con: Effect, Args: []Type{Int, RowEmpty{}, RowEmpty{}}},
			Apply{Con: Effect, Args: []Type{String, RowEmpty{}, RowEmpty{}}},
			false,
		},
		{
			"different arity",
			Apply{Con: Effect, Args: []Type{Int, RowEmpty{}}},
			Apply{Con: Effect, Args: []Type{Int, RowEmpty{}, RowEmpty{}}},
			false,
		},

		{
			"same function",
			Arrow(Int, String),
			Arrow(Int, String),
			true,
		},
		{
			"function domain and codomain are not interchangeable",
			Arrow(Int, String),
			Arrow(String, Int),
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
	if got := Union("ParseError", "NoSuchFile"); !Equal(got, want) {
		t.Errorf("Union() = %s, want %s", Print(got), Print(want))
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
		{RowCase{}, "()"},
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
		{Name: "A", Variance: Covariant, Row: false},
		{Name: "E", Variance: Covariant, Row: true},
		{Name: "R", Variance: Contravariant, Row: true},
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
		{"record row", Record(Entry{Label: "io", Type: named("Io")}), true},
		{"union row", Union("ParseError"), true},
		{"primitive", Int, false},
		{"type variable", Var{Name: "a"}, false},
		{"application", Apply{Con: Effect, Args: []Type{Int, RowEmpty{}, RowEmpty{}}}, false},
		{"function", Arrow(Int, String), false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsRow(c.typ); got != c.want {
				t.Errorf("IsRow(%s) = %v, want %v", Print(c.typ), got, c.want)
			}
		})
	}
}
