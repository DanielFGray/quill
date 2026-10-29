import { Succeed, Sync, Suspend, Callback, fromProgram, stepProgram } from './effect.js';
import { Ok } from './cause.js';
import { removeReference } from './array.js';

// Now is an Effect that reads the host clock in integer milliseconds since the epoch
// when it runs (design.md#clock-capability).
function Now() {
  return Sync(() => Ok(Date.now()));
}

// Sleep completes after ms milliseconds. A sleep of 0 or less completes at once and
// starts no timer. The wait is a Callback, so an outstanding sleep keeps the run
// alive, and its cleanup clears the timer: an interrupted sleeper must not hold
// the process open for its full delay. A Promise from a plain service member
// cannot do that, because an interrupted fiber only stops waiting.
//
// setTimeout is read when the effect runs, not when this module loads, so a test
// can stub the timer functions.
function Sleep(ms) {
  if (ms <= 0) return Succeed(null);
  return Callback((done) => {
    const timer = globalThis.setTimeout(() => done(Succeed(null)), ms);
    return Sync(() => {
      globalThis.clearTimeout(timer);
      return Ok(null);
    });
  });
}

// YieldNow puts the current fiber behind every fiber that is runnable now. It
// orders two ready fibers; it does not wait for the fibers they fork.
function YieldNow() {
  return fromProgram({ tag: 'yield' });
}

// Settle parks the caller until no fiber is runnable, however many fibers the
// others fork on the way. Scheduler.Run wakes one settler at a time, when its queue
// is empty. Quiescence says nothing about a fiber parked on a host operation: the
// host may still wake that fiber later.
function Settle() {
  return fromProgram(stepProgram((fiber) => {
    const settlers = fiber.scheduler.settlers;
    return Suspend((resume) => {
      const waiter = () => resume(Succeed(null));
      settlers.push(waiter);
      return Sync(() => {
        removeReference(settlers, waiter);
        return Ok(null);
      });
    }).program;
  }));
}

export { Now, Sleep, YieldNow, Settle };
