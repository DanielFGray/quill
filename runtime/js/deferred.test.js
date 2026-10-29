import test from 'node:test';
import assert from 'node:assert/strict';
import { NewDeferred, MakeDeferred, DeferredDone, Succeeded, Scheduler, Run, Succeed, FailCause, DieCause, InterruptCause } from './index.js';

test('Deferred wakes all waiters with one completion and rejects later completion', async () => {
  const cell = NewDeferred();
  const scheduler = new Scheduler();
  const first = scheduler.Fork(cell.await());
  const second = scheduler.Fork(cell.await());
  scheduler.Run();
  assert.equal(first.exit()[1], false);
  assert.equal(scheduler.Fork(cell.succeed(42)).exit()[1], false);
  scheduler.Run();
  assert.deepEqual(first.exit()[0].value(), [42, true]);
  assert.deepEqual(second.exit()[0].value(), [42, true]);
  const secondCompletion = scheduler.Fork(cell.succeed(9));
  scheduler.Run();
  assert.deepEqual(secondCompletion.exit()[0].value(), [false, true]);
});

test('an interrupted waiter leaves the cell available to other fibers', async () => {
  const cell = NewDeferred();
  const scheduler = new Scheduler();
  const interrupted = scheduler.Fork(cell.await());
  const survivor = scheduler.Fork(cell.await());
  scheduler.Run();
  interrupted.interruptUnsafe();
  scheduler.Run();
  assert.equal(interrupted.exit()[0].cause()[0].isInterrupted(), true);
  assert.equal(survivor.exit()[1], false);
  scheduler.Fork(cell.succeed('ready'));
  scheduler.Run();
  assert.deepEqual(survivor.exit()[0].value(), ['ready', true]);
});

test('Deferred propagates the completed Exit without changing its cause', async () => {
  for (const [exit, predicate] of [
    [{ effect: null }, 'isFailure'],
    [{ effect: null }, 'isDefect'],
    [{ effect: null }, 'isInterrupted'],
  ]) {
    const cell = NewDeferred();
    const scheduler = new Scheduler();
    const waiter = scheduler.Fork(cell.await());
    scheduler.Run();
    const effect = predicate === 'isFailure' ? cell.failCause(FailCause('nope'))
      : predicate === 'isDefect' ? cell.die('bug')
        : cell.done({ cause: () => [InterruptCause(3), true] });
    scheduler.Fork(effect);
    scheduler.Run();
    assert.equal(waiter.exit()[0].cause()[0][predicate](), true);
  }
});

test('make, poll and isDone expose the one-shot state', async () => {
  const scheduler = new Scheduler();
  const made = scheduler.Fork(MakeDeferred());
  scheduler.Run();
  const [cell] = made.exit()[0].value();
  const pendingState = scheduler.Fork(cell.isDone());
  assert.equal(pendingState.exit()[1], false);
  scheduler.Run();
  const emptyPoll = scheduler.Fork(cell.poll());
  scheduler.Run();
  assert.deepEqual(emptyPoll.exit()[0].value(), [null, true]);
  const completion = scheduler.Fork(cell.succeed(7));
  scheduler.Run();
  assert.deepEqual(completion.exit()[0].value(), [true, true]);
  const doneState = scheduler.Fork(cell.isDone());
  scheduler.Run();
  assert.deepEqual(doneState.exit()[0].value(), [true, true]);
  const completedPoll = scheduler.Fork(cell.poll());
  scheduler.Run();
  const [stored] = completedPoll.exit()[0].value();
  assert.deepEqual((await Run(stored)).value(), [7, true]);
});

test('interrupt completes with the completing fiber as its cause', async () => {
  const cell = NewDeferred();
  const scheduler = new Scheduler();
  const waiter = scheduler.Fork(cell.await());
  scheduler.Run();
  const completion = scheduler.Fork(cell.interrupt());
  scheduler.Run();
  assert.deepEqual(completion.exit()[0].value(), [true, true]);
  assert.equal(waiter.exit()[0].cause()[0].interruptedBy()[0], completion.id());
});

// DeferredDone is the function a Quill program binds: it completes the cell with the
// Exit as deferred.done does, and answers whether this call was the one that did.
test('DeferredDone completes the cell with the Exit and answers false the second time', () => {
  const cell = NewDeferred();
  const scheduler = new Scheduler();
  const waiter = scheduler.Fork(cell.await());
  scheduler.Run();
  const first = scheduler.Fork(DeferredDone(cell, Succeeded(7)));
  const second = scheduler.Fork(DeferredDone(cell, Succeeded(8)));
  scheduler.Run();
  assert.deepEqual([first.exit()[0].value()[0], second.exit()[0].value()[0]], [true, false]);
  assert.equal(waiter.exit()[0].value()[0], 7);
});
