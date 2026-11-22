import { Ok, ExitHasInterrupts } from './cause.js';
import { Succeed, Sync, fromProgram, stepProgram, exitProgram, bind } from './effect.js';
import { OnExit } from './scope.js';
import { startChildNow } from './fork.js';

// Cached gives an effect that runs self once and then answers with self's exit, a
// failure included, at every later run (design.md#build-failure: the idiom for a
// setup that may fail, held in a build step). The first run forks self as a detached
// fiber under the caller's services, and concurrent runs join it. A run that every
// caller has left is interrupted and not cached, so the next run starts again.
//
// Translated from Effect 4.0.2 packages/effect/src/internal/effect.ts cached and
// makeCachedUnsafe, with an infinite time to live and no invalidation. The notice is in
// THIRD_PARTY_NOTICES.md.
function Cached(self) {
  return Sync(() => Ok(cachedRun(self)));
}

function cachedRun(self) {
  let exit = null;
  let current = null;
  const join = (waiter, run) => {
    run.awaiters++;
    waiter.onLeave((outcome) => {
      // Abandon the run once every caller has left, unless it already finished.
      // Detach it first, so a new caller starts a new run instead of joining one that
      // is being interrupted.
      if (--run.awaiters > 0 || current !== run) return outcome;
      current = null;
      run.fiber.requestInterrupt(waiter.fiberID);
      return outcome;
    });
    return bind(run.fiber.awaitProgram(), (done) => exitProgram(done), null);
  };
  return fromProgram(stepProgram((waiter) => {
    if (current !== null) return join(waiter, current);
    if (exit !== null) return exitProgram(exit);
    const run = { fiber: null, awaiters: 0 };
    current = run;
    run.fiber = startChildNow(waiter, OnExit(self, (done) => {
      // An abandoned run must not overwrite or clear a replacement run, and an
      // interruption is abandonment, so it is never cached.
      if (current === run) {
        current = null;
        if (!ExitHasInterrupts(done)) exit = done;
      }
      return Succeed(null);
    }), false);
    return run.fiber.done ? exitProgram(run.fiber.untypedExit) : join(waiter, run);
  }));
}

export { Cached };
