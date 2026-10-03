package runtime

import (
	"strings"
	"testing"
)

// A release is built by calling a function, and calling it is not the same as
// running it. The release of a bracket is called on the release path alone, so
// the order of the two is what a test asserts: a release that is never reached is
// never called, and one that is reached is called and then runs.
func TestTheReleaseIsCalledOnTheReleasePathAndNotBefore(t *testing.T) {
	var log eventLog
	release := func(string, Exit[any, any]) Effect[any, testErr] {
		log.note("release called")
		return Sync(func() Result[any, testErr] { log.note("release ran"); return ok[any](nil) })
	}

	// The body fails, so the release is called and then runs.
	failed := Run(AcquireUseRelease(pure("resource"),
		func(string) Effect[any, testErr] { return Fail[any, testErr](testErr{"body failed"}) },
		release,
	), nil, NewDefaults())
	if got := log.order(); got != "release called,release ran" {
		t.Errorf("want the release to be called then to run, got %s", got)
	}
	if c := causeOf[any, testErr](t, failed); !c.IsFailure() {
		t.Errorf("want the body's typed failure, got %v", c)
	}
}

// The release of a bracket must run once on every way out, and the count is the
// assertion: running twice leaks nothing but a second release, and running zero
// times leaks the resource.
func TestScopeReleaseRunsExactlyOnceOnEveryExitPath(t *testing.T) {
	cases := []struct {
		name string
		use  Effect[any, testErr]
		want string
	}{
		{"success", pure[any]("used"), "success"},
		{"typed failure", Fail[any, testErr](testErr{"use failed"}), "typed failure: use failed"},
		{"defect", Die[any, testErr]("a bug"), "defect: a bug"},
		{"interruption", Interrupt[any, testErr](), "interrupted:"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var log eventLog
			var released Exit[any, any]
			exit := Run(AcquireUseRelease(pure("resource"),
				func(string) Effect[any, testErr] { return c.use },
				func(resource string, observed Exit[any, any]) Effect[any, testErr] {
					if resource != "resource" {
						t.Errorf("release resource = %q", resource)
					}
					released = observed
					log.note("release")
					return pure[any](nil)
				},
			), nil, NewDefaults())

			if got := log.count("release"); got != 1 {
				t.Errorf("want the release to run once, it ran %d times", got)
			}
			if c.name == "success" {
				if got := value[any, any](t, released); got != "used" {
					t.Errorf("release success = %v, want used", got)
				}
				if got := value[any, testErr](t, exit); got != "used" {
					t.Errorf("want the use's value, got %v", got)
				}
				return
			}
			cause := causeOf[any, testErr](t, exit)
			observed := causeOf[any, any](t, released)
			if observed.String() != cause.String() {
				t.Errorf("release cause = %v, want %v", observed, cause)
			}
			if got := cause.String(); !strings.Contains(got, c.want) {
				t.Errorf("want a cause reading %q, got %q", c.want, got)
			}
		})
	}
}

// The release of a nested bracket runs from the inside out, whichever way the
// inner use ended, because the inner cause is raised again on the way out.
func TestNestedScopesReleaseInnerThenOuter(t *testing.T) {
	for _, ending := range []string{"success", "typed failure", "defect", "interruption"} {
		t.Run(ending, func(t *testing.T) {
			var log eventLog
			inner := AcquireUseRelease(pure("inner"),
				func(string) Effect[any, testErr] { return endingEffect[any](ending) },
				func(string, Exit[any, any]) Effect[any, testErr] { log.note("inner release"); return pure[any](nil) },
			)
			outer := AcquireUseRelease(pure("outer"),
				func(string) Effect[any, testErr] { return inner },
				func(string, Exit[any, any]) Effect[any, testErr] { log.note("outer release"); return pure[any](nil) },
			)

			Run(outer, nil, NewDefaults())
			if got := log.order(); got != "inner release,outer release" {
				t.Errorf("want the inner release then the outer release, got %s", got)
			}
		})
	}
}

// A defect raised while the resource is in the hand must not skip the release.
// The defect and the release are separate steps, so the release is still pending
// when the defect arrives.
func TestADefectRaisedInsideTheUseDoesNotSkipTheRelease(t *testing.T) {
	var log eventLog
	exit := Run(AcquireUseRelease(pure("resource"),
		func(string) Effect[any, testErr] {
			return FlatMap(Sync(func() Result[any, testErr] { log.note("use"); return ok[any](nil) }),
				func(any) Effect[any, testErr] { return Die[any, testErr]("a bug in the use") })
		},
		func(string, Exit[any, any]) Effect[any, testErr] { log.note("release"); return pure[any](nil) },
	), nil, NewDefaults())

	if got := log.count("release"); got != 1 {
		t.Errorf("want the release to run once, it ran %d times", got)
	}
	if c := causeOf[any, testErr](t, exit); !c.IsDefect() {
		t.Errorf("want the defect to be the exit, got %v", c)
	}
}

// A panic in the use is a defect, and a defect is a cause like any other, so the
// release is on its path.
func TestAPanicInTheUseDoesNotSkipTheRelease(t *testing.T) {
	released := 0
	exit := Run(AcquireUseRelease(pure("resource"),
		func(string) Effect[any, testErr] { return Die[any, testErr]("a bug") },
		func(string, Exit[any, any]) Effect[any, testErr] { released++; return pure[any](nil) },
	), nil, NewDefaults())
	if released != 1 {
		t.Errorf("want the release to run once, it ran %d times", released)
	}
	if c := causeOf[any, testErr](t, exit); !c.IsDefect() {
		t.Errorf("want a defect, got %v", c)
	}
}

// A fiber that cancels itself while it is running, with a resource in its hand,
// still releases it. The interruption is a cause in the flow, and the release is
// on the failure path of the use.
func TestASelfInterruptMidFlightRunsItsScopeRelease(t *testing.T) {
	var log eventLog
	exit := Run(AcquireUseRelease(pure("resource"),
		func(string) Effect[any, testErr] {
			return FlatMap(Sync(func() Result[any, testErr] { log.note("use"); return ok[any](nil) }),
				func(any) Effect[any, testErr] { return Interrupt[any, testErr]() })
		},
		func(string, Exit[any, any]) Effect[any, testErr] { log.note("release"); return pure[any](nil) },
	), nil, NewDefaults())

	if got := log.order(); got != "use,release" {
		t.Errorf("want the use then the release, got %s", got)
	}
	if got := log.count("release"); got != 1 {
		t.Errorf("want the release to run once, it ran %d times", got)
	}
	c := causeOf[any, testErr](t, exit)
	if !c.IsInterrupted() {
		t.Errorf("want an interruption, got %v", c)
	}
}

// The hardest interruption path: the use is parked on a host operation that will
// not finish, the fiber is cancelled from outside, and the release must still run.
// The operation's own resume arrives afterwards and must be dropped, or it would
// undo the cancel and run the release a second time.
func TestAFiberInterruptedWhileParkedInAScopeStillReleases(t *testing.T) {
	var log eventLog
	var parked Done[any, testErr]

	scheduler := NewScheduler(nil, NewDefaults())
	f := scheduler.Fork(AcquireUseRelease(pure("resource"),
		func(string) Effect[any, testErr] {
			return Callback(func(done Done[any, testErr]) Effect[any, testErr] {
				parked = done
				return Effect[any, testErr]{}
			})
		},
		func(string, Exit[any, any]) Effect[any, testErr] { log.note("release"); return pure[any](nil) },
	))

	scheduler.Run()
	if _, finished := f.Exit(); finished {
		t.Fatal("the fiber finished although its use was parked")
	}
	if parked == nil {
		t.Fatal("the use never reached the host operation")
	}

	f.InterruptUnsafe()
	scheduler.Run()

	if got := log.count("release"); got != 1 {
		t.Fatalf("want the release to run once, it ran %d times", got)
	}
	c := causeOf[any, testErr](t, mustExit[any, testErr](t, f))
	if !c.IsInterrupted() {
		t.Errorf("want an interruption, got %v", c)
	}
	if by, ok := c.InterruptedBy(); !ok || by != f.ID() {
		t.Errorf("want the interruption to name fiber %d, got %d", f.ID(), by)
	}

	parked(Succeed[any, testErr](nil))
	scheduler.Run()
	if got := log.count("release"); got != 1 {
		t.Errorf("the late resume ran the release again: %d times", got)
	}
}

// The release of a bracket that is interrupted, then continued, must not be able
// to run a second time when the operation the use was waiting on finally reports.
func TestAReleaseIsNotRerunByTheOperationItWasWaitingFor(t *testing.T) {
	released := 0
	scheduler := NewScheduler(nil, NewDefaults())
	f := scheduler.Fork(AcquireUseRelease(pure("resource"),
		func(string) Effect[any, testErr] {
			return Sync(func() Result[any, testErr] { return Err[any, testErr](testErr{"use failed"}) })
		},
		func(string, Exit[any, any]) Effect[any, testErr] { released++; return pure[any](nil) },
	))
	scheduler.Run()

	if released != 1 {
		t.Errorf("want the release to run once, it ran %d times", released)
	}
	f.InterruptUnsafe() // a cancel after the fact changes nothing
	scheduler.Run()
	if released != 1 {
		t.Errorf("the cancel after the fact ran the release again: %d times", released)
	}
	if c := causeOf[any, testErr](t, mustExit[any, testErr](t, f)); !c.IsFailure() {
		t.Errorf("want the typed failure to remain the exit, got %v", c)
	}
}

// endingEffect is the use of a bracket, ending in the named way. The success case
// has no value worth asserting on here, so it reports the zero value of whatever
// the use returns.
func endingEffect[A any](ending string) Effect[A, testErr] {
	switch ending {
	case "success":
		var zero A
		return Succeed[A, testErr](zero)
	case "typed failure":
		return Fail[A, testErr](testErr{"use failed"})
	case "defect":
		return Die[A, testErr]("a bug")
	}
	return Interrupt[A, testErr]()
}
