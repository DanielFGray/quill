package runtime

import "testing"

func TestSucceedIsASuccessWithItsValue(t *testing.T) {
	exit := Run(pure(42), nil, NewDefaults())
	if !exit.IsSuccess() {
		t.Fatalf("want a success, got %v", causeOf(t, exit))
	}
	if got := value(t, exit); got != 42 {
		t.Errorf("want 42, got %v", got)
	}
}

func TestSyncRunsWhenTheFiberReachesItAndNotWhenItIsBuilt(t *testing.T) {
	runs := 0
	effect := Sync(func() Result[int, testErr] {
		runs++
		return ok(7)
	})
	if runs != 0 {
		t.Fatalf("Sync ran its function while the Effect was built, %d times", runs)
	}
	if got := value(t, Run(effect, nil, NewDefaults())); got != 7 {
		t.Errorf("want 7, got %d", got)
	}
	if runs != 1 {
		t.Errorf("want the function to run once, it ran %d times", runs)
	}
}

func TestAFailingSyncIsATypedFailure(t *testing.T) {
	exit := Run(Sync(func() Result[int, testErr] { return failing[int](testErr{"cannot read"}) }), nil, NewDefaults())
	c := causeOf[int, testErr](t, exit)
	if !c.IsFailure() {
		t.Fatalf("want a typed failure, got %v", c)
	}
	if got, _ := c.Typed(); got != (testErr{"cannot read"}) {
		t.Errorf("want the typed error %q, got %q", "cannot read", got.why)
	}
}

func TestFlatMapSequencesTheSecondEffectOnTheValueOfTheFirst(t *testing.T) {
	var log eventLog
	exit := Run(FlatMap(pure(2), func(n int) Effect[int, testErr] {
		log.note("second")
		return Sync(func() Result[int, testErr] {
			log.note("third")
			return ok(n * 3)
		})
	}), nil, NewDefaults())

	if got := value(t, exit); got != 6 {
		t.Errorf("want 6, got %d", got)
	}
	if got := log.order(); got != "second,third" {
		t.Errorf("want the effects to run in order second,third, got %s", got)
	}
}

func TestFlatMapDoesNotRunTheSecondEffectWhenTheFirstFails(t *testing.T) {
	second := 0
	exit := Run(FlatMap(Fail[int, testErr](testErr{"first failed"}), func(int) Effect[int, testErr] {
		second++
		return pure(1)
	}), nil, NewDefaults())

	if second != 0 {
		t.Errorf("the second effect ran %d times after a failure", second)
	}
	c := causeOf[int, testErr](t, exit)
	if !c.IsFailure() {
		t.Fatalf("want the typed failure of the first effect, got %v", c)
	}
	if got, _ := c.Typed(); got != (testErr{"first failed"}) {
		t.Errorf("want the typed error %q, got %q", "first failed", got.why)
	}
}

func TestMapTransformsTheSuccessValueOnly(t *testing.T) {
	doubled := Map(pure(21), func(n int) int { return n * 2 })
	if got := value(t, Run(doubled, nil, NewDefaults())); got != 42 {
		t.Errorf("want 42, got %d", got)
	}

	untouched := Map(Fail[any, testErr](testErr{"nope"}), func(v any) string { return "mapped" })
	c := causeOf(t, Run(untouched, nil, NewDefaults()))
	if !c.IsFailure() {
		t.Fatalf("want the typed failure to pass through Map, got %v", c)
	}
	if got, _ := c.Typed(); got != (testErr{"nope"}) {
		t.Errorf("want the typed error %q, got %q", "nope", got.why)
	}
}

func TestCatchHandlesATypedFailureAndLeavesADefectAlone(t *testing.T) {
	handled := Catch(Fail[any, testErr](testErr{"recoverable"}), func(e testErr) Effect[any, testErr] {
		if e.why != "recoverable" {
			t.Errorf("the handler got the wrong error %q", e.why)
		}
		return pure[any]("handled")
	})
	if got := value(t, Run(handled, nil, NewDefaults())); got != "handled" {
		t.Errorf("want the handler's value, got %v", got)
	}

	bug := Catch(Die[any, testErr]("nil map"), func(testErr) Effect[any, testErr] {
		t.Error("catch handled a defect")
		return pure[any](nil)
	})
	c := causeOf[any, testErr](t, Run(bug, nil, NewDefaults()))
	if !c.IsDefect() {
		t.Fatalf("want the defect to pass through catch, got %v", c)
	}
	if got, _ := c.Defect(); got != "nil map" {
		t.Errorf("want the defect value %q, got %v", "nil map", got)
	}
}

func TestCatchTagHandlesOneTagAndLeavesTheOthers(t *testing.T) {
	handled := CatchTag(Fail[any, appError](notFound{key: "quill"}), "NotFound",
		func(missing notFound) Effect[any, appError] { return tagged[any]("no " + missing.key) })
	if got := value(t, Run(handled, nil, NewDefaults())); got != "no quill" {
		t.Errorf("want the handler's value, got %v", got)
	}

	other := CatchTag(Fail[any, appError](invalid{why: "empty"}), "NotFound",
		func(notFound) Effect[any, appError] {
			t.Error("a catchTag for NotFound handled an Invalid failure")
			return tagged[any](nil)
		})
	c := causeOf(t, Run(other, nil, NewDefaults()))
	if !c.IsFailure() {
		t.Fatalf("want the Invalid failure to pass through, got %v", c)
	}
	if got, _ := c.Typed(); got != (invalid{why: "empty"}) {
		t.Errorf("want the Invalid failure to pass through unchanged, got %v", got)
	}
}

func TestOnInterruptRunsItsFinalizerOnlyOnAnInterruption(t *testing.T) {
	var log eventLog
	finalizer := func() Effect[any, testErr] {
		log.note("finalizer")
		return pure[any](nil)
	}

	if got := value(t, Run(OnInterrupt(pure("done"), finalizer), nil, NewDefaults())); got != "done" {
		t.Errorf("want the value, got %v", got)
	}
	if got := log.count("finalizer"); got != 0 {
		t.Errorf("the finalizer ran %d times on a success, want 0", got)
	}

	failed := Run(OnInterrupt(Fail[any, testErr](testErr{"typed"}), finalizer), nil, NewDefaults())
	if c := causeOf[any, testErr](t, failed); !c.IsFailure() {
		t.Errorf("want the typed failure, got %v", c)
	}
	if got := log.count("finalizer"); got != 0 {
		t.Errorf("the finalizer ran %d times on a typed failure, want 0", got)
	}

	cancelled := Run(OnInterrupt(Interrupt[any, testErr](), finalizer), nil, NewDefaults())
	if c := causeOf[any, testErr](t, cancelled); !c.IsInterrupted() {
		t.Errorf("want an interruption, got %v", c)
	}
	if got := log.count("finalizer"); got != 1 {
		t.Errorf("the finalizer ran %d times on an interruption, want 1", got)
	}
}

// A chain of flatMaps must not turn into a chain of stack frames. The
// interpreter keeps its continuations on a slice, so the depth of the chain costs
// that slice and no Go stack. Every link here is a step, so the interpreter really
// does run all of them.
//
// Finishing at all is not proof: Go will happily grow a stack to hold a million
// frames, so a recursive encoding passes a "did not crash" test and dies on real
// code later. The stack depth is therefore the assertion, measured at the deepest
// point of the run.
func TestADeepChainOfFlatMapsDoesNotUseTheStack(t *testing.T) {
	const links = 10000
	chain := pure(0)
	for i := 0; i < links; i++ {
		chain = FlatMap(chain, func(n int) Effect[int, testErr] {
			return Sync(func() Result[int, testErr] { return ok(n + 1) })
		})
	}

	deepest := 0
	exit := Run(FlatMap(chain, func(n int) Effect[int, testErr] {
		deepest = stackDepth()
		return pure(n)
	}), nil, NewDefaults())

	if got := value(t, exit); got != links {
		t.Errorf("want %d after %d links, got %d", links, links, got)
	}
	if deepest > maxStackDepth {
		t.Errorf("the stack reached %d frames across %d links, so the chain is recursing", deepest, links)
	}
}

// A host operation parks the fiber until it calls its Done, and the Done is what
// continues it. Nothing here waits for real time: the operation is a closure the
// test controls.
func TestAHostOperationWakesTheFiberItParked(t *testing.T) {
	var parked Done[string, testErr]
	effect := FlatMap(Callback(func(done Done[string, testErr]) Effect[any, testErr] {
		parked = done
		return Effect[any, testErr]{}
	}),
		func(name string) Effect[int, testErr] { return pure(len(name)) })

	scheduler := NewScheduler(nil, NewDefaults())
	f := scheduler.Fork(effect)
	scheduler.Run()
	if _, finished := f.Exit(); finished {
		t.Fatal("the fiber finished although the host operation had not called Done")
	}
	if parked == nil {
		t.Fatal("the host operation was never handed a Done")
	}

	parked(Succeed[string, testErr]("quill"))
	scheduler.Run()
	if got := value(t, mustExit(t, f)); got != 5 {
		t.Errorf("want 5, got %v", got)
	}
}

func TestAFailingHostOperationIsATypedFailure(t *testing.T) {
	exit := Run(Callback(func(done Done[int, testErr]) Effect[any, testErr] {
		done(Fail[int, testErr](testErr{"read failed"}))
		return Effect[any, testErr]{}
	}), nil, NewDefaults())
	c := causeOf[int, testErr](t, exit)
	if !c.IsFailure() {
		t.Fatalf("want a typed failure, got %v", c)
	}
	if got, _ := c.Typed(); got != (testErr{"read failed"}) {
		t.Errorf("want the typed error %q, got %q", "read failed", got.why)
	}
}

// clock is a host primitive, and a test host is a value the program asks for by
// its type rather than by a name.
type clock struct{ hour int }

func (c clock) Now() int { return c.hour }

func TestAHostPrimitiveIsReadFromTheRowByItsType(t *testing.T) {
	read := FlatMap(Service[clock](), func(c clock) Effect[int, any] { return untyped(c.Now()) })
	if got := value(t, Run(read, clock{hour: 9}, NewDefaults())); got != 9 {
		t.Errorf("want 9, got %v", got)
	}
}

func TestProvideSuppliesAServiceToTheEffectItWrapsAndToNothingElse(t *testing.T) {
	read := FlatMap(Service[clock](), func(c clock) Effect[int, any] { return untyped(c.Now()) })
	if got := value(t, Run(Provide(read, clock{hour: 3}), clock{hour: 9}, NewDefaults())); got != 3 {
		t.Errorf("want the provided clock's 3, got %v", got)
	}

	if got := value(t, Run(read, clock{hour: 9}, NewDefaults())); got != 9 {
		t.Errorf("want the host's clock outside the provide, got %v", got)
	}
}

// A row with no entry of the type a program asked for is a bug in the host, and a
// bug is a defect: a program cannot be asked to handle a host that did not supply
// what the host declared.
func TestAServiceTheHostDoesNotSupplyIsADefect(t *testing.T) {
	c := causeOf(t, Run(Service[clock](), nil, NewDefaults()))
	if !c.IsDefect() {
		t.Fatalf("want a defect for a missing host primitive, got %v", c)
	}
}

// A panic in a step is a bug in the program. A bug is a defect, and turning it
// into one is what keeps it from skipping the release of an open scope.
func TestAPanicInAStepIsADefect(t *testing.T) {
	exit := Run(Sync(func() Result[int, testErr] { panic("the index was out of range") }), nil, NewDefaults())
	c := causeOf[int, testErr](t, exit)
	if !c.IsDefect() {
		t.Fatalf("want a defect for a panic, got %v", c)
	}
	if c.IsFailure() {
		t.Error("a panic became a typed failure")
	}
}

func TestAZeroEffectIsADefect(t *testing.T) {
	// A function that returns a zero Effect has returned no program at all, which
	// is a bug rather than a computation.
	exit := Run(FlatMap(pure(1), func(int) Effect[int, testErr] { return Effect[int, testErr]{} }), nil, NewDefaults())
	if c := causeOf[int, testErr](t, exit); !c.IsDefect() {
		t.Errorf("want a defect for a zero Effect, got %v", c)
	}
}

func mustExit[A, E any](t *testing.T, f *Fiber[A, E]) Exit[A, E] {
	t.Helper()
	exit, finished := f.Exit()
	if !finished {
		t.Fatal("the fiber has no exit: it is still runnable or parked")
	}
	return exit
}
