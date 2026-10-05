package typelevel

import (
	"slices"
	"testing"

	"quill/internal/types"
)

// TestArithmeticComputes reduces Add<S<S<Z>>, S<Z>> to 3 against real
// types.Apply values from the committed representation.
func TestArithmeticComputes(t *testing.T) {
	expr := Add(Nat(2), Nat(1))
	if _, ok := expr.(types.Apply); !ok {
		t.Fatalf("quoted Add is not a types.Apply: %T", expr)
	}
	got, fuel, err := EvalNat(expr)
	if err != nil {
		t.Fatal(err)
	}
	if got != 3 {
		t.Fatalf("EvalNat(Add(2,1)) = %d, want 3", got)
	}
	if fuel.Burns == 0 {
		t.Fatal("arithmetic burned no fuel; measure was not checked")
	}
	if fuel.Burned() != fuel.Burns {
		t.Fatalf("Burned=%d Burns=%d", fuel.Burned(), fuel.Burns)
	}
	// Depth of Add(S(S(Z)), S(Z)) is 2+1=3; every S is burned once.
	if fuel.Start != 3 || fuel.Left != 0 {
		t.Fatalf("fuel start=%d left=%d, want start=3 left=0", fuel.Start, fuel.Left)
	}
}

// TestPredicateDecidesFalseAndHalts is the load-bearing claim: a predicate can
// return false, and the interpreter reaches that answer by structural descent
// on the Peano numerals, not by an artificial step counter that invents false.
func TestPredicateDecidesFalseAndHalts(t *testing.T) {
	// Eq(S(Z), Z) is false. The mismatch is Z vs S: no further recursion, so
	// the call returns false after burning nothing on that branch. Fuel still
	// starts at the structural size so a true case that walks both spines can
	// prove the same measure decrements.
	pred := Eq(Nat(1), Nat(0))
	if _, ok := pred.(types.Apply); !ok {
		t.Fatalf("quoted Eq is not a types.Apply: %T", pred)
	}
	got, fuel, err := EvalBool(pred)
	if err != nil {
		t.Fatal(err)
	}
	if got {
		t.Fatal("Eq(1,0) decided true; want false")
	}
	// Structural fuel was taken from the input, not invented as MaxSteps.
	if fuel.Start != peanoDepth(Nat(1))+peanoDepth(Nat(0)) {
		t.Fatalf("fuel start=%d, want peano depth sum %d", fuel.Start, peanoDepth(Nat(1))+peanoDepth(Nat(0)))
	}
	if fuel.Reason == "" {
		t.Fatal("fuel has no reason; a measure with no name is not an argument")
	}

	// A true Eq that walks both spines must burn, proving the measure moves.
	yes, fuelYes, err := EvalBool(Eq(Nat(2), Nat(2)))
	if err != nil {
		t.Fatal(err)
	}
	if !yes {
		t.Fatal("Eq(2,2) decided false; want true")
	}
	if fuelYes.Burns == 0 {
		t.Fatal("true Eq burned no fuel; successor cases did not check the measure")
	}
	if fuelYes.Left != 0 {
		t.Fatalf("true Eq left %d fuel; every matched S should burn", fuelYes.Left)
	}

	// Lt also decides false and halts: Lt(S(S(Z)), S(Z)) -> Lt(S(Z), Z) -> false.
	lt, fuelLt, err := EvalBool(Lt(Nat(2), Nat(1)))
	if err != nil {
		t.Fatal(err)
	}
	if lt {
		t.Fatal("Lt(2,1) decided true; want false")
	}
	if fuelLt.Burns == 0 {
		t.Fatal("false Lt burned no fuel before the Z mismatch; expected one S-pair burn")
	}
	if fuelLt.Burned() != fuelLt.Burns {
		t.Fatalf("Lt Burned=%d Burns=%d", fuelLt.Burned(), fuelLt.Burns)
	}
}

// TestRecursiveWalkHaltsOnCycle walks RecursiveKnot, which is a cyclic types.Apply
// built the same way internal/types closes loops in its own tests. The fuel is
// the number of distinct Apply nodes; a revisit must not burn again.
func TestRecursiveWalkHaltsOnCycle(t *testing.T) {
	recursive := RecursiveKnot()
	if _, ok := recursive.(types.Apply); !ok {
		t.Fatalf("RecursiveKnot is not a types.Apply: %T", recursive)
	}
	// Sanity: the committed printer recognises the cycle rather than diverging.
	printed := types.Print(recursive)
	if printed == "" {
		t.Fatal("Print returned empty for RecursiveKnot")
	}

	out := Walk(recursive)
	if out.Fuel.Burns == 0 {
		t.Fatal("walk burned no fuel; distinct-node measure was not checked")
	}
	if out.Fuel.Left != 0 {
		t.Fatalf("walk left %d fuel; every distinct Apply should burn once", out.Fuel.Left)
	}
	if out.Nodes != out.Fuel.Burns {
		t.Fatalf("Nodes=%d Burns=%d", out.Nodes, out.Fuel.Burns)
	}
	// Each recursive constructor appears once in the walk.
	if !slices.Contains(out.Labels, "Next") || !slices.Contains(out.Labels, "Start") {
		t.Fatalf("walk labels %v missing Next or Start", out.Labels)
	}
	if !slices.Contains(out.Labels, "value") || !slices.Contains(out.Labels, "next") {
		t.Fatalf("walk labels %v missing value or next", out.Labels)
	}
	// Walking twice yields the same finite answer: the seen-set, not luck.
	again := Walk(recursive)
	if again.Nodes != out.Nodes || again.Fuel.Burns != out.Fuel.Burns {
		t.Fatalf("second walk Nodes=%d Burns=%d, first Nodes=%d Burns=%d",
			again.Nodes, again.Fuel.Burns, out.Nodes, out.Fuel.Burns)
	}
}

// TestFuelExhaustionIsNotFalseAnswer pins the contract that running out of
// structural fuel is a bug in the measure, not a false proposition. A step
// counter that returned false here would be the lie this spike exists to refuse.
func TestFuelExhaustionIsNotFalseAnswer(t *testing.T) {
	defer func() {
		r := recover()
		if r == nil {
			t.Fatal("expected panic when fuel is wrong, got decision")
		}
	}()
	fuel := Fuel{Left: 0, Start: 0, Reason: "deliberately empty"}
	fuel.Burn()
}
