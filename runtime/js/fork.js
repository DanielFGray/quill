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

// MakeRunner is the Effect that hands a host a way to run Quill programs after the
// run that made the runner has moved on. It runs on the fiber that makes the runner,
// and captures that fiber's world: its scheduler, its current Scope (the ScopeKey
// service, read the way ForkScoped reads it), its host row and its provided
// services. Every RunWith, RunExitWith and ForkWith is then a fiber of the same
// scheduler, forked into that Scope with those services, so a run lives and dies
// with the fiber that made the runner. design.md#effect-callbacks.
function MakeRunner() {
  return fromProgram(stepProgram((fiber) => bind(
    Service(ScopeKey).program,
    // The row is copied here, not read at each call. A runner is a value handed to
    // JS, and the world it was built in is the world it keeps: a Provide that ends
    // before JS calls back has left the row by then, and the call must still see
    // what it had when the runner was made.
    (scope) => valueProgram(new Runner(fiber.scheduler, scope, { host: fiber.host, provided: [...fiber.provided] })),
    null,
  )));
}

class Runner {
  #scheduler;
  #scope;
  #services;
  constructor(scheduler, scope, services) {
    this.#scheduler = scheduler;
    this.#scope = scope;
    this.#services = services;
  }
  get closed() { return this.#scope.closed; }
  // start forks self into the runner's Scope under the runner's services. The
  // services are copied again, because the run pushes and pops services of its own
  // and must not write through to the row the runner keeps.
  start(self) {
    const fiber = this.#scheduler.Fork(self);
    fiber.host = this.#services.host;
    fiber.provided = [...this.#services.provided];
    attachInScope(this.#scope, fiber, fiber.fiberID);
    return fiber;
  }
}

// RunnerClosed is the rejection of a call made after the Scope the runner was made
// in has closed: the resource the call would have used is gone, and answering with a
// value or a failure the program never produced would be a false report.
class RunnerClosed extends Error {
  constructor() {
    super('the runner was called after its scope closed');
    this.name = 'RunnerClosed';
  }
}

// RunFailure is what RunWith rejects with when the run ends in a cause. It keeps the
// cause as data in `reasons`, the list a failed HostExit holds, so the host can tell
// a typed failure from a defect and from an interruption.
class RunFailure extends Error {
  constructor(cause) {
    super(cause.toString());
    this.name = 'RunFailure';
    this.reasons = hostReasons(cause);
  }
}

// RunWith answers a promise for the value of self, and rejects with a RunFailure
// when the run ends in a cause. A rejection nobody awaits is the caller's to handle,
// as for any promise.
function RunWith(runner, self) {
  if (runner.closed) return Promise.reject(new RunnerClosed());
  const fiber = runner.start(self);
  return new Promise((resolve, reject) => {
    fiber.addObserver((exit) => {
      const [cause, failed] = exit.cause();
      if (failed) reject(new RunFailure(cause));
      else resolve(exit.value()[0]);
    });
  });
}

// RunExitWith answers a promise for the HostExit of self. It resolves however the
// run ends: a failure is data here, not a rejection.
function RunExitWith(runner, self) {
  if (runner.closed) return Promise.reject(new RunnerClosed());
  const fiber = runner.start(self);
  return new Promise((resolve) => {
    fiber.addObserver((exit) => {
      const [cause, failed] = exit.cause();
      resolve(failed
        ? { _tag: 'Failure', reasons: hostReasons(cause) }
        : { _tag: 'Success', value: exit.value()[0] });
    });
  });
}

// ForkWith starts self for a host API that ignores what its callback returns. After
// the Scope closes it does nothing. A typed failure cannot occur (E is never) and an
// interruption is the Scope doing its work, so only a defect has somewhere to go: it
// is thrown from a microtask, which reaches the host's uncaught-error path the way
// an exception in an event handler does.
function ForkWith(runner, self) {
  if (runner.closed) return null;
  runner.start(self).addObserver((exit) => {
    const [cause, failed] = exit.cause();
    if (failed && cause.isDefect()) queueMicrotask(() => { throw new RunFailure(cause); });
  });
  return null;
}

// hostReasons is a cause as plain data, one object per reason, tagged by channel.
function hostReasons(cause) {
  return cause.reasons().map((reason) => {
    if (reason.tag === 'Fail') return { _tag: 'Fail', error: reason.error };
    if (reason.tag === 'Die') return { _tag: 'Die', defect: reason.defect };
    return { _tag: 'Interrupt', by: reason.by };
  });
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
export { ForkChild, ForkDetach, ForkIn, ForkScoped, InterruptAll, InterruptFibers, MakeRunner, RunWith, RunExitWith, ForkWith, RunnerClosed, RunFailure, awaitFibers, startChild, startChildNow };
