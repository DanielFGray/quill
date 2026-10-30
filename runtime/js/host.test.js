// The host drives the scheduler, and the boundary operations design.md#effect-callbacks, design.md#js-error and
// design.md#sync-or-async sit under it. Everything here is about the edge between a computation and
// the world outside it: a wake, a run through a runner, a throw, a promise.
import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  Succeed,
  Fail,
  FlatMap,
  Sync,
  Ok,
  Run,
  Scheduler,
  Callback,
  Adopt,
  CaptureSync,
  Perform,
  JsError,
  MakeRunner,
  RunWith,
  RunExitWith,
  ForkWith,
  RunnerClosed,
  RunFailure,
  Die,
  Provide,
  Scoped,
  NewDeferred,
  Service,
  ScopeKey,
} from './index.js';
import { value, cause, mustExit } from './fixture.js';

// settled reports whether a promise settles before the next turn of the event
// loop. Awaiting an answer that never comes would hang the test instead of
// failing it, so a run that must stay pending is raced against one turn.
const SETTLED = 'settled';
const PENDING = 'pending';
function settled(answer) {
  return Promise.race([
    answer.then(() => SETTLED, () => SETTLED),
    new Promise((resolve) => setImmediate(() => resolve(PENDING))),
  ]);
}

const PARKED_FOREVER = 'the computation parked and nothing woke it';

// A wake arrives on a later turn of the event loop, after the drain that began the
// run has already finished. The host has to bring the machine back, which is the
// whole of design.md#host-drives-scheduler and the shape a setImmediate poll used to paper over.
test('a wake after the first drain finishes the run', async () => {
  let resolveHost;
  const hostAnswer = new Promise((resolve) => { resolveHost = resolve; });
  const run = Run(FlatMap(Adopt(hostAnswer), (n) => Sync(() => Ok(n * 2))));
  resolveHost(21);
  assert.equal(value(assert, await run), 42);
});

test('several wakes arrive on later turns, each one finishing its own step', async () => {
  let parked = 0;
  const wake = (n) => Callback((done) => {
    parked++;
    setImmediate(() => done(Succeed(n)));
  });
  const run = Run(FlatMap(FlatMap(wake(1), () => wake(2)), (reached) => Succeed(reached)));
  assert.equal(value(assert, await run), 2);
  assert.equal(parked, 2, `want both host operations to have parked, ${parked} did`);
});

test('a host operation that answers while it registers never parks', async () => {
  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(Callback((done) => done(Succeed(1))));
  scheduler.Run();
  assert.equal(value(assert, mustExit(assert, fiber)), 1);
  assert.equal(scheduler.hostOperations, 0, 'a registration that answered while registering counted as outstanding');
});

// A parked Callback is an outstanding host operation whatever its registration
// returned, and an outstanding host operation means the run waits: the host may
// still move it. This one never does, so the run never answers, as Effect.never
// does not.
test('a callback the host never completes leaves the run pending', async () => {
  assert.equal(await settled(Run(Callback(() => {}))), PENDING);
});

// A run with nothing runnable and nothing outstanding can never move again, and
// saying so is a defect rather than a hang. A Deferred nobody completes is the
// plainest such run: nothing outside the machine owes it an answer.
test('a fiber waiting on a deferred nobody completes is a deadlock', async () => {
  const exit = await Run(NewDeferred().await());
  const c = cause(assert, exit);
  assert.ok(c.isDefect(), `want a deadlock to be a defect, got ${c}`);
  const [payload] = c.defect();
  assert.equal(payload, PARKED_FOREVER);
});

// The same run with one host operation outstanding is not yet a deadlock, because
// the host may still wake it. When that operation finishes and leaves the fiber on
// a Deferred nobody completes, the run reports the deadlock then and not before.
test('a deadlock is reported once the last outstanding host operation finishes', async () => {
  const deferred = NewDeferred();
  let hostAnswer = null;
  const run = Run(FlatMap(Callback((done) => { hostAnswer = done; }), () => deferred.await()));
  assert.equal(await settled(run), PENDING, 'the run answered while a host operation was outstanding');

  hostAnswer(Succeed(null));
  const exit = await run;
  const c = cause(assert, exit);
  assert.ok(c.isDefect(), `want a deadlock once nothing was outstanding, got ${c}`);
  assert.equal(c.defect()[0], PARKED_FOREVER);
});

// Interruption has to end the outstanding operation, or a later run can never be
// told it is deadlocked: the count would sit above zero forever.
test('interrupting a fiber lowers the outstanding count exactly once', async () => {
  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(Callback((done) => { globalThis.__late = done; }));
  scheduler.Run();
  assert.equal(scheduler.hostOperations, 1, 'a parked callback is not an outstanding host operation');

  fiber.requestInterrupt(fiber.id());
  scheduler.Run();
  assert.equal(scheduler.hostOperations, 0, `the interrupted wait left ${scheduler.hostOperations} outstanding`);

  globalThis.__late(Succeed('too late'));
  scheduler.Run();
  assert.equal(scheduler.hostOperations, 0, 'a late answer from a cancelled wait counted again');
  assert.ok(cause(assert, mustExit(assert, fiber)).isInterrupted(), 'a late answer reopened a cancelled fiber');
  delete globalThis.__late;
});

// MakeRunner is what a program hands a host callback, so every test here goes through
// a program rather than calling the constructor: the runner is read off a running
// fiber, and JS calls it afterwards, from outside the scheduler.
//
// The program hands the runner out and then parks on a host operation nobody
// completes, which is what keeps the run and its Scope alive for the test to call
// into. That park is the shape a real caller has anyway: a function handed to JS
// stays usable while the run that made it is still running.
//
// openRunner runs MakeRunner under whatever services the caller wants, and returns
// the runner once the run has parked.
function openRunner(host = new Map(), wrap = (made) => made) {
  const scheduler = new Scheduler();
  let runner = null;
  Run(FlatMap(
    wrap(MakeRunner()),
    (made) => {
      runner = made;
      // Park on a host operation that never answers, so the Scope the runner
      // captured stays open for the test to call into.
      return Callback(() => {});
    },
  ), host);
  scheduler.Run();
  return [runner, scheduler];
}

test('a run through a runner runs from outside the scheduler on that scheduler', async () => {
  const [runner, scheduler] = openRunner();

  const answer = RunWith(runner, FlatMap(Service(ScopeKey), () => Succeed('ran')));
  scheduler.Run();
  assert.equal(await answer, 'ran');
});

// The services are the caller's: the host row the run was given, and a value it
// provided over that same key, both have to reach a run the caller did not perform.
test('a run through a runner sees the host row and the services the caller had', async () => {
  const [fromHostRow, hostScheduler] = openRunner(new Map([['clock', { hour: 9 }]]));
  const fromHost = RunWith(fromHostRow, FlatMap(Service('clock'), (clock) => Succeed(clock.hour)));
  hostScheduler.Run();
  assert.equal(await fromHost, 9, 'the run did not see the host row');

  const [underProvide, provideScheduler] = openRunner(
    new Map([['clock', { hour: 9 }]]),
    (made) => Provide(made, 'clock', { hour: 11 }),
  );
  const fromProvided = RunWith(underProvide, FlatMap(Service('clock'), (clock) => Succeed(clock.hour)));
  provideScheduler.Run();
  assert.equal(await fromProvided, 11, 'the run did not see the value the caller provided');
});

test('runWith rejects with a RunFailure that keeps each reason, and runExitWith resolves with them', async () => {
  const [runner, scheduler] = openRunner();

  const typed = RunWith(runner, Fail('no good'));
  const defect = RunWith(runner, Die('boom'));
  const exit = RunExitWith(runner, Fail('no good'));
  scheduler.Run();
  await assert.rejects(typed, (rejected) => {
    assert.ok(rejected instanceof RunFailure);
    assert.deepEqual(rejected.reasons, [{ _tag: 'Fail', error: 'no good' }]);
    return true;
  });
  await assert.rejects(defect, (rejected) => {
    assert.deepEqual(rejected.reasons, [{ _tag: 'Die', defect: 'boom' }]);
    return true;
  });
  assert.deepEqual(await exit, { _tag: 'Failure', reasons: [{ _tag: 'Fail', error: 'no good' }] });
});

// After the Scope closes a call has nothing to run in: runWith and runExitWith
// reject with RunnerClosed, since a value or a failure would claim a result the
// program never produced, and forkWith does nothing.
test('a run form called after the run that made the runner ended is closed', async () => {
  let runner = null;
  const exit = await Run(Scoped(FlatMap(MakeRunner(), (made) => {
    runner = made;
    return Succeed(null);
  })));
  assert.equal(value(assert, exit), null);

  // The run finished, so the Scope MakeRunner captured closed with it.
  const scheduler = new Scheduler();
  let ran = false;
  const late = Sync(() => { ran = true; return Ok(null); });
  await assert.rejects(RunWith(runner, late), RunnerClosed);
  await assert.rejects(RunExitWith(runner, late), RunnerClosed);
  assert.equal(ForkWith(runner, late), null);
  scheduler.Run();
  assert.equal(ran, false, 'a run started after the Scope it was given closed');
});

// An interruption is the Scope doing its work and a typed failure cannot occur, so
// a defect is the one thing forkWith has to report. It must reach the host's
// uncaught-error path and not be swallowed.
test('a defect in a forkWith run is thrown to the host, and a normal run is not', async () => {
  const [runner, scheduler] = openRunner();
  const seen = [];
  // The test runner listens for uncaught errors too, and would fail this test for the
  // very throw it checks, so its listeners step aside while this one runs.
  const others = process.listeners('uncaughtException');
  process.removeAllListeners('uncaughtException');
  process.on('uncaughtException', (error) => { seen.push(error); });
  try {
    ForkWith(runner, Succeed(1));
    ForkWith(runner, Die('boom'));
    scheduler.Run();
    await new Promise((resolve) => setImmediate(resolve));
  } finally {
    process.removeAllListeners('uncaughtException');
    for (const other of others) process.on('uncaughtException', other);
  }
  assert.equal(seen.length, 1);
  assert.ok(seen[0] instanceof RunFailure);
  assert.deepEqual(seen[0].reasons, [{ _tag: 'Die', defect: 'boom' }]);
});

test('a promise adopts to a value, and a rejection is a typed failure or a defect', async () => {
  assert.equal(value(assert, await Run(Adopt(Promise.resolve(42)))), 42);

  const rejected = cause(assert, await Run(Adopt(Promise.reject(new Error('offline')))));
  assert.ok(rejected.isFailure(), `want a typed failure from a rejection, got ${rejected}`);
  assert.equal(rejected.typed()[0]._tag, 'JsError');
  assert.equal(rejected.typed()[0].message, 'offline');

  const asDefect = cause(assert, await Run(Adopt(Promise.reject(new TypeError('offline')), false)));
  assert.ok(asDefect.isDefect(), `want a defect from a rejection, got ${asDefect}`);
  const [payload] = asDefect.defect();
  assert.equal(payload._tag, 'JsError');
  assert.equal(payload.name, 'TypeError');
  assert.equal(payload.message, 'offline');
});

test('a synchronous throw is captured as a typed failure or a defect', async () => {
  const thrown = Object.assign(new Error('bad host call'), { name: 'RangeError' });
  const typed = cause(assert, await Run(CaptureSync(() => { throw thrown; })));
  assert.ok(typed.isFailure(), `want a typed failure, got ${typed}`);
  assert.equal(typed.typed()[0]._tag, 'JsError');
  assert.equal(typed.typed()[0].name, 'RangeError');
  assert.equal(typed.typed()[0].original, thrown);

  const defect = cause(assert, await Run(CaptureSync(() => { throw thrown; }, false)));
  assert.ok(defect.isDefect(), `want a defect, got ${defect}`);
  assert.equal(defect.defect()[0]._tag, 'JsError');
  assert.equal(defect.defect()[0].original, thrown);
});

// Perform is the whole of a host call, so each half is proved here and the pair
// is proved with them: a call that answers at once, a call that answers later, a
// call that throws before it answers, and a promise that rejects. The typed flag
// is one flag for both halves, so a defect is a defect whichever side reported it.
test('a host call that answers at once is a success', async () => {
  assert.equal(value(assert, await Run(Perform(() => 42))), 42);
  assert.equal(value(assert, await Run(Perform(() => 'ready'))), 'ready');
});

test('a host call that answers later is adopted', async () => {
  // The promise answers on a later turn of the event loop, which is the shape a
  // real host call has: the answer is not in hand when the call returns.
  const later = new Promise((resolve) => { setImmediate(() => resolve(42)); });
  assert.equal(value(assert, await Run(Perform(() => later))), 42);
});

test('a host call that throws is a typed failure or a defect', async () => {
  const thrown = Object.assign(new Error('bad host call'), { name: 'RangeError' });

  const typed = cause(assert, await Run(Perform(() => { throw thrown; })));
  assert.ok(typed.isFailure(), `want a typed failure, got ${typed}`);
  assert.equal(typed.typed()[0]._tag, 'JsError');
  assert.equal(typed.typed()[0].name, 'RangeError');
  assert.equal(typed.typed()[0].original, thrown);

  const defect = cause(assert, await Run(Perform(() => { throw thrown; }, false)));
  assert.ok(defect.isDefect(), `want a defect, got ${defect}`);
  assert.equal(defect.defect()[0].original, thrown);
});

test('a host call whose promise rejects is a typed failure or a defect', async () => {
  const rejected = cause(assert, await Run(Perform(() => Promise.reject(new TypeError('offline')))));
  assert.ok(rejected.isFailure(), `want a typed failure from a rejection, got ${rejected}`);
  assert.equal(rejected.typed()[0].name, 'TypeError');

  const asDefect = cause(assert, await Run(Perform(() => Promise.reject(new TypeError('offline')), false)));
  assert.ok(asDefect.isDefect(), `want a defect from a rejection, got ${asDefect}`);
  assert.equal(asDefect.defect()[0].name, 'TypeError');
});

// A call that throws is never adopted: the throw is the whole answer, and a
// thenable hidden behind it is a host's own mistake rather than a value to wait
// for. Capture comes first in the pair precisely so a throw never reaches Adopt.
test('a host call that throws never reaches the adoption', async () => {
  let adopted = false;
  const thenable = { then: () => { adopted = true; } };
  const thrown = cause(assert, await Run(Perform(() => { throw thenable; })));
  assert.ok(thrown.isFailure(), `want the throw itself, got ${thrown}`);
  assert.equal(thrown.typed()[0].original, thenable);
  assert.equal(adopted, false, 'a thrown thenable was adopted instead of reported');
});

test('JsError carries the name, message, stack and original value', () => {
  const thrown = new TypeError('nope');
  const error = JsError(thrown);
  assert.equal(error._tag, 'JsError');
  assert.equal(error.name, 'TypeError');
  assert.equal(error.message, 'nope');
  assert.equal(typeof error.stack, 'string');
  assert.equal(error.original, thrown);

  // A thrown value that is not an error object still becomes a JsError, because a
  // host may throw anything and the boundary cannot refuse to describe it.
  const primitive = JsError('a bare string');
  assert.equal(primitive.name, 'Error');
  assert.equal(primitive.message, 'a bare string');
  assert.equal(primitive.original, 'a bare string');
});

// A promise cannot be cancelled, so an interruption ends the wait and the late
// answer is dropped. The count has to fall with it, or this run would look alive
// forever.
test('an interrupted adoption drops the late settle and lowers the count', async () => {
  const scheduler = new Scheduler();
  let settle = null;
  const fiber = scheduler.Fork(Adopt(new Promise((resolve) => { settle = resolve; })));
  scheduler.Run();
  assert.equal(scheduler.hostOperations, 1, 'an adoption in flight is not an outstanding host operation');

  fiber.requestInterrupt(fiber.id());
  scheduler.Run();
  assert.equal(scheduler.hostOperations, 0, `an interrupted adoption left ${scheduler.hostOperations} outstanding`);
  assert.ok(cause(assert, mustExit(assert, fiber)).isInterrupted(), 'the interrupted adoption did not end on the interruption');

  settle(99);
  scheduler.Run();
  assert.ok(cause(assert, mustExit(assert, fiber)).isInterrupted(), 'a late settle reopened a cancelled adoption');
  assert.equal(scheduler.hostOperations, 0, 'a late settle counted as a host operation again');
});

test('Adopt runs a runtime Effect as the answer, as a service implemented in Quill gives one', async () => {
  const answer = FlatMap(Succeed(20), (n) => Sync(() => Ok(n + 1)));
  assert.equal(value(assert, await Run(Adopt(answer))), 21);
  assert.equal(value(assert, await Run(Perform(() => answer, false))), 21);
});
