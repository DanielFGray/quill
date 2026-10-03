package runtime

// Deferred is a one-shot cell containing an Effect. Waiters resume with that
// Effect, as in Effect 4.0.0 packages/effect/src/Deferred.ts.
type Deferred[A, E any] struct {
	effect  *Effect[A, E]
	resumes []*deferredResume[A, E]
}

type deferredResume[A, E any] struct{ resume Done[A, E] }

// NewDeferred allocates an empty cell synchronously. Effect 4.0.0
// packages/effect/src/Deferred.ts makeUnsafe.
func NewDeferred[A, E any]() *Deferred[A, E] { return &Deferred[A, E]{} }

// MakeDeferred creates an empty cell in an Effect workflow. Effect 4.0.0
// packages/effect/src/Deferred.ts make.
func MakeDeferred[A, E any]() Effect[*Deferred[A, E], any] {
	return Sync(func() Result[*Deferred[A, E], any] { return Ok[*Deferred[A, E], any](NewDeferred[A, E]()) })
}

// Await resumes with the completed Effect. Callback cleanup unregisters only
// the interrupted waiter. Effect 4.0.0 packages/effect/src/Deferred.ts await.
func (d *Deferred[A, E]) Await() Effect[A, E] {
	return Callback(func(resume Done[A, E]) Effect[any, E] {
		if d.effect != nil {
			resume(*d.effect)
			return Effect[any, E]{}
		}
		waiter := &deferredResume[A, E]{resume: resume}
		d.resumes = append(d.resumes, waiter)
		return Sync(func() Result[any, E] {
			d.remove(waiter)
			return Ok[any, E](nil)
		})
	})
}

// Done attempts to complete from an already computed Exit. Effect 4.0.0
// packages/effect/src/Deferred.ts done and doneUnsafe.
func (d *Deferred[A, E]) Done(exit Exit[A, E]) Effect[bool, E] {
	return d.complete(fromProgram[A, E](exitProgram(exit)))
}

func (d *Deferred[A, E]) Succeed(value A) Effect[bool, E] {
	return d.Done(Succeeded[A, E](value))
}

func (d *Deferred[A, E]) Fail(error E) Effect[bool, E] {
	return d.Done(Failed[A, E](FailCause[E](error)))
}

func (d *Deferred[A, E]) FailCause(cause Cause[E]) Effect[bool, E] {
	return d.Done(Failed[A, E](cause))
}

func (d *Deferred[A, E]) Die(defect any) Effect[bool, E] {
	return d.Done(Failed[A, E](DieCause[E](defect)))
}

func (d *Deferred[A, E]) Interrupt() Effect[bool, E] {
	return fromProgram[bool, E](stepProgram(func(f *fiber) program {
		return d.completeProgram(fromProgram[A, E](failureProgram{cause: InterruptCause[any](f.id)}))
	}))
}

// Poll returns the completion Effect and false before completion. Effect
// 4.0.0 packages/effect/src/Deferred.ts poll.
func (d *Deferred[A, E]) Poll() Effect[*Effect[A, E], any] {
	return Sync(func() Result[*Effect[A, E], any] { return Ok[*Effect[A, E], any](d.effect) })
}

func (d *Deferred[A, E]) IsDone() Effect[bool, any] {
	return Sync(func() Result[bool, any] { return Ok[bool, any](d.effect != nil) })
}

func (d *Deferred[A, E]) complete(effect Effect[A, E]) Effect[bool, E] {
	return fromProgram[bool, E](stepProgram(func(*fiber) program { return d.completeProgram(effect) }))
}

func (d *Deferred[A, E]) completeProgram(effect Effect[A, E]) program {
	if d.effect != nil {
		return valueProgram{value: false}
	}
	d.effect = &effect
	resumes := d.resumes
	d.resumes = nil
	for _, waiter := range resumes {
		waiter.resume(effect)
	}
	return valueProgram{value: true}
}

func (d *Deferred[A, E]) remove(target *deferredResume[A, E]) {
	for i, waiter := range d.resumes {
		if waiter == target {
			copy(d.resumes[i:], d.resumes[i+1:])
			d.resumes[len(d.resumes)-1] = nil
			d.resumes = d.resumes[:len(d.resumes)-1]
			return
		}
	}
}
