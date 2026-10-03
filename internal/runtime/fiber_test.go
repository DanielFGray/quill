package runtime

import "testing"

// Nothing in an Effect runs before the scheduler runs, and a ready fiber runs all
// the way to its result.
func TestASchedulerRunsAReadyFiberToCompletion(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	f := scheduler.Fork(FlatMap(pure(1), func(n int) Effect[int, testErr] { return pure(n + 1) }))

	if _, finished := f.Exit(); finished {
		t.Fatal("Fork ran the fiber; an Effect runs when the scheduler runs, not before")
	}
	scheduler.Run()

	exit, finished := f.Exit()
	if !finished {
		t.Fatal("the scheduler left a ready fiber unfinished")
	}
	if got := value(t, exit); got != 2 {
		t.Errorf("want 2, got %d", got)
	}
}

// The scheduler is single-threaded and deterministic, so the order fibers finish
// in is the order they were forked in. A test can assert that without waiting.
func TestASchedulerRunsFibersInTheOrderTheyWereForked(t *testing.T) {
	var log eventLog
	note := func(name string) Effect[any, testErr] {
		return Sync(func() Result[any, testErr] { log.note(name); return Ok[any, testErr](nil) })
	}

	scheduler := NewScheduler(nil, NewDefaults())
	first := scheduler.Fork(note("first"))
	second := scheduler.Fork(note("second"))
	third := scheduler.Fork(note("third"))
	scheduler.Run()

	if got := log.order(); got != "first,second,third" {
		t.Errorf("want first,second,third, got %s", got)
	}
	for _, f := range []*Fiber[any, testErr]{first, second, third} {
		if _, finished := f.Exit(); !finished {
			t.Error("a fiber was left unfinished by the scheduler")
		}
	}
}

// A fiber parked on a host operation does not hold up the others: a parked fiber
// is not progress, and the queue moves on.
func TestAParkedFiberDoesNotHoldUpTheOthers(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	parked := scheduler.Fork(Callback(func(Done[int, testErr]) Effect[any, testErr] {
		return Effect[any, testErr]{}
	}))
	ready := scheduler.Fork(pure(7))

	scheduler.Run()

	if _, finished := parked.Exit(); finished {
		t.Error("a fiber whose host operation never called Done reported an exit")
	}
	if got := value(t, mustExit(t, ready)); got != 7 {
		t.Errorf("want 7, got %v", got)
	}
}

// An interruption is a cause, not a typed failure, and it names the fiber it
// stopped.
func TestInterruptionIsACauseAndNotAFailure(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	f := scheduler.Fork(Interrupt[any, testErr]())
	scheduler.Run()

	c := causeOf[any, testErr](t, mustExit[any, testErr](t, f))
	if !c.IsInterrupted() {
		t.Fatalf("want an interruption, got %v", c)
	}
	if c.IsFailure() {
		t.Error("an interruption reported itself as a typed failure")
	}
	if c.IsDefect() {
		t.Error("an interruption reported itself as a defect")
	}
	by, ok := c.InterruptedBy()
	if !ok || by != f.ID() {
		t.Errorf("want the interruption to name fiber %d, got %d (named=%v)", f.ID(), by, ok)
	}
}

// Cancelling a fiber that has already finished changes nothing. The operation it
// was waiting on, if it had one, cannot be used to reopen it either.
func TestCancellingAFinishedFiberChangesNothing(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	f := scheduler.Fork(pure("done"))
	scheduler.Run()
	before := mustExit(t, f)

	f.InterruptUnsafe()
	scheduler.Run()

	after := mustExit(t, f)
	if !after.IsSuccess() || value(t, after) != "done" {
		t.Errorf("the cancel changed a finished fiber's exit to %v", after)
	}
	if _, ok := before.Cause(); ok {
		t.Error("the exit before the cancel was already a failure")
	}
}

// Fibers on one scheduler have distinct ids, so an interruption says which fiber
// it stopped.
func TestFibersOnOneSchedulerHaveDistinctIDs(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	first := scheduler.Fork(pure(1))
	second := scheduler.Fork(pure(2))
	if first.ID() == second.ID() {
		t.Errorf("two fibers share the id %d", first.ID())
	}
}

// Run reports a computation that parks and is never woken as a defect rather than
// waiting for something this runtime will not wait for.
func TestRunReportsAComputationThatNeverFinishesAsADefect(t *testing.T) {
	c := causeOf[any, testErr](t, Run(Callback(func(Done[any, testErr]) Effect[any, testErr] {
		return Effect[any, testErr]{}
	}), nil, NewDefaults()))
	if !c.IsDefect() {
		t.Fatalf("want a defect for a computation that never finishes, got %v", c)
	}
}
