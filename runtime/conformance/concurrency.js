import * as rt from '../js/index.js';

function renderReasons(cause, renderValue) {
  return cause.reasons().map((r) => {
    if (r.tag === 'Fail') return { kind: 'typed-failure', value: renderValue(r.error) };
    if (r.tag === 'Die') return { kind: 'defect', payload: rt.DefectText(r.defect) };
    return { kind: 'interruption', by: r.by };
  });
}
function concurrency(ctx, node, arg, build, kindOf, buildError) {
  const combinator = listOrRaceCombinator(ctx, node, arg, build);
  if (combinator !== null) return combinator;
  switch (node.tag) {
    case 'deferred': {
      const cell = rt.NewDeferred();
      let complete;
      switch (node.completion) {
        case 'await':
          ctx.deferreds ??= new Map();
          ctx.deferreds.set(node.name, cell);
          return cell.await();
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

function listOrRaceCombinator(ctx, node, arg, build) {
  switch (node.tag) {
    case 'orDie': return rt.OrDie(build(ctx, node.of, arg));
    case 'all': return rt.All(policy(node), buildEffects(ctx, node.effects, build));
    case 'allResults': return allResults(node, buildEffects(ctx, node.effects, build));
    case 'forEach': return rt.ForEach(policy(node), node.effects, (item) => build(ctx, item, null));
    case 'withConcurrency': return rt.WithConcurrency(policy(node), build(ctx, node.of, arg));
    case 'zipWith': return zipWith(node, buildEffects(ctx, node.effects, build));
    case 'race': case 'raceFirst': return racePair(node, buildEffects(ctx, node.effects, build));
    case 'raceAll': return rt.RaceAll(policy(node), buildEffects(ctx, node.effects, build));
    default: return null;
  }
}

// buildEffects builds the effects of a list or of a record. A record keeps each
// label as an own field, so the record reaches All the way a Quill record does.
function buildEffects(ctx, nodes, build) {
  if (Array.isArray(nodes)) {
    return nodes.map((effect) => build(ctx, effect, null));
  }
  return Object.fromEntries(Object.entries(nodes).map(([label, effect]) => [label, build(ctx, effect, null)]));
}

function allResults(node, effects) {
  return rt.Map(rt.AllResults(policy(node), effects), (exits) => exits.map(summarizeExit));
}

function zipWith(node, effects) {
  return rt.ZipWith(policy(node), effects[0], effects[1], (left, right) => left + right);
}

function racePair(node, effects) {
  return node.tag === 'race'
    ? rt.Race(policy(node), effects[0], effects[1])
    : rt.RaceFirst(policy(node), effects[0], effects[1]);
}

function policy(node) {
  switch (node.concurrency) {
    case 'sequential': return rt.Sequential;
    case 'bounded': return rt.Bounded(node.limit);
    case 'unbounded': return rt.Unbounded;
    case 'inherit': return rt.Inherit;
    default: throw new Error(`unknown concurrency ${JSON.stringify(node.concurrency)}`);
  }
}

function summarizeExit(exit) {
  if (exit.isSuccess()) return { kind: 'success', value: exit.value()[0] };
  const cause = exit.cause()[0];
  if (cause.isFailure() && !cause.isDefect() && !cause.isInterrupted()) {
    return { kind: 'typed-failure', value: cause.typed()[0] };
  }
  if (cause.isDefect() && !cause.isFailure() && !cause.isInterrupted()) {
    return { kind: 'defect', value: rt.DefectText(cause.defect()[0]) };
  }
  if (cause.isInterrupted() && !cause.isFailure() && !cause.isDefect()) {
    return { kind: 'interruption', by: cause.interruptedBy()[0] };
  }
  return { kind: 'multi-cause', reasons: renderReasons(cause, (value) => value) };
}
function withRestore(ctx, restore, body) {
  const previous = ctx.restore;
  ctx.restore = restore;
  try { return body(); } finally { ctx.restore = previous; }
}
export { concurrency, renderReasons, withRestore };
