import { CombineCause, DieCause, FailCause, InterruptCause } from './cause.js';
import { Suspend, fromProgram, stepProgram, valueProgram, failureProgram, bind } from './effect.js';
import { InterruptAll, startChild } from './fork.js';
import { Provide } from './scope.js';

const Sequential = Object.freeze({ tag: 'sequential' });
const Unbounded = Object.freeze({ tag: 'unbounded' });
const Inherit = Object.freeze({ tag: 'inherit' });
const ConcurrencyKey = Symbol('Concurrency');

function Bounded(limit) {
  if (!Number.isSafeInteger(limit) || limit <= 0) {
    throw new RangeError('bounded concurrency requires a positive integer limit');
  }
  return Object.freeze({ tag: 'bounded', limit });
}

function resolveConcurrency(concurrency) {
  switch (concurrency.tag) {
    case 'sequential': return 1;
    case 'bounded': return concurrency.limit;
    case 'unbounded': return Number.POSITIVE_INFINITY;
    case 'inherit': return 1;
    default: return 1;
  }
}

function WithConcurrency(concurrency, self) {
  return Provide(self, ConcurrencyKey, concurrency);
}

function ForEach(concurrency, items, f) {
  return collectValues(concurrency, items.length, (index) => f(items[index], index));
}

function ForEachResults(concurrency, items, f) {
  return collectExits(concurrency, items.length, (index) => f(items[index], index));
}

function All(concurrency, effects) {
  return collectValues(concurrency, effects.length, (index) => effects[index]);
}

function AllResults(concurrency, effects) {
  return collectExits(concurrency, effects.length, (index) => effects[index]);
}

function collectValues(concurrency, count, effectAt) {
  return fromProgram(mapProgram(runParallel(count, concurrency, (index) => MapToAny(effectAt(index)), 'failFast').program, (result) =>
    result.exits.map((exit) => exit.value()[0])));
}

function collectExits(concurrency, count, effectAt) {
  return fromProgram(mapProgram(runParallel(count, concurrency, (index) => MapToAny(effectAt(index)), 'collect').program, (result) => result.exits));
}

function ZipWith(concurrency, left, right, combine) {
  return fromProgram(mapProgram(runPair(concurrency, left, right, 'failFast').program, (result) =>
    combine(result.exits[0].value()[0], result.exits[1].value()[0])));
}

// Effect 4.0.0 packages/effect/src/internal/effect.ts race delegates to raceAll: the first success
// wins, while failures accumulate until a success or the last failure.
function Race(concurrency, left, right) {
  return RaceAll(concurrency, [left, right]);
}

function RaceAll(concurrency, effects) {
  return fromProgram(mapProgram(runParallel(effects.length, concurrency, (index) => MapToAny(effects[index]), 'firstSuccess').program, (result) =>
    result.winnerExit.value()[0]));
}

function RaceFirst(concurrency, left, right) {
  return fromProgram(mapProgram(runPair(concurrency, left, right, 'firstCompletion').program, (result) =>
    result.winnerExit.value()[0]));
}

function runPair(concurrency, left, right, mode) {
  return runParallel(2, concurrency, (index) => index === 0 ? MapToAny(left) : MapToAny(right), mode);
}

function OrDie(self) {
  return fromProgram(bind(self.program,
    (value) => valueProgram(value),
    (cause) => failureProgram(orDieCause(cause))));
}

function MapToAny(effect) {
  return fromProgram(mapProgram(effect.program, (value) => value));
}

function mapProgram(program, f) {
  return {
    tag: 'step',
    run(fiber) {
      fiber.kont.push({ after: (value) => valueProgram(f(value)), onCause: null });
      return program;
    },
  };
}

function combineMaybe(left, right) {
  if (left === null) return right;
  if (right === null) return left;
  return CombineCause(left, right);
}

function orDieCause(cause) {
  let out = null;
  for (const reason of cause.reasons()) {
    const next = reason.tag === 'Fail'
      ? DieCause(reason.error)
      : reason.tag === 'Die'
        ? DieCause(reason.defect)
        : InterruptCause(reason.by);
    out = combineMaybe(out, next);
  }
  return out;
}

function withoutInterruptions(cause) {
  let out = null;
  for (const reason of cause.reasons()) {
    if (reason.tag === 'Interrupt') continue;
    const next = reason.tag === 'Fail' ? FailCause(reason.error) : DieCause(reason.defect);
    out = combineMaybe(out, next);
  }
  return out;
}

function runParallel(count, concurrency, effectAt, mode) {
  return fromProgram(stepProgram((parent) => {
    const state = {
      parent,
      effectAt,
      count,
      limit: resolveConcurrency(concurrency.tag === 'inherit' ? inheritedConcurrency(parent) : concurrency),
      mode,
      next: 0,
      active: new Map(),
      exits: new Array(count),
      winner: -1,
      winnerExit: null,
      terminal: false,
      terminalCause: null,
      cleanupCause: null,
      failures: null,
      resume: null,
    };
    if ((mode === 'firstSuccess' || mode === 'firstCompletion') && count === 0) return wait(state);
    return pump(state);
  }));
}

// The private service key keeps the policy in the same copied row as other
// fiber-local services; no binding means Sequential.
function inheritedConcurrency(fiber) {
  for (let index = fiber.provided.length - 1; index >= 0; index--) {
    const entry = fiber.provided[index];
    if (entry.key === ConcurrencyKey && entry.value.tag !== 'inherit') return entry.value;
  }
  return Sequential;
}

function pump(state) {
  if (state.terminal) {
    if (state.active.size > 0) return wait(state);
    return finishTerminal(state);
  }

  while (state.active.size < state.limit && state.next < state.count) {
    const index = state.next++;
    const child = startChild(state.parent, state.effectAt(index));
    state.active.set(child, index);
    child.addObserver(() => completedChild(state, child));
  }

  if (state.active.size > 0) return wait(state);
  if (state.next < state.count) return pump(state);
  if (state.mode === 'firstSuccess' && state.winner < 0) return failureProgram(state.failures);
  return valueProgram({ exits: state.exits, winner: state.winner, winnerExit: state.winnerExit });
}

// A combinator waits on its own children, which the machine resolves as they
// finish, so this is a machine wait rather than a host operation.
function wait(state) {
  return Suspend((resume) => {
    state.resume = resume;
    return InterruptAll(...state.active.keys());
  }).program;
}

function completedChild(state, child) {
  const index = state.active.get(child);
  if (index === undefined) return;
  state.active.delete(child);
  const [exit] = child.exit();
  state.exits[index] = exit;
  const [cause, failed] = exit.cause();

  switch (state.mode) {
    case 'failFast': completeFailFast(state, cause, failed); break;
    case 'firstSuccess': completeFirstSuccess(state, index, exit, cause, failed); break;
    case 'firstCompletion': completeFirstCompletion(state, index, exit, cause, failed); break;
  }
  if (state.resume !== null) {
    const resume = state.resume;
    state.resume = null;
    resume(fromProgram(stepProgram(() => pump(state))));
  }
}

function completeFailFast(state, cause, failed) {
  if (!failed) return;
  if (state.terminal) {
    state.cleanupCause = combineMaybe(state.cleanupCause, withoutInterruptions(cause));
    return;
  }
  state.terminal = true;
  state.terminalCause = cause;
  interruptActive(state);
}

function completeFirstSuccess(state, index, exit, cause, failed) {
  if (state.terminal) {
    if (failed) state.cleanupCause = combineMaybe(state.cleanupCause, withoutInterruptions(cause));
    return;
  }
  if (failed) {
    state.failures = combineMaybe(state.failures, cause);
    return;
  }
  state.terminal = true;
  state.winner = index;
  state.winnerExit = exit;
  interruptActive(state);
}

function completeFirstCompletion(state, index, exit, cause, failed) {
  if (state.terminal) {
    if (failed) state.cleanupCause = combineMaybe(state.cleanupCause, withoutInterruptions(cause));
    return;
  }
  state.terminal = true;
  state.winner = index;
  state.winnerExit = exit;
  state.terminalCause = failed ? cause : null;
  interruptActive(state);
}

function interruptActive(state) {
  for (const child of state.active.keys()) child.requestInterrupt(state.parent.fiberID);
}

function finishTerminal(state) {
  if (state.mode === 'failFast') {
    return failureProgram(combineMaybe(state.terminalCause, state.cleanupCause));
  }
  if (state.mode === 'firstCompletion' && !state.winnerExit.isSuccess()) {
    return failureProgram(combineMaybe(state.terminalCause, state.cleanupCause));
  }
  if (state.cleanupCause !== null) return failureProgram(state.cleanupCause);
  return valueProgram({ exits: state.exits, winner: state.winner, winnerExit: state.winnerExit });
}

export {
  Sequential,
  Bounded,
  Unbounded,
  Inherit,
  WithConcurrency,
  ForEach,
  ForEachResults,
  All,
  AllResults,
  ZipWith,
  Race,
  RaceAll,
  RaceFirst,
  OrDie,
};
