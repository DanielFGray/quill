package runtime

// ForkChild supervises the child until the parent exits; failures remain in the
// child's exit. The default child is interruptible even inside a parent's mask.
// Effect 4 internal/effect.ts forkUnsafe, forkChild, and fiberInterruptChildren.
func ForkChild[A, E any](self Effect[A, E]) Effect[*Fiber[A, E], E] { return fork(self, nil, true) }

// ForkDetach starts a child with inherited services and no parent lifetime.
// The caller must arrange its termination; parent exit does not cancel it.
// Effect 4 internal/effect.ts forkDetach and forkUnsafe.
func ForkDetach[A, E any](self Effect[A, E]) Effect[*Fiber[A, E], E] { return fork(self, nil, false) }

// ForkIn gives the child to scope rather than the current parent. Scope close
// interrupts and awaits it through the same LIFO registry as resources, so a
// resource registered before the child outlives it. A closed scope cancels startup.
// Effect 4 internal/effect.ts forkIn and scopeAddFinalizerExit.
func ForkIn[A, E any](self Effect[A, E], scope *Scope) Effect[*Fiber[A, E], E] {
	return fork(self, scope, false)
}

// ForkScoped starts a child owned by the current Scope service. Missing scope
// is a defect rather than an unsupervised child, following Effect 4
// internal/effect.ts forkScoped and forkIn.
func ForkScoped[A, E any](self Effect[A, E]) Effect[*Fiber[A, E], E] {
	return fromProgram[*Fiber[A, E], E](bind(Service[*Scope]().program, func(v any) program { return ForkIn(self, v.(*Scope)).program }, nil))
}
func fork[A, E any](self Effect[A, E], scope *Scope, attached bool) Effect[*Fiber[A, E], E] {
	return fromProgram[*Fiber[A, E], E](stepProgram(func(parent *fiber) program {
		child := startChild(parent, self, attached)
		if scope != nil {
			if scope.closed {
				child.requestInterrupt(parent.id)
			} else {
				child.scope = scope
				scope.finalizers = append(scope.finalizers, scopeFinalizer{key: child.fiber, run: func(Exit[any, any]) program {
					return stepProgram(func(closer *fiber) program {
						if closer == child.fiber {
							return valueProgram{value: nil}
						}
						child.requestInterrupt(closer.id)
						return bind(child.awaitProgram(), func(any) program { return valueProgram{value: nil} }, nil)
					})
				}})
			}
		}
		return valueProgram{value: child}
	}))
}

func startChild[A, E any](parent *fiber, self Effect[A, E], attached bool) *Fiber[A, E] {
	child := parent.scheduler.Fork(self)
	child.host = parent.host
	child.provided = append([]any(nil), parent.provided...)
	if attached {
		child.parent = parent
		parent.children = append(parent.children, child.fiber)
	}
	return child
}

type fiberObserver struct {
	notify func(Exit[any, any])
}

func (f *fiber) addObserver(observer func(Exit[any, any])) *fiberObserver {
	entry := &fiberObserver{notify: observer}
	if f.done {
		entry.notify(f.exit)
		return entry
	}
	f.observers = append(f.observers, entry)
	return entry
}

func (f *fiber) removeObserver(observer *fiberObserver) {
	f.observers = removeRegistration(f.observers, observer)
}

// FiberHandle permits interruption of a heterogeneous group of fibers.
type FiberHandle interface {
	ID() FiberID
	requestInterrupt(FiberID)
	awaitProgram() program
}

// Await observes an Exit; Join raises the child's full cause. Effect 4
// internal/effect.ts fiberAwait and fiberJoin.
func (f *Fiber[A, E]) Await() Effect[Exit[A, E], E] {
	return fromProgram[Exit[A, E], E](bind(f.awaitProgram(), func(any) program { e, _ := f.Exit(); return valueProgram{value: e} }, nil))
}

// Join raises the target's full Cause rather than discarding additional reasons.
// Effect 4 internal/effect.ts fiberJoin.
func (f *Fiber[A, E]) Join() Effect[A, E] {
	return fromProgram[A, E](bind(f.awaitProgram(), func(v any) program { return exitProgram(v.(Exit[any, any])) }, nil))
}

// Interrupt waits for the target's exit, including all finalizers. Effect 4
// internal/effect.ts fiberInterruptAs requests first, then awaits.
func (f *Fiber[A, E]) Interrupt() Effect[any, E] {
	return fromProgram[any, E](stepProgram(func(parent *fiber) program {
		f.requestInterrupt(parent.id)
		return bind(f.awaitProgram(), func(any) program { return valueProgram{value: nil} }, nil)
	}))
}

// InterruptAll requests cancellation of every target before awaiting any exit.
// A slow finalizer cannot delay another target's cancellation; returning means
// all targets have finished cleanup. Effect 4 internal/effect.ts fiberInterruptAll.
func InterruptAll[E any](fibers ...FiberHandle) Effect[any, E] {
	return fromProgram[any, E](stepProgram(func(parent *fiber) program {
		for _, f := range fibers {
			f.requestInterrupt(parent.id)
		}
		var wait program = valueProgram{value: nil}
		for i := len(fibers) - 1; i >= 0; i-- {
			next := wait
			wait = bind(fibers[i].awaitProgram(), func(any) program { return next }, nil)
		}
		return wait
	}))
}

func (f *fiber) awaitProgram() program {
	return stepProgram(func(waiter *fiber) program {
		if f.done {
			return valueProgram{value: f.exit}
		}
		observer := f.addObserver(func(exit Exit[any, any]) { waiter.wake(valueProgram{value: exit}) })
		waiter.onLeave(func(outcome program) program {
			f.removeObserver(observer)
			return outcome
		})
		return parkProgram{resume: func(p program) { waiter.wake(p) }}
	})
}
func (f *fiber) removeChild(child *fiber) {
	for i, c := range f.children {
		if c == child {
			copy(f.children[i:], f.children[i+1:])
			f.children[len(f.children)-1] = nil
			f.children = f.children[:len(f.children)-1]
			return
		}
	}
}
func awaitFibers(fibers []*fiber, except *fiber) program {
	var wait program = valueProgram{value: nil}
	for i := len(fibers) - 1; i >= 0; i-- {
		if fibers[i] == except {
			continue
		}
		next := wait
		wait = bind(fibers[i].awaitProgram(), func(any) program { return next }, nil)
	}
	return wait
}
func (f *fiber) terminate(exit Exit[any, any]) program {
	if len(f.children) > 0 {
		children := f.children
		f.children = nil
		for _, child := range children {
			child.parent = nil
			child.requestInterrupt(f.id)
		}
		return masked(bind(awaitFibers(children, nil), func(any) program { return exitProgram(exit) }, nil), false)
	}
	f.finish(exit)
	return nil
}
func exitProgram[A, E any](exit Exit[A, E]) program {
	if c, failed := exit.Cause(); failed {
		return failureProgram{cause: Cause[any]{reasons: eraseReasons(c.Reasons())}}
	}
	v, _ := exit.Value()
	return valueProgram{value: v}
}

func eraseReasons[E any](reasons []Reason[E]) []Reason[any] {
	out := make([]Reason[any], len(reasons))
	for i, reason := range reasons {
		out[i] = Reason[any]{channel: reason.channel, err: reason.err, defect: reason.defect, by: reason.by}
	}
	return out
}
