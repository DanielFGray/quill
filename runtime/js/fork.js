import { fromProgram, stepProgram, valueProgram, bind, Service } from './effect.js';
import { ScopeKey } from './scope.js';

// Effect 4 internal/effect.ts forkUnsafe: children inherit context, are
// interruptible by default, and attach before their scheduled startup.
function ForkChild(self) { return fork(self, null, true); }
// ForkDetach inherits services without attaching lifetime to the parent.
// Callers must arrange termination. Effect 4 internal/effect.ts forkDetach.
function ForkDetach(self) { return fork(self, null, false); }
// ForkIn gives the child to scope, whose LIFO close interrupts and awaits it.
// Resources registered earlier outlive the child; closed scopes cancel startup.
// Effect 4 internal/effect.ts forkIn and scopeAddFinalizerExit.
function ForkIn(self, scope) { return fork(self, scope, false); }
// ForkScoped uses the current Scope; a missing scope is a defect instead of
// an unsupervised child. Effect 4 internal/effect.ts forkScoped.
function ForkScoped(self) { return fromProgram(bind(Service(ScopeKey).program, (scope) => ForkIn(self, scope).program, null)); }
function fork(self, scope, attached) {
  return fromProgram(stepProgram((parent) => {
    const child = startChild(parent, self, attached);
    if (scope !== null) {
      if (scope.closed) child.requestInterrupt(parent.fiberID);
      else { child.scope = scope;
        scope.finalizers.push({ key: child, run: () => stepProgram((closer) => {
          if (closer === child) return valueProgram(null);
          child.requestInterrupt(closer.fiberID);
          return bind(child.awaitProgram(), () => valueProgram(null), null);
        }) }); }
    }
    return valueProgram(child);
  }));
}

function startChild(parent, self, attached = true) {
  const child = parent.scheduler.Fork(self);
  child.host = parent.host;
  child.provided = [...parent.provided];
  if (attached) {
    child.parent = parent;
    parent.children.push(child);
  }
  return child;
}
// InterruptAll requests all cancellations before waiting for cleanup, so a slow
// finalizer cannot delay another request. Effect 4 internal/effect.ts fiberInterruptAll.
function InterruptAll(...fibers) {
  return fromProgram(stepProgram((parent) => {
    for (const fiber of fibers) fiber.requestInterrupt(parent.fiberID);
    return awaitFibers(fibers, null);
  }));
}
function awaitFibers(fibers, except) {
  let wait = valueProgram(null);
  for (let i = fibers.length - 1; i >= 0; i--) {
    if (fibers[i] === except) continue;
    const next = wait;
    wait = bind(fibers[i].awaitProgram(), () => next, null);
  }
  return wait;
}
export { ForkChild, ForkDetach, ForkIn, ForkScoped, InterruptAll, awaitFibers, startChild };
