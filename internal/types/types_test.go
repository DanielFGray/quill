package types

import "testing"

func TestEqual(t *testing.T) {
	rows := Record(Entry{Label: "io", Type: named("Io")}, Entry{Label: "log", Type: named("Log")})
	rowsOtherOrder := Record(Entry{Label: "log", Type: named("Log")}, Entry{Label: "io", Type: named("Io")})
	rowsReorderedByHand := RowExtend{Label: "log", Value: named("Log"), Tail: RowExtend{Label: "io", Value: named("Io"), Tail: RowEmpty{}}}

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
			RowExtend{Label: "io", Value: named("Io"), Tail: RowExtend{Label: "log", Value: named("Log"), Tail: RowVar{Name: "r"}}},
			false,
		},
		{
			"open rows with the same tail",
			RowExtend{Label: "io", Value: named("Io"), Tail: RowVar{Name: "r"}},
			RowExtend{Label: "io", Value: named("Io"), Tail: RowVar{Name: "r"}},
			true,
		},
		{
			"open rows with different tails",
			RowExtend{Label: "io", Value: named("Io"), Tail: RowVar{Name: "r"}},
			RowExtend{Label: "io", Value: named("Io"), Tail: RowVar{Name: "s"}},
			false,
		},
		{
			"union row is not a record row",
			Union("io"),
			Record(Entry{Label: "io", Type: named("Io")}),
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
			Func{Domain: Int, Codomain: String},
			Func{Domain: Int, Codomain: String},
			true,
		},
		{
			"function domain and codomain are not interchangeable",
			Func{Domain: Int, Codomain: String},
			Func{Domain: String, Codomain: Int},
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
	want := RowCase{
		Label: "ParseError",
		Value: named("ParseError"),
		Tail:  RowCase{Label: "NoSuchFile", Value: named("NoSuchFile"), Tail: RowEmpty{}},
	}
	if got := Union("ParseError", "NoSuchFile"); !Equal(got, want) {
		t.Errorf("Union() = %s, want %s", Print(got), Print(want))
	}
}

// TestEffectParams pins what Effect says about its three arguments. It is the
// claim the rest of the system depends on, so it is data a test reads rather
// than a comment a reader trusts.
func TestEffectParams(t *testing.T) {
	want := []Param{
		{Variance: Covariant, Row: false},
		{Variance: Covariant, Row: true},
		{Variance: Contravariant, Row: true},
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
		{"function", Func{Domain: Int, Codomain: String}, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := IsRow(c.typ); got != c.want {
				t.Errorf("IsRow(%s) = %v, want %v", Print(c.typ), got, c.want)
			}
		})
	}
}
