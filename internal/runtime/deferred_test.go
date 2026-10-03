package runtime

import "testing"

func TestDeferredWakesEveryWaiterWithTheSameCompletion(t *testing.T) {
	cell := NewDeferred[int, testErr]()
	scheduler := NewScheduler(nil, NewDefaults())
	waiters := []*Fiber[int, testErr]{scheduler.Fork(cell.Await()), scheduler.Fork(cell.Await())}
	scheduler.Run()
	if _, done := waiters[0].Exit(); done {
		t.Fatal("an empty Deferred completed an awaiter")
	}
	completion := cell.Done(Succeeded[int, testErr](42))
	if !value(t, Run(completion, nil, NewDefaults())) {
		t.Fatal("the first completion was rejected")
	}
	scheduler.Run()
	for _, waiter := range waiters {
		if got := value(t, waiterExit(t, waiter)); got != 42 {
			t.Errorf("want 42, got %d", got)
		}
	}
	if value(t, Run(cell.Done(Succeeded[int, testErr](7)), nil, NewDefaults())) {
		t.Fatal("a second completion was accepted")
	}
}

func TestInterruptedDeferredWaiterDoesNotCompleteOrPoisonCell(t *testing.T) {
	cell := NewDeferred[int, testErr]()
	scheduler := NewScheduler(nil, NewDefaults())
	interrupted := scheduler.Fork(cell.Await())
	survivor := scheduler.Fork(cell.Await())
	scheduler.Run()
	interrupted.InterruptUnsafe()
	scheduler.Run()
	if cause := causeOf(t, mustExit(t, interrupted)); !cause.IsInterrupted() {
		t.Fatalf("want interrupted waiter, got %v", cause)
	}
	if _, done := survivor.Exit(); done {
		t.Fatal("interrupting one waiter completed another")
	}
	if !value(t, Run(cell.Done(Succeeded[int, testErr](9)), nil, NewDefaults())) {
		t.Fatal("the interrupted waiter poisoned the Deferred")
	}
	scheduler.Run()
	if got := value(t, waiterExit(t, survivor)); got != 9 {
		t.Fatalf("want survivor to receive 9, got %d", got)
	}
}

func TestDeferredPropagatesFailureDefectAndInterruption(t *testing.T) {
	cases := []struct {
		name string
		exit Exit[int, testErr]
		kind func(Cause[testErr]) bool
	}{
		{"failure", Failed[int, testErr](FailCause[testErr](testErr{"nope"})), func(c Cause[testErr]) bool { return c.IsFailure() }},
		{"defect", Failed[int, testErr](DieCause[testErr]("bug")), func(c Cause[testErr]) bool { return c.IsDefect() }},
		{"interruption", Failed[int, testErr](InterruptCause[testErr](3)), func(c Cause[testErr]) bool { return c.IsInterrupted() }},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			cell := NewDeferred[int, testErr]()
			scheduler := NewScheduler(nil, NewDefaults())
			waiter := scheduler.Fork(cell.Await())
			scheduler.Run()
			if !value(t, Run(cell.Done(test.exit), nil, NewDefaults())) {
				t.Fatal("completion was rejected")
			}
			scheduler.Run()
			cause := causeOf(t, waiterExit(t, waiter))
			if !test.kind(cause) {
				t.Fatalf("want %s, got %v", test.name, cause)
			}
		})
	}
}

func TestDeferredCompletionMethodsAndPoll(t *testing.T) {
	cell := NewDeferred[int, testErr]()
	if got := value(t, Run(cell.IsDone(), nil, NewDefaults())); got {
		t.Fatal("a new Deferred is done")
	}
	if got := value(t, Run(cell.Poll(), nil, NewDefaults())); got != nil {
		t.Fatal("an empty Deferred has a completion")
	}
	if !value(t, Run(cell.Succeed(42), nil, NewDefaults())) {
		t.Fatal("succeed did not complete the Deferred")
	}
	completed := value(t, Run(cell.Poll(), nil, NewDefaults()))
	if completed == nil || value(t, Run(*completed, nil, NewDefaults())) != 42 {
		t.Fatal("poll did not return the stored completion")
	}
	if value(t, Run(cell.Fail(testErr{"late"}), nil, NewDefaults())) {
		t.Fatal("fail replaced a completed Deferred")
	}
}

func TestDeferredFailDieAndInterruptMethods(t *testing.T) {
	tests := []struct {
		name     string
		complete func(*Deferred[int, testErr]) Effect[bool, testErr]
		check    func(Cause[testErr]) bool
	}{
		{"fail", func(d *Deferred[int, testErr]) Effect[bool, testErr] { return d.Fail(testErr{"nope"}) }, func(c Cause[testErr]) bool { e, ok := c.Typed(); return ok && e.why == "nope" }},
		{"die", func(d *Deferred[int, testErr]) Effect[bool, testErr] { return d.Die("bug") }, func(c Cause[testErr]) bool { defect, ok := c.Defect(); return ok && defect == "bug" }},
		{"interrupt", func(d *Deferred[int, testErr]) Effect[bool, testErr] { return d.Interrupt() }, func(c Cause[testErr]) bool { by, ok := c.InterruptedBy(); return ok && by == 1 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			d := NewDeferred[int, testErr]()
			if !value(t, Run(test.complete(d), nil, NewDefaults())) {
				t.Fatal("completion was rejected")
			}
			exit := Run(d.Await(), nil, NewDefaults())
			cause, failed := exit.Cause()
			if !failed || !test.check(cause) {
				t.Fatalf("completion cause did not match: %v", cause)
			}
		})
	}
}

func waiterExit[A, E any](t *testing.T, waiter *Fiber[A, E]) Exit[A, E] {
	t.Helper()
	exit, done := waiter.Exit()
	if !done {
		t.Fatal("waiter did not finish")
	}
	return exit
}
