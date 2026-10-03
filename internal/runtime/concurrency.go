package runtime

type concurrencyMode uint8

const (
	sequentialConcurrency concurrencyMode = iota
	boundedConcurrency
	unboundedConcurrency
	inheritedConcurrency
)

// Concurrency is the execution policy for list and zip combinators. The zero
// value is Sequential. Effect 4.0.0 Types.ts Concurrency and internal/effect.ts
// resolveConcurrency supply the bounded/unbounded mechanics; Inherit and its
// fiber-scoped default follow D59.3. Bounded limits are positive, and private
// fields keep invalid modes out of programs.
type Concurrency struct {
	mode  concurrencyMode
	limit int
}

// Sequential runs one effect at a time.
func Sequential() Concurrency { return Concurrency{mode: sequentialConcurrency} }

// Unbounded starts every available effect without a limit.
func Unbounded() Concurrency { return Concurrency{mode: unboundedConcurrency} }

// Inherit reads the default set by WithConcurrency on the current fiber.
func Inherit() Concurrency { return Concurrency{mode: inheritedConcurrency} }

// Bounded runs no more than limit effects at once. A non-positive limit is
// invalid, so construction panics instead of silently changing the policy.
func Bounded(limit int) Concurrency {
	if limit <= 0 {
		panic("bounded concurrency requires a positive limit")
	}
	return Concurrency{mode: boundedConcurrency, limit: limit}
}

func (c Concurrency) resolved() int {
	switch c.mode {
	case sequentialConcurrency:
		return 1
	case boundedConcurrency:
		return c.limit
	case unboundedConcurrency:
		return int(^uint(0) >> 1)
	default:
		return 1
	}
}

// WithConcurrency sets the current fiber's default for combinators that use
// Inherit, then restores the prior value on every exit.
func WithConcurrency[A, E any](concurrency Concurrency, self Effect[A, E]) Effect[A, E] {
	return Provide(self, concurrency)
}

type parallelMode uint8

const (
	failFast parallelMode = iota
	collectResults
	firstSuccess
	firstCompletion
)

// Never is the empty typed-failure channel returned by OrDie. The unexported
// method seals it so callers can name the channel but cannot create a value.
type Never interface {
	never()
}

type parallelResult[E any] struct {
	exits      []Exit[any, E]
	winner     int
	winnerExit Exit[any, E]
}

type parallelState[E any] struct {
	parent        *fiber
	effectAt      func(int) Effect[any, E]
	count         int
	limit         int
	mode          parallelMode
	next          int
	active        map[*Fiber[any, E]]int
	exits         []Exit[any, E]
	winner        int
	winnerExit    Exit[any, E]
	terminal      bool
	terminalCause Cause[E]
	cleanupCause  Cause[E]
	failures      Cause[E]
	resume        Done[parallelResult[E], E]
}

// ForEach applies f to each input and keeps results in input order. A failed
// item stops new work, interrupts started siblings, and waits for their cleanup.
// Effect 4.0.0 internal/effect.ts forEach, resolveConcurrency and iterateConcurrentImpl.
func ForEach[A, B, E any](concurrency Concurrency, items []A, f func(A, int) Effect[B, E]) Effect[[]B, E] {
	return collectValues(concurrency, len(items), func(index int) Effect[B, E] {
		return f(items[index], index)
	})
}

// ForEachResults runs every mapped effect and returns its Exit at the matching
// input index. An item failure is data; an interruption of the parent still
// cancels the whole operation through normal fiber supervision.
func ForEachResults[A, B, E any](concurrency Concurrency, items []A, f func(A, int) Effect[B, E]) Effect[[]Exit[B, E], E] {
	return collectExits(concurrency, len(items), func(index int) Effect[B, E] {
		return f(items[index], index)
	})
}

// All runs a list of effects and returns their values in input order. A failure
// interrupts started effects and leaves later effects unstarted.
// Effect 4.0.0 internal/effect.ts all and forEach.
func All[A, E any](concurrency Concurrency, effects []Effect[A, E]) Effect[[]A, E] {
	return collectValues(concurrency, len(effects), func(index int) Effect[A, E] {
		return effects[index]
	})
}

// AllResults runs every effect and returns each exit in input order.
// Effect 4.0.0 internal/effect.ts all with mode "result".
func AllResults[A, E any](concurrency Concurrency, effects []Effect[A, E]) Effect[[]Exit[A, E], E] {
	return collectExits(concurrency, len(effects), func(index int) Effect[A, E] {
		return effects[index]
	})
}

func collectValues[A, E any](concurrency Concurrency, count int, effectAt func(int) Effect[A, E]) Effect[[]A, E] {
	return Map(runParallel(count, concurrency, func(index int) Effect[any, E] {
		return widen(effectAt(index))
	}, failFast), func(result parallelResult[E]) []A {
		values := make([]A, len(result.exits))
		for i, exit := range result.exits {
			value, _ := exit.Value()
			values[i] = asValue[A](value)
		}
		return values
	})
}

func collectExits[A, E any](concurrency Concurrency, count int, effectAt func(int) Effect[A, E]) Effect[[]Exit[A, E], E] {
	return Map(runParallel(count, concurrency, func(index int) Effect[any, E] {
		return widen(effectAt(index))
	}, collectResults), func(result parallelResult[E]) []Exit[A, E] {
		out := make([]Exit[A, E], len(result.exits))
		for i, exit := range result.exits {
			out[i] = castExit[A](exit)
		}
		return out
	})
}

func widen[A, E any](self Effect[A, E]) Effect[any, E] {
	return Map(self, func(value A) any { return value })
}

// ZipWith combines the values of two effects. The same concurrency policy used
// by list operations controls whether their executions can overlap.
// Effect 4.0.0 internal/effect.ts zipWith.
func ZipWith[A, B, C, E any](concurrency Concurrency, left Effect[A, E], right Effect[B, E], combine func(A, B) C) Effect[C, E] {
	return Map(runPair(concurrency, widen(left), widen(right), failFast), func(result parallelResult[E]) C {
		leftValue, _ := result.exits[0].Value()
		rightValue, _ := result.exits[1].Value()
		return combine(asValue[A](leftValue), asValue[B](rightValue))
	})
}

// Race returns the first successful value. A failure does not finish the race
// while another effect can still succeed; all failure reasons are kept if they
// all fail. The value type is shared by both effects, as Quill unions name cases.
// Effect 4.0.0 internal/effect.ts race delegates to raceAll.
func Race[A, E any](concurrency Concurrency, left, right Effect[A, E]) Effect[A, E] {
	return RaceAll(concurrency, []Effect[A, E]{left, right})
}

// RaceAll returns the first successful value. If every effect fails, the exit
// contains every distinct reason. Once a success wins, started losers are
// interrupted and awaited; unstarted effects are skipped.
// Effect 4.0.0 internal/effect.ts raceAll.
func RaceAll[A, E any](concurrency Concurrency, effects []Effect[A, E]) Effect[A, E] {
	return Map(runParallel(len(effects), concurrency, func(index int) Effect[any, E] {
		return widen(effects[index])
	}, firstSuccess), func(result parallelResult[E]) A {
		value, _ := result.winnerExit.Value()
		return asValue[A](value)
	})
}

// RaceFirst returns the first exit, success or failure, and interrupts the other
// side. Both effects have one value type so the result needs no union wrapper.
// Effect 4.0.0 internal/effect.ts raceFirst delegates to raceAllFirst.
func RaceFirst[A, E any](concurrency Concurrency, left, right Effect[A, E]) Effect[A, E] {
	return Map(runPair(concurrency, widen(left), widen(right), firstCompletion), func(result parallelResult[E]) A {
		value, _ := result.winnerExit.Value()
		return asValue[A](value)
	})
}

func runPair[E any](concurrency Concurrency, left, right Effect[any, E], mode parallelMode) Effect[parallelResult[E], E] {
	return runParallel(2, concurrency, func(index int) Effect[any, E] {
		if index == 0 {
			return left
		}
		return right
	}, mode)
}

func runParallel[E any](count int, concurrency Concurrency, effectAt func(int) Effect[any, E], mode parallelMode) Effect[parallelResult[E], E] {
	return fromProgram[parallelResult[E], E](stepProgram(func(parent *fiber) program {
		if concurrency.mode == inheritedConcurrency {
			concurrency = inheritedConcurrencyFromContext(parent)
		}
		limit := concurrency.resolved()
		state := &parallelState[E]{
			parent:   parent,
			effectAt: effectAt,
			count:    count,
			limit:    limit,
			mode:     mode,
			active:   make(map[*Fiber[any, E]]int),
			exits:    make([]Exit[any, E], count),
			winner:   -1,
		}
		if (mode == firstSuccess || mode == firstCompletion) && count == 0 {
			return state.wait()
		}
		return state.pump()
	}))
}

// Inherit is a service in the provided row, so forks copy the setting together
// with the rest of their context. Without a binding the policy is Sequential.
func inheritedConcurrencyFromContext(f *fiber) Concurrency {
	for i := len(f.provided) - 1; i >= 0; i-- {
		if concurrency, ok := f.provided[i].(Concurrency); ok {
			if concurrency.mode != inheritedConcurrency {
				return concurrency
			}
		}
	}
	return Sequential()
}

func castExit[A, E any](exit Exit[any, E]) Exit[A, E] {
	if cause, failed := exit.Cause(); failed {
		return Failed[A, E](cause)
	}
	value, _ := exit.Value()
	return Succeeded[A, E](asValue[A](value))
}

func (s *parallelState[E]) pump() program {
	if s.terminal {
		if len(s.active) > 0 {
			return s.wait()
		}
		return s.finishTerminal()
	}
	for len(s.active) < s.limit && s.next < s.count {
		index := s.next
		s.next++
		child := startChild(s.parent, s.effectAt(index), true)
		s.active[child] = index
		child.addObserver(func(Exit[any, any]) { s.completedChild(child) })
	}
	if len(s.active) > 0 {
		return s.wait()
	}
	if s.next < s.count {
		return s.pump()
	}
	if s.mode == firstSuccess && s.winner < 0 {
		return failureProgram{cause: Cause[any]{reasons: eraseReasons(s.failures.Reasons())}}
	}
	return valueProgram{value: parallelResult[E]{exits: s.exits, winner: s.winner, winnerExit: s.winnerExit}}
}

func (s *parallelState[E]) wait() program {
	return Callback[parallelResult[E], E](func(resume Done[parallelResult[E], E]) Effect[any, E] {
		s.resume = resume
		fibers := make([]FiberHandle, 0, len(s.active))
		for child := range s.active {
			fibers = append(fibers, child)
		}
		return InterruptAll[E](fibers...)
	}).program
}

func (s *parallelState[E]) completedChild(child *Fiber[any, E]) {
	index, wasActive := s.active[child]
	if !wasActive {
		return
	}
	delete(s.active, child)
	exit, _ := child.Exit()
	s.exits[index] = exit
	failed := !exit.IsSuccess()

	switch s.mode {
	case collectResults:
	case failFast:
		if failed {
			cause, _ := exit.Cause()
			if !s.terminal {
				s.terminal = true
				s.terminalCause = cause
				s.interruptActive()
			} else {
				s.cleanupCause = CombineCause(s.cleanupCause, withoutInterruptions(cause))
			}
		}
	case firstSuccess:
		if !s.terminal && exit.IsSuccess() {
			s.terminal = true
			s.winner = index
			s.winnerExit = exit
			s.interruptActive()
		} else if !s.terminal && failed {
			cause, _ := exit.Cause()
			s.failures = CombineCause(s.failures, cause)
		} else if s.terminal && failed {
			cause, _ := exit.Cause()
			s.cleanupCause = CombineCause(s.cleanupCause, withoutInterruptions(cause))
		}
	case firstCompletion:
		if !s.terminal {
			s.terminal = true
			s.winner = index
			s.winnerExit = exit
			if failed {
				s.terminalCause, _ = exit.Cause()
			}
			s.interruptActive()
		} else if failed {
			cause, _ := exit.Cause()
			s.cleanupCause = CombineCause(s.cleanupCause, withoutInterruptions(cause))
		}
	}
	if s.resume != nil {
		resume := s.resume
		s.resume = nil
		resume(fromProgram[parallelResult[E], E](stepProgram(func(*fiber) program { return s.pump() })))
	}
}

func (s *parallelState[E]) interruptActive() {
	for child := range s.active {
		child.requestInterrupt(s.parent.id)
	}
}

func (s *parallelState[E]) finishTerminal() program {
	if s.mode == failFast {
		cause := CombineCause(s.terminalCause, s.cleanupCause)
		return failureProgram{cause: Cause[any]{reasons: eraseReasons(cause.Reasons())}}
	}
	if s.mode == firstCompletion && !s.winnerExit.IsSuccess() {
		cause := CombineCause(s.terminalCause, s.cleanupCause)
		return failureProgram{cause: Cause[any]{reasons: eraseReasons(cause.Reasons())}}
	}
	if len(s.cleanupCause.reasons) > 0 {
		return failureProgram{cause: Cause[any]{reasons: eraseReasons(s.cleanupCause.Reasons())}}
	}
	return valueProgram{value: parallelResult[E]{exits: s.exits, winner: s.winner, winnerExit: s.winnerExit}}
}

func withoutInterruptions[E any](cause Cause[E]) Cause[E] {
	reasons := make([]Reason[E], 0, len(cause.reasons))
	for _, reason := range cause.reasons {
		if !reason.IsInterrupted() {
			reasons = append(reasons, reason)
		}
	}
	return Cause[E]{reasons: reasons}
}

// OrDie changes typed failures to defects, so callers can choose explicitly to
// crash when a failure reaches them. Effect 4.0.0 internal/effect.ts orDie.
func OrDie[A, E any](self Effect[A, E]) Effect[A, Never] {
	return fromProgram[A, Never](bind(self.program,
		func(value any) program { return valueProgram{value: value} },
		func(cause Cause[any]) program {
			reasons := cause.Reasons()
			for i := range reasons {
				if reasons[i].IsFailure() {
					reasons[i] = Reason[any]{channel: causeDefect, defect: reasons[i].err}
				}
			}
			var converted Cause[any]
			for _, reason := range reasons {
				converted = CombineCause(converted, Cause[any]{reasons: []Reason[any]{reason}})
			}
			return failureProgram{cause: converted}
		},
	))
}
