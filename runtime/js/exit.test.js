import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  Succeed,
  Fail,
  Die,
  Map,
  FlatMap,
  Sync,
  Ok,
  Err,
  Run,
  Scheduler,
  Callback,
  Interrupt,
  AcquireUseRelease,
  OnInterrupt,
} from './index.js';
import { invalid, eventLog, value, cause, mustExit } from './fixture.js';

// The Go package counts the goroutines before and after a hundred runs of a
// computation that parks on nothing, because a runtime that leaves one behind per
// run leaks a thread per run. There is nothing to count here: a fiber is an object
// on an array in one thread. The property that test guards is the one
// TestAHostOperationThatNeverFinishes guards, that a computation which parks and is
// never woken is reported rather than waited for.

test('a late result after a cancel cannot report success', () => {
  let wake = null;
  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(AcquireUseRelease(Succeed('resource'),
    () => FlatMap(Callback((done) => {
      wake = done;
    }), (n) => Succeed(n)),
    (_resource, _exit) => Succeed(null)));
  scheduler.Run();
  assert.ok(wake !== null, 'the use never reached the host operation');

  fiber.interruptUnsafe();
  scheduler.Run();

  const exit = mustExit(assert, fiber);
  assert.ok(!exit.isSuccess(), 'a cancelled fiber reported success');
  assert.ok(cause(assert, exit).isInterrupted(), 'want an interruption');

  // The work the fiber was waiting on finishes afterwards, and the cancel is final:
  // the operation is over and its result would undo a cancel already delivered.
  wake(Succeed(99));
  scheduler.Run();
  assert.ok(!mustExit(assert, fiber).isSuccess(), 'the late result reopened a cancelled fiber');
});

test('a host operation that reports a value does not park', async () => {
  let ran = 0;
  const exit = await Run(Sync(() => {
    ran++;
    return Ok(7);
  }));
  assert.equal(ran, 1, 'the step did not run exactly once');
  assert.equal(value(assert, exit), 7);
});

test('a failing step is a typed failure', async () => {
  const c = cause(assert, await Run(Sync(() => Err(invalid('cannot read')))));
  assert.ok(c.isFailure(), `want a typed failure, got ${c}`);
  const [held] = c.typed();
  assert.equal(held.why, 'cannot read');
});

test('a step that throws is a defect and not a crash', async () => {
  const c = cause(assert, await Run(Sync(() => {
    throw new Error('the index was out of range');
  })));
  assert.ok(c.isDefect(), `want a defect for a throw, got ${c}`);
  assert.ok(!c.isFailure(), 'a throw became a typed failure');
  const [payload] = c.defect();
  assert.equal(payload._tag, 'JsError');
  assert.equal(payload.name, 'Error');
  assert.equal(payload.message, 'the index was out of range');
  assert.equal(String(c), 'defect: Error: the index was out of range');
});

test('a step that throws something that is not an error is a defect carrying what it threw', async () => {
  const c = cause(assert, await Run(Sync(() => {
    throw 'a bare string';
  })));
  assert.ok(c.isDefect(), `want a defect, got ${c}`);
  const [payload] = c.defect();
  assert.equal(payload._tag, 'JsError');
  assert.equal(payload.message, 'a bare string');
  assert.equal(payload.original, 'a bare string');
});

// A description with no program in it is a bug. The Go machine reads the missing
// program as no case of its type switch, so the fiber parks and Run reports that as
// a defect; a machine that read a tag off nothing would throw instead, and the
// throw would be a different defect that says something else.
test('an effect with no program in it is a defect and not a crash', async () => {
  const c = cause(assert, await Run(FlatMap(Succeed(1), () => ({ program: null }))));
  assert.ok(c.isDefect(), `want a defect, got ${c}`);
  const [payload] = c.defect();
  assert.equal(payload, 'the computation parked and nothing woke it');
});

// A program of no known shape is a bug of another kind: the step returned something
// the machine cannot run. Go answers with a defect of its own, and so does this.
test('a step that returns a program of no known shape is a defect', async () => {
  const c = cause(assert, await Run(FlatMap(Succeed(1), () => ({ program: { tag: 'nonsense' } }))));
  assert.ok(c.isDefect(), `want a defect, got ${c}`);
  const [payload] = c.defect();
  assert.equal(payload, 'a step returned no program to continue with');
});

test('an interruption names the fiber it stopped', () => {
  const scheduler = new Scheduler();
  const first = scheduler.Fork(Interrupt());
  const second = scheduler.Fork(Interrupt());
  scheduler.Run();

  for (const fiber of [first, second]) {
    const c = cause(assert, mustExit(assert, fiber));
    assert.ok(c.isInterrupted(), `want an interruption, got ${c}`);
    const [by, named] = c.interruptedBy();
    assert.ok(named, 'the interruption named no fiber');
    assert.equal(by, fiber.id(), `the interruption names fiber ${by}, want ${fiber.id()}`);
  }
});

test('two nested scopes with the inner one parked, cancelled from outside, release inner then outer', () => {
  const log = new eventLog();
  let wake = null;
  const inner = AcquireUseRelease(Succeed('inner'),
    () => Callback((done) => {
      wake = done;
    }),
    (_resource, _exit) => {
      log.note('inner');
      return Succeed(null);
    });
  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(AcquireUseRelease(Succeed('outer'),
    () => inner,
    (_resource, _exit) => {
      log.note('outer');
      return Succeed(null);
    }));
  scheduler.Run();
  assert.ok(wake !== null, 'the inner scope never parked');
  assert.equal(log.count('inner'), 0, 'the inner release ran before the cancel');

  fiber.interruptUnsafe();
  scheduler.Run();

  assert.equal(log.order(), 'inner,outer');
  assert.ok(cause(assert, mustExit(assert, fiber)).isInterrupted());
});

test('an effect is a description and can be run twice', async () => {
  let released = 0;
  const effect = AcquireUseRelease(Succeed('resource'),
    () => Succeed(7),
    (_resource, _exit) => {
      released++;
      return Succeed(null);
    });
  for (let run = 1; run <= 2; run++) {
    assert.equal(value(assert, await Run(effect)), 7, `run ${run}`);
  }
  assert.equal(released, 2, `want the release once per run, it ran ${released} times`);
});

test('a finalizer failure joins the original interruption', async () => {
  const c = cause(assert, await Run(OnInterrupt(Interrupt(), () => Fail(invalid('cleanup failed')))));
  assert.ok(c.isFailure(), `want the failure in the cleanup, got ${c}`);
  assert.equal(c.reasons().length, 2);
  assert.equal(c.interruptedBy()[0], 1);
  assert.equal(c.typed()[0].why, 'cleanup failed');
});

test('a defect in a program does not skip the release of a scope it is inside', async () => {
  let released = 0;
  const exit = await Run(AcquireUseRelease(Succeed('resource'),
    () => Die('a bug'),
    (_resource, _exit) => {
      released++;
      return Succeed(null);
    }));
  assert.equal(released, 1, `want the release once, it ran ${released} times`);
  assert.ok(cause(assert, exit).isDefect());
});

test('a map of a value is a value and a map of a cause is that cause', async () => {
  assert.equal(value(assert, await Run(Map(Succeed(21), (n) => n * 2))), 42);
  const c = cause(assert, await Run(Map(Die('a bug'), () => 'mapped')));
  assert.ok(c.isDefect(), `want the defect to pass through, got ${c}`);
  const [payload] = c.defect();
  assert.equal(payload, 'a bug');
});

test('a throw that names its error keeps the name on the JsError defect', async () => {
  const c = cause(assert, await Run(Sync(() => {
    throw Object.assign(new Error('x requires y'), { name: 'RefinementViolation' });
  })));
  const [payload] = c.defect();
  assert.equal(payload.name, 'RefinementViolation');
  assert.equal(String(c), 'defect: RefinementViolation: x requires y');
});
