import * as rt from '../js/index.js';

function renderReasons(cause, renderValue) {
  return cause.reasons().map((r) => {
    if (r.tag === 'Fail') return { kind: 'typed-failure', value: renderValue(r.error) };
    if (r.tag === 'Die') return { kind: 'defect', payload: String(r.defect) };
    return { kind: 'interruption', by: r.by };
  });
}
function concurrency(ctx, node, arg, build, kindOf, buildError) {
  switch (node.tag) {
    case 'deferred': {
      const cell = rt.NewDeferred();
      let complete;
      switch (node.completion) {
        case 'fail': complete = cell.fail(buildError(node.error)); break;
        case 'failCause': complete = cell.failCause(rt.FailCause(buildError(node.error))); break;
        case 'die': complete = cell.die(node.defect); break;
        case 'interrupt': complete = cell.interrupt(); break;
        default: complete = cell.done(rt.Succeeded(node.value));
      }
      return rt.FlatMap(complete, () => cell.await());
    }
    case 'throw': throw new Error(node.throw);
    case 'scoped': return rt.Scoped(build(ctx, node.of, arg));
    case 'uninterruptible': return rt.Uninterruptible(build(ctx, node.of, arg));
    case 'interruptible': return rt.Interruptible(build(ctx, node.of, arg));
    case 'mask': return rt.UninterruptibleMask((restore) => {
      const previous = ctx.restore;
      ctx.restore = restore;
      const body = build(ctx, node.of, arg);
      ctx.restore = previous;
      return body;
    });
    case 'restore': {
      if (!ctx.restore) throw new Error('restore outside a mask');
      return ctx.restore.apply(build(ctx, node.of, arg));
    }
    case 'onExit': return rt.OnExit(build(ctx, node.of, arg), (exit) => build(ctx, node.finalizer, exit));
    case 'addFinalizer': return rt.AddFinalizer((exit) => build(ctx, node.finalizer, exit));
    case 'acquireRelease': return rt.AcquireRelease(build(ctx, node.acquire, arg), (resource) => build(ctx, node.release, resource));
    case 'forkChild': case 'forkDetach': case 'forkScoped': case 'forkIn': {
      const self = build(ctx, node.of, arg);
      const forks = { forkChild: rt.ForkChild, forkDetach: rt.ForkDetach, forkScoped: rt.ForkScoped };
      const fork = node.tag === 'forkIn' ? rt.FlatMap(rt.Service(rt.ScopeKey), (scope) => rt.ForkIn(self, scope)) : forks[node.tag](self);
      return rt.Map(fork, (fiber) => {
        if (node.name) { ctx.fibers ??= new Map(); ctx.fibers.set(node.name, fiber); }
        return null;
      });
    }
    case 'join': case 'await': case 'interruptFiber': return rt.FlatMap(rt.Sync(() => {
      const fiber = ctx.fibers?.get(node.name);
      if (!fiber) throw new Error('unknown fiber ' + node.name);
      return rt.Ok(fiber);
    }), (fiber) => {
      if (node.tag === 'join') return fiber.join();
      if (node.tag === 'await') return rt.Map(fiber.await(), kindOf);
      return fiber.interrupt();
    });
    case 'interruptAll': return rt.FlatMap(rt.Sync(() => rt.Ok(node.names.map((name) => {
      const fiber = ctx.fibers?.get(name);
      if (!fiber) throw new Error('unknown fiber ' + name);
      return fiber;
    }))), (fibers) => rt.InterruptAll(...fibers));
    default: return null;
  }
}
function withRestore(ctx, restore, body) {
  const previous = ctx.restore;
  ctx.restore = restore;
  try { return body(); } finally { ctx.restore = previous; }
}
export { concurrency, renderReasons, withRestore };
