package runtime

import (
	"reflect"
	"testing"
)

func TestForEachBoundedLimitsStartedEffectsAndKeepsInputOrder(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	items := []int{0, 1, 2, 3, 4}
	done := map[int]Done[int, testErr]{}
	started := []int{}
	effect := ForEach(Bounded(2), items, func(item, _ int) Effect[int, testErr] {
		return Callback(func(resume Done[int, testErr]) Effect[any, testErr] {
			started = append(started, item)
			done[item] = resume
			return Succeed[any, testErr](nil)
		})
	})
	fiber := scheduler.Fork(effect)
	scheduler.Run()
	if !reflect.DeepEqual(started, []int{0, 1}) {
		t.Fatalf("started %v before either effect finished, want [0 1]", started)
	}

	done[1](Succeed[int, testErr](10))
	scheduler.Run()
	if !reflect.DeepEqual(started, []int{0, 1, 2}) {
		t.Fatalf("started %v after one slot opened, want [0 1 2]", started)
	}
	done[0](Succeed[int, testErr](0))
	scheduler.Run()
	done[2](Succeed[int, testErr](20))
	scheduler.Run()
	done[3](Succeed[int, testErr](30))
	scheduler.Run()
	done[4](Succeed[int, testErr](40))
	scheduler.Run()

	if got := value(t, mustExit(t, fiber)); !reflect.DeepEqual(got, []int{0, 10, 20, 30, 40}) {
		t.Fatalf("ForEach returned %v, want values in input order", got)
	}
}

func TestForEachFailureInterruptsStartedEffectsAndSkipsTheRest(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	started := []int{}
	var fail Done[int, testErr]
	var wake Done[int, testErr]
	interrupted := 0
	effect := ForEach(Bounded(2), []int{0, 1, 2}, func(item, _ int) Effect[int, testErr] {
		started = append(started, item)
		if item == 0 {
			return Callback(func(done Done[int, testErr]) Effect[any, testErr] {
				fail = done
				return Succeed[any, testErr](nil)
			})
		}
		if item == 1 {
			return OnInterrupt(Callback(func(done Done[int, testErr]) Effect[any, testErr] {
				wake = done
				return Succeed[any, testErr](nil)
			}), func() Effect[any, testErr] {
				interrupted++
				return Die[any, testErr]("cleanup")
			})
		}
		return Succeed[int, testErr](item)
	})
	fiber := scheduler.Fork(effect)
	scheduler.Run()
	if !reflect.DeepEqual(started, []int{0, 1}) || fail == nil || wake == nil {
		t.Fatalf("started %v, fail callback set=%t, second callback set=%t", started, fail != nil, wake != nil)
	}

	fail(Fail[int, testErr](testErr{"stop"}))
	scheduler.Run()
	cause := causeOf(t, mustExit(t, fiber))
	if got := cause.String(); got != "typed failure: stop; defect: cleanup" {
		t.Fatalf("failure cause %q, want the initiating failure and cleanup defect", got)
	}
	if interrupted != 1 {
		t.Fatalf("started sibling was interrupted %d times, want once", interrupted)
	}
	if !reflect.DeepEqual(started, []int{0, 1}) {
		t.Fatalf("started unstarted effect after failure: %v", started)
	}
}

func TestInterruptingForEachDoesNotWakeAParentFinalizerParkedOnDeferred(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	started := []int{}
	completed := make(map[int]bool)
	interrupted := make(map[int]int)
	wake := make(map[int]Done[int, testErr])
	gate := NewDeferred[any, testErr]()
	finalizerStarted := false
	finalizerCompleted := false
	parentEffect := OnExit(ForEach(Bounded(2), []int{0, 1, 2, 3}, func(item, _ int) Effect[int, testErr] {
		return OnInterrupt(Callback(func(done Done[int, testErr]) Effect[any, testErr] {
			started = append(started, item)
			wake[item] = done
			return Succeed[any, testErr](nil)
		}), func() Effect[any, testErr] {
			interrupted[item]++
			return Succeed[any, testErr](nil)
		})
	}), func(Exit[[]int, testErr]) Effect[any, testErr] {
		finalizerStarted = true
		return FlatMap(gate.Await(), func(any) Effect[any, testErr] {
			finalizerCompleted = true
			return Succeed[any, testErr](nil)
		})
	})
	parent := scheduler.Fork(parentEffect)
	scheduler.Run()
	if !reflect.DeepEqual(started, []int{0, 1}) {
		t.Fatalf("started %v before interruption, want the bounded prefix [0 1]", started)
	}

	interruptor := scheduler.Fork(parent.Interrupt())
	scheduler.Run()
	if !finalizerStarted {
		t.Fatal("parent finalizer did not start after interruption")
	}

	// A host response belongs to the child that registered it. It must not wake
	// the parent's unrelated Deferred wait or cause ForEach to start more items.
	for item := 0; item < len(wake); item++ {
		if resume := wake[item]; resume != nil && !completed[item] {
			completed[item] = true
			resume(Succeed[int, testErr](item))
			scheduler.Run()
		}
	}

	if finalizerCompleted {
		t.Error("a child completion woke the parent's Deferred finalizer before the Deferred completed")
	}
	if !reflect.DeepEqual(started, []int{0, 1}) {
		t.Errorf("started %v after the parent was interrupted, want no new effects", started)
	}
	for _, item := range []int{0, 1} {
		if interrupted[item] != 1 {
			t.Errorf("started child %d was interrupted %d times, want once", item, interrupted[item])
		}
	}
	if _, finished := interruptor.Exit(); finished {
		t.Error("parent interrupt was acknowledged before its finalizer completed")
	}

	scheduler.Fork(gate.Done(Succeeded[any, testErr](nil)))
	scheduler.Run()
	if !finalizerCompleted {
		t.Error("parent finalizer did not finish after the Deferred completed")
	}
	if exit, finished := parent.Exit(); !finished || !causeOf(t, exit).IsInterrupted() {
		t.Errorf("parent exit %v (finished=%t), want its original interruption", exit, finished)
	}
	if _, finished := interruptor.Exit(); !finished {
		t.Error("parent interrupt did not finish after finalizer cleanup")
	}
}

func TestAllResultsCollectsSuccessFailureDefectAndInterruption(t *testing.T) {
	effects := []Effect[int, testErr]{
		Succeed[int, testErr](7),
		Fail[int, testErr](testErr{"typed"}),
		Die[int, testErr]("defect"),
		Interrupt[int, testErr](),
	}
	exits := value(t, Run(AllResults(Unbounded(), effects), nil, NewDefaults()))
	if len(exits) != 4 {
		t.Fatalf("collected %d outcomes, want 4", len(exits))
	}
	if got, ok := exits[0].Value(); !ok || got != 7 {
		t.Fatalf("first outcome %#v, want success 7", exits[0])
	}
	if got := causeOf(t, exits[1]); !got.IsFailure() || got.IsDefect() || got.IsInterrupted() {
		t.Fatalf("second outcome cause %v, want only typed failure", got)
	}
	if got := causeOf(t, exits[2]); !got.IsDefect() || got.IsFailure() || got.IsInterrupted() {
		t.Fatalf("third outcome cause %v, want only defect", got)
	}
	if got := causeOf(t, exits[3]); !got.IsInterrupted() || got.IsFailure() || got.IsDefect() {
		t.Fatalf("fourth outcome cause %v, want only interruption", got)
	}
}

func TestWithConcurrencyMakesInheritUseTheScopedLimit(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	started := []int{}
	done := map[int]Done[int, testErr]{}
	effect := WithConcurrency(Bounded(2), ForEach(Inherit(), []int{0, 1, 2}, func(item, _ int) Effect[int, testErr] {
		return Callback(func(resume Done[int, testErr]) Effect[any, testErr] {
			started = append(started, item)
			done[item] = resume
			return Succeed[any, testErr](nil)
		})
	}))
	fiber := scheduler.Fork(effect)
	scheduler.Run()
	if !reflect.DeepEqual(started, []int{0, 1}) {
		t.Fatalf("Inherit started %v, want the scoped limit of two", started)
	}
	done[0](Succeed[int, testErr](0))
	scheduler.Run()
	done[1](Succeed[int, testErr](1))
	scheduler.Run()
	done[2](Succeed[int, testErr](2))
	scheduler.Run()
	if got := value(t, mustExit(t, fiber)); !reflect.DeepEqual(got, []int{0, 1, 2}) {
		t.Fatalf("Inherit result %v, want input order", got)
	}
}

func TestWithConcurrencyRestoresTheOuterDefault(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	started := []int{}
	done := map[int]Done[int, testErr]{}
	inside := WithConcurrency(Bounded(2), pure[any](nil))
	program := FlatMap(inside, func(any) Effect[[]int, testErr] {
		return ForEach(Inherit(), []int{0, 1}, func(item, _ int) Effect[int, testErr] {
			return Callback(func(resume Done[int, testErr]) Effect[any, testErr] {
				started = append(started, item)
				done[item] = resume
				return Succeed[any, testErr](nil)
			})
		})
	})
	fiber := scheduler.Fork(program)
	scheduler.Run()
	if !reflect.DeepEqual(started, []int{0}) {
		t.Fatalf("outer Inherit started %v after the scoped limit ended, want sequential [0]", started)
	}
	done[0](Succeed[int, testErr](0))
	scheduler.Run()
	if !reflect.DeepEqual(started, []int{0, 1}) {
		t.Fatalf("outer sequential iteration started %v, want [0 1]", started)
	}
	done[1](Succeed[int, testErr](1))
	scheduler.Run()
	if got := value(t, mustExit(t, fiber)); !reflect.DeepEqual(got, []int{0, 1}) {
		t.Fatalf("outer iteration returned %v, want input order", got)
	}
}

func TestForkedForEachInheritsItsParentConcurrencyDefault(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	started := []int{}
	done := map[int]Done[int, testErr]{}
	program := WithConcurrency(Bounded(2), ForEach(Inherit(), []int{0}, func(int, int) Effect[[]int, testErr] {
		return ForEach(Inherit(), []int{10, 20}, func(value, _ int) Effect[int, testErr] {
			return Callback(func(resume Done[int, testErr]) Effect[any, testErr] {
				started = append(started, value)
				done[value] = resume
				return Succeed[any, testErr](nil)
			})
		})
	}))
	fiber := scheduler.Fork(program)
	scheduler.Run()
	if !reflect.DeepEqual(started, []int{10, 20}) {
		t.Fatalf("child Inherit started %v, want its parent's limit of two", started)
	}
	done[20](Succeed[int, testErr](20))
	scheduler.Run()
	done[10](Succeed[int, testErr](10))
	scheduler.Run()
	if got := value(t, mustExit(t, fiber)); !reflect.DeepEqual(got, [][]int{{10, 20}}) {
		t.Fatalf("nested forEach returned %v, want input order", got)
	}
}

func TestNestedWithConcurrencyInheritKeepsTheOuterLimit(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	started := []int{}
	active, peak := 0, 0
	done := make(map[int]Done[int, testErr])
	items := []int{0, 1, 2, 3}
	program := WithConcurrency(Bounded(4), WithConcurrency(Inherit(), ForEach(Inherit(), items, func(item, _ int) Effect[int, testErr] {
		return FlatMap(Callback(func(resume Done[int, testErr]) Effect[any, testErr] {
			started = append(started, item)
			active++
			if active > peak {
				peak = active
			}
			done[item] = resume
			return Succeed[any, testErr](nil)
		}), func(value int) Effect[int, testErr] {
			active--
			return Succeed[int, testErr](value)
		})
	})))
	fiber := scheduler.Fork(program)
	scheduler.Run()
	if peak != 4 || len(started) != 4 {
		t.Errorf("nested Inherit reached peak %d with started items %v, want peak 4", peak, started)
	}
	for _, item := range items {
		if resume := done[item]; resume != nil {
			resume(Succeed[int, testErr](item))
			scheduler.Run()
		}
	}
	if got := value(t, mustExit(t, fiber)); !reflect.DeepEqual(got, items) {
		t.Fatalf("nested Inherit returned %v, want %v", got, items)
	}
}

func TestZipWithUsesConcurrencyAndCombinesTheTwoValues(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	started := []string{}
	var left, right Done[int, testErr]
	leftEffect := Callback(func(done Done[int, testErr]) Effect[any, testErr] {
		started = append(started, "left")
		left = done
		return Succeed[any, testErr](nil)
	})
	rightEffect := Callback(func(done Done[int, testErr]) Effect[any, testErr] {
		started = append(started, "right")
		right = done
		return Succeed[any, testErr](nil)
	})
	fiber := scheduler.Fork(ZipWith(Bounded(2), leftEffect, rightEffect, func(a, b int) int { return a + b }))
	scheduler.Run()
	if !reflect.DeepEqual(started, []string{"left", "right"}) {
		t.Fatalf("zipWith started %v before either finished, want both", started)
	}
	right(Succeed[int, testErr](9))
	scheduler.Run()
	left(Succeed[int, testErr](33))
	scheduler.Run()
	if got := value(t, mustExit(t, fiber)); got != 42 {
		t.Fatalf("zipWith returned %v, want 42", got)
	}
}

func TestRaceStartupInterruptsAQueuedLoserBeforeItsBodyRuns(t *testing.T) {
	started := false
	effect := Race(Unbounded(),
		Succeed[int, testErr](42),
		Sync(func() Result[int, testErr] {
			started = true
			return Ok[int, testErr](0)
		}),
	)
	exit := Run(effect, nil, NewDefaults())
	if got := value(t, exit); got != 42 {
		t.Fatalf("race returned %v, want the first success 42", got)
	}
	if started {
		t.Fatal("race winner left its queued loser running")
	}
}

func TestRaceAllWaitsForSuccessAndCombinesEveryFailure(t *testing.T) {
	exit := Run(RaceAll(Unbounded(), []Effect[int, testErr]{
		Fail[int, testErr](testErr{"left"}),
		Fail[int, testErr](testErr{"right"}),
	}), nil, NewDefaults())
	cause := causeOf(t, exit)
	if got := cause.String(); got != "typed failure: left; typed failure: right" {
		t.Fatalf("raceAll cause %q, want both failures in completion order", got)
	}
}

func TestRaceFirstReturnsTheFirstFailureAndInterruptsTheOtherSide(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	var fail Done[int, testErr]
	var wake Done[int, testErr]
	interrupted := 0
	leftEffect := Callback(func(done Done[int, testErr]) Effect[any, testErr] {
		fail = done
		return Succeed[any, testErr](nil)
	})
	slowEffect := OnInterrupt(Callback(func(done Done[int, testErr]) Effect[any, testErr] {
		wake = done
		return Succeed[any, testErr](nil)
	}), func() Effect[any, testErr] {
		interrupted++
		return Succeed[any, testErr](nil)
	})
	fiber := scheduler.Fork(RaceFirst(Unbounded(), leftEffect, slowEffect))
	scheduler.Run()
	if fail == nil || wake == nil {
		t.Fatal("raceFirst did not start both effects")
	}
	fail(Fail[int, testErr](testErr{"first"}))
	scheduler.Run()
	if got, ok := causeOf(t, mustExit(t, fiber)).Typed(); !ok || got.why != "first" {
		t.Fatalf("raceFirst cause %v, want first failure", causeOf(t, mustExit(t, fiber)))
	}
	if interrupted != 1 {
		t.Fatalf("loser finalizer ran %d times, want once", interrupted)
	}
}

func TestInterruptedFiberAwaiterDetachesBeforeTheTargetCompletes(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	var completeTarget Done[int, testErr]
	target := scheduler.Fork(Callback(func(done Done[int, testErr]) Effect[any, testErr] {
		completeTarget = done
		return Succeed[any, testErr](nil)
	}))
	continued := false
	awaiter := scheduler.Fork(FlatMap(target.Await(), func(Exit[int, testErr]) Effect[bool, testErr] {
		continued = true
		return pure(true)
	}))
	scheduler.Run()
	awaiter.InterruptUnsafe()
	scheduler.Run()
	completeTarget(Succeed[int, testErr](17))
	scheduler.Run()
	if continued {
		t.Fatal("a cancelled awaiter ran its continuation when the target completed")
	}
	if got := value(t, mustExit(t, target)); got != 17 {
		t.Fatalf("target returned %v, want its host result", got)
	}
	if !causeOf(t, mustExit(t, awaiter)).IsInterrupted() {
		t.Fatal("cancelled awaiter did not retain its interruption")
	}
}

func TestOrDieMovesTypedFailureToDefectAndLeavesOtherChannels(t *testing.T) {
	exit := Run(OrDie(Fail[int, testErr](testErr{"fatal"})), nil, NewDefaults())
	cause := causeOf(t, exit)
	if failure, ok := cause.Typed(); ok || failure != nil {
		t.Fatalf("orDie left a typed failure: %v", cause)
	}
	if defect, ok := cause.Defect(); !ok || defect.(testErr).why != "fatal" {
		t.Fatalf("orDie defect %v (present=%t), want typed error fatal", defect, ok)
	}
}

func TestOrDieConvertsEveryTypedReasonAndKeepsOtherChannels(t *testing.T) {
	combined := CombineCause(
		FailCause[testErr](testErr{"first"}),
		CombineCause(FailCause[testErr](testErr{"second"}), InterruptCause[testErr](9)),
	)
	cell := NewDeferred[int, testErr]()
	effect := FlatMap(cell.FailCause(combined), func(bool) Effect[int, testErr] { return cell.Await() })
	result := causeOf(t, Run(OrDie(effect), nil, NewDefaults()))
	reasons := result.Reasons()
	if len(reasons) != 3 || !reasons[0].IsDefect() || !reasons[1].IsDefect() || !reasons[2].IsInterrupted() {
		t.Fatalf("orDie reasons %v, want two defects and the original interruption", reasons)
	}
	first, _ := reasons[0].Defect()
	second, _ := reasons[1].Defect()
	by, _ := reasons[2].InterruptedBy()
	if first.(testErr).why != "first" || second.(testErr).why != "second" || by != 9 {
		t.Fatalf("orDie changed payloads: %v", reasons)
	}
}
