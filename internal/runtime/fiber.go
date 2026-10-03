package runtime

import (
	"errors"
	"fmt"
	"slices"
)

// Run turns a description into a result. It runs self on a new scheduler with the
// host's row of primitives and returns the exit. Nothing in an Effect happens
// before this. A computation that parks and is never woken is a bug, and this
// runtime waits for nothing, so Run reports it as a defect instead of blocking
// forever on an operation that will not come. Run owns the scheduler's root
// Scope, which it closes after self exits so default resources release after the
// body, in reverse acquisition order.
func Run[A, E any](self Effect[A, E], host Services, defaults *Defaults) Exit[A, E] {
	scheduler := NewScheduler(host, defaults)
	f := scheduler.ForkMain(self)
	scheduler.Run()
	exit, finished := f.Exit()
	if !finished {
		return Failed[A, E](DieCause[E](errParkedForever))
	}
	return exit
}

// Scheduler runs fibers. It is single-threaded and deterministic: a fiber runs
// until it parks or finishes, then the next one starts, in the order they were
// forked. A fiber parked on a host operation is not progress, so Run returns with
// it parked, and the resume that finishes the operation puts it back in the queue.
// There are no priorities, no time slicing, and no request batching: a fiber that
// is ready runs, and a fiber that is not, does not. Being single-threaded is also
// what lets a test assert the order of things without waiting for anything.
type Scheduler struct {
	host      Services
	queue     []*fiber
	head      int
	nextID    FiberID
	defaults  *Defaults
	rootScope *Scope
}

// NewScheduler returns a scheduler with no fibers. The defaults table belongs to
// this scheduler for its life.
func NewScheduler(host Services, defaults *Defaults) *Scheduler {
	return &Scheduler{host: host, defaults: defaults, rootScope: NewScope()}
}

// Fork starts a fiber for self. The fiber runs when the scheduler runs, not now,
// and it is scheduled in the order it was forked.
func (s *Scheduler) Fork[A, E any](self Effect[A, E]) *Fiber[A, E] {
	s.nextID++
	f := &fiber{id: s.nextID, current: self.program, host: s.host, scheduler: s}
	s.enqueue(f)
	return &Fiber[A, E]{fiber: f}
}

// ForkMain starts self as this run's main fiber. Its root Scope is installed
// before the body and closed after the body exits.
func (s *Scheduler) ForkMain[A, E any](self Effect[A, E]) *Fiber[A, E] {
	return s.Fork(withScope(self, s.rootScope))
}

// Run runs fibers until none of them can make progress. It returns with parked
// fibers parked and never blocks.
func (s *Scheduler) Run() {
	for s.head < len(s.queue) {
		f := s.queue[s.head]
		s.queue[s.head] = nil
		s.head++
		f.queued = false
		f.run()
	}
	s.queue, s.head = nil, 0
}

// enqueue makes a fiber runnable. A fiber is in the queue once however many times
// it is woken, so a wake that arrives while it is already queued does not run it
// twice.
func (s *Scheduler) enqueue(f *fiber) {
	if f.queued {
		return
	}
	f.queued = true
	s.queue = append(s.queue, f)
}

// Fiber is a computation running on a Scheduler. A fiber advances one step at a
// time and can be interrupted at any step boundary. It is a handle onto the
// machine the scheduler runs, and it carries the value and error types the fiber's
// program was built with.
type Fiber[A, E any] struct {
	*fiber
}

// Exit reports the fiber's result, and false while the fiber is still runnable or
// parked. A finished fiber has exactly one result, and this is where the untyped
// channels the interpreter carried become a typed Exit.
func (f *Fiber[A, E]) Exit() (Exit[A, E], bool) {
	if !f.done {
		return Exit[A, E]{}, false
	}
	if c, failed := f.exit.Cause(); failed {
		return Failed[A, E](typedCause[E](c)), true
	}
	v, _ := f.exit.Value()
	return Succeeded[A, E](asValue[A](v)), true
}

// FiberID names a fiber. An interruption carries the id of the fiber it stopped,
// so a caller can tell which fiber was cancelled.
type FiberID uint64

// A frame is a pending continuation: what to do with a value, and what to do
// instead when the computation fails instead of producing one. A nil onCause
// raises the cause again, which is how a failure travels out to the scope around
// it. after is always set, because a continuation without one would have nothing
// to do with the value it was pushed for.
type frame struct {
	after   func(any) program
	onCause func(Cause[any]) program
}

// fiber is the machine: one computation's state, with no type on the value or the
// error channel, because a program splices effects with different error channels
// into one. The typed channels come back in Fiber.Exit and nowhere else.
type fiber struct {
	id        FiberID
	current   program
	kont      []frame
	resume    func(program)
	exit      Exit[any, any]
	done      bool
	queued    bool
	host      Services
	provided  []any
	scheduler *Scheduler
	masked    bool
	pending   Cause[any]
	running   bool
	waitID    uint64
	parent    *fiber
	scope     *Scope
	children  []*fiber
	observers []*fiberObserver
}

// onLeave restores dynamic state on either outcome, before propagation resumes.
// A single frame owns both paths so interruption and defects cannot skip restore.
func (f *fiber) onLeave(restore func(program) program) {
	f.kont = append(f.kont, frame{
		after:   func(value any) program { return restore(valueProgram{value: value}) },
		onCause: func(cause Cause[any]) program { return restore(failureProgram{cause: cause}) },
	})
}

// removeRegistration removes one pending notification without changing the
// order of registrations that remain.
func removeRegistration[T comparable](registrations []T, target T) []T {
	if index := slices.Index(registrations, target); index >= 0 {
		return slices.Delete(registrations, index, index+1)
	}
	return registrations
}

// ID names the fiber.
func (f *fiber) ID() FiberID { return f.id }

// InterruptUnsafe asks the fiber to stop without waiting for its finalizers.
// Delivery occurs at a step boundary, or on leaving a mask. A parked fiber is
// woken when interruptible, and its suspension generation invalidates late host
// responses so they cannot undo cancellation or rerun cleanup. Effect 4
// Fiber.ts interruptUnsafe and internal/effect.ts FiberImpl.interruptUnsafe.
func (f *fiber) InterruptUnsafe() { f.requestInterrupt(f.id) }
func (f *fiber) requestInterrupt(by FiberID) {
	if f.done {
		return
	}
	f.pending = CombineCause(f.pending, InterruptCause[any](by))
	if !f.masked && !f.running {
		f.resume = nil
		f.waitID++
		f.current = f.deliverInterrupt(f.current)
		f.scheduler.enqueue(f)
	}
}
func (f *fiber) deliverInterrupt(next program) program {
	if f.masked || len(f.pending.reasons) == 0 {
		return next
	}
	c := f.pending
	f.pending = Cause[any]{}
	if original, ok := next.(failureProgram); ok {
		c = CombineCause(original.cause, c)
	}
	return failureProgram{cause: c}
}

// wake hands a parked fiber the program to continue with. A resume that arrives
// after the fiber has moved on is dropped, which is what makes the cancel of a
// parked fiber final.
func (f *fiber) wake(next program) {
	if f.resume == nil {
		return
	}
	f.resume = nil
	f.current = next
	f.scheduler.enqueue(f)
}

// run advances the fiber until it parks or finishes.
func (f *fiber) run() {
	f.running = true
	defer func() { f.running = false }()
	for {
		f.current = f.deliverInterrupt(f.current)
		next := f.advance()
		if next == nil {
			return
		}
		f.current = next
	}
}

// advance performs one step of the fiber and returns the program to continue with,
// or nil when the fiber has finished or parked. Every case is a jump and not a
// call: a continuation is a frame on the fiber's stack, and the program to continue
// with is run by the next turn of the loop. A chain of flatMaps is therefore a
// slice of frames and no Go stack, which is what the deep chain test in this
// package exists to keep true.
//
// A panic in a step, or in a continuation it delivers to, is a bug in the program.
// A bug is a defect, and a defect must not skip the release of an open scope, so
// the panic becomes a cause and goes down the failure path like any other failure.
func (f *fiber) advance() (next program) {
	defer func() {
		if r := recover(); r != nil {
			next = failureProgram{cause: DieCause[any](fmt.Errorf("panic in a step: %v", r))}
		}
	}()
	switch p := f.current.(type) {
	case valueProgram:
		if len(f.kont) == 0 {
			return f.terminate(Succeeded[any, any](p.value))
		}
		return f.pop().after(p.value)
	case failureProgram:
		if len(f.kont) == 0 {
			return f.terminate(Failed[any, any](p.cause))
		}
		k := f.pop()
		if k.onCause == nil {
			return failureProgram{cause: p.cause}
		}
		return k.onCause(p.cause)
	case stepProgram:
		return p(f)
	case parkProgram:
		f.resume = p.resume
		return nil
	}
	// A program that is none of the four is a bug: a step that returned nothing,
	// or a function that returned a zero Effect.
	return failureProgram{cause: DieCause[any](errNoProgram)}
}

// pop takes the top pending continuation off the stack. The frame is gone before
// its continuation runs, so a continuation that fails cannot be asked to run
// twice, and a release cannot run twice.
func (f *fiber) pop() frame {
	last := len(f.kont) - 1
	k := f.kont[last]
	f.kont[last] = frame{}
	f.kont = f.kont[:last]
	return k
}

// finish records the fiber's result. A fiber ends with a value or with a cause, and
// this is the only place either is stored.
func (f *fiber) finish(exit Exit[any, any]) {
	f.exit = exit
	f.done = true
	f.current = nil
	f.kont = nil
	f.resume = nil
	f.provided = nil
	f.host = nil
	f.pending = Cause[any]{}
	if f.parent != nil {
		f.parent.removeChild(f)
		f.parent = nil
	}
	if f.scope != nil {
		f.scope.remove(f)
		f.scope = nil
	}
	observers := f.observers
	f.observers = nil
	for _, observer := range observers {
		observer.notify(exit)
	}
}

var (
	// errNoProgram is the defect a program that is none of the four shapes
	// reports. Only a step that returned nothing, or a function that returned a
	// zero Effect, can produce one.
	errNoProgram = errors.New("a step returned no program to continue with")
	// errParkedForever is the defect a computation that never finishes reports to
	// Run. Nothing in this runtime waits for anything to happen.
	errParkedForever = errors.New("the computation parked and nothing woke it")
)
