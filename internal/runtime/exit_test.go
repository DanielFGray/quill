package runtime

import (
	"runtime"
	"strings"
	"testing"
)

func TestNoGoroutineSurvivesARun(t *testing.T) {
	before := runtime.NumGoroutine()
	for i := 0; i < 200; i++ {
		Run(Callback(func(Done[int, testErr]) Effect[any, testErr] {
			return Effect[any, testErr]{}
		}), nil, NewDefaults())
	}
	after := runtime.NumGoroutine()
	if after > before+1 {
		t.Errorf("goroutines went from %d to %d across 200 runs", before, after)
	}
}

// A computation that is interrupted from the outside while a scope is open, and
// then has its operation finish, must end on the interruption. The cancel is
// final: a late result from the work the fiber was waiting on must not reopen it
// and report success.
func TestALateResultAfterACancelCannotReportSuccess(t *testing.T) {
	var wake Done[int, testErr]
	scheduler := NewScheduler(nil, NewDefaults())
	f := scheduler.Fork(AcquireUseRelease(pure("resource"),
		func(string) Effect[int, testErr] {
			return FlatMap(Callback(func(done Done[int, testErr]) Effect[any, testErr] {
				wake = done
				return Effect[any, testErr]{}
			}),
				func(n int) Effect[int, testErr] { return pure(n) })
		},
		func(string, Exit[any, any]) Effect[any, testErr] { return pure[any](nil) },
	))
	scheduler.Run()
	f.InterruptUnsafe()
	scheduler.Run()

	exit, finished := f.Exit()
	if !finished {
		t.Fatal("the fiber did not finish after the cancel")
	}
	if exit.IsSuccess() {
		t.Fatalf("a cancelled fiber reported success: %v", value(t, exit))
	}
	c := causeOf(t, exit)
	if !c.IsInterrupted() {
		t.Errorf("want an interruption, got %v", c)
	}

	wake(Succeed[int, testErr](99))
	scheduler.Run()
	after := mustExit(t, f)
	if after.IsSuccess() {
		t.Errorf("the late result reopened a cancelled fiber: %v", value(t, after))
	}
}

// The fiber's own interrupt effect and an outside cancel must agree about the id
// the cause names: an interruption names the fiber it stopped, and a caller has to
// be able to tell which fiber was cancelled.
func TestAnInterruptionNamesTheFiberItStopped(t *testing.T) {
	scheduler := NewScheduler(nil, NewDefaults())
	first := scheduler.Fork(Interrupt[any, testErr]())
	second := scheduler.Fork(Interrupt[any, testErr]())
	scheduler.Run()

	for _, f := range []*Fiber[any, testErr]{first, second} {
		c := causeOf(t, mustExit(t, f))
		by, ok := c.InterruptedBy()
		if !ok {
			t.Fatalf("want an interruption naming a fiber, got %v", c)
		}
		if by != f.ID() {
			t.Errorf("the interruption names fiber %d, want %d", by, f.ID())
		}
	}
}

// Two nested scopes where the inner one parks, and the fiber is cancelled while it
// is parked: both releases must run, inner first, and the exit is the interruption.
func TestBothReleasesRunWhenCancelledWhileTheInnerScopeIsParked(t *testing.T) {
	var log eventLog
	var wake Done[any, testErr]

	inner := AcquireUseRelease(pure("inner"),
		func(string) Effect[any, testErr] {
			return Callback(func(done Done[any, testErr]) Effect[any, testErr] {
				wake = done
				return Effect[any, testErr]{}
			})
		},
		func(string, Exit[any, any]) Effect[any, testErr] { log.note("inner"); return pure[any](nil) },
	)
	scheduler := NewScheduler(nil, NewDefaults())
	f := scheduler.Fork(AcquireUseRelease(pure("outer"),
		func(string) Effect[any, testErr] { return inner },
		func(string, Exit[any, any]) Effect[any, testErr] { log.note("outer"); return pure[any](nil) },
	))
	scheduler.Run()
	if wake == nil {
		t.Fatal("the inner scope never parked")
	}
	if got := log.count("inner"); got != 0 {
		t.Errorf("the inner release ran before the cancel: %d times", got)
	}

	f.InterruptUnsafe()
	scheduler.Run()

	if got := log.order(); got != "inner,outer" {
		t.Errorf("want the inner release then the outer release, got %s", got)
	}
	if c := causeOf(t, mustExit(t, f)); !c.IsInterrupted() {
		t.Errorf("want an interruption, got %v", c)
	}
}

func TestTheCauseStringNamesTheChannel(t *testing.T) {
	cases := []struct {
		name  string
		cause Cause[testErr]
		want  string
	}{
		{"typed failure", FailCause[testErr](testErr{"nope"}), "typed failure: nope"},
		{"defect", DieCause[testErr]("a bug"), "defect: a bug"},
		{"interruption", InterruptCause[testErr](7), "interrupted: fiber 7"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := c.cause.String(); got != c.want {
				t.Errorf("want %q, got %q", c.want, got)
			}
		})
	}
}

// A cause that no constructor built is not a cause, and every channel check says
// so rather than guessing one.
func TestACauseThatNoConstructorBuiltIsNotInAnyChannel(t *testing.T) {
	var c Cause[testErr]
	if c.IsFailure() || c.IsDefect() || c.IsInterrupted() {
		t.Errorf("a zero cause reports a channel: %v", c)
	}
	if _, ok := c.Typed(); ok {
		t.Error("a zero cause carries a typed value")
	}
	if _, ok := c.Defect(); ok {
		t.Error("a zero cause carries a defect")
	}
	if _, ok := c.InterruptedBy(); ok {
		t.Error("a zero cause names a fiber")
	}
	if got := c.String(); !strings.Contains(got, "no cause") {
		t.Errorf("want a zero cause to read as no cause, got %q", got)
	}
}

// An Exit of a failure has no value, and a test that wants one must be told so
// rather than handed a zero value that looks like a result.
func TestAFailedExitHasNoValueToRead(t *testing.T) {
	exit := Failed[int, testErr](FailCause[testErr](testErr{"nope"}))
	if exit.IsSuccess() {
		t.Error("a failed exit reports success")
	}
	if v, ok := exit.Value(); ok {
		t.Errorf("a failed exit handed out the value %d", v)
	}
	if c, ok := exit.Cause(); !ok || !c.IsFailure() {
		t.Errorf("want the typed failure, got %v (ok=%v)", c, ok)
	}
}

// An effect built once and run twice is a description, so it must behave the same
// both times. A runtime that carried state in the description would not.
func TestAnEffectIsADescriptionAndCanBeRunTwice(t *testing.T) {
	released := 0
	effect := AcquireUseRelease(pure("resource"),
		func(string) Effect[int, testErr] { return pure(7) },
		func(string, Exit[any, any]) Effect[any, testErr] { released++; return pure[any](nil) },
	)
	for run := 1; run <= 2; run++ {
		if got := value(t, Run(effect, nil, NewDefaults())); got != 7 {
			t.Errorf("run %d: want 7, got %d", run, got)
		}
	}
	if released != 2 {
		t.Errorf("want the release to run once per run, it ran %d times", released)
	}
}
