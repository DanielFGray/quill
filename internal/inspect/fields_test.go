package inspect

import (
	"slices"
	"testing"

	"quill/internal/types"
)

// A function-typed argument holds arrows of its own. Peeling from the structure keeps it one
// argument; a split of the printed type at arrows would cut it in two.
func TestFieldOfKeepsAFunctionArgumentWhole(t *testing.T) {
	step := types.Function([]types.Type{types.Int}, types.Int)
	each := types.Function([]types.Type{step, types.String}, types.Unit)

	f := printer{}.fieldOf("each", each)
	if want := []string{types.Print(step), "string"}; !slices.Equal(f.Params, want) {
		t.Errorf("params = %q, want %q", f.Params, want)
	}
	if f.Result != "unit" {
		t.Errorf("result = %q", f.Result)
	}
	if f.Type != types.Print(each) {
		t.Errorf("type = %q, want %q", f.Type, types.Print(each))
	}
}

func TestFieldOfAValueHasNoParams(t *testing.T) {
	f := printer{}.fieldOf("limit", types.Int)
	if len(f.Params) != 0 || f.Params == nil || f.Result != "int" {
		t.Errorf("field = %+v", f)
	}
}
