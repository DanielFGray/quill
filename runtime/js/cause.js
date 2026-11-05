import { DataEqual, dataTokens, hashTokens } from './data.js';

const BUILT = Symbol('cause constructors');
// Cause keeps typed errors, bugs and cancellation in separate channels so typed
// recovery cannot swallow a defect or interruption. Each reason owns its channel's
// payload; the immutable list preserves every failure when cleanup also fails.
// Effect 4.0.0 packages/effect/src/Cause.ts reasons and internal/effect.ts causeCombine use a flat union,
// with the same ordered deduplication for sequential and concurrent composition.
class Cause {
  #reasons;
  constructor(token, reasons) {
    if (token !== BUILT) throw new TypeError('a cause is built by FailCause, DieCause or InterruptCause');
    this.#reasons = Object.freeze(reasons);
  }
  // reasons returns the immutable registry; callers cannot rewrite the cause.
  // Effect 4.0.0 packages/effect/src/Cause.ts reasons keeps all channels independently observable.
  reasons() { return this.#reasons; }
  // isFailure reports any typed failure, independently of the other channels.
  // Effect 4.0.0 packages/effect/src/Cause.ts reasons keeps all channels independently observable.
  isFailure() { return this.#reasons.some((r) => r.tag === 'Fail'); }
  // isDefect reports any bug; typed recovery must not swallow it.
  // Effect 4.0.0 packages/effect/src/Cause.ts reasons keeps all channels independently observable.
  isDefect() { return this.#reasons.some((r) => r.tag === 'Die'); }
  // isInterrupted reports any cancellation, independently of typed errors or bugs.
  // Effect 4.0.0 packages/effect/src/Cause.ts reasons keeps all channels independently observable.
  isInterrupted() { return this.#reasons.some((r) => r.tag === 'Interrupt'); }
  // typed returns the first typed error and its presence; reasons retains the rest.
  // Effect 4.0.0 packages/effect/src/Cause.ts reasons keeps all channels independently observable.
  typed() { const r = this.#reasons.find((r) => r.tag === 'Fail'); return r ? [r.error, true] : [undefined, false]; }
  // defect returns the first bug and its presence; reasons retains the rest.
  // Effect 4.0.0 packages/effect/src/Cause.ts reasons keeps all channels independently observable.
  defect() { const r = this.#reasons.find((r) => r.tag === 'Die'); return r ? [r.defect, true] : [undefined, false]; }
  // interruptedBy returns the first requesting fiber and its presence; reasons retains the rest.
  // Effect 4.0.0 packages/effect/src/Cause.ts reasons keeps all channels independently observable.
  interruptedBy() { const r = this.#reasons.find((r) => r.tag === 'Interrupt'); return r ? [r.by, true] : [undefined, false]; }
  toString() {
    if (this.#reasons.length === 0) return 'no cause';
    return this.#reasons.map((r) => {
      if (r.tag === 'Fail') return 'typed failure: ' + r.error;
      if (r.tag === 'Die') return 'defect: ' + DefectText(r.defect);
      // Constructors admit only these three channels, so the remaining reason
      // is interruption; a payload never silently changes its channel.
      return 'interrupted: fiber ' + r.by;
    }).join('; ');
  }
}
// DefectText is how a person reads a defect payload: a JsError (a host or step throw)
// as "<name>: <message>", the form a JavaScript Error prints in, and any other payload
// as String shows it. design.md#js-error.
function DefectText(defect) {
  if (defect !== null && typeof defect === 'object' && defect._tag === 'JsError') return defect.name + ': ' + defect.message;
  return String(defect);
}
// FailCause records the typed error promised by the program; only this channel reaches typed handlers. Effect 4.0.0 packages/effect/src/Cause.ts fail.
function FailCause(error) { return new Cause(BUILT, [Object.freeze({ tag: 'Fail', error })]); }
// DieCause records a bug outside the typed error contract. Effect 4.0.0 packages/effect/src/Cause.ts die.
function DieCause(defect) { return new Cause(BUILT, [Object.freeze({ tag: 'Die', defect })]); }
// InterruptCause records the requesting fiber, keeping cancellation apart from typed errors. Effect 4.0.0 packages/effect/src/Cause.ts interrupt.
function InterruptCause(by) { return new Cause(BUILT, [Object.freeze({ tag: 'Interrupt', by })]); }
// CombineCause unions reasons in encounter order, retaining body and cleanup failures.
// Hash buckets narrow comparisons; DataEqual resolves collisions without a second
// equality. Effect 4.0.0 packages/effect/src/internal/effect.ts causeCombine and dedupeReasons.
function CombineCause(left, right) {
  const buckets = new Map();
  const reasons = [];
  for (const reason of [...left.reasons(), ...right.reasons()]) {
    const hash = hashTokens(dataTokens(reason));
    let bucket = buckets.get(hash);
    if (bucket === undefined) { bucket = []; buckets.set(hash, bucket); }
    if (!bucket.some((previous) => DataEqual(previous, reason))) {
      bucket.push(reason);
      reasons.push(reason);
    }
  }
  return new Cause(BUILT, reasons);
}

// Ok is a result with a value. Err is a result with a typed failure. A result is
// a tagged object because it is a sum, and it is a sum and not a pair of fields
// because a pair of fields cannot tell a failure carrying the zero value of the
// error type from a success, which is the trap a plain pair leaves open in any
// language.
function Ok(value) {
  return { tag: 'ok', value };
}

function Err(error) {
  return { tag: 'error', error };
}

// Exit is the whole result of a computation: a value, or a cause. There are two
// cases and no third, and a failed computation has no value to read. The cause is
// null on a success, so the two constructors below are the only way to build an
// exit.
const EXIT_BUILT = Symbol('an exit is built by Succeeded or Failed');

class Exit {
  #value;
  #cause;

  constructor(token, value, cause) {
    if (token !== EXIT_BUILT) {
      throw new TypeError('an exit is built by Succeeded or Failed');
    }
    this.#value = value;
    this.#cause = cause;
  }

  // isSuccess reports whether the computation produced a value.
  isSuccess() {
    return this.#cause === null;
  }

  // value reports the value, and false when the computation failed. There is no
  // value to read from a failure, and nothing standing in for one.
  //
  // The two-element result is Go's (A, bool) pair. It stays a pair because a
  // lone null would be indistinguishable from a computation that succeeded with
  // no value, which is the trap the pair exists to close.
  value() {
    return this.#cause === null ? [this.#value, true] : [undefined, false];
  }

  // cause reports the cause, and false when the computation succeeded.
  cause() {
    return this.#cause === null ? [null, false] : [this.#cause, true];
  }
}

// Succeeded is the exit of a computation that produced a value.
function Succeeded(value) {
  return new Exit(EXIT_BUILT, value, null);
}

// Failed is the exit of a computation that ended with a cause: a typed failure, a
// defect, or an interruption.
function Failed(cause) {
  return new Exit(EXIT_BUILT, undefined, cause);
}

// ExitHasInterrupts reports whether a failed exit holds an interruption. A success
// holds none. Effect 4.0.0 packages/effect/src/Exit.ts hasInterrupt.
function ExitHasInterrupts(exit) {
  const [cause, failed] = exit.cause();
  return failed && cause.isInterrupted();
}

export {
  Cause,
  DefectText,
  ExitHasInterrupts,
  Exit,
  FailCause,
  DieCause,
  InterruptCause,
  CombineCause,
  Ok,
  Err,
  Succeeded,
  Failed,
};
