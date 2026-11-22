import { CombineCause, Succeeded, Failed, Ok } from './cause.js';
import { FlatMap, fromProgram, stepProgram, valueProgram, failureProgram, pushService, popService, bind, Service, Succeed, Sync } from './effect.js';
import { Uninterruptible, UninterruptibleMask, masked } from './mask.js';
import { NewDeferred } from './deferred.js';
import { ForkIn } from './fork.js';

// AcquireUseRelease acquires, uses and releases on every way out, passing the
// resource and the use's Exit to release. Release runs on both success and
// failure paths: typed error, defect and interruption unwind the same OnExit
// frame, so cancellation cannot skip cleanup. Acquisition runs masked; use
// restores entry interruptibility. Effect 4.0.0 packages/effect/src/internal/effect.ts acquireUseRelease
// is an onExit over the use rather than a scope, so no Scope is built per
// bracket. The release captures the acquisition services, as AcquireRelease
// does, and is built on the release path alone: calling release constructs a
// description, and a release never reached is never built. A fiber forked with
// ForkScoped inside the use shares the enclosing scope and outlives the bracket,
// matching Effect 4.0.0 packages/effect/src/internal/effect.ts acquireUseRelease.
function AcquireUseRelease(acquire, use, release) {
  return UninterruptibleMask((restore) => fromProgram(stepProgram((fiber) => {
    const context = [...fiber.provided];
    const host = fiber.host;
    return FlatMap(acquire, (resource) => OnExit(
      restore.apply(fromProgram(stepProgram(() => use(resource).program))),
      (exit) => fromProgram(withServices(stepProgram(() => release(resource, exit).program), context, host)),
    )).program;
  })));
}
// Effect 4.0.0 packages/effect/src/internal/effect.ts acquireRelease masks acquisition and registration.
function AcquireRelease(acquire, release) {
  return Uninterruptible(fromProgram(stepProgram((fiber) => {
    const context = [...fiber.provided];
    const host = fiber.host;
    return bind(Service(ScopeKey).program, (scope) => bind(acquire.program, (resource) => {
      const register = scope.addProgram(null, (exit) => withServices(stepProgram(() => release(resource, exit).program), context, host));
      return bind(register, () => valueProgram(resource), null);
    }, null), null);
  })));
}
// Scoped allocates a fresh Scope on each execution. Capturing one in the reusable
// description would release later resources before their use. Finalizers capture
// their own services, following Effect 4.0.0 packages/effect/src/internal/effect.ts scoped.
function Scoped(self) {
  return fromProgram(stepProgram((fiber) => enterScope(fiber, self, NewScope())));
}
function withScope(self, scope) {
  return fromProgram(stepProgram((fiber) => enterScope(fiber, self, scope)));
}


// AddFinalizer captures current services and registers cleanup for every exit.
// Late registration runs immediately and masked, following Effect 4.0.0 packages/effect/src/internal/effect.ts addFinalizer and scopeAddFinalizerExit.
function AddFinalizer(finalizer) {
  return fromProgram(stepProgram((fiber) => {
    const context = [...fiber.provided];
    const host = fiber.host;
    return bind(Service(ScopeKey).program, (scope) => scope.addProgram(null, (exit) => {
      return withServices(stepProgram(() => finalizer(exit).program), context, host);
    }), null);
  }));
}
function withServices(body, services, host) {
  return stepProgram((fiber) => {
    const previous = fiber.provided;
    const previousHost = fiber.host;
    fiber.host = host;
    fiber.provided = services;
    const restore = (outcome) => { fiber.provided = previous; fiber.host = previousHost; return outcome; };
    fiber.onLeave(restore);
    return body;
  });
}
// Effect 4.0.0 packages/effect/src/internal/effect.ts OnExitImpl and combineFinalizerCause retain throwing cleanup (#8427).
function OnExit(self, finalizer) {
  return fromProgram(bind(self.program,
    (value) => releaseThen(() => finalizer(Succeeded(value)).program, valueProgram(value)),
    (cause) => releaseThen(() => finalizer(Failed(cause)).program, failureProgram(cause))));
}
// releaseThen masks cleanup before propagating the body's outcome. Release is a
// thunk because constructing an effect can throw and belongs on the interpreted
// release path; a release never reached is never built. A cleanup failure replaces
// success and combines with failure, so neither cause is hidden. The body frame
// is already popped, preventing cleanup from running twice on a later cause.
// Effect 4.0.0 packages/effect/src/internal/effect.ts OnExitImpl and combineFinalizerCause (#8427).
function releaseThen(release, outcome) {
  return masked(bind(stepProgram(() => release()), () => outcome, (cause) => {
    return failureProgram(outcome.tag === 'failure' ? CombineCause(outcome.cause, cause) : cause);
  }), false);
}
// Provide pushes a service for self and pops it on every outcome. A failed,
// defective or interrupted body leaves the row as it found it; it uses the same
// OnExit cleanup path as resources. Effect 4.0.0 packages/effect/src/internal/effect.ts provideService.
function Provide(self, key, value) {
  return fromProgram(bind(pushService(key, value), () => OnExit(self, () => fromProgram(popService())).program, null));
}

// Effect 4.0.0 packages/effect/src/Scope.ts scopeCloseFinalizers runs every finalizer in reverse registration order.
const ScopeKey = Symbol('Scope');
class Scope {
  constructor() {
    this.closed = false;
    this.closeExit = null;
    this.finalizers = [];
  }
  // addFinalizer registers the builder for close, or runs it immediately masked
  // with the stored Exit after close. No late resource is stranded.
  // Effect 4.0.0 packages/effect/src/internal/effect.ts scopeAddFinalizerExit.
  addFinalizer(finalizer) { return fromProgram(this.addProgram(null, (exit) => finalizer(exit).program)); }
  addProgram(key, finalizer) {
    return stepProgram(() => {
      if (this.closed) return masked(stepProgram(() => finalizer(this.closeExit)), false);
      this.finalizers.push({ key, run: finalizer });
      return valueProgram(null);
    });
  }
  // close runs all finalizers LIFO and masked, preserving every cleanup failure.
  // The first close owns the registry; later closes do nothing.
  // Effect 4.0.0 packages/effect/src/internal/effect.ts scopeCloseUnsafe and scopeCloseFinalizers.
  close(exit) { return fromProgram(this.closeProgram(exit)); }
  closeProgram(exit) {
    return masked(stepProgram(() => {
      if (this.closed) return valueProgram(null);
      this.closed = true;
      this.closeExit = exit;
      const finalizers = this.finalizers;
      this.finalizers = [];
      return this.runFinalizers(finalizers, finalizers.length - 1, null);
    }), false);
  }
  runFinalizers(finalizers, index, cause) {
    if (index < 0) return cause === null ? valueProgram(null) : failureProgram(cause);
    const finalizer = finalizers[index];
    finalizers[index] = null;
    return bind(stepProgram(() => finalizer.run(this.closeExit)),
      () => this.runFinalizers(finalizers, index - 1, cause),
      (next) => this.runFinalizers(finalizers, index - 1, cause === null ? next : CombineCause(cause, next)));
  }
  remove(fiber) {
    const index = this.finalizers.findIndex((f) => f.key === fiber);
    if (index >= 0) this.finalizers.splice(index, 1);
  }
}
// NewScope creates an open resource and fiber registry which must be closed to
// run cleanup. Effect 4.0.0 packages/effect/src/internal/effect.ts scopeMakeUnsafe.
function NewScope() { return new Scope(); }
function withRootScope(self) {
  return fromProgram(stepProgram((fiber) => {
    const root = fiber.scheduler.rootScope;
    const previous = fiber.provided;
    fiber.provided = [{ key: ScopeKey, value: root }];
    fiber.onLeave((outcome) => {
      fiber.provided = previous;
      return outcome;
    });
    return self.program;
  }));
}

// Effect 4.0.0 packages/effect/src/Layer.ts MemoMap: the table maps a service to (layer, pick); the
// memo maps a layer to its Deferred, so one layer that provides two services is
// built once. A completed failure stays in the Deferred (MemoMapImpl
// getOrElseMemoize). Effect also tracks an observer count to release an entry
// for rebuilding across scopes; one Run never rebuilds after main ends, so this
// port has no observer count.
function readDefault(fiber, key) {
  const table = fiber.scheduler.defaults;
  if (!table.has(key)) {
    return null;
  }
  const spec = table.get(key);
  const layer = spec.build;
  const pick = spec.pick;
  let deferred = fiber.scheduler.memo.get(layer);
  const picked = (record) => Succeed(pick == null ? record : record[pick]);
  if (deferred === undefined) {
    deferred = NewDeferred();
    fiber.scheduler.memo.set(layer, deferred);
    const build = OnExit(withRootScope(layer), (exit) => deferred.done(exit));
    return FlatMap(ForkIn(build, fiber.scheduler.rootScope), () => FlatMap(deferred.await(), picked)).program;
  }
  return FlatMap(deferred.await(), (record) => picked(record)).program;
}

// Lazy is a layer built at its first read, not when its provide builds it
// (design.md#build-strategies). The provide's build of Lazy(layer) takes the provide's
// Scope and services, and gives a record whose every field is a LazyCell over one shared
// build. Service forces a cell when it reads one, so the first member call, or the
// first build that captures the label, builds layer. The build runs as a fiber in the
// provide's Scope under the provide's services, so its resources last until the
// provide ends, whichever fiber read first, and an interrupted reader leaves it
// running. Concurrent first readers wait on one Deferred, as readDefault's do. The
// checker admits only a layer whose build cannot fail, so no read fails with the
// build's typed error. The record's keys are the labels the layer gives, which only
// the type knows, so a Proxy makes the cell for each key the provide reads.
// Effect 4.0.2 packages/effect/src/Context.ts Reference computes its default "lazily
// and cached on the reference".
function Lazy(layer) {
  return fromProgram(stepProgram((fiber) => {
    const build = new LazyBuild(layer, scopeOf(fiber), [...fiber.provided], fiber.host);
    const cells = new Map();
    return valueProgram(new Proxy({}, {
      get(_, key) {
        if (typeof key !== 'string') return undefined;
        if (!cells.has(key)) cells.set(key, new LazyCell(build, key));
        return cells.get(key);
      },
    }));
  }));
}
class LazyBuild {
  constructor(layer, scope, services, host) {
    this.layer = layer;
    this.scope = scope;
    this.services = services;
    this.host = host;
    this.deferred = null;
  }
  // record is the program that gives the built record, and starts the build at its
  // first run.
  record() {
    if (this.deferred !== null) {
      return this.deferred.await().program;
    }
    const deferred = NewDeferred();
    this.deferred = deferred;
    const built = fromProgram(withServices(InScope(this.layer, this.scope).program, [...this.services], this.host));
    const build = OnExit(built, (exit) => deferred.done(exit));
    return FlatMap(ForkIn(build, this.scope), () => deferred.await()).program;
  }
}
class LazyCell {
  constructor(build, key) { this.build = build; this.key = key; }
  read() { return bind(this.build.record(), (record) => valueProgram(record[this.key]), null); }
}
// scopeOf is the Scope in force on fiber's row, as CurrentScope reads it.
function scopeOf(fiber) {
  for (let i = fiber.provided.length - 1; i >= 0; i--) {
    if (fiber.provided[i].key === ScopeKey) return fiber.provided[i].value;
  }
  return fiber.scheduler.rootScope;
}

// installScope makes scope the current Scope for self and restores the row on every
// outcome. It does not close the scope: closing belongs to whoever made it.
function installScope(fiber, self, scope) {
  const previous = fiber.provided;
  fiber.provided = [...previous, { key: ScopeKey, value: scope }];
  fiber.onLeave((outcome) => {
    fiber.provided = previous;
    return outcome;
  });
  return self.program;
}
// enterScope also closes the scope when self leaves, with self's exit, after the
// row is restored. It is registered first, so it runs after the restoring frame.
// The caller owns whether the scope is fresh or shared.
function enterScope(fiber, self, scope) {
  fiber.onLeave((outcome) => {
    const exit = outcome.tag === 'failure' ? Failed(outcome.cause) : Succeeded(outcome.value);
    return releaseThen(() => scope.closeProgram(exit), outcome);
  });
  return installScope(fiber, self, scope);
}

// MakeScope allocates a Scope that nothing closes but a call to its close.
function MakeScope() { return Sync(() => Ok(NewScope())); }
// ScopeAddFinalizer is the function form of Scope.addFinalizer. The finalizer
// must answer with an Effect, which a host method binding could not take.
function ScopeAddFinalizer(scope, finalizer) { return scope.addFinalizer(finalizer); }
// ScopeClose is the function form of Scope.close: a Quill program binds functions, and a
// method returning an Effect would be adopted by a host boundary as a value.
function ScopeClose(scope, exit) { return scope.close(exit); }
// CurrentScope reads the Scope the running code registers finalizers on.
function CurrentScope() { return Service(ScopeKey); }
// InScope runs self with scope as the current Scope and leaves the scope open, so
// its finalizers wait for a close by hand (design.md#layer-resources).
function InScope(self, scope) {
  return fromProgram(stepProgram((fiber) => installScope(fiber, self, scope)));
}

// A Captured holds the services a fiber had when it was made: its row and its host.
// WithCaptured runs an effect under them in place of the caller's row, wherever the
// caller is, so an effect built under one provide reads that provide's services when
// it runs under another. Effect 4.0.0 packages/effect/src/internal/effect.ts provideContext.
class CapturedServices {
  constructor(services, host) { this.services = services; this.host = host; }
}
function Captured() {
  return fromProgram(stepProgram((fiber) => valueProgram(new CapturedServices([...fiber.provided], fiber.host))));
}
// The row is copied on each run: a provide inside self pushes and pops on it, and
// two runs of one Captured must not share that stack.
function WithCaptured(captured, self) {
  return fromProgram(withServices(stepProgram(() => self.program), [...captured.services], captured.host));
}

export { AcquireUseRelease, AcquireRelease, AddFinalizer, Scoped, Provide, OnExit, Scope, NewScope, ScopeKey, MakeScope, ScopeAddFinalizer, ScopeClose, CurrentScope, InScope, Captured, WithCaptured, Lazy, LazyCell, readDefault, withScope };
