package runtime

import (
	"reflect"
	"testing"
)

// observed runs build with an observer installed, so the nodes build builds are
// the observed ones, and returns what the observer heard. A site is the number of
// the node in construction order, which lets a test say which node reported.
func observed(build func() Effect[int, appError]) ([]Event, Exit[int, appError]) {
	var heard []Event
	sites := 0
	restore := Observe(Observer{
		Site:   func() any { sites++; return sites },
		Report: func(e Event) { heard = append(heard, e) },
	})
	program := build()
	restore()
	return heard, Run(program, "host", NewDefaults())
}

func failWith(e appError) Effect[int, appError] { return Fail[int, appError](e) }

func handled() func(notFound) Effect[int, appError] {
	return func(notFound) Effect[int, appError] { return Succeed[int, appError](1) }
}

func TestAFailureThatTheSecondCatchTagHandlesReportsRaisedPassedCaught(t *testing.T) {
	heard, exit := observed(func() Effect[int, appError] {
		failure := failWith(notFound{"k"})
		first := CatchTag(failure, "Invalid", func(invalid) Effect[int, appError] { return Succeed[int, appError](0) })
		return CatchTag(first, "NotFound", handled())
	})
	want := []Event{
		{Kind: Raised, Value: notFound{"k"}, Site: 1},
		{Kind: Passed, Tag: "NotFound", Handles: "Invalid", Site: 2},
		{Kind: Caught, Tag: "NotFound", Handles: "NotFound", Site: 3},
	}
	if !reflect.DeepEqual(heard, want) {
		t.Errorf("want %+v, got %+v", want, heard)
	}
	if got := value(t, exit); got != 1 {
		t.Errorf("want the handler's value, got %v", got)
	}
}

func TestAFailureNoCatchTagHandlesEndsTheRunAfterEveryPassed(t *testing.T) {
	heard, exit := observed(func() Effect[int, appError] {
		first := CatchTag(failWith(invalid{"x"}), "NotFound", handled())
		return CatchTag(first, "Other", func(invalid) Effect[int, appError] { return Succeed[int, appError](0) })
	})
	want := []Event{
		{Kind: Raised, Value: invalid{"x"}, Site: 1},
		{Kind: Passed, Tag: "Invalid", Handles: "NotFound", Site: 2},
		{Kind: Passed, Tag: "Invalid", Handles: "Other", Site: 3},
	}
	if !reflect.DeepEqual(heard, want) {
		t.Errorf("want %+v, got %+v", want, heard)
	}
	if _, failed := exit.Cause(); !failed {
		t.Error("want the run to end in the failure")
	}
}

func TestADefectIsRaisedAndNoCatchTagSeesIt(t *testing.T) {
	heard, _ := observed(func() Effect[int, appError] {
		return CatchTag(Die[int, appError]("bug"), "NotFound", handled())
	})
	want := []Event{{Kind: Raised, Value: "bug", Defect: true, Site: 1}}
	if !reflect.DeepEqual(heard, want) {
		t.Errorf("want %+v, got %+v", want, heard)
	}
}

func TestAServiceReadReportsALookupLabelledWithItsType(t *testing.T) {
	var heard []Event
	restore := Observe(Observer{Report: func(e Event) { heard = append(heard, e) }})
	program := Service[string]()
	restore()
	Run(program, "host", NewDefaults())
	want := []Event{{Kind: Lookup, Label: "string"}}
	if !reflect.DeepEqual(heard, want) {
		t.Errorf("want %+v, got %+v", want, heard)
	}
}

func TestUnwindingThroughFlatMapsReportsNothingBetweenRaisedAndCaught(t *testing.T) {
	heard, _ := observed(func() Effect[int, appError] {
		chain := failWith(notFound{"k"})
		for n := 0; n < 50; n++ {
			chain = FlatMap(chain, func(int) Effect[int, appError] { return Succeed[int, appError](0) })
		}
		return CatchTag(chain, "NotFound", handled())
	})
	kinds := []EventKind{}
	for _, e := range heard {
		kinds = append(kinds, e.Kind)
	}
	if want := []EventKind{Raised, Caught}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("want %v, got %v", want, kinds)
	}
}

func TestANodeBuiltWithNoObserverReportsNothingEvenIfOneIsInstalledWhenItRuns(t *testing.T) {
	program := CatchTag(failWith(notFound{"k"}), "NotFound", handled())
	var heard []Event
	restore := Observe(Observer{Report: func(e Event) { heard = append(heard, e) }})
	defer restore()
	Run(program, nil, NewDefaults())
	if len(heard) != 0 {
		t.Errorf("want no events from nodes built before the observer, got %+v", heard)
	}
}

func TestRestoreGivesTheNextProgramTheObserverBeforeIt(t *testing.T) {
	var outer, inner []Event
	restoreOuter := Observe(Observer{Report: func(e Event) { outer = append(outer, e) }})
	restoreInner := Observe(Observer{Report: func(e Event) { inner = append(inner, e) }})
	Run(failWith(notFound{"a"}), nil, NewDefaults())
	restoreInner()
	Run(failWith(notFound{"b"}), nil, NewDefaults())
	restoreOuter()
	Run(failWith(notFound{"c"}), nil, NewDefaults())
	if len(inner) != 1 || len(outer) != 1 || observer != nil {
		t.Errorf("want one event each and no observer left, got inner %d, outer %d, installed %v", len(inner), len(outer), observer != nil)
	}
}
