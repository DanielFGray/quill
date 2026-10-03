import { test } from 'node:test';
import assert from 'node:assert/strict';

import { Succeed, FlatMap, Sync, Ok, Run, Scheduler, Callback, Interrupt } from './index.js';
import { eventLog, value, cause, mustExit } from './fixture.js';

test('a scheduler runs a ready fiber to completion', () => {
  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(FlatMap(Succeed(1), (n) => Succeed(n + 1)));

  const [, finishedBefore] = fiber.exit();
  assert.ok(!finishedBefore, 'fork ran the fiber; an effect runs when the scheduler runs, not before');
  scheduler.Run();

  const [exit, finished] = fiber.exit();
  assert.ok(finished, 'the scheduler left a ready fiber unfinished');
  assert.equal(value(assert, exit), 2);
});

// The scheduler is single-threaded and deterministic, so the order fibers finish in
// is the order they were forked in. A test can assert that without waiting.
test('a scheduler runs fibers in the order they were forked', () => {
  const log = new eventLog();
  const note = (name) => Sync(() => {
    log.note(name);
    return Ok(null);
  });

  const scheduler = new Scheduler();
  const fibers = [scheduler.Fork(note('first')), scheduler.Fork(note('second')), scheduler.Fork(note('third'))];
  scheduler.Run();

  assert.equal(log.order(), 'first,second,third');
  for (const fiber of fibers) {
    const [, finished] = fiber.exit();
    assert.ok(finished, 'a fiber was left unfinished by the scheduler');
  }
});

// A fiber parked on a host operation does not hold up the others: a parked fiber is
// not progress, and the queue moves on.
test('a parked fiber does not hold up the others', () => {
  const scheduler = new Scheduler();
  const parked = scheduler.Fork(Callback(() => {}));
  const ready = scheduler.Fork(Succeed(7));

  scheduler.Run();

  const [, parkedFinished] = parked.exit();
  assert.ok(!parkedFinished, 'a fiber whose host operation never called done reported an exit');
  assert.equal(value(assert, mustExit(assert, ready)), 7);
});

test('an interruption is a cause and not a typed failure', () => {
  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(Interrupt());
  scheduler.Run();

  const c = cause(assert, mustExit(assert, fiber));
  assert.ok(c.isInterrupted(), `want an interruption, got ${c}`);
  assert.ok(!c.isFailure(), 'an interruption reported itself as a typed failure');
  assert.ok(!c.isDefect(), 'an interruption reported itself as a defect');
  const [by, named] = c.interruptedBy();
  assert.ok(named && by === fiber.id(), `want the interruption to name fiber ${fiber.id()}, got ${by} (named=${named})`);
});

test('an interrupted awaiter detaches before its target completes', () => {
  const scheduler = new Scheduler();
  let completeTarget;
  let continued = false;
  const target = scheduler.Fork(Callback((done) => { completeTarget = done; }));
  const waiter = scheduler.Fork(FlatMap(target.await(), () => {
    continued = true;
    return Succeed(true);
  }));
  scheduler.Run();
  waiter.interruptUnsafe();
  scheduler.Run();
  completeTarget(Succeed(17));
  scheduler.Run();
  assert.equal(continued, false);
  assert.equal(value(assert, mustExit(assert, target)), 17);
  assert.ok(cause(assert, mustExit(assert, waiter)).isInterrupted());
});

// Cancelling a fiber that has already finished changes nothing, and the operation it
// was waiting on, if it had one, cannot be used to reopen it either.
test('cancelling a finished fiber changes nothing', () => {
  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(Succeed('done'));
  scheduler.Run();
  const before = mustExit(assert, fiber);

  fiber.interruptUnsafe();
  scheduler.Run();

  const after = mustExit(assert, fiber);
  assert.ok(after.isSuccess() && value(assert, after) === 'done', 'the cancel changed a finished fiber');
  const [, hasCause] = before.cause();
  assert.ok(!hasCause, 'the exit before the cancel was already a failure');
});

test('fibers on one scheduler have distinct ids', () => {
  const scheduler = new Scheduler();
  const first = scheduler.Fork(Succeed(1));
  const second = scheduler.Fork(Succeed(2));
  assert.notEqual(first.id(), second.id(), 'two fibers share an id');
});

test('run reports a computation that never finishes as a defect', () => {
  const c = cause(assert, Run(Callback(() => {})));
  assert.ok(c.isDefect(), `want a defect for a computation that never finishes, got ${c}`);
  const [payload] = c.defect();
  assert.equal(payload, 'the computation parked and nothing woke it');
});
