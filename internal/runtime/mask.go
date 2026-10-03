package runtime

// Restore remembers the interruptibility at entry, including an enclosing mask.
// Effect 4 internal/effect.ts uninterruptibleMask uses identity when already masked.
type Restore struct{ interruptible bool }

// Apply runs self at the interruptibility captured on mask entry, then restores
// the surrounding region. A nested mask therefore cannot accidentally unmask its
// caller. Effect 4 internal/effect.ts uninterruptibleMask supplies this restore.
func (r Restore) Apply[A, E any](self Effect[A, E]) Effect[A, E] {
	return fromProgram[A, E](masked(self.program, r.interruptible))
}

// Uninterruptible defers interruption through self, including suspension and
// cleanup. The pending request is delivered when interruptibility resumes rather
// than discarded. Effect 4 internal/effect.ts uninterruptible and SetInterruptible.
func Uninterruptible[A, E any](self Effect[A, E]) Effect[A, E] {
	return fromProgram[A, E](masked(self.program, false))
}

// Interruptible permits interruption through self, then restores the enclosing
// mask. It can explicitly reopen a masked region, following Effect 4
// internal/effect.ts interruptible and SetInterruptible.
func Interruptible[A, E any](self Effect[A, E]) Effect[A, E] {
	return fromProgram[A, E](masked(self.program, true))
}

// UninterruptibleMask masks body and supplies its entry interruptibility as
// Restore. Acquisition and finalizer registration can be atomic while use remains
// interruptible. Effect 4 internal/effect.ts uninterruptibleMask.
func UninterruptibleMask[A, E any](body func(Restore) Effect[A, E]) Effect[A, E] {
	return fromProgram[A, E](stepProgram(func(f *fiber) program {
		restore := Restore{interruptible: !f.masked}
		return masked(stepProgram(func(*fiber) program { return body(restore).program }), false)
	}))
}
func masked(body program, interruptible bool) program {
	return stepProgram(func(f *fiber) program {
		previous := f.masked
		if previous == !interruptible {
			return body
		}
		f.masked = !interruptible
		restore := func(outcome program) program { f.masked = previous; return f.deliverInterrupt(outcome) }
		f.onLeave(restore)
		return f.deliverInterrupt(body)
	})
}
