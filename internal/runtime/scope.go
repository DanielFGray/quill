package runtime

// AcquireUseRelease acquires a resource, uses it, and releases it on every way
// out, passing release both the resource and the use's Exit. Its private Scope
// uses the same registry as AcquireRelease and ForkIn; there is one release
// mechanism. Effect 4 internal/effect.ts acquireUseRelease and acquireRelease.
//
// Release sits on the failure path as well as the success path. Typed failure,
// defect, and interruption all unwind the same frame, so cancellation cannot
// fall through cleanup. Acquisition and registration are masked together; use
// runs at the interruptibility captured on entry.
func AcquireUseRelease[A, B, E any](acquire Effect[A, E], use func(A) Effect[B, E], release func(A, Exit[any, any]) Effect[any, E]) Effect[B, E] {
	return Scoped(UninterruptibleMask(func(restore Restore) Effect[B, E] {
		return FlatMap(AcquireRelease(acquire, release), func(a A) Effect[B, E] {
			return restore.Apply(fromProgram[B, E](stepProgram(func(*fiber) program { return use(a).program })))
		})
	}))
}

// AcquireRelease retains the resource until the current scope closes. Acquisition
// and registration are masked together. Effect 4 internal/effect.ts acquireRelease.
func AcquireRelease[A, E any](acquire Effect[A, E], release func(A, Exit[any, any]) Effect[any, E]) Effect[A, E] {
	return Uninterruptible(fromProgram[A, E](stepProgram(func(f *fiber) program {
		context := append([]any(nil), f.provided...)
		host := f.host
		return bind(Service[*Scope]().program, func(v any) program {
			scope := v.(*Scope)
			return bind(acquire.program, func(a any) program {
				register := scope.addProgram(nil, func(exit Exit[any, any]) program {
					return withServices(stepProgram(func(*fiber) program { return release(asValue[A](a), exit).program }), context, host)
				})
				return bind(register, func(any) program { return valueProgram{value: a} }, nil)
			}, nil)
		}, nil)
	})))
}

// Scoped installs a fresh scope and restores the preceding services before close,
// as Effect 4 internal/effect.ts scoped does. Finalizers capture their own context.
func Scoped[A, E any](self Effect[A, E]) Effect[A, E] {
	return withScope(self, NewScope())
}

func withScope[A, E any](self Effect[A, E], scope *Scope) Effect[A, E] {
	return fromProgram[A, E](stepProgram(func(f *fiber) program {
		previous := f.provided
		f.provided = append(append([]any(nil), previous...), scope)
		f.onLeave(func(outcome program) program {
			f.provided = previous
			var exit Exit[any, any]
			if failed, ok := outcome.(failureProgram); ok {
				exit = Failed[any, any](failed.cause)
			} else {
				exit = Succeeded[any, any](outcome.(valueProgram).value)
			}
			return releaseThen(func() program { return scope.closeProgram(exit) }, outcome)
		})
		return self.program
	}))
}

// AddFinalizer registers cleanup in the current Scope, capturing the services
// available here. It receives the scope's Exit and runs on every way out; an
// already closed scope runs it immediately, masked. Effect 4
// internal/effect.ts addFinalizer and scopeAddFinalizerExit.
func AddFinalizer[E any](finalizer func(Exit[any, any]) Effect[any, E]) Effect[any, E] {
	return fromProgram[any, E](stepProgram(func(f *fiber) program {
		context := append([]any(nil), f.provided...)
		host := f.host
		return bind(Service[*Scope]().program, func(v any) program {
			return v.(*Scope).addProgram(nil, func(exit Exit[any, any]) program {
				return withServices(stepProgram(func(*fiber) program { return finalizer(exit).program }), context, host)
			})
		}, nil)
	}))
}
func withServices(body program, services []any, host Services) program {
	return stepProgram(func(f *fiber) program {
		previous := f.provided
		previousHost := f.host
		f.host = host
		f.provided = services
		restore := func(outcome program) program { f.provided = previous; f.host = previousHost; return outcome }
		f.onLeave(restore)
		return body
	})
}

// OnExit preserves the original cause when cleanup fails or its builder panics.
// Effect 4 internal/effect.ts OnExitImpl and combineFinalizerCause (#8427).
func OnExit[A, E any](self Effect[A, E], finalizer func(Exit[A, E]) Effect[any, E]) Effect[A, E] {
	return fromProgram[A, E](bind(self.program,
		func(v any) program {
			return releaseThen(func() program { return finalizer(Succeeded[A, E](asValue[A](v))).program }, valueProgram{value: v})
		},
		func(c Cause[any]) program {
			return releaseThen(func() program { return finalizer(Failed[A, E](typedCause[E](c))).program }, failureProgram{cause: c})
		},
	))
}

// releaseThen runs cleanup masked before propagating the body's outcome. The
// release is a thunk: building an effect may throw, so construction belongs on
// the interpreted release path and a release never reached is never built.
// A cleanup failure replaces success but combines with failure; neither the
// original cause nor the cleanup bug is hidden. The body frame is already popped,
// so a later cause cannot reach it and run cleanup twice. Effect 4
// internal/effect.ts OnExitImpl and combineFinalizerCause (#8427).
func releaseThen(release func() program, outcome program) program {
	return masked(bind(stepProgram(func(*fiber) program { return release() }), func(any) program { return outcome }, func(c Cause[any]) program {
		if original, failed := outcome.(failureProgram); failed {
			c = CombineCause(original.cause, c)
		}
		return failureProgram{cause: c}
	}), false)
}

// Scope runs finalizers in reverse registration order and keeps every cleanup
// failure. Effect 4 internal/effect.ts scopeCloseUnsafe and scopeCloseFinalizers.
type Scope struct {
	closed     bool
	exit       Exit[any, any]
	finalizers []scopeFinalizer
}
type scopeFinalizer struct {
	key *fiber
	run func(Exit[any, any]) program
}

// NewScope creates an open LIFO registry shared by resources and scoped fibers.
// It owns no fiber until registration and must be closed to run cleanup, following
// Effect 4 internal/effect.ts scopeMakeUnsafe.
func NewScope() *Scope { return &Scope{} }

// AddFinalizer registers cleanup without running its builder early. Once closed,
// the stored Exit is used to run new registrations immediately and masked; no
// resource can be stranded by late registration. Effect 4 internal/effect.ts
// scopeAddFinalizerExit and scopeAddFinalizerUnsafe.
func (s *Scope) AddFinalizer[E any](finalizer func(Exit[any, any]) Effect[any, E]) Effect[any, E] {
	return fromProgram[any, E](s.addProgram(nil, func(exit Exit[any, any]) program { return finalizer(exit).program }))
}
func (s *Scope) addProgram(key *fiber, finalizer func(Exit[any, any]) program) program {
	return stepProgram(func(*fiber) program {
		if s.closed {
			return masked(stepProgram(func(*fiber) program { return finalizer(s.exit) }), false)
		}
		s.finalizers = append(s.finalizers, scopeFinalizer{key: key, run: finalizer})
		return valueProgram{value: nil}
	})
}

// Close runs every finalizer in reverse registration order, masked, with exit.
// The first close owns the registry; subsequent closes do nothing. Failures are
// combined after all cleanup has run, rather than aborting remaining finalizers.
// Effect 4 internal/effect.ts scopeCloseUnsafe and scopeCloseFinalizers.
func (s *Scope) Close(exit Exit[any, any]) Effect[any, any] {
	return fromProgram[any, any](s.closeProgram(exit))
}
func (s *Scope) closeProgram(exit Exit[any, any]) program {
	return masked(stepProgram(func(*fiber) program {
		if s.closed {
			return valueProgram{value: nil}
		}
		s.closed = true
		s.exit = exit
		finalizers := s.finalizers
		s.finalizers = nil
		return s.runFinalizers(finalizers, len(finalizers)-1, Cause[any]{})
	}), false)
}
func (s *Scope) runFinalizers(finalizers []scopeFinalizer, index int, cause Cause[any]) program {
	if index < 0 {
		if len(cause.reasons) > 0 {
			return failureProgram{cause: cause}
		}
		return valueProgram{value: nil}
	}
	finalizer := finalizers[index]
	finalizers[index] = scopeFinalizer{}
	return bind(stepProgram(func(*fiber) program { return finalizer.run(s.exit) }),
		func(any) program { return s.runFinalizers(finalizers, index-1, cause) },
		func(c Cause[any]) program { return s.runFinalizers(finalizers, index-1, CombineCause(cause, c)) },
	)
}
func (s *Scope) remove(target *fiber) {
	for i, finalizer := range s.finalizers {
		if finalizer.key == target {
			copy(s.finalizers[i:], s.finalizers[i+1:])
			s.finalizers[len(s.finalizers)-1] = scopeFinalizer{}
			s.finalizers = s.finalizers[:len(s.finalizers)-1]
			return
		}
	}
}
