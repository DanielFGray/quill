package runtime

import (
	"errors"
	"testing"
)

type secondDefaultService struct{ value int }

func TestServicesFromOneDefaultLayerShareOneBuild(t *testing.T) {
	type layerRecord struct {
		clock clock
		other secondDefaultService
	}
	defaults := NewDefaults()
	builds := 0
	layer := NewDefaultLayer(Sync(func() Result[layerRecord, any] {
		builds++
		return Ok[layerRecord, any](layerRecord{clock: clock{hour: 4}, other: secondDefaultService{value: 9}})
	}))
	SetDefaultFrom(defaults, layer, func(v any) (clock, error) { return v.(layerRecord).clock, nil })
	SetDefaultFrom(defaults, layer, func(v any) (secondDefaultService, error) { return v.(layerRecord).other, nil })
	program := FlatMap(Service[clock](), func(c clock) Effect[int, any] {
		return FlatMap(Service[secondDefaultService](), func(other secondDefaultService) Effect[int, any] {
			return untyped(c.Now() + other.value)
		})
	})
	scheduler := NewScheduler(nil, defaults)
	fiber := scheduler.Fork(program)
	scheduler.Run()
	if got := value(t, mustExit(t, fiber)); got != 13 {
		t.Fatalf("got %d, want 13", got)
	}
	if builds != 1 {
		t.Fatalf("one layer build supplied both services but ran %d times", builds)
	}
}

func TestDefaultPickerErrorsBecomeDefects(t *testing.T) {
	defaults := NewDefaults()
	layer := NewDefaultLayer(Succeed[any, any](map[string]any{"other": "value"}))
	SetDefaultFrom(defaults, layer, func(value any) (clock, error) {
		record := value.(map[string]any)
		if _, found := record["clock"]; !found {
			return clock{}, errors.New("default record has no clock service")
		}
		return record["clock"].(clock), nil
	})

	cause := causeOf(t, Run(Service[clock](), nil, defaults))
	defect, ok := cause.Defect()
	if !ok {
		t.Fatalf("default picker error is not a defect: %v", cause)
	}
	problem, ok := defect.(error)
	if !ok || problem.Error() != "default record has no clock service" {
		t.Fatalf("default picker defect = %v, want the missing service shape", defect)
	}
}

// Two provided values of the same type must resolve to the innermost one, because
// a row is a stack and the inner declaration shadows the outer. Reading the row by
// type, with no key, still has to get this right or provide is useless.
func TestTheInnermostProvideShadowsAnOuterOneOfTheSameType(t *testing.T) {
	read := FlatMap(Service[clock](), func(c clock) Effect[int, any] { return untyped(c.Now()) })
	effect := Provide(Provide(read, clock{hour: 2}), clock{hour: 1})
	if got := value(t, Run(effect, clock{hour: 9}, NewDefaults())); got != 2 {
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
				exit := Run(FlatMap(provided, func(int) Effect[int, any] { return read() }), clock{hour: 9}, NewDefaults())
				if got := value(t, exit); got != 9 {
					t.Errorf("want the host's clock 9 after the provided scope, got %v", got)
				}
				return
			}

			// A typed failure is catchable, so a read after the scope still runs and
			// the row it finds is the host's.
			recovered := Catch(provided, func(any) Effect[int, any] { return read() })
			if got := value(t, Run(recovered, clock{hour: 9}, NewDefaults())); got != 9 {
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
	scheduler := NewScheduler(nil, NewDefaults())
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

func TestADefaultIsBuiltOnceOnLookupMiss(t *testing.T) {
	builds := 0
	defaults := NewDefaults()
	SetDefault(defaults, Sync(func() Result[clock, any] {
		builds++
		return Ok[clock, any](clock{hour: 4})
	}))
	read := FlatMap(Service[clock](), func(c clock) Effect[int, any] {
		return FlatMap(Service[clock](), func(again clock) Effect[int, any] { return untyped(again.Now() + c.Now()) })
	})
	scheduler := NewScheduler(nil, defaults)
	fiber := scheduler.Fork(read)
	scheduler.Run()
	if got := value(t, mustExit(t, fiber)); got != 8 {
		t.Errorf("want 8 from the default clock twice, got %v", got)
	}
	if builds != 1 {
		t.Errorf("want one default build, got %d", builds)
	}
}

func TestConcurrentDefaultReadersShareOneBuild(t *testing.T) {
	builds := 0
	var wake Done[clock, any]
	defaults := NewDefaults()
	SetDefault(defaults, Callback(func(done Done[clock, any]) Effect[any, any] {
		builds++
		wake = done
		return Effect[any, any]{}
	}))
	read := FlatMap(Service[clock](), func(c clock) Effect[int, any] { return untyped(c.Now()) })
	scheduler := NewScheduler(nil, NewDefaults())
	scheduler.defaults = defaults
	parent := scheduler.Fork(FlatMap(ForkChild(read), func(a *Fiber[int, any]) Effect[int, any] {
		return FlatMap(ForkChild(read), func(b *Fiber[int, any]) Effect[int, any] {
			return FlatMap(a.Join(), func(x int) Effect[int, any] {
				return FlatMap(b.Join(), func(y int) Effect[int, any] { return untyped(x + y) })
			})
		})
	}))
	scheduler.Run()
	if builds != 1 {
		t.Fatalf("want the first reader to start one build, got %d", builds)
	}
	if wake == nil {
		t.Fatal("the default build never parked")
	}
	wake(Succeed[clock, any](clock{hour: 4}))
	scheduler.Run()
	if got := value(t, mustExit(t, parent)); got != 8 {
		t.Errorf("want both readers to see 4, sum 8, got %v", got)
	}
	if builds != 1 {
		t.Errorf("want one shared build, got %d", builds)
	}
}

func TestInterruptedFirstReaderDoesNotInterruptTheDefaultBuild(t *testing.T) {
	defaults := NewDefaults()
	builds := 0
	var wakeBuild Done[clock, any]
	SetDefault(defaults, Callback(func(done Done[clock, any]) Effect[any, any] {
		builds++
		wakeBuild = done
		return Effect[any, any]{}
	}))
	var wakeGate Done[any, any]
	read := Service[clock]()
	var first *Fiber[clock, any]
	main := FlatMap(ForkChild(read), func(reader *Fiber[clock, any]) Effect[int, any] {
		first = reader
		return FlatMap(Callback(func(done Done[any, any]) Effect[any, any] {
			wakeGate = done
			return Effect[any, any]{}
		}), func(any) Effect[int, any] {
			return FlatMap(reader.Interrupt(), func(any) Effect[int, any] {
				return FlatMap(ForkChild(read), func(next *Fiber[clock, any]) Effect[int, any] {
					return Map(next.Join(), func(value clock) int { return value.Now() })
				})
			})
		})
	})
	scheduler := NewScheduler(nil, defaults)
	parent := scheduler.ForkMain(main)
	scheduler.Run()
	if builds != 1 || wakeGate == nil || wakeBuild == nil {
		t.Fatalf("first reader did not start and park on one build: builds=%d gate=%t build=%t", builds, wakeGate != nil, wakeBuild != nil)
	}
	wakeGate(Succeed[any, any](nil))
	scheduler.Run()
	if first == nil {
		t.Fatal("the first reader was not started")
	}
	firstExit, finished := first.Exit()
	if !finished {
		t.Fatal("the first reader did not finish after interruption")
	}
	if cause, failed := firstExit.Cause(); !failed || !cause.IsInterrupted() {
		t.Fatalf("first reader exit = %v, want interruption", firstExit)
	}
	if builds != 1 {
		t.Fatalf("interrupting the first reader restarted the build %d times", builds)
	}
	wakeBuild(Succeed[clock, any](clock{hour: 4}))
	scheduler.Run()
	if got := value(t, mustExit(t, parent)); got != 4 {
		t.Fatalf("second reader got %d, want 4", got)
	}
	if builds != 1 {
		t.Fatalf("one run started %d default builds", builds)
	}
}

func TestAnExplicitProvideShadowsTheDefault(t *testing.T) {
	builds := 0
	defaults := NewDefaults()
	SetDefault(defaults, Sync(func() Result[clock, any] {
		builds++
		return Ok[clock, any](clock{hour: 4})
	}))
	read := FlatMap(Service[clock](), func(c clock) Effect[int, any] { return untyped(c.Now()) })
	scheduler := NewScheduler(nil, defaults)
	fiber := scheduler.Fork(Provide(read, clock{hour: 7}))
	scheduler.Run()
	if got := value(t, mustExit(t, fiber)); got != 7 {
		t.Errorf("want the provided clock, got %v", got)
	}
	if builds != 0 {
		t.Errorf("the shadowed default still built %d times", builds)
	}
}

func TestAFailingDefaultBuildFailsLaterReadersWithoutRetry(t *testing.T) {
	builds := 0
	defaults := NewDefaults()
	SetDefault(defaults, Sync(func() Result[clock, any] {
		builds++
		return Err[clock, any](testErr{"no clock"})
	}))
	read := Catch(Service[clock](), func(any) Effect[int, any] {
		return Catch(Service[clock](), func(any) Effect[int, any] { return untyped(builds) })
	})
	scheduler := NewScheduler(nil, defaults)
	fiber := scheduler.Fork(read)
	scheduler.Run()
	if got := value(t, mustExit(t, fiber)); got != 1 {
		t.Errorf("want one build visible to the second reader, got %v", got)
	}
}

func TestADefaultResourceReleasesAfterTheRootScopeBody(t *testing.T) {
	var log eventLog
	defaults := NewDefaults()
	SetDefault(defaults, FlatMap(
		AcquireRelease(Succeed[string, any]("res"), func(string, Exit[any, any]) Effect[any, any] {
			log.note("release")
			return Succeed[any, any](nil)
		}),
		func(string) Effect[clock, any] { return Succeed[clock, any](clock{hour: 1}) },
	))
	program := Scoped(FlatMap(Service[clock](), func(clock) Effect[int, any] {
		log.note("body")
		return untyped(1)
	}))
	scheduler := NewScheduler(nil, defaults)
	fiber := scheduler.ForkMain(program)
	scheduler.Run()
	if got := value(t, mustExit(t, fiber)); got != 1 {
		t.Errorf("want 1, got %v", got)
	}
	if got := log.entries; len(got) != 2 || got[0] != "body" || got[1] != "release" {
		t.Errorf("order = %v, want body then release", got)
	}
}
