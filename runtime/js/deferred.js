import { Suspend, Sync, Succeed, Fail, Die, fromProgram, stepProgram, valueProgram, failureProgram, exitProgram } from './effect.js';
import { Ok, InterruptCause } from './cause.js';
import { removeReference } from './array.js';

// Deferred is a one-shot cell containing an Effect. Effect 4.0.0 packages/effect/src/Deferred.ts
// make, await, doneUnsafe and poll.
class Deferred {
  constructor() {
    this.effect = null;
    this.resumes = [];
  }

  // await is a machine wait, not a host operation: the machine resolves it, and a
  // run whose only wait is this one is a deadlock rather than a live run.
  await() {
    return Suspend((resume) => {
      if (this.effect !== null) {
        resume(this.effect);
        return undefined;
      }
      const waiter = { resume };
      this.resumes.push(waiter);
      return Sync(() => {
        this.remove(waiter);
        return Ok(null);
      });
    });
  }

  succeed(value) { return this.complete(Succeed(value)); }
  fail(error) { return this.complete(Fail(error)); }
  failCause(cause) { return this.complete(fromProgram(failureProgram(cause))); }
  die(defect) { return this.complete(Die(defect)); }
  interrupt() {
    return fromProgram(stepProgram((fiber) => {
      return this.completeProgram(fromProgram(failureProgram(InterruptCause(fiber.fiberID))));
    }));
  }

  done(exit) { return this.complete(fromProgram(exitProgram(exit))); }

  poll() { return Sync(() => Ok(this.effect)); }
  isDone() { return Sync(() => Ok(this.effect !== null)); }

  complete(effect) {
    return fromProgram(stepProgram(() => this.completeProgram(effect)));
  }

  completeProgram(effect) {
    if (this.effect !== null) return valueProgram(false);
    this.effect = effect;
    const resumes = this.resumes;
    this.resumes = [];
    for (const waiter of resumes) waiter.resume(this.effect);
    return valueProgram(true);
  }

  remove(target) {
    removeReference(this.resumes, target);
  }
}

function NewDeferred() { return new Deferred(); }

// Effect 4.0.0 packages/effect/src/Deferred.ts make.
function MakeDeferred() { return Sync(() => Ok(NewDeferred())); }

// The function forms a Quill program binds: a method returning an Effect would be
// adopted by the boundary as a value instead of run.
function DeferredAwait(deferred) { return deferred.await(); }
function DeferredSucceed(deferred, value) { return deferred.succeed(value); }
function DeferredDone(deferred, exit) { return deferred.done(exit); }

export { Deferred, NewDeferred, MakeDeferred, DeferredAwait, DeferredSucceed, DeferredDone };
