package runtime

import "testing"

// Two provided values of the same type must resolve to the innermost one, because
// a row is a stack and the inner declaration shadows the outer. Reading the row by
// type, with no key, still has to get this right or provide is useless.
func TestTheInnermostProvideShadowsAnOuterOneOfTheSameType(t *testing.T) {
	read := FlatMap(Service[clock](), func(c clock) Effect[int, any] { return untyped(c.Now()) })
	effect := Provide(Provide(read, clock{hour: 2}), clock{hour: 1})
	if got := value(t, Run(effect, clock{hour: 9})); got != 2 {
		t.Errorf("want the innermost provided clock's 2, got %v", got)
	}
}

// A provided value must not outlive the scope that pushed it. The row is a stack,
// so a leak is a value still visible after the scope that provided it is gone, and
// a test sees it by reading the row from outside the scope.
//
// A provided scope that ends in a defect or an interruption cannot be read from
// outside, because nothing in the typed API continues past either. The pop on
// those two paths is the same release the bracket tests count, and this test does
// not pretend to prove it twice.
func TestAProvidedValueDoesNotOutliveItsScope(t *testing.T) {
	// The provided clock is 7 and the host's is 9. A read inside the scope finds
	// the provided one; a read after it finds the host's.
	read := func() Effect[int, any] {
		return FlatMap(Service[clock](), func(c clock) Effect[int, any] { return untyped(c.Now()) })
	}

	for _, ending := range []string{"success", "typed failure"} {
		t.Run(ending, func(t *testing.T) {
			provided := Provide(
				FlatMap(read(), func(int) Effect[int, any] { return endingEffectUntyped[int](ending) }),
				clock{hour: 7},
			)
			if ending == "success" {
				exit := Run(FlatMap(provided, func(int) Effect[int, any] { return read() }), clock{hour: 9})
				if got := value(t, exit); got != 9 {
					t.Errorf("want the host's clock 9 after the provided scope, got %v", got)
				}
				return
			}

			// A typed failure is catchable, so a read after the scope still runs and
			// the row it finds is the host's.
			recovered := Catch(provided, func(any) Effect[int, any] { return read() })
			if got := value(t, Run(recovered, clock{hour: 9})); got != 9 {
				t.Errorf("want the host's clock 9 after a provided scope that failed, got %v", got)
			}
		})
	}
}

func endingEffectUntyped[A any](ending string) Effect[A, any] {
	switch ending {
	case "success":
		var zero A
		return Succeed[A, any](zero)
	case "typed failure":
		return Fail[A, any](testErr{"failed"})
	case "defect":
		return Die[A, any]("a bug")
	}
	return Interrupt[A, any]()
}

// A scope released twice runs somebody's cleanup twice, so the count is the
// assertion for a bracket whose release itself parks and is then woken. That is
// the shape in which a double release is easiest to introduce.
func TestAReleaseThatParksAndIsWokenRunsOnce(t *testing.T) {
	released := 0
	var wake Done[any, testErr]
	scheduler := NewScheduler(nil)
	f := scheduler.Fork(AcquireUseRelease(pure("resource"),
		func(string) Effect[any, testErr] { return pure[any]("used") },
		func(string, Exit[any, any]) Effect[any, testErr] {
			return FlatMap(Callback(func(done Done[any, testErr]) Effect[any, testErr] {
				wake = done
				return Effect[any, testErr]{}
			}),
				func(any) Effect[any, testErr] {
					released++
					return pure[any](nil)
				})
		},
	))
	scheduler.Run()
	if released != 0 {
		t.Fatalf("the release ran before the use finished: %d times", released)
	}
	if wake == nil {
		t.Fatal("the release never parked on its host operation")
	}

	wake(Succeed[any, testErr](nil))
	scheduler.Run()
	if released != 1 {
		t.Errorf("want the release to run once, it ran %d times", released)
	}

	// A second Done from the same operation must not run the release again.
	wake(Succeed[any, testErr](nil))
	scheduler.Run()
	if released != 1 {
		t.Errorf("the second Done ran the release again: %d times", released)
	}
	if got := value(t, mustExit(t, f)); got != "used" {
		t.Errorf("want the use's value, got %v", got)
	}
}
