package types

import "testing"

func TestDescribeNamesEachShape(t *testing.T) {
	inner := NewCon("Inner")
	option := Apply{Con: Con{Module: PreludeModule, Name: "Option", Params: []Param{{Name: "a"}}}, Args: []Type{Int}}
	cases := []struct {
		name  string
		typ   Type
		shape Shape
	}{
		{"primitive", Int, ShapePrimitive},
		{"function", Function([]Type{Int}, Int), ShapeFunction},
		{"record", Record(Member("x", Int, RowEmpty{})), ShapeRecord},
		{"union", Case("On", RowEmpty{}, RowEmpty{}), ShapeUnion},
		{"array", ArrayOf(Int), ShapeArray},
		{"option", option, ShapeOption},
		{"refinement", Refined{Name: "Port", Base: Int}, ShapeRefinement},
		{"inline refinement", InlineWhere(Int, "p", PredBool{Value: true}), ShapeRefinement},
		{"declared type", Apply{Con: inner}, ShapeNamed},
		{"type parameter", Var{Name: "a"}, ShapeNamed},
		{"open record row", Record(Member("x", Int, RowVar{Name: "r"})), ShapeOther},
		{"union payload that is not a record", Case("On", Int, RowEmpty{}), ShapeOther},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Describe(c.typ).Shape; got != c.shape {
				t.Fatalf("shape = %d, want %d", got, c.shape)
			}
		})
	}
}

func TestDescribeReturnsTheParts(t *testing.T) {
	record := Describe(Record(Member("x", Int, Member("tags", ArrayOf(String), RowEmpty{}))))
	if len(record.Fields) != 2 || record.Fields[0].Label != "x" || record.Fields[1].Label != "tags" {
		t.Fatalf("record fields = %+v, want x then tags", record.Fields)
	}
	if element := Describe(ArrayOf(Int)).Inner; element != Int {
		t.Fatalf("array element = %v, want int", element)
	}
	cases := Describe(Case("Circle", Record(Member("radius", Float, RowEmpty{})), Case("Empty", RowEmpty{}, RowEmpty{})))
	if len(cases.Cases) != 2 || cases.Cases[0].Label != "Circle" || len(cases.Cases[0].Fields) != 1 || len(cases.Cases[1].Fields) != 0 {
		t.Fatalf("union cases = %+v, want Circle with one field, then Empty with none", cases.Cases)
	}
}

func TestOptionElementRecognisesOnlyThePreludeOption(t *testing.T) {
	local := Apply{Con: Con{Module: "app/main", Name: "Option", Params: []Param{{Name: "a"}}}, Args: []Type{Int}}
	if _, ok := OptionElement(local); ok {
		t.Fatal("a local type named Option was taken for the prelude's")
	}
}
