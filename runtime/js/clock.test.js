// Sleep is a host timer a program can cancel, and Now reads the host clock. The
// timer functions are stubbed so a test sees exactly which timers were set and
// cleared, and fires them by hand.
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { FlatMap, Sync, Ok, Run, Scheduler, Sleep, Now, YieldNow, Settle } from './index.js';
import { value, mustExit } from './fixture.js';

// stubTimers replaces setTimeout and clearTimeout for one test and hands back the
// timers it saw. restore must run in a finally.
function stubTimers() {
  const real = { set: globalThis.setTimeout, clear: globalThis.clearTimeout };
  const timers = [];
  globalThis.setTimeout = (fn, ms) => {
    const timer = { fn, ms, cleared: false };
    timers.push(timer);
    return timer;
  };
  globalThis.clearTimeout = (timer) => { timer.cleared = true; };
  return {
    timers,
    restore() {
      globalThis.setTimeout = real.set;
      globalThis.clearTimeout = real.clear;
    },
  };
}

test('Sleep sets a timer for its delay and completes when it fires', () => {
  const stub = stubTimers();
  try {
    const scheduler = new Scheduler();
    const fiber = scheduler.ForkMain(Sleep(250));
    scheduler.Run();
    assert.equal(stub.timers.length, 1);
    assert.equal(stub.timers[0].ms, 250);
    assert.equal(fiber.exit()[1], false);
    stub.timers[0].fn();
    assert.equal(fiber.exit()[1], true);
    assert.equal(stub.timers[0].cleared, false);
  } finally {
    stub.restore();
  }
});

test('an interrupted Sleep clears its timer', () => {
  const stub = stubTimers();
  try {
    const scheduler = new Scheduler();
    const fiber = scheduler.ForkMain(Sleep(60000));
    scheduler.Run();
    assert.equal(stub.timers.length, 1);
    assert.equal(stub.timers[0].cleared, false);
    fiber.interruptUnsafe();
    scheduler.Run();
    assert.equal(stub.timers[0].cleared, true);
    assert.equal(scheduler.hostOperations, 0);
    assert.equal(mustExit(assert, fiber).cause()[0].isInterrupted(), true);
  } finally {
    stub.restore();
  }
});

test('Sleep of zero or less sets no timer', async () => {
  const stub = stubTimers();
  try {
    for (const ms of [0, -5]) {
      const exit = await Run(Sleep(ms));
      assert.equal(value(assert, exit), null);
    }
    assert.equal(stub.timers.length, 0);
  } finally {
    stub.restore();
  }
});

test('Now is an Effect that reads the host clock in milliseconds when it runs', () => {
  const scheduler = new Scheduler();
  const effect = Now();
  const before = Date.now();
  const fiber = scheduler.ForkMain(effect);
  scheduler.Run();
  const now = value(assert, mustExit(assert, fiber));
  assert.ok(Number.isInteger(now));
  assert.ok(now >= before && now <= Date.now());
});

test('Settle in a run with a lone fiber completes instead of parking forever', async () => {
  assert.equal(value(assert, await Run(FlatMap(Settle(), () => Sync(() => Ok(7))))), 7);
  assert.equal(value(assert, await Run(FlatMap(YieldNow(), () => Sync(() => Ok(8))))), 8);
});

test('an interrupted settler leaves the scheduler no stale settler', () => {
  const scheduler = new Scheduler();
  const fiber = scheduler.ForkMain(Settle());
  // Run wakes the settler at once, so interrupt before the scheduler runs.
  fiber.interruptUnsafe();
  scheduler.Run();
  assert.equal(scheduler.settlers.length, 0);
  assert.equal(mustExit(assert, fiber).cause()[0].isInterrupted(), true);
});
