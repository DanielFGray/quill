package types

import "testing"

// PrintHoles marks an unbound variable as a hole, so "the checker did not
// determine this" reads differently from a polymorphic name. A closed type
// prints identically in both modes.
func TestPrintHoles(t *testing.T) {
	refOf := Apply{Con: NewCon("Ref", Param{Name: "a"}), Args: []Type{ArrayOf(Var{Name: "t18"})}}
	if got := PrintHoles(refOf); got != "Ref<Array<?>>" {
		t.Errorf("PrintHoles(Ref<Array<t18>>) = %q, want %q", got, "Ref<Array<?>>")
	}
	closed := Apply{Con: NewCon("Ref", Param{Name: "a"}), Args: []Type{ArrayOf(Primitive{name: "int"})}}
	if got := PrintHoles(closed); got != "Ref<Array<int>>" {
		t.Errorf("PrintHoles on a closed type must not change it: %q", got)
	}
	if got := Print(closed); got != PrintHoles(closed) {
		t.Errorf("Print and PrintHoles disagree on a closed type: Print=%q PrintHoles=%q", Print(closed), got)
	}
}

func TestPrintHolesDistinguishesTwo(t *testing.T) {
	pair := Apply{
		Con:  NewCon("Pair", Param{Name: "a"}, Param{Name: "b"}),
		Args: []Type{Var{Name: "t1"}, Var{Name: "t2"}},
	}
	got := PrintHoles(pair)
	if got != "Pair<?, ?a>" {
		t.Errorf("two holes must be distinct: %q, want Pair<?, ?a>", got)
	}
}

func TestPrintHolesReusesSameVariable(t *testing.T) {
	v := Var{Name: "a1"}
	got := PrintHoles(Apply{
		Con:  NewCon("Add", Param{Name: "a"}, Param{Name: "b"}, Param{Name: "c"}),
		Args: []Type{v, v, Primitive{name: "int"}},
	})
	if got != "Add<?, ?, int>" {
		t.Errorf("same variable must reuse one hole: %q, want Add<?, ?, int>", got)
	}
}
