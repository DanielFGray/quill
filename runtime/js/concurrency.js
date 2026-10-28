import { CombineCause, DieCause, FailCause, InterruptCause, Succeeded, Failed } from './cause.js';
import { Suspend, fromProgram, stepProgram, valueProgram, failureProgram, bind } from './effect.js';
import { awaitFibers, startChildNow } from './fork.js';
import { Provide } from './scope.js';

// Concurrency values share Quill's emitted ADT shape: { _tag, ...fields } with
// constructor names Sequential | Bounded | Unbounded | Inherit (design.md#concurrency-argument).
const Sequential = Object.freeze({ _tag: 'Sequential' });
const Unbounded = Object.freeze({ _tag: 'Unbounded' });
const Inherit = Object.freeze({ _tag: 'Inherit' });
const ConcurrencyKey = Symbol('Concurrency');

function positiveBoundedLimit(limit) {
  if (!Number.isSafeInteger(limit) || limit <= 0) {
    throw new RangeError('bounded concurrency requires a positive integer limit');
  }
  return limit;
}

function Bounded(limit) {
  return Object.freeze({ _tag: 'Bounded', limit: positiveBoundedLimit(limit) });
}

function resolveConcurrency(concurrency) {
  switch (concurrency && concurrency._tag) {
    case 'Sequential': return 1;
    case 'Bounded': return positiveBoundedLimit(concurrency.limit);
    case 'Unbounded': return Number.POSITIVE_INFINITY;
    case 'Inherit': return 1;
    default:
      throw new RangeError(
        `unknown concurrency policy: ${concurrency && concurrency._tag}`,
      );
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
  if (Array.isArray(effects)) {
    return collectValues(concurrency, effects.length, (index) => effects[index]);
  }
  // Closed Quill records are plain objects; preserve source labels including
  // reserved JavaScript property names (design.md#all-over-records).
  const keys = Object.keys(effects);
  if (keys.length === 0) {
    return fromProgram(valueProgram({}));
  }
  // Assigning out.__proto__ sets the prototype and makes no own property, so that
  // one label is defined as an own data property. Its index is found once per All.
  const protoIndex = keys.indexOf('__proto__');
  return fromProgram(mapProgram(
    collectValues(concurrency, keys.length, (index) => effects[keys[index]]).program,
    (values) => {
      const out = {};
      for (let index = 0; index < keys.length; index++) {
        if (index === protoIndex) {
          Object.defineProperty(out, '__proto__', { value: values[index], enumerable: true, writable: true, configurable: true });
        } else {
          out[keys[index]] = values[index];
        }
      }
      return out;
    },
  ));
}

function AllResults(concurrency, effects) {
  return collectExits(concurrency, effects.length, (index) => effects[index]);
}

function collectValues(concurrency, count, effectAt) {
  // failFast values write straight into the result array. Effect 4's forEach does
  // the same (out[index] = exit.value) and never builds an Exit per success.
  return runParallel(count, concurrency, effectAt, 'failFast');
}

function collectExits(concurrency, count, effectAt) {
  return fromProgram(mapProgram(runParallel(count, concurrency, effectAt, 'collect').program, (result) => result.exits));
}

function ZipWith(concurrency, left, right, combine) {
  return fromProgram(mapProgram(runPair(concurrency, left, right, 'failFast').program, (values) =>
    combine(values[0], values[1])));
}

// Effect 4.0.0 packages/effect/src/internal/effect.ts race delegates to raceAll: the first success
// wins, while failures accumulate until a success or the last failure.
function Race(concurrency, left, right) {
  return RaceAll(concurrency, [left, right]);
}

function RaceAll(concurrency, effects) {
  return fromProgram(mapProgram(runParallel(effects.length, concurrency, (index) => effects[index], 'firstSuccess').program, (result) =>
    result.winnerExit.value()[0]));
}

function RaceFirst(concurrency, left, right) {
  return fromProgram(mapProgram(runPair(concurrency, left, right, 'firstCompletion').program, (result) =>
    result.winnerExit.value()[0]));
}

function runPair(concurrency, left, right, mode) {
  return runParallel(2, concurrency, (index) => index === 0 ? left : right, mode);
}

function OrDie(self) {
  return fromProgram(bind(self.program,
    (value) => valueProgram(value),
    (cause) => failureProgram(orDieCause(cause))));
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
    const valuesOnly = mode === 'failFast';
    const state = {
      parent,
      effectAt,
      count,
      limit: resolveConcurrency(concurrency._tag === 'Inherit' ? inheritedConcurrency(parent) : concurrency),
      mode: valuesOnly ? 'failFast' : mode,
      valuesOnly,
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
    if ((mode === 'firstSuccess' || mode === 'firstCompletion') && count === 0) return parkOnce(state);
    return pump(state);
  }));
}

// The private service key keeps the policy in the same copied row as other
// fiber-local services; no binding means Sequential.
function inheritedConcurrency(fiber) {
  for (let index = fiber.provided.length - 1; index >= 0; index--) {
    const entry = fiber.provided[index];
    if (entry.key === ConcurrencyKey && entry.value._tag !== 'Inherit') return entry.value;
  }
  return Sequential;
}

// pump matches Effect 4 iterateConcurrent: inline an already-done Effect, run a
// short child on this turn, and park the parent once. While parked, child
// observers call pump again and only resume the parent with a final program.
// Returning null means "stay parked".
function pump(state) {
  if (state.terminal) {
    if (state.active.size > 0) return state.resume !== null ? null : parkOnce(state);
    return finishTerminal(state);
  }

  while (state.active.size < state.limit && state.next < state.count) {
    const index = state.next++;
    const effect = state.effectAt(index);
    const program = effect.program;
    if (program !== null && program !== undefined && program.tag === 'value') {
      applySuccess(state, index, program.value);
      if (state.terminal) break;
      continue;
    }
    if (program !== null && program !== undefined && program.tag === 'failure') {
      applyExit(state, index, Failed(program.cause));
      if (state.terminal) break;
      continue;
    }

    const child = startChildNow(state.parent, effect);
    if (child.done) {
      const [exit] = child.exit();
      applyExit(state, index, exit);
      if (state.terminal) break;
      continue;
    }

    state.active.set(child, index);
    child.addObserver(() => completedChild(state, child));
  }

  if (state.terminal) {
    if (state.active.size > 0) return state.resume !== null ? null : parkOnce(state);
    return finishTerminal(state);
  }
  if (state.active.size > 0) return state.resume !== null ? null : parkOnce(state);
  if (state.next < state.count) return pump(state);
  return finalSuccess(state);
}

// parkOnce is Effect's single callback park: interrupt cleanup reads the live
// active set when the parent is interrupted, not a snapshot from the first wait.
function parkOnce(state) {
  return Suspend((resume) => {
    state.resume = resume;
    return interruptActiveCleanup(state);
  }).program;
}

function interruptActiveCleanup(state) {
  return fromProgram(stepProgram((parent) => {
    const fibers = [...state.active.keys()];
    for (const fiber of fibers) fiber.requestInterrupt(parent.fiberID);
    return awaitFibers(fibers, null);
  }));
}

function completedChild(state, child) {
  const index = state.active.get(child);
  if (index === undefined) return;
  state.active.delete(child);
  const [exit] = child.exit();
  applyExit(state, index, exit);
  // Parent still filling the window on its own stack: it will park or finish.
  if (state.resume === null) return;
  const result = pump(state);
  if (result === null) return;
  const resume = state.resume;
  state.resume = null;
  resume(fromProgram(result));
}

function finalSuccess(state) {
  if (state.mode === 'firstSuccess' && state.winner < 0) return failureProgram(state.failures);
  if (state.valuesOnly) return valueProgram(state.exits);
  return valueProgram({ exits: state.exits, winner: state.winner, winnerExit: state.winnerExit });
}

function applySuccess(state, index, value) {
  if (state.valuesOnly) {
    state.exits[index] = value;
    return;
  }
  applyExit(state, index, Succeeded(value));
}

function applyExit(state, index, exit) {
  if (state.valuesOnly) {
    const [cause, failed] = exit.cause();
    if (failed) {
      completeFailFast(state, cause, true);
      return;
    }
    state.exits[index] = exit.value()[0];
    return;
  }
  state.exits[index] = exit;
  const [cause, failed] = exit.cause();
  switch (state.mode) {
    case 'failFast': completeFailFast(state, cause, failed); break;
    case 'firstSuccess': completeFirstSuccess(state, index, exit, cause, failed); break;
    case 'firstCompletion': completeFirstCompletion(state, index, exit, cause, failed); break;
    case 'collect': break;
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
  if (state.valuesOnly) return valueProgram(state.exits);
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
