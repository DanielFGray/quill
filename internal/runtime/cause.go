package runtime

import "fmt"

// Cause is why a computation did not succeed. It keeps three channels apart, and
// the separation is the reason the type exists: a typed failure is part of a
// program's contract, a defect is a bug, and an interruption is a cancellation.
// Effect v4 keeps the same three channels (Cause.ts: fail, die, interrupt), and a
// program there can handle a failure without swallowing a bug. Nothing here turns
// a defect into a typed failure or the other way round.
//
// The fields are unexported and the constructors are the only way to build a
// cause, so a cause carries a value for its own channel and nothing for the
// other two. A Cause that was never built reports every channel as false, which
// is the honest answer for a value that is not a cause.
type Cause[E any] struct {
	channel causeChannel
	err     E
	defect  any
	by      FiberID
}

type causeChannel int

const (
	// causeNone is the channel of a Cause that no constructor built.
	causeNone causeChannel = iota
	// causeTypedFailure carries E: a failure the program said it could have.
	causeTypedFailure
	// causeDefect carries an arbitrary value: a bug in the program.
	causeDefect
	// causeInterrupt carries the id of a fiber: a cancellation, not an error.
	causeInterrupt
)

// FailCause is the expected channel: a typed failure carrying E. Returning one is
// how a program keeps its promise about what it can fail with, and it is the only
// channel a handler is obliged to deal with.
func FailCause[E any](e E) Cause[E] { return Cause[E]{channel: causeTypedFailure, err: e} }

// DieCause is the bug channel: a defect carrying an arbitrary value. No contract
// mentions a defect, so nothing is obliged to handle one and a typed handler never
// sees it.
func DieCause[E any](defect any) Cause[E] { return Cause[E]{channel: causeDefect, defect: defect} }

// InterruptCause is the cancellation channel: the fiber named by the id was asked
// to stop. Cancellation is not a failure and carries no error value, so it cannot
// be read as a typed error.
func InterruptCause[E any](by FiberID) Cause[E] { return Cause[E]{channel: causeInterrupt, by: by} }

// IsFailure reports whether the cause is a typed failure, the channel a program's
// contract lives in.
func (c Cause[E]) IsFailure() bool { return c.channel == causeTypedFailure }

// IsDefect reports whether the cause is a defect, the channel a bug arrives in. A
// typed handler never sees one, which is the point of keeping the channels apart.
func (c Cause[E]) IsDefect() bool { return c.channel == causeDefect }

// IsInterrupted reports whether the cause is an interruption, the channel a
// cancellation arrives in.
func (c Cause[E]) IsInterrupted() bool { return c.channel == causeInterrupt }

// Typed reports the value a typed failure carries, and false on the other two
// channels. A defect read as a typed failure is a mistake this type makes visible
// instead of hiding.
func (c Cause[E]) Typed() (E, bool) {
	if c.channel != causeTypedFailure {
		var zero E
		return zero, false
	}
	return c.err, true
}

// Defect reports the value a defect carries, and false on the other two channels.
func (c Cause[E]) Defect() (any, bool) {
	if c.channel != causeDefect {
		return nil, false
	}
	return c.defect, true
}

// InterruptedBy reports the fiber an interruption names, and false on the other
// two channels.
func (c Cause[E]) InterruptedBy() (FiberID, bool) {
	if c.channel != causeInterrupt {
		return 0, false
	}
	return c.by, true
}

func (c Cause[E]) String() string {
	switch c.channel {
	case causeTypedFailure:
		return fmt.Sprintf("typed failure: %v", c.err)
	case causeDefect:
		return fmt.Sprintf("defect: %v", c.defect)
	case causeInterrupt:
		return fmt.Sprintf("interrupted: fiber %d", c.by)
	}
	return "no cause"
}

// typedCause restores the error channel of a cause the interpreter carried without
// one. This is the only place the channel comes back: a finished program becomes
// an Exit here and nowhere else. A typed failure whose value is not an E was not
// built by the fiber's own API, which is a bug, and a bug arrives as a defect
// rather than as a typed failure that would mean nothing to the caller.
func typedCause[E any](c Cause[any]) Cause[E] {
	switch c.channel {
	case causeTypedFailure:
		if e, ok := c.err.(E); ok {
			return FailCause(e)
		}
		return DieCause[E](fmt.Errorf("a typed failure carried %T, which is not the error channel of this computation", c.err))
	case causeDefect:
		return DieCause[E](c.defect)
	case causeInterrupt:
		return InterruptCause[E](c.by)
	}
	return DieCause[E](fmt.Errorf("a cause with no channel reached the exit of a computation"))
}

// Result is one of two things: a value, or a typed failure carrying E. It is what
// a plain Go function returns when it can fail, and what a host operation reports
// when it wakes a parked fiber. It is a sum and not a pair of fields because a
// pair of fields cannot tell a failure carrying the zero value of the error type
// from a success, which is the trap a plain func() (A, E) leaves open.
type Result[A, E any] interface {
	isResult()
}

type resolved[A, E any] struct{ value A }

type rejected[A, E any] struct{ err E }

func (resolved[A, E]) isResult() {}
func (rejected[A, E]) isResult() {}

// Ok is a result with a value.
func Ok[A, E any](a A) Result[A, E] { return resolved[A, E]{value: a} }

// Err is a result with a typed failure.
func Err[A, E any](e E) Result[A, E] { return rejected[A, E]{err: e} }

// split destructures a result by handing each case to the function for it. It is
// the only place the two cases are matched, and exactly one function is called.
func split[A, E any](r Result[A, E], onValue func(A), onFailure func(E)) {
	switch r := r.(type) {
	case resolved[A, E]:
		onValue(r.value)
	case rejected[A, E]:
		onFailure(r.err)
	}
}

// Exit is the whole result of a computation: a value, or a cause. There are two
// cases and no third, and a failed computation has no value to read. A nil cause
// is a success, so the constructors are the only way to build one.
type Exit[A, E any] struct {
	value A
	cause *Cause[E]
}

// Succeeded is the exit of a computation that produced a value.
func Succeeded[A, E any](a A) Exit[A, E] { return Exit[A, E]{value: a} }

// Failed is the exit of a computation that ended with a cause: a typed failure, a
// defect, or an interruption.
func Failed[A, E any](c Cause[E]) Exit[A, E] { return Exit[A, E]{cause: &c} }

// IsSuccess reports whether the computation produced a value.
func (e Exit[A, E]) IsSuccess() bool { return e.cause == nil }

// Value reports the value, and false when the computation failed. There is no
// value to read from a failure, and no zero value standing in for one.
func (e Exit[A, E]) Value() (A, bool) {
	if e.cause != nil {
		var zero A
		return zero, false
	}
	return e.value, true
}

// Cause reports the cause, and false when the computation succeeded.
func (e Exit[A, E]) Cause() (Cause[E], bool) {
	if e.cause == nil {
		var zero Cause[E]
		return zero, false
	}
	return *e.cause, true
}
