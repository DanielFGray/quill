package inspect

import (
	"slices"
	"testing"

	"quill/internal/types"
)

// A field whose type is a parameter list reports every parameter, so
// `(string, int) -> string` is two parameters and not one.
func TestFieldOfReportsEveryParameter(t *testing.T) {
	f := printer{}.fieldOf("apply", types.Function([]types.Type{types.String, types.Int}, types.String))
	if want := []string{"string", "int"}; !slices.Equal(f.Params, want) {
		t.Fatalf("params = %q, want %q", f.Params, want)
	}
	if f.Result != "string" {
		t.Fatalf("result = %q, want string", f.Result)
	}
}

// effectOf's arity is the number of parameters the function declares, so a
// binding of `(string, int) -> Effect<...>` has arity two.
func TestEffectOfCountsEveryParameter(t *testing.T) {
	result := types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, types.Int)
	fn := types.Function([]types.Type{types.String, types.Int}, result)
	effect := printer{}.effectOf(fn)
	if effect == nil {
		t.Fatal("effectOf saw no Effect")
	}
	if effect.Arity != 2 {
		t.Fatalf("arity = %d, want 2", effect.Arity)
	}
}
