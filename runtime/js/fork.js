import { fromProgram, stepProgram, valueProgram, bind, Service } from './effect.js';
import { ScopeKey } from './scope.js';

// Effect 4.0.0 packages/effect/src/internal/effect.ts forkUnsafe: children inherit context, are
// interruptible by default, and attach before their scheduled startup.
function ForkChild(self) { return fork(self, null, true); }
// ForkDetach inherits services without attaching lifetime to the parent.
// Callers must arrange termination. Effect 4.0.0 packages/effect/src/internal/effect.ts forkDetach.
function ForkDetach(self) { return fork(self, null, false); }
// ForkIn gives the child to scope, whose LIFO close interrupts and awaits it.
// Resources registered earlier outlive the child; closed scopes cancel startup.
// Effect 4.0.0 packages/effect/src/internal/effect.ts forkIn and scopeAddFinalizerExit.
function ForkIn(self, scope) { return fork(self, scope, false); }
// ForkScoped uses the current Scope; a missing scope is a defect instead of
// an unsupervised child. Effect 4.0.0 packages/effect/src/internal/effect.ts forkScoped.
function ForkScoped(self) { return fromProgram(bind(Service(ScopeKey).program, (scope) => ForkIn(self, scope).program, null)); }
function fork(self, scope, attached) {
  return fromProgram(stepProgram((parent) => {
    const child = startChild(parent, self, attached);
    if (scope !== null) attachInScope(scope, child, parent.fiberID);
    return valueProgram(child);
  }));
}

// attachInScope gives a fiber's lifetime to a scope. A scope already closed
// interrupts it before it starts; an open one interrupts and awaits it on close,
// and the fiber takes itself off the registry when it finishes so a live fiber is
// never closed twice. The fiber that closed the scope is the one named by the
// interruption, except when the scope was closed already: by is the fiber asking,
// and a run nobody asked for interrupts itself.
function attachInScope(scope, fiber, by) {
  if (scope.closed) {
    fiber.requestInterrupt(by);
    return;
  }
  fiber.scope = scope;
  scope.finalizers.push({ key: fiber, run: () => stepProgram((closer) => {
    if (closer === fiber) return valueProgram(null);
    fiber.requestInterrupt(closer.fiberID);
    return bind(fiber.awaitProgram(), () => valueProgram(null), null);
  }) });
}

// CurrentDispatcher is the Effect the emitter builds a Quill callback with. It runs
// on the fiber that hands the function to JS, and captures that fiber's world: its
// scheduler, its current Scope (the ScopeKey service, read the way ForkScoped reads
// it), its host row and its provided services. Every call is then a fiber of the
// same scheduler, forked into that Scope with those services, so a dispatched run
// lives and dies with the fiber that made the dispatcher. design.md#effect-callbacks.
function CurrentDispatcher() {
  return fromProgram(stepProgram((fiber) => bind(
    Service(ScopeKey).program,
    // The row is copied here, not read at each call. A dispatcher is a value handed
    // to JS, and the world it was built in is the world it keeps: a Provide that
    // ends before JS calls back has left the row by then, and the call must still
    // see what it had when the function was passed out.
    (scope) => valueProgram(dispatcherFor(fiber.scheduler, scope, { host: fiber.host, provided: [...fiber.provided] })),
    null,
  )));
}

// dispatcherFor builds the JS-callable form of a Quill callback. The call answers
// with a promise for the value, and rejects with the Cause the run ended on, because
// a Cause is the one value that carries every channel where JavaScript has none.
//
// After that scope closes a call does nothing, and says so by handing back a
// promise that never settles: settling it would claim a value the computation never
// produced or invent a failure that did not happen, and the promise goes with the
// dispatcher once nothing holds it. A rejection nobody is waiting for takes the
// process down, so a failed run is marked handled here and a caller that does await
// it still sees it. cats-effect Dispatcher, and Effect's runFork over a captured
// context.
function dispatcherFor(scheduler, scope, services) {
  return (self) => {
    if (scope.closed) return new Promise(() => {});
    const fiber = scheduler.Fork(self);
    fiber.host = services.host;
    // A copy, because the run pushes and pops services of its own and must not
    // write through to the row it was handed.
    fiber.provided = [...services.provided];
    attachInScope(scope, fiber, fiber.fiberID);
    const answer = new Promise((resolve, reject) => {
      fiber.addObserver((exit) => {
        const [cause, failed] = exit.cause();
        if (failed) reject(cause);
        else resolve(exit.value()[0]);
      });
    });
    answer.catch(() => {});
    return answer;
  };
}

function startChild(parent, self, attached = true) {
  return attachChild(parent, parent.scheduler.Fork(self), attached);
}

// startChildNow attaches, then runs the child on this turn. A sync finish leaves
// through Fiber.finish before the parent continues; a park waits for wake.
// Effect 4.0.0 packages/effect/src/internal/effect.ts forkUnsafe.
function startChildNow(parent, self, attached = true) {
  const child = attachChild(parent, parent.scheduler.spawn(self), attached);
  child.run();
  return child;
}

function attachChild(parent, child, attached) {
  child.host = parent.host;
  child.provided = [...parent.provided];
  if (attached) {
    child.parent = parent;
    parent.children.push(child);
  }
  return child;
}
// InterruptAll requests all cancellations before waiting for cleanup, so a slow
// finalizer cannot delay another request. Effect 4.0.0 packages/effect/src/internal/effect.ts fiberInterruptAll.
function InterruptAll(...fibers) {
  return fromProgram(stepProgram((parent) => {
    for (const fiber of fibers) fiber.requestInterrupt(parent.fiberID);
    return awaitFibers(fibers, null);
  }));
}
// InterruptFibers is InterruptAll over an array, the form a Quill program holds.
function InterruptFibers(fibers) { return InterruptAll(...fibers); }
function awaitFibers(fibers, except) {
  let wait = valueProgram(null);
  for (let i = fibers.length - 1; i >= 0; i--) {
    if (fibers[i] === except) continue;
    const next = wait;
    wait = bind(fibers[i].awaitProgram(), () => next, null);
  }
  return wait;
}
export { ForkChild, ForkDetach, ForkIn, ForkScoped, InterruptAll, InterruptFibers, CurrentDispatcher, awaitFibers, startChild, startChildNow };
