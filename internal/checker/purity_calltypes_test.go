package checker

import (
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// An Effect check read inside a requires clause is coerced to bool for the
// predicate tree; callTypes must keep the Effect so pureCall stays opaque.
func TestPureCallSeesEffectRecordedBeforeRequiresBoolCoercion(t *testing.T) {
	call := &syntax.Call{Function: &syntax.Name{Text: "check"}, Arguments: []syntax.Expr{&syntax.Name{Text: "n"}}}
	effect := types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, types.Bool)
	c := &Checker{
		u:         types.New(),
		callTypes: map[*syntax.Call]types.Type{call: effect},
		env: map[string]types.Type{
			"check": types.Function([]types.Type{types.Int}, effect),
		},
	}
	if c.pureCall(call) {
		t.Fatal("Effect in callTypes must be impure")
	}
}
