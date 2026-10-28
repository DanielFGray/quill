package checker

import (
	"testing"

	"quill/internal/syntax"
	"quill/internal/types"
)

// of : a -> m<a> has an ApplyVar result. Purity must not treat the declared
// result alone as a non-Effect head: instantiating m to Effect makes the call
// effectful. pureCall reads the call's type (here, via callTypes).
func TestPureCallUsesCallTypeForApplyVarResult(t *testing.T) {
	m := types.Var{Name: "m"}
	a := types.Var{Name: "a"}
	declared := types.Function([]types.Type{a}, types.ApplyVar{Head: m, Args: []types.Type{a}})
	name := &syntax.Name{Text: "of"}
	call := &syntax.Call{Function: name, Arguments: []syntax.Expr{&syntax.Name{Text: "x"}}}
	effect := types.EffectOf(types.Record(types.RowEmpty{}), types.RowEmpty{}, types.Bool)
	c := &Checker{
		u:         types.New(),
		env:       map[string]types.Type{"of": declared},
		callTypes: map[*syntax.Call]types.Type{call: effect},
	}
	if c.pureCall(call) {
		t.Fatal("a call typed Effect must be impure even when the declared result is m<a>")
	}
}
