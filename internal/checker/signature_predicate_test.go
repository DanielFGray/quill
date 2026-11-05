package checker

import (
	"testing"

	"quill/internal/types"
)

// typedRequires builds a typed copy of a predicate. The input belongs to a stored
// function type, so no slice it holds may change, and a constructor call with a
// different number of arguments than the constructor has fields stays a call.
func TestTypedRequiresDoesNotWriteIntoItsInput(t *testing.T) {
	c := &Checker{}
	literal := func() Expr { return &Name{ExprInfo: ExprInfo{Type: types.Int}, Text: "x"} }
	marked := types.PredInt{Text: "1"}
	unmarked := types.PredInt{Text: "2"}

	t.Run("call arguments", func(t *testing.T) {
		arguments := []types.PredicateExpr{types.PredCall{Function: types.PredName{Name: "g"}, Arguments: []types.PredicateExpr{marked}}}
		input := types.PredCall{Function: types.PredName{Name: "f"}, Arguments: arguments}
		tree := &Call{Arguments: []Expr{&Call{Arguments: []Expr{literal()}}}}
		out := c.typedRequires(input, tree).(types.PredCall)
		if arguments[0].(types.PredCall).ArgTypes != nil {
			t.Fatal("typedRequires wrote argument types into the caller's argument slice")
		}
		if out.Arguments[0].(types.PredCall).ArgTypes == nil {
			t.Fatal("the copy has no argument types")
		}
	})

	t.Run("array elements", func(t *testing.T) {
		elements := []types.PredicateExpr{types.PredBinary{Op: "==", Left: marked, Right: unmarked}}
		input := types.PredArray{Elements: elements}
		tree := &Array{Elements: []ArrayElement{{Value: &Binary{Left: literal(), Right: literal()}}}}
		out := c.typedRequires(input, tree).(types.PredArray)
		if &out.Elements[0] == &elements[0] {
			t.Fatal("typedRequires returned the caller's element slice")
		}
	})

	t.Run("record fields", func(t *testing.T) {
		fields := []types.PredField{{Name: "a", Value: marked}}
		input := types.PredRecord{Fields: fields}
		tree := &Record{Fields: []RecordField{{Label: "a", Value: literal()}}}
		out := c.typedRequires(input, tree).(types.PredRecord)
		if &out.Fields[0] == &fields[0] {
			t.Fatal("typedRequires returned the caller's field slice")
		}
	})

	t.Run("constructor call with too few arguments", func(t *testing.T) {
		input := types.PredCall{Function: types.PredName{Name: "Pair"}, Arguments: []types.PredicateExpr{marked}}
		tree := &Construct{Constructor: "Pair", Fields: []RecordField{{Label: "first", Value: literal()}, {Label: "second", Value: literal()}}}
		out := c.typedRequires(input, tree)
		if record, isRecord := out.(types.PredRecord); isRecord {
			for _, field := range record.Fields {
				if field.Value == nil {
					t.Fatalf("field %s has no value", field.Name)
				}
			}
		}
	})
}
