package runtime

import (
	"fmt"
	"strings"
)

// Cause is why a computation did not succeed. It keeps three channels apart:
// a typed failure is part of a program's contract, a defect is a bug, and an
// interruption is cancellation. A typed handler can recover from the first
// without swallowing the other two; no reason is converted to another channel.
//
// Effect 4 Cause.ts reasons and internal/effect.ts causeCombine retain a flat
// list rather than a sequential/parallel tree. Sequential and concurrent cleanup
// use the same ordered, deduplicated union, so cleanup cannot erase the body's
// failure. Each Reason owns only its channel's payload; private fields prevent
// callers from mixing channels. An unbuilt Cause reports every channel as false.
type Cause[E any] struct{ reasons []Reason[E] }

// Reason is one failure, defect, or interruption. Its channel owns its payload.
type Reason[E any] struct {
	channel causeChannel
	err     E
	defect  any
	by      FiberID
}
type causeChannel int

const (
	// causeNone is the channel of an unbuilt Reason.
	causeNone causeChannel = iota
	// causeTypedFailure is a failure promised by the typed contract.
	causeTypedFailure
	// causeDefect is a bug outside the typed contract.
	causeDefect
	// causeInterrupt is cancellation with the requesting fiber identifier.
	causeInterrupt
)

// FailCause records the expected error channel promised by the program.
// Only this channel reaches typed handlers, following Effect 4 Cause.ts fail.
func FailCause[E any](e E) Cause[E] {
	return Cause[E]{reasons: []Reason[E]{{channel: causeTypedFailure, err: e}}}
}

// DieCause records a bug outside the typed error contract. Typed handlers
// cannot consume it, following Effect 4 Cause.ts die.
func DieCause[E any](defect any) Cause[E] {
	return Cause[E]{reasons: []Reason[E]{{channel: causeDefect, defect: defect}}}
}

// InterruptCause records which fiber requested cancellation, not a typed
// error. Effect 4 Cause.ts interrupt carries the interrupting fiber identifier.
func InterruptCause[E any](by FiberID) Cause[E] {
	return Cause[E]{reasons: []Reason[E]{{channel: causeInterrupt, by: by}}}
}

// Reasons returns a snapshot of all channels, following Effect 4 Cause.ts
// reasons.
// Copying the registry prevents callers from rewriting the computation's cause.
func (c Cause[E]) Reasons() []Reason[E] { return append([]Reason[E](nil), c.reasons...) }

// IsFailure reports whether this reason is a typed error; a bug is never a typed
// error.
// Effect 4 Cause.ts Fail, Die and Interrupt use separate payloads for this
// reason.
func (r Reason[E]) IsFailure() bool { return r.channel == causeTypedFailure }

// IsDefect reports whether this reason is a bug outside the typed contract.
// Effect 4 Cause.ts Fail, Die and Interrupt use separate payloads for this
// reason.
func (r Reason[E]) IsDefect() bool { return r.channel == causeDefect }

// IsInterrupted reports whether this reason is cancellation rather than an error.
// Effect 4 Cause.ts Fail, Die and Interrupt use separate payloads for this
// reason.
func (r Reason[E]) IsInterrupted() bool { return r.channel == causeInterrupt }

// Typed returns the typed payload only on the failure channel; false
// distinguishes a missing payload from its zero value.
// Effect 4 Cause.ts Fail, Die and Interrupt use separate payloads for this
// reason.
func (r Reason[E]) Typed() (E, bool) { return r.err, r.IsFailure() }

// Defect returns the defect payload only on the bug channel; false means this
// reason belongs to another channel.
// Effect 4 Cause.ts Fail, Die and Interrupt use separate payloads for this
// reason.
func (r Reason[E]) Defect() (any, bool) { return r.defect, r.IsDefect() }

// InterruptedBy returns the requesting fiber only on the cancellation channel;
// false means this reason belongs to another channel.
// Effect 4 Cause.ts Fail, Die and Interrupt use separate payloads for this
// reason.
func (r Reason[E]) InterruptedBy() (FiberID, bool) { return r.by, r.IsInterrupted() }

// IsFailure reports whether any reason is a typed failure, even when other
// channels are also present.
// Effect 4 Cause.ts reasons keeps all channels independently observable.
func (c Cause[E]) IsFailure() bool { _, ok := c.Typed(); return ok }

// IsDefect reports whether any reason is a bug; typed recovery must not swallow
// it.
// Effect 4 Cause.ts reasons keeps all channels independently observable.
func (c Cause[E]) IsDefect() bool { _, ok := c.Defect(); return ok }

// IsInterrupted reports whether any reason requests cancellation, independently
// of other channels.
// Effect 4 Cause.ts reasons keeps all channels independently observable.
func (c Cause[E]) IsInterrupted() bool { _, ok := c.InterruptedBy(); return ok }

// Typed returns the first typed failure, or false; Reasons preserves additional
// failures.
// Effect 4 Cause.ts reasons keeps all channels independently observable.
func (c Cause[E]) Typed() (E, bool) {
	for _, r := range c.reasons {
		if r.IsFailure() {
			return r.err, true
		}
	}
	var zero E
	return zero, false
}

// Defect returns the first defect, or false; Reasons preserves additional
// defects.
// Effect 4 Cause.ts reasons keeps all channels independently observable.
func (c Cause[E]) Defect() (any, bool) {
	for _, r := range c.reasons {
		if r.IsDefect() {
			return r.defect, true
		}
	}
	return nil, false
}

// InterruptedBy returns the first requesting fiber, or false; Reasons preserves
// additional requests.
// Effect 4 Cause.ts reasons keeps all channels independently observable.
func (c Cause[E]) InterruptedBy() (FiberID, bool) {
	for _, r := range c.reasons {
		if r.IsInterrupted() {
			return r.by, true
		}
	}
	return 0, false
}
func (c Cause[E]) String() string {
	parts := make([]string, len(c.reasons))
	for i, r := range c.reasons {
		switch r.channel {
		case causeTypedFailure:
			parts[i] = fmt.Sprintf("typed failure: %v", r.err)
		case causeDefect:
			parts[i] = fmt.Sprintf("defect: %v", r.defect)
		case causeInterrupt:
			parts[i] = fmt.Sprintf("interrupted: fiber %d", r.by)
		}
	}
	if len(parts) == 0 {
		return "no cause"
	}
	return strings.Join(parts, "; ")
}

// CombineCause unions reasons in encounter order without hiding either outcome.
// Like Effect 4 internal/effect.ts causeCombine and dedupeReasons, hash buckets
// limit comparisons and equality resolves collisions. DataEqual is the one data
// equality, so references stay identity leaves and immutable records are
// structural.
func CombineCause[E any](left, right Cause[E]) Cause[E] {
	if len(left.reasons) == 0 {
		return right
	}
	if len(right.reasons) == 0 {
		return left
	}
	type key struct {
		channel causeChannel
		hash    uint64
	}
	buckets := make(map[key][]Reason[E], len(left.reasons)+len(right.reasons))
	reasons := make([]Reason[E], 0, len(left.reasons)+len(right.reasons))
	for _, input := range [][]Reason[E]{left.reasons, right.reasons} {
		for _, reason := range input {
			payload := reason.payload()
			bucketKey := key{reason.channel, hashTokens(dataTokens(payload))}
			duplicate := false
			for _, previous := range buckets[bucketKey] {
				if DataEqual(previous.payload(), payload) {
					duplicate = true
					break
				}
			}
			if !duplicate {
				buckets[bucketKey] = append(buckets[bucketKey], reason)
				reasons = append(reasons, reason)
			}
		}
	}
	return Cause[E]{reasons: reasons}
}
func (r Reason[E]) payload() any {
	switch r.channel {
	case causeTypedFailure:
		return r.err
	case causeDefect:
		return r.defect
	case causeInterrupt:
		return r.by
	}
	return nil
}

// typedCause restores the error channel of each reason carried by the
// interpreter. A typed payload outside E is a bug, so it becomes a defect rather
// than a meaningless typed failure; existing defects and interruptions keep
// their channels. Effect 4 Cause.ts reasons preserves each channel independently.
func typedCause[E any](c Cause[any]) Cause[E] {
	out := Cause[E]{reasons: make([]Reason[E], 0, len(c.reasons))}
	for _, r := range c.reasons {
		reason := Reason[E]{channel: r.channel, defect: r.defect, by: r.by}
		if r.IsFailure() {
			e, ok := r.err.(E)
			if !ok && r.err != nil {
				reason = Reason[E]{channel: causeDefect, defect: fmt.Errorf("a typed failure carried %T, which is not the error channel of this computation", r.err)}
			} else {
				reason.err = e
			}
		}
		out.reasons = append(out.reasons, reason)
	}
	if len(out.reasons) == 0 {
		return DieCause[E](fmt.Errorf("a cause with no channel reached the exit of a computation"))
	}
	return out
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
