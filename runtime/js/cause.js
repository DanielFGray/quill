'use strict';

// The three channels a cause travels on. Go numbers them with an int enum; the
// names are here so a cause reads the same in a log as it does in the spec.
const FAILURE = 'typed-failure';
const DEFECT = 'defect';
const INTERRUPT = 'interrupt';

// Cause is why a computation did not succeed. It keeps three channels apart, and
// the separation is the reason the type exists: a typed failure is part of a
// program's contract, a defect is a bug, and an interruption is a cancellation.
// A program can handle a failure without swallowing a bug, and nothing here turns
// a defect into a typed failure or the other way round.
//
// The fields are closed and the three constructors below are the only way to
// build a cause, so a cause carries a value for its own channel and nothing for
// the other two. Go says the same with unexported fields and no exported
// constructor from outside; the token is what keeps that promise in a language
// whose classes take a public constructor.
const BUILT = Symbol('a cause is built by failCause, dieCause or interruptCause');

class Cause {
  #channel;
  #error;
  #defect;
  #fiber;

  constructor(token, channel, error, defect, fiber) {
    if (token !== BUILT) {
      throw new TypeError('a cause is built by FailCause, DieCause or InterruptCause');
    }
    this.#channel = channel;
    this.#error = error;
    this.#defect = defect;
    this.#fiber = fiber;
  }

  // isFailure reports whether the cause is a typed failure, the channel a
  // program's contract lives in.
  isFailure() {
    return this.#channel === FAILURE;
  }

  // isDefect reports whether the cause is a defect, the channel a bug arrives in.
  // A typed handler never sees one, which is the point of keeping them apart.
  isDefect() {
    return this.#channel === DEFECT;
  }

  // isInterrupted reports whether the cause is an interruption, the channel a
  // cancellation arrives in.
  isInterrupted() {
    return this.#channel === INTERRUPT;
  }

  // typed reports the value a typed failure carries, and false on the other two
  // channels. A defect read as a typed failure is a mistake this type makes
  // visible instead of hiding.
  //
  // This is the one place the whole port reads anything out of a cause. Go
  // restores the error channel here with a type assertion, and the assertion is
  // what makes a value the program did not build a defect at the exit instead.
  // JavaScript has no channel to restore and no type to assert, so the channel
  // decides and the value comes with it.
  typed() {
    return this.isFailure() ? [this.#error, true] : [undefined, false];
  }

  // defect reports the value a defect carries, and false on the other two
  // channels.
  defect() {
    return this.isDefect() ? [this.#defect, true] : [undefined, false];
  }

  // interruptedBy reports the fiber an interruption names, and false on the other
  // two channels.
  interruptedBy() {
    return this.isInterrupted() ? [this.#fiber, true] : [undefined, false];
  }

  toString() {
    // The three channels are exhaustive: only the three constructors below build
    // a cause, and each names one of them, so this switch cannot fall through.
    switch (this.#channel) {
      case FAILURE:
        return `typed failure: ${this.#error}`;
      case DEFECT:
        return `defect: ${this.#defect}`;
      case INTERRUPT:
        return `interrupted: fiber ${this.#fiber}`;
    }
  }
}

// FailCause is the expected channel: a typed failure carrying the program's own
// error type. Returning one is how a program keeps its promise about what it can
// fail with, and it is the only channel a handler is obliged to deal with.
function FailCause(error) {
  return new Cause(BUILT, FAILURE, error, undefined, undefined);
}

// DieCause is the bug channel: a defect carrying an arbitrary value. No contract
// mentions a defect, so nothing is obliged to handle one and a typed handler
// never sees it.
function DieCause(defect) {
  return new Cause(BUILT, DEFECT, undefined, defect, undefined);
}

// InterruptCause is the cancellation channel: the fiber named by the id was asked
// to stop. Cancellation is not a failure and carries no error value, so it cannot
// be read as a typed error.
function InterruptCause(by) {
  return new Cause(BUILT, INTERRUPT, undefined, undefined, by);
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

module.exports = {
  Cause,
  Exit,
  FailCause,
  DieCause,
  InterruptCause,
  Ok,
  Err,
  Succeeded,
  Failed,
};
