import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  Succeed,
  Fail,
  Die,
  Interrupt,
  FlatMap,
  Sync,
  Ok,
  Err,
  Run,
  Scheduler,
  Callback,
  AcquireUseRelease,
  AcquireRelease,
  ForkScoped,
  Scoped,
  Provide,
  Service,
  CurrentScope,
  InScope,
  MakeScope,
  ScopeAddFinalizer,
  ScopeClose,
  Captured,
  WithCaptured,
  ExitHasInterrupts,
  Succeeded,
  Failed,
  InterruptCause,
  FailCause,
} from './index.js';
import { invalid, eventLog, value, cause, mustExit, endingEffect } from './fixture.js';

// A release is built by calling a function, and calling it is not the same as
// running it. The release of a bracket is called on the release path alone, so the
// order of the two is what this asserts: a release that is never reached is never
// called, and one that is reached is called and then runs.
test('the release is called on the release path and not before', async () => {
  const log = new eventLog();
  const release = (_resource, _exit) => {
    log.note('release called');
    return Sync(() => {
      log.note('release ran');
      return Ok(null);
    });
  };

  const failed = await Run(AcquireUseRelease(Succeed('resource'),
    () => Fail(invalid('body failed')),
    release));
  assert.equal(log.order(), 'release called,release ran');
  assert.ok(cause(assert, failed).isFailure());
});

// The release of a bracket must run once on every way out, and the count is the
// assertion: running twice leaks nothing but a second release, and running zero
// times leaks the resource.
test('a scope release runs exactly once on every exit path', async () => {
  for (const ending of ['success', 'typed failure', 'defect', 'interruption']) {
    const log = new eventLog();
    const exit = await Run(AcquireUseRelease(Succeed('resource'),
      () => endingEffect(assert, ending),
      (resource, released) => {
        assert.equal(resource, 'resource');
        if (ending === 'success') assert.deepEqual(released.value(), ['used', true]);
        else {
          const [c, failed] = released.cause();
          assert.equal(failed, true);
          if (ending === 'typed failure') assert.equal(c.typed()[0].why, 'use failed');
          else if (ending === 'defect') assert.equal(c.defect()[0], 'a bug');
          else assert.equal(c.isInterrupted(), true);
        }
        log.note('release');
        return Succeed(null);
      }));

    assert.equal(log.count('release'), 1, `${ending}: want the release once, it ran ${log.count('release')} times`);
    if (ending === 'success') {
      assert.equal(value(assert, exit), 'used', `${ending}: want the use's value`);
      continue;
    }
    const c = cause(assert, exit);
    const [payload] = ending === 'typed failure' ? c.typed() : ending === 'defect' ? c.defect() : c.interruptedBy();
    assert.ok(String(payload).length > 0, `${ending}: the cause carried nothing`);
  }
});

// The release of a nested bracket runs from the inside out, whichever way the inner
// use ended, because the inner cause is raised again on the way out.
test('nested scopes release inner then outer on every path', async () => {
  for (const ending of ['success', 'typed failure', 'defect', 'interruption']) {
    const log = new eventLog();
    const inner = AcquireUseRelease(Succeed('inner'),
      () => endingEffect(assert, ending),
      (_resource, _exit) => {
        log.note('inner release');
        return Succeed(null);
      });
    const outer = AcquireUseRelease(Succeed('outer'),
      () => inner,
      (_resource, _exit) => {
        log.note('outer release');
        return Succeed(null);
      });

    await Run(outer);
    assert.equal(log.order(), 'inner release,outer release', ending);
    assert.equal(log.count('inner release'), 1, `${ending}: want the inner release once`);
    assert.equal(log.count('outer release'), 1, `${ending}: want the outer release once`);
  }
});

// A defect raised while the resource is in the hand must not skip the release. The
// defect and the release are separate steps, so the release is still pending when
// the defect arrives.
test('a defect raised inside the use does not skip the release', async () => {
  const log = new eventLog();
  const exit = await Run(AcquireUseRelease(Succeed('resource'),
    () => FlatMap(Sync(() => {
      log.note('use');
      return Ok(null);
    }), () => Die('a bug in the use')),
    (_resource, _exit) => {
      log.note('release');
      return Succeed(null);
    }));
  assert.equal(log.count('release'), 1, `want the release once, it ran ${log.count('release')} times`);
  assert.ok(cause(assert, exit).isDefect());
});

// A fiber that cancels itself while it is running, with a resource in its hand,
// still releases it. The interruption is a cause in the flow, and the release is on
// the failure path of the use.
test('a self-interrupt mid flight runs the scope release', async () => {
  const log = new eventLog();
  const exit = await Run(AcquireUseRelease(Succeed('resource'),
    () => FlatMap(Sync(() => {
      log.note('use');
      return Ok(null);
    }), () => Interrupt()),
    (_resource, _exit) => {
      log.note('release');
      return Succeed(null);
    }));
  assert.equal(log.order(), 'use,release');
  assert.equal(log.count('release'), 1);
  assert.ok(cause(assert, exit).isInterrupted());
});

// The hardest interruption path: the use is parked on a host operation that will not
// finish, the fiber is cancelled from outside, and the release must still run. The
// operation's own resume arrives afterwards and must be dropped, or it would undo
// the cancel and run the release a second time.
test('a fiber interrupted while parked in a scope still releases', () => {
  const log = new eventLog();
  let parked = null;

  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(AcquireUseRelease(Succeed('resource'),
    () => Callback((done) => {
      parked = done;
    }),
    (_resource, _exit) => {
      log.note('release');
      return Succeed(null);
    }));

  scheduler.Run();
  const [, finished] = fiber.exit();
  assert.ok(!finished, 'the fiber finished although its use was parked');
  assert.ok(parked !== null, 'the use never reached the host operation');

  fiber.interruptUnsafe();
  scheduler.Run();

  assert.equal(log.count('release'), 1, `want the release once, it ran ${log.count('release')} times`);
  const c = cause(assert, mustExit(assert, fiber));
  assert.ok(c.isInterrupted(), `want an interruption, got ${c}`);
  const [by, named] = c.interruptedBy();
  assert.ok(named && by === fiber.id(), `want the interruption to name fiber ${fiber.id()}, got ${by}`);

  parked(Succeed(null));
  scheduler.Run();
  assert.equal(log.count('release'), 1, 'the late resume ran the release again');
});

// A release of a bracket that is interrupted, then continued, must not be able to
// run a second time when the operation the use was waiting on finally reports.
test('a release is not rerun by the operation it was waiting for', () => {
  let released = 0;
  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(AcquireUseRelease(Succeed('resource'),
    () => Sync(() => Err(invalid('use failed'))),
    (_resource, _exit) => {
      released++;
      return Succeed(null);
    }));
  scheduler.Run();
  assert.equal(released, 1, `want the release once, it ran ${released} times`);

  // A cancel after the fact changes nothing.
  fiber.interruptUnsafe();
  scheduler.Run();
  assert.equal(released, 1, `the cancel after the fact ran the release again: ${released} times`);
  assert.ok(cause(assert, mustExit(assert, fiber)).isFailure());
});

test('a die inside a scope is a defect and the scope still releases', async () => {
  let released = 0;
  const exit = await Run(AcquireUseRelease(Succeed('resource'),
    () => Die('a bug'),
    (_resource, _exit) => {
      released++;
      return Succeed(null);
    }));
  assert.equal(released, 1);
  assert.ok(cause(assert, exit).isDefect());
});

test('an interrupt inside a scope is an interruption and the scope still releases', async () => {
  let released = 0;
  const exit = await Run(AcquireUseRelease(Succeed('resource'),
    () => Interrupt(),
    (_resource, _exit) => {
      released++;
      return Succeed(null);
    }));
  assert.equal(released, 1);
  assert.ok(cause(assert, exit).isInterrupted());
});

// The use of a bracket shares the enclosing scope, matching Effect 4.0.0 packages/effect/src/internal/effect.ts
// acquireUseRelease, which builds no scope: a fiber forked with ForkScoped
// inside the use outlives the bracket and dies with the outer scope, so the
// release runs while the child is still parked, and the outer close interrupts
// it.
test('a scoped fork inside a bracket use outlives the bracket and dies with the outer scope', () => {
  const scheduler = new Scheduler();
  let child = null;
  let childDoneAtRelease = null;
  const fiber = scheduler.Fork(Scoped(AcquireUseRelease(Succeed('resource'),
    () => FlatMap(ForkScoped(Callback(() => {})), (scoped) => {
      child = scoped;
      return Succeed('used');
    }),
    (_resource, _exit) => {
      childDoneAtRelease = child.exit()[1];
      return Succeed(null);
    })));
  scheduler.Run();
  assert.equal(value(assert, mustExit(assert, fiber)), 'used');
  assert.equal(childDoneAtRelease, false, 'the release ran after the scoped child finished');
  assert.ok(cause(assert, mustExit(assert, child)).isInterrupted(), 'the outer scope did not interrupt the scoped child');
});

// A scope made by hand is attached to nothing: finalizers run when the code that made
// it closes it, last registered first, and one added after the close runs at once.
// ScopeClose is the function a Quill program binds, so it closes exactly as the method does.
test('ScopeClose closes a scope as scope.close does', async () => {
  const log = new eventLog();
  const exit = await Run(FlatMap(MakeScope(), (scope) => FlatMap(ScopeAddFinalizer(scope, () => Sync(() => { log.note('closed'); return Ok(null); })), () =>
    ScopeClose(scope, Succeeded(0)))));
  assert.equal(value(assert, exit), null);
  assert.equal(log.order(), 'closed');
});

test('a scope closed by hand runs its finalizers last-in first-out, and a late one at once', async () => {
  const log = new eventLog();
  const note = (name) => () => Sync(() => { log.note(name); return Ok(null); });
  const exit = await Run(FlatMap(MakeScope(), (scope) => FlatMap(ScopeAddFinalizer(scope, note('first')), () =>
    FlatMap(ScopeAddFinalizer(scope, note('second')), () => FlatMap(Sync(() => { log.note('open'); return Ok(null); }), () =>
      FlatMap(scope.close(Succeeded(0)), () => ScopeAddFinalizer(scope, note('late'))))))));
  assert.equal(value(assert, exit), null);
  assert.equal(log.order(), 'open,second,first,late');
});

// CurrentScope reads the scope Scoped installed, and InScope installs another without
// closing it: the finalizer waits for the close.
test('InScope runs a body on the given scope and leaves it open', async () => {
  const log = new eventLog();
  const exit = await Run(FlatMap(MakeScope(), (scope) =>
    FlatMap(InScope(FlatMap(CurrentScope(), (inner) => Succeed(inner === scope)), scope), (same) =>
      FlatMap(ScopeAddFinalizer(scope, () => Sync(() => { log.note('closed'); return Ok(null); })), () =>
        FlatMap(Sync(() => { log.note('after body'); return Ok(null); }), () =>
          FlatMap(scope.close(Succeeded(0)), () => Succeed(same)))))));
  assert.equal(value(assert, exit), true);
  assert.equal(log.order(), 'after body,closed');
});

test('a finalizer on the current scope of Scoped runs when the body ends', async () => {
  const log = new eventLog();
  const exit = await Run(Scoped(FlatMap(CurrentScope(), (scope) =>
    ScopeAddFinalizer(scope, () => Sync(() => { log.note('closed'); return Ok(null); })))));
  assert.equal(value(assert, exit), null);
  assert.equal(log.order(), 'closed');
});

// Captured copies the row where it is made. WithCaptured runs under that copy, so a
// capture under one Provide reads that Provide's service from under another.
test('WithCaptured reads the services of the provide it was captured under', async () => {
  const read = Service('name');
  const exit = await Run(Provide(FlatMap(Captured(), (held) =>
    Provide(FlatMap(WithCaptured(held, read), (captured) => FlatMap(read, (here) => Succeed([captured, here]))), 'name', 'B')),
  'name', 'A'));
  assert.deepEqual(value(assert, exit), ['A', 'B']);
});

test('two runs of one Captured do not share a row', async () => {
  const read = Service('name');
  const inner = Provide(read, 'name', 'inner');
  const exit = await Run(Provide(FlatMap(Captured(), (held) =>
    FlatMap(WithCaptured(held, inner), (first) => FlatMap(WithCaptured(held, read), (second) => Succeed([first, second])))),
  'name', 'A'));
  assert.deepEqual(value(assert, exit), ['inner', 'A']);
});

test('ExitHasInterrupts is true for an interruption alone', () => {
  assert.equal(ExitHasInterrupts(Succeeded(1)), false);
  assert.equal(ExitHasInterrupts(Failed(FailCause('no'))), false);
  assert.equal(ExitHasInterrupts(Failed(InterruptCause(1))), true);
});
