package runtime

import "testing"

// An operation that calls Done before it returns has already finished, so the
// fiber must not park. If it parked, the operation's result would be lost and the
// fiber would wait for a Done that had already been given.
func TestAHostOperationThatFinishesWithoutParkingDoesNotPark(t *testing.T) {
	var woken bool
	exit := Run(Callback(func(done Done[int, testErr]) Effect[any, testErr] {
		done(Succeed[int, testErr](7))
		woken = true

		return Effect[any, testErr]{}
	}), nil, NewDefaults())
	if !woken {
		t.Fatal("the operation never called Done")
	}
	if got := value(t, exit); got != 7 {
		t.Errorf("want 7, got %d", got)
	}
}

// A Done called twice is a host operation that reported twice. The fiber has
// moved on after the first, and the second result would reopen it, so the second
// call must be dropped.
func TestASecondDoneFromTheSameOperationIsDropped(t *testing.T) {
	var done Done[int, testErr]
	scheduler := NewScheduler(nil, NewDefaults())
	f := scheduler.Fork(FlatMap(Callback(func(d Done[int, testErr]) Effect[any, testErr] {
		done = d
		return Effect[any, testErr]{}
	}),
		func(n int) Effect[int, testErr] { return pure(n * 2) }))
	scheduler.Run()

	if _, finished := f.Exit(); finished {
		t.Fatal("the fiber finished although the host operation had not called Done")
	}
	done(Succeed[int, testErr](21))
	scheduler.Run()
	if got := value(t, mustExit(t, f)); got != 42 {
		t.Fatalf("want 42, got %d", got)
	}

	done(Succeed[int, testErr](1000))
	scheduler.Run()
	if got := value(t, mustExit(t, f)); got != 42 {
		t.Errorf("the second Done changed a finished fiber's result to %d", got)
	}
}
