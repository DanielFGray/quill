package runtime

import (
	"reflect"
	"testing"
)

func TestCauseCombinationKeepsEveryDistinctReason(t *testing.T) {
	c := CombineCause(CombineCause(FailCause("left"), DieCause[string]("cleanup")), CombineCause(FailCause("right"), InterruptCause[string](7)))
	c = CombineCause(c, FailCause("left"))
	if got := c.String(); got != "typed failure: left; defect: cleanup; typed failure: right; interrupted: fiber 7" {
		t.Fatal(got)
	}
	if len(c.Reasons()) != 4 || !c.IsFailure() || !c.IsDefect() || !c.IsInterrupted() {
		t.Fatal(c)
	}
}

func TestThrowingFinalizerKeepsOriginalFailure8427(t *testing.T) {
	p := OnExit(Fail[any, testErr](testErr{"original"}), func(Exit[any, testErr]) Effect[any, testErr] { panic("cleanup") })
	c := causeOf(t, Run(p, nil, NewDefaults()))
	if got := c.String(); got != "typed failure: original; defect: panic in a step: cleanup" {
		t.Fatal(got)
	}
}

func TestInterruptWaitsForUninterruptibleDisposal8512(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	var body, release Done[any, testErr]
	log := []string{}
	target := s.Fork(AcquireUseRelease(pure("resource"), func(string) Effect[any, testErr] {
		return Callback(func(d Done[any, testErr]) Effect[any, testErr] {
			body = d
			return Effect[any, testErr]{}
		})
	}, func(string, Exit[any, any]) Effect[any, testErr] {
		return FlatMap(Callback(func(d Done[any, testErr]) Effect[any, testErr] {
			release = d
			log = append(log, "disposing")
			return Effect[any, testErr]{}
		}), func(any) Effect[any, testErr] { log = append(log, "disposed"); return pure[any](nil) })
	}))
	s.Run()
	waiter := s.Fork(FlatMap(target.Interrupt(), func(any) Effect[any, testErr] { log = append(log, "acknowledged"); return pure[any](nil) }))
	s.Run()
	if release == nil {
		t.Fatal("release not started")
	}
	if _, done := waiter.Exit(); done {
		t.Fatal("interrupt acknowledged before disposal")
	}
	target.InterruptUnsafe()
	body(Succeed[any, testErr]("late"))
	s.Run()
	if _, done := target.Exit(); done {
		t.Fatal("disposal interrupted")
	}
	release(Succeed[any, testErr](nil))
	s.Run()
	if !reflect.DeepEqual(log, []string{"disposing", "disposed", "acknowledged"}) {
		t.Fatal(log)
	}
	if _, done := waiter.Exit(); !done {
		t.Fatal("interrupt never acknowledged")
	}
}

func TestMaskedAcquireInstallsReleaseBeforeCancellation(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	var acquire Done[string, testErr]
	log := []string{}
	target := s.Fork(AcquireUseRelease(Callback(func(d Done[string, testErr]) Effect[any, testErr] {
		acquire = d
		return Effect[any, testErr]{}
	}), func(string) Effect[any, testErr] { log = append(log, "used"); return pure[any](nil) }, func(string, Exit[any, any]) Effect[any, testErr] {
		log = append(log, "released")
		return pure[any](nil)
	}))
	s.Run()
	target.InterruptUnsafe()
	s.Run()
	if _, done := target.Exit(); done {
		t.Fatal("masked acquire interrupted")
	}
	acquire(Succeed[string, testErr]("resource"))
	s.Run()
	if !reflect.DeepEqual(log, []string{"released"}) {
		t.Fatal(log)
	}
	if !causeOf(t, mustExit(t, target)).IsInterrupted() {
		t.Fatal("cancel lost")
	}
}

func TestNestedMaskRestorePreservesEntryInterruptibility(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	var done Done[any, testErr]
	visited := false
	p := UninterruptibleMask(func(outer Restore) Effect[any, testErr] {
		return UninterruptibleMask(func(inner Restore) Effect[any, testErr] {
			return FlatMap(inner.Apply(Callback(func(d Done[any, testErr]) Effect[any, testErr] {
				done = d
				return Effect[any, testErr]{}
			})), func(any) Effect[any, testErr] { visited = true; return pure[any](nil) })
		})
	})
	f := s.Fork(p)
	s.Run()
	f.InterruptUnsafe()
	s.Run()
	if _, finished := f.Exit(); finished {
		t.Fatal("inner restore enabled interruption")
	}
	done(Succeed[any, testErr](nil))
	s.Run()
	if !visited || !causeOf(t, mustExit(t, f)).IsInterrupted() {
		t.Fatal("mask did not restore outer state")
	}
}

func TestInterruptibleRestoreDeliversPendingCancellation(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	var done Done[any, testErr]
	visited := false
	f := s.Fork(UninterruptibleMask(func(restore Restore) Effect[any, testErr] {
		return FlatMap(Callback(func(d Done[any, testErr]) Effect[any, testErr] {
			done = d
			return Effect[any, testErr]{}
		}), func(any) Effect[any, testErr] {
			return restore.Apply(Sync(func() Result[any, testErr] { visited = true; return ok[any](nil) }))
		})
	}))
	s.Run()
	f.InterruptUnsafe()
	done(Succeed[any, testErr](nil))
	s.Run()
	if visited || !causeOf(t, mustExit(t, f)).IsInterrupted() {
		t.Fatal("restore did not deliver pending cancellation")
	}
}

func TestConcurrentInterruptionDoesNotLoseFailure8585(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	var wake Done[any, testErr]
	f := s.Fork(Uninterruptible(Callback(func(d Done[any, testErr]) Effect[any, testErr] {
		wake = d
		return Effect[any, testErr]{}
	})))
	s.Run()
	wake(Fail[any, testErr](testErr{"operation failed"}))
	f.InterruptUnsafe()
	s.Run()
	c := causeOf(t, mustExit(t, f))
	if got := c.String(); got != "typed failure: operation failed; interrupted: fiber 1" {
		t.Fatal(got)
	}
}

func TestSupervisionCancelsQueuedStartup8607(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	started := false
	var child *Fiber[any, testErr]
	parent := s.Fork(FlatMap(ForkChild(Sync(func() Result[any, testErr] { started = true; return ok[any](nil) })), func(f *Fiber[any, testErr]) Effect[any, testErr] { child = f; return pure[any]("winner") }))
	s.Run()
	if started {
		t.Fatal("queued loser ran after parent finished")
	}
	if got := value(t, mustExit(t, parent)); got != "winner" {
		t.Fatal(got)
	}
	if !causeOf(t, mustExit(t, child)).IsInterrupted() {
		t.Fatal("loser left alive")
	}
}

func TestJoinAndAwaitObserveChildFailureWithoutFailingParent(t *testing.T) {
	for _, join := range []bool{false, true} {
		t.Run(map[bool]string{false: "await", true: "join"}[join], func(t *testing.T) {
			s := NewScheduler(nil, NewDefaults())
			var child *Fiber[any, testErr]
			p := FlatMap(ForkChild(Fail[any, testErr](testErr{"child failed"})), func(f *Fiber[any, testErr]) Effect[any, testErr] {
				child = f
				if join {
					return f.Join()
				}
				return Map(f.Await(), func(e Exit[any, testErr]) any { c, _ := e.Cause(); return c.String() })
			})
			f := s.Fork(p)
			s.Run()
			if join {
				if c := causeOf(t, mustExit(t, f)); c.String() != "typed failure: child failed" {
					t.Fatal(c)
				}
			} else {
				if got := value(t, mustExit(t, f)); got != "typed failure: child failed" {
					t.Fatal(got)
				}
			}
			if c := causeOf(t, mustExit(t, child)); c.String() != "typed failure: child failed" {
				t.Fatal(c)
			}
		})
	}
}

func TestForkScopeAndDetachLifetimes(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	scope := NewScope()
	var scoped, detached *Fiber[any, testErr]
	var detachedWake Done[any, testErr]
	parent := s.Fork(FlatMap(ForkIn(Callback(func(Done[any, testErr]) Effect[any, testErr] {
		return Effect[any, testErr]{}
	}), scope), func(f *Fiber[any, testErr]) Effect[any, testErr] {
		scoped = f
		return Map(ForkDetach(Callback(func(d Done[any, testErr]) Effect[any, testErr] {
			detachedWake = d
			return Effect[any, testErr]{}
		})), func(f *Fiber[any, testErr]) any { detached = f; return "parent" })
	}))
	s.Run()
	if value(t, mustExit(t, parent)) != "parent" {
		t.Fatal("parent failed")
	}
	if _, done := scoped.Exit(); done {
		t.Fatal("forkIn attached to parent")
	}
	closer := s.Fork(scope.Close(Succeeded[any, any](nil)))
	s.Run()
	if !mustExit(t, closer).IsSuccess() || !causeOf(t, mustExit(t, scoped)).IsInterrupted() {
		t.Fatal("scope failed to close")
	}
	if _, done := detached.Exit(); done {
		t.Fatal("detached fiber cancelled")
	}
	detachedWake(Succeed[any, testErr]("detached"))
	s.Run()
	if value(t, mustExit(t, detached)) != "detached" {
		t.Fatal("detach did not survive")
	}
}

func TestForkScopedUsesProvidedScopeAndClosedScopeStopsStartup(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	scope := NewScope()
	var child *Fiber[any, testErr]
	p := Provide(ForkScoped(Callback(func(Done[any, testErr]) Effect[any, testErr] {
		return Effect[any, testErr]{}
	})), scope)
	f := s.Fork(p)
	s.Run()
	child = value(t, mustExit(t, f))
	s.Fork(scope.Close(Succeeded[any, any](nil)))
	s.Run()
	if !causeOf(t, mustExit(t, child)).IsInterrupted() {
		t.Fatal("provided scope did not cancel")
	}
	ran := false
	late := s.Fork(ForkIn(Sync(func() Result[any, testErr] { ran = true; return ok[any](nil) }), scope))
	s.Run()
	child = value(t, mustExit(t, late))
	if ran || !causeOf(t, mustExit(t, child)).IsInterrupted() {
		t.Fatal("closed scope allowed startup")
	}
}

func TestInterruptAllRequestsEveryFiberBeforeWaiting(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	var wakes [2]Done[any, testErr]
	fibers := make([]FiberHandle, 2)
	for i := range fibers {
		fibers[i] = s.Fork(OnInterrupt(Callback(func(Done[any, testErr]) Effect[any, testErr] {
			return Effect[any, testErr]{}
		}), func() Effect[any, testErr] {
			return Callback(func(d Done[any, testErr]) Effect[any, testErr] {
				wakes[i] = d
				return Effect[any, testErr]{}
			})
		}))
	}
	s.Run()
	waiter := s.Fork(InterruptAll[testErr](fibers...))
	s.Run()
	if wakes[0] == nil || wakes[1] == nil {
		t.Fatal("interruptAll waited before requesting all")
	}
	wakes[0](Succeed[any, testErr](nil))
	s.Run()
	if _, done := waiter.Exit(); done {
		t.Fatal("acknowledged before second finalizer")
	}
	wakes[1](Succeed[any, testErr](nil))
	s.Run()
	if !mustExit(t, waiter).IsSuccess() {
		t.Fatal("interruptAll failed")
	}
}

func TestScopeFinalizersReverseOrderAndKeepAllFailures(t *testing.T) {
	log := []string{}
	p := Scoped(FlatMap(AddFinalizer(func(exit Exit[any, any]) Effect[any, testErr] {
		log = append(log, "first")
		return Fail[any, testErr](testErr{"first failed"})
	}), func(any) Effect[any, testErr] {
		return FlatMap(AddFinalizer(func(exit Exit[any, any]) Effect[any, testErr] { log = append(log, "second"); panic("second failed") }), func(any) Effect[any, testErr] { return Fail[any, testErr](testErr{"body failed"}) })
	}))
	c := causeOf(t, Run(p, nil, NewDefaults()))
	if !reflect.DeepEqual(log, []string{"second", "first"}) {
		t.Fatal(log)
	}
	if got := c.String(); got != "typed failure: body failed; defect: panic in a step: second failed; typed failure: first failed" {
		t.Fatal(got)
	}
}

func TestAcquireReleaseLivesUntilScopeClosesOnEveryExit(t *testing.T) {
	for _, ending := range []string{"success", "typed failure", "defect", "interruption"} {
		t.Run(ending, func(t *testing.T) {
			released := false
			seen := ""
			p := Scoped(FlatMap(AcquireRelease(pure("resource"), func(resource string, exit Exit[any, any]) Effect[any, testErr] {
				if resource != "resource" {
					t.Fatal(resource)
				}
				released = true
				if exit.IsSuccess() {
					seen = "success"
				} else {
					c, _ := exit.Cause()
					seen = c.String()
				}
				return pure[any](nil)
			}), func(string) Effect[any, testErr] {
				if released {
					t.Fatal("released before use")
				}
				return endingEffect[any](ending)
			}))
			exit := Run(p, nil, NewDefaults())
			if !released {
				t.Fatal("resource leaked")
			}
			expected := map[string]string{"success": "success", "typed failure": "typed failure: use failed", "defect": "defect: a bug", "interruption": "interrupted: fiber 1"}[ending]
			if seen != expected {
				t.Fatalf("release received %q, want %q", seen, expected)
			}
			if exit.IsSuccess() != (ending == "success") {
				t.Fatal(exit)
			}
		})
	}
}

func TestScopedChildFinalizerFollowsRegistrationOrder(t *testing.T) {
	for _, childFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "child registered last", true: "child registered first"}[childFirst], func(t *testing.T) {
			s := NewScheduler(nil, NewDefaults())
			var wake Done[any, testErr]
			log := []string{}
			child := OnInterrupt(Callback(func(Done[any, testErr]) Effect[any, testErr] {
				return Effect[any, testErr]{}
			}), func() Effect[any, testErr] { log = append(log, "child disposed"); return pure[any](nil) })
			registerChild := Map(ForkScoped(child), func(*Fiber[any, testErr]) any { return nil })
			registerOther := AddFinalizer(func(Exit[any, any]) Effect[any, testErr] { log = append(log, "other disposed"); return pure[any](nil) })
			first, second := registerOther, registerChild
			if childFirst {
				first, second = second, first
			}
			p := Scoped(FlatMap(first, func(any) Effect[any, testErr] {
				return FlatMap(second, func(any) Effect[any, testErr] {
					return Callback(func(d Done[any, testErr]) Effect[any, testErr] {
						wake = d
						return Effect[any, testErr]{}
					})
				})
			}))
			f := s.Fork(p)
			s.Run()
			wake(Succeed[any, testErr](nil))
			s.Run()
			want := []string{"child disposed", "other disposed"}
			if childFirst {
				want = []string{"other disposed", "child disposed"}
			}
			if !reflect.DeepEqual(log, want) {
				t.Fatalf("got %v, want %v", log, want)
			}
			if !mustExit(t, f).IsSuccess() {
				t.Fatal("scope failed")
			}
		})
	}
}

func TestFinalizerAddedAfterCloseRunsImmediatelyWithStoredExit(t *testing.T) {
	scope := NewScope()
	s := NewScheduler(nil, NewDefaults())
	closing := s.Fork(scope.Close(Failed[any, any](FailCause[any]("closed"))))
	s.Run()
	if !mustExit(t, closing).IsSuccess() {
		t.Fatal("close failed")
	}
	seen := ""
	f := s.Fork(scope.AddFinalizer(func(exit Exit[any, any]) Effect[any, testErr] {
		c, _ := exit.Cause()
		seen = c.String()
		return pure[any](nil)
	}))
	s.Run()
	if !mustExit(t, f).IsSuccess() || seen != "typed failure: closed" {
		t.Fatal(seen)
	}
}

func TestFinalizerKeepsRegistrationServices(t *testing.T) {
	type resourceService struct{ value string }
	seen := ""
	p := Scoped(Provide(AddFinalizer(func(Exit[any, any]) Effect[any, testErr] {
		return fromProgram[any, testErr](bind(Service[resourceService]().program, func(v any) program { seen = v.(resourceService).value; return valueProgram{value: nil} }, nil))
	}), resourceService{"registered"}))
	if exit := Run(p, nil, NewDefaults()); !exit.IsSuccess() || seen != "registered" {
		t.Fatal(exit, seen)
	}
}

func TestFinalizerKeepsHostServicesAcrossSchedulers(t *testing.T) {
	type hostService struct{ value string }
	scope := NewScope()
	seen := ""
	register := Provide(AddFinalizer(func(Exit[any, any]) Effect[any, testErr] {
		return fromProgram[any, testErr](bind(Service[hostService]().program, func(v any) program { seen = v.(hostService).value; return valueProgram{value: nil} }, nil))
	}), scope)
	if e := Run(register, hostService{"registered host"}, NewDefaults()); !e.IsSuccess() {
		t.Fatal(e)
	}
	closed := Run(scope.Close(Succeeded[any, any](nil)), nil, NewDefaults())
	if !closed.IsSuccess() || seen != "registered host" {
		t.Fatal(closed, seen)
	}
}

func TestSupervisionWaitsForChildDisposal(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	var parentWake, childRelease Done[any, testErr]
	parent := s.Fork(FlatMap(ForkChild(OnInterrupt(Callback(func(Done[any, testErr]) Effect[any, testErr] {
		return Effect[any, testErr]{}
	}), func() Effect[any, testErr] {
		return Callback(func(done Done[any, testErr]) Effect[any, testErr] {
			childRelease = done
			return Effect[any, testErr]{}
		})
	})), func(*Fiber[any, testErr]) Effect[any, testErr] {
		return Callback(func(done Done[any, testErr]) Effect[any, testErr] {
			parentWake = done
			return Effect[any, testErr]{}
		})
	}))
	s.Run()
	parentWake(Succeed[any, testErr]("parent"))
	s.Run()
	if childRelease == nil {
		t.Fatal("child cleanup was not started")
	}
	if _, done := parent.Exit(); done {
		t.Fatal("parent finished before child's finalizers")
	}
	childRelease(Succeed[any, testErr](nil))
	s.Run()
	if got := value(t, mustExit(t, parent)); got != "parent" {
		t.Fatal(got)
	}
}

func TestCauseUnionPreservesRefIdentityInsideData(t *testing.T) {
	type failure struct{ Cell *Ref[int] }
	left, right := RefNew(1), RefNew(1)
	c := CombineCause(FailCause(failure{left}), FailCause(failure{right}))
	if len(c.Reasons()) != 2 {
		t.Fatal("distinct Ref leaves were merged")
	}
	if len(CombineCause(c, FailCause(failure{left})).Reasons()) != 2 {
		t.Fatal("same Ref leaf was not deduplicated")
	}
}

func TestInterruptibleRegionOverridesEnclosingMask(t *testing.T) {
	s := NewScheduler(nil, NewDefaults())
	target := s.Fork(Uninterruptible(Interruptible(Callback(func(Done[any, testErr]) Effect[any, testErr] {
		return Effect[any, testErr]{}
	}))))
	s.Run()
	target.InterruptUnsafe()
	s.Run()
	if c := causeOf(t, mustExit(t, target)); !c.IsInterrupted() {
		t.Fatal(c)
	}
}
