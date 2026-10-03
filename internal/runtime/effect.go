package runtime

import (
	"fmt"
	"reflect"
)

// Effect is a description of a computation, not a running one. Nothing in an
// Effect happens until Run or a scheduler runs it, so an Effect is a value: it
// can be built, held, and passed around without doing anything.
//
// The description is a program, and a program is one of four things: a value, a
// cause, a step of work, or a wait for a host operation. Binding an effect does
// not wrap it in a call. It puts a continuation on the fiber's stack and carries
// on, so a program stays flat and a chain of a million flatMaps is a slice of
// frames rather than a million stack frames. The deep chain test in this package
// exists to keep that true.
type Effect[A, E any] struct {
	program program
}

// Succeed is a computation that has already succeeded. It has nothing to do, so
// nothing runs.
func Succeed[A, E any](a A) Effect[A, E] { return fromProgram[A, E](valueProgram{value: a}) }

// Fail is a computation that has already failed with a typed error. The error
// lands in the typed channel of a cause, which is the channel a handler looks for
// and the only one it can find.
func Fail[A, E any](e E) Effect[A, E] {
	return fromProgram[A, E](raising(FailCause[any](e)))
}

// Die is a computation that has already failed with a defect: a bug, carrying any
// value at all. A defect is not a typed failure, so no catch and no catchTag can
// see it. It is how a program says that something is wrong with the program
// rather than with its input.
func Die[A, E any](defect any) Effect[A, E] {
	return fromProgram[A, E](raising(DieCause[any](defect)))
}

// Map transforms the value of a successful computation and leaves every kind of
// failure alone. The transformation runs inside the interpreter, so a panic in it
// is a defect of the program rather than a crash of the program.
func Map[A, B, E any](self Effect[A, E], f func(A) B) Effect[B, E] {
	return fromProgram[B, E](bind(self.program,
		func(v any) program { return valueProgram{value: f(asValue[A](v))} },
		nil,
	))
}

// FlatMap sequences two computations: the second runs on the value of the first,
// and does not run at all if the first failed. A typed failure, a defect, and an
// interruption all stop it, and each keeps the channel it arrived on.
func FlatMap[A, B, E any](self Effect[A, E], f func(A) Effect[B, E]) Effect[B, E] {
	return fromProgram[B, E](bind(self.program,
		func(v any) program { return f(asValue[A](v)).program },
		nil,
	))
}

// Catch handles a typed failure and leaves the other two channels alone. The
// handler may change the error channel: the error type of a computation is the
// type of the errors that can still reach its caller, and catching one only ever
// removes errors. A defect is a bug and an interruption is a cancellation, and
// neither belongs to the program to handle.
func Catch[A, E, B, E2 any](self Effect[A, E], handle func(E) Effect[B, E2]) Effect[B, E2] {
	return fromProgram[B, E2](bind(self.program,
		func(v any) program { return valueProgram{value: v} },
		func(c Cause[any]) program {
			if e, isFailure := typedValue[E](c); isFailure {
				return handle(e).program
			}
			return failureProgram{cause: c}
		},
	))
}

// Tagged is an error that names its own case. A multi-tag error union is a row of
// types that all satisfy this, which is what lets CatchTag pick one case out
// without a string per declaration.
type Tagged interface {
	Tag() string
}

// CatchTag handles one tag of a multi-tag error union and leaves the other tags
// alone. The tag names the case and the handler takes the error of that case,
// which is how the compiler narrows the union at the call site. A failure whose
// error carries no tag, or a different tag, is raised again untouched, so a
// catchTag never loses a failure the program has not handled.
func CatchTag[A any, E Tagged, T any, B any](self Effect[A, E], tag string, handle func(T) Effect[B, E]) Effect[B, E] {
	w := watching()
	return fromProgram[B, E](bind(self.program,
		func(v any) program { return valueProgram{value: v} },
		func(c Cause[any]) program {
			e, isFailure := typedValue[E](c)
			if !isFailure {
				return failureProgram{cause: c}
			}
			var boxed any = e
			tagged, hasTag := boxed.(Tagged)
			if !hasTag || tagged.Tag() != tag {
				if w != nil {
					seen := ""
					if hasTag {
						seen = tagged.Tag()
					}
					w.report(Event{Kind: Passed, Tag: seen, Handles: tag})
				}
				return failureProgram{cause: c}
			}
			narrowed, isCase := boxed.(T)
			if !isCase {
				// The tag named a case and the value is not that case: the
				// declaration and the value disagree, which is a bug, and a bug is
				// a defect rather than a failure the program asked for.
				return failureProgram{cause: DieCause[any](fmt.Errorf("a failure tagged %q carried %T, which is not the case the tag names", tag, e))}
			}
			if w != nil {
				w.report(Event{Kind: Caught, Tag: tag, Handles: tag})
			}
			return handle(narrowed).program
		},
	))
}

// Sync lifts a plain Go function into an Effect. The function runs when a fiber
// reaches this step, not when Sync is called, because an Effect is a description.
// Its outcome is a Result, so a function that can fail reports a typed failure and
// a function that cannot is a single Ok.
func Sync[A, E any](thunk func() Result[A, E]) Effect[A, E] {
	return fromProgram[A, E](stepProgram(func(*fiber) program {
		return resultProgram[A, E](thunk())
	}))
}

// Done resumes a callback with an Effect. Effect 4.0.0 internal/effect.ts callback.
type Done[A, E any] func(Effect[A, E])

// Callback parks a fiber until a host callback resumes it with an Effect. A
// registration may return cleanup, which runs masked if the parked fiber is
// interrupted. Inline, duplicate, and stale resumes are handled at this boundary.
// Effect 4.0.0 internal/effect.ts callback and callbackOptions.
func Callback[A, E any](operation func(done Done[A, E]) Effect[any, E]) Effect[A, E] {
	return fromProgram[A, E](stepProgram(func(f *fiber) program {
		// A resume before registration returns is delivered directly; otherwise
		// it wakes the parked fiber. The generation rejects callbacks left over
		// from an interrupted wait.
		var doneNow program
		f.waitID++
		id := f.waitID
		completed := false
		cleanup := operation(func(effect Effect[A, E]) {
			if completed || f.waitID != id || f.done {
				return
			}
			completed = true
			if f.resume == nil {
				doneNow = effect.program
				return
			}
			f.wake(effect.program)
		})
		if doneNow != nil {
			return doneNow
		}
		parked := fromProgram[A, E](parkProgram{resume: func(p program) { f.wake(p) }})
		if cleanup.program == nil {
			return parked.program
		}
		return OnInterrupt(parked, func() Effect[any, E] { return cleanup }).program
	}))
}

// Interrupt ends the current fiber with an interruption cause naming the fiber
// itself. It is how a program cancels itself. It is cancellation and not failure:
// the exit is an interruption, and a scope the program holds still releases,
// because an interruption travels down the same path a failure does.
func Interrupt[A, E any]() Effect[A, E] {
	return fromProgram[A, E](stepProgram(func(f *fiber) program {
		return failureProgram{cause: InterruptCause[any](f.id)}
	}))
}

// OnInterrupt runs a finalizer when the fiber is interrupted, and does nothing
// when it is not. It is the cleanup for a cancellation that will not run the rest
// of the program. The finalizer is a thunk for the reason a bracket's release is:
// calling it builds a description, and the description of a step that never runs
// is work nobody asked for.
//
// The finalizer runs masked before the interruption becomes the exit. A cleanup
// failure joins the interruption's reasons: a bug in cleanup must not hide the
// cancellation, and cancellation must not hide a cleanup bug. Effect 4
// internal/effect.ts OnExitImpl and combineFinalizerCause.
func OnInterrupt[A, E any](self Effect[A, E], finalizer func() Effect[any, E]) Effect[A, E] {
	return OnExit(self, func(exit Exit[A, E]) Effect[any, E] {
		if c, failed := exit.Cause(); failed && c.IsInterrupted() {
			return finalizer()
		}
		return Succeed[any, E](nil)
	})
}

// Services is the row of host primitives a computation reads. The host builds the
// row and hands it to Run; the runtime carries the row and never looks an entry
// up by name, so a program cannot ask for a primitive that was not declared. An
// entry is found by its type: a value supplied by provide, nearest one first, or
// the host's own row when that row is itself of the type the program asks for.
type Services any

// Service reads one entry from the row. A provided value wins, then the host,
// then a default from the run's table. Effect 4.0.0 Context.ts get falls back to
// a Reference's default; Layer.ts MemoMap builds that default once. A row with
// no entry and no default is a bug in the host rather than a failure a program
// should handle, so the read dies: a program cannot recover from a host that did
// not supply what it declared.
func Service[T any]() Effect[T, any] {
	w := watching()
	return fromProgram[T, any](stepProgram(func(f *fiber) program {
		if w != nil {
			w.report(Event{Kind: Lookup, Label: reflect.TypeFor[T]().String()})
		}
		for i := len(f.provided) - 1; i >= 0; i-- {
			if v, isEntry := f.provided[i].(T); isEntry {
				return valueProgram{value: v}
			}
		}
		if v, isHost := f.host.(T); isHost {
			return valueProgram{value: v}
		}
		typ := reflect.TypeFor[T]()
		if binding, ok := f.scheduler.defaults.lookup(typ); ok {
			return defaultService[T](f, binding)
		}
		var none T
		return failureProgram{cause: DieCause[any](fmt.Errorf("the row has no service of type %T", none))}
	}))
}

// Provide supplies value as the service of type T for self. The value is visible
// to self and to everything self runs, and to nothing outside it: the row is a
// stack, and provide pushes and pops. It is a bracket over that stack, so a self
// that fails, dies, or is interrupted leaves the row as it found it.
func Provide[A, E, T any](self Effect[A, E], value T) Effect[A, E] {
	return fromProgram[A, E](bind(pushService(value), func(any) program {
		return OnExit(self, func(Exit[A, E]) Effect[any, E] { return fromProgram[any, E](popService()) }).program
	}, nil))
}

func pushService[T any](value T) program {
	return stepProgram(func(f *fiber) program {
		f.provided = append(f.provided, value)
		return valueProgram{value: value}
	})
}

func popService() program {
	return stepProgram(func(f *fiber) program {
		// The row is a stack and every push is bracketed, so the value on top is
		// the one the bracket around this release pushed.
		f.provided = f.provided[:len(f.provided)-1]
		return valueProgram{value: nil}
	})
}

// A program is the untyped body of an Effect, and it is one of four things. The
// value and the error are untyped inside the runtime because Map and FlatMap
// change the value channel at every link and Catch can change the error channel;
// the typed channels come back where a program becomes an Exit.
type program interface {
	isProgram()
}

// valueProgram is a computation that has a value and nothing left to do.
type valueProgram struct{ value any }

// failureProgram is a computation that ended with a cause. The cause is untyped;
// typedCause restores its channel.
type failureProgram struct{ cause Cause[any] }

// stepProgram is one step of work. It returns the program to continue with, which
// is a value, a cause, or a wait.
type stepProgram func(*fiber) program

// parkProgram stops the fiber until the host operation it belongs to calls the
// resume. The resume takes the program to continue with.
type parkProgram struct{ resume func(program) }

func (valueProgram) isProgram()   {}
func (failureProgram) isProgram() {}
func (stepProgram) isProgram()    {}
func (parkProgram) isProgram()    {}

// bind returns a program that runs self and hands what comes out to onValue, or
// what went wrong to onCause. The continuations go on the fiber's stack instead of
// into a nested call, so a chain of flatMaps is a chain of frames on a slice and
// costs no Go stack at all. A nil onCause raises the cause again, which is what
// every continuation but a scope's wants.
func bind(self program, onValue func(any) program, onCause func(Cause[any]) program) program {
	return stepProgram(func(f *fiber) program {
		f.kont = append(f.kont, frame{after: onValue, onCause: onCause})
		return self
	})
}

// fromProgram gives a program its typed Effect. Every constructor ends here: the
// typed API is a shell over a program, and the interpreter only ever sees programs.
func fromProgram[A, E any](p program) Effect[A, E] { return Effect[A, E]{program: p} }

// asValue recovers a typed value from the untyped one the interpreter carries. A
// program built by this package's constructors only puts a value of its own type
// in that slot, so the assertion holds; a value that is a nil interface asserts to
// a nil value of the type asked for, which is the value it carried.
func asValue[A any](v any) A {
	a, _ := v.(A)
	return a
}

// typedValue reports the value of a typed failure, and whether the cause is a
// typed failure at all. The value comes back as the zero E when the failure
// carries a nil error on an interface channel, and the zero is then the value it
// carried.
func typedValue[E any](c Cause[any]) (E, bool) {
	value, ok := c.Typed()
	if !ok {
		var zero E
		return zero, false
	}
	e, _ := value.(E)
	return e, true
}

// resultProgram turns an outcome into the program the interpreter continues with.
// A typed failure becomes a failure program, so it keeps the channel it was given,
// and a defect stays a defect on the way out.
func resultProgram[A, E any](r Result[A, E]) program {
	var next program
	split(r,
		func(v A) { next = valueProgram{value: v} },
		func(e E) { next = failureProgram{cause: FailCause[any](e)} },
	)
	return next
}
