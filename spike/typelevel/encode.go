package typelevel

import "quill/internal/types"

// Constructors used to quote Peano arithmetic and predicates as types.Apply
// values. They are ordinary Con values from the committed representation; the
// spike does not invent a second type language.
var (
	conZ   = types.NewCon("Z")
	conS   = types.NewCon("S", types.Param{Name: "n", Variance: types.Covariant})
	conAdd = types.NewCon("Add",
		types.Param{Name: "a", Variance: types.Covariant},
		types.Param{Name: "b", Variance: types.Covariant},
	)
	conEq = types.NewCon("Eq",
		types.Param{Name: "a", Variance: types.Covariant},
		types.Param{Name: "b", Variance: types.Covariant},
	)
	conLt = types.NewCon("Lt",
		types.Param{Name: "a", Variance: types.Covariant},
		types.Param{Name: "b", Variance: types.Covariant},
	)
)

// Z is the Peano zero, quoted as a nullary application.
func Z() types.Type {
	return types.Apply{Con: conZ}
}

// S is the Peano successor: S<n>.
func S(n types.Type) types.Type {
	return types.Apply{Con: conS, Args: []types.Type{n}}
}

// Nat quotes a non-negative integer as a Peano type.
func Nat(n int) types.Type {
	t := Z()
	for i := 0; i < n; i++ {
		t = S(t)
	}
	return t
}

// Add quotes addition: Add<a, b>.
func Add(a, b types.Type) types.Type {
	return types.Apply{Con: conAdd, Args: []types.Type{a, b}}
}

// Eq quotes an equality predicate over Peano numerals: Eq<a, b>.
func Eq(a, b types.Type) types.Type {
	return types.Apply{Con: conEq, Args: []types.Type{a, b}}
}

// Lt quotes a less-than predicate over Peano numerals: Lt<a, b>.
func Lt(a, b types.Type) types.Type {
	return types.Apply{Con: conLt, Args: []types.Type{a, b}}
}

// ListKnot builds a recursive List type the way the committed representation
// closes a cycle: share the Args slice of an Apply, then write the body back
// into that slice. Shape:
//
//	List< Nil | Cons { head: int, tail: List<...> } >
//
// The knot is the fuel case for a recursive walk: without a seen-set the walk
// would follow the cycle forever.
func ListKnot() types.Type {
	args := make([]types.Type, 1)
	list := types.Apply{Con: types.NewCon("List", types.Param{Name: "body", Variance: types.Covariant}), Args: args}
	nilCase := types.Case("Nil", types.Apply{Con: types.NewCon("Nil")}, types.RowEmpty{})
	consFields := types.Record(
		types.Entry{Label: "head", Type: types.Int},
		types.Entry{Label: "tail", Type: list},
	)
	consCase := types.Case("Cons", consFields, nilCase)
	args[0] = consCase
	return list
}
