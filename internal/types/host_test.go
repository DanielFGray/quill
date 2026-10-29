package types

import "testing"

func TestMarkHostMarksReturnedFunctionsNotRequirements(t *testing.T) {
	parse := Function([]Type{String}, Int)
	effect := EffectOf(Record(Member("shared", Function([]Type{Unit}, Int), RowEmpty{})), RowEmpty{}, parse)
	marked := MarkHost(effect)
	if got, want := Print(marked), "Effect<{ shared: (unit -> int) }, never, Host (string -> int)>"; got != want {
		t.Errorf("Print = %q, want %q", got, want)
	}
}

func TestHostIsInvisibleToUnificationAndEquality(t *testing.T) {
	plain := Function([]Type{String}, Int)
	host := MarkHost(plain)
	if !Equal(plain, host) {
		t.Error("Equal distinguishes Host from a plain function")
	}
	if err := New().Unify(plain, host); err != nil {
		t.Errorf("a plain function does not unify with a Host function: %v", err)
	}
}

func TestCarryHostKeepsTheMarkPastAWrittenType(t *testing.T) {
	declared := Record(Member("p", Function([]Type{String}, Int), Member("q", Function([]Type{Int}, Int), RowEmpty{})))
	actual := Record(Member("q", Function([]Type{Int}, Int), Member("p", MarkHost(Function([]Type{String}, Int)), RowEmpty{})))
	got := CarryHost(declared, actual)
	if want := "{ p: Host (string -> int), q: (int -> int) }"; Print(got) != want {
		t.Errorf("CarryHost = %s, want %s", Print(got), want)
	}
}
