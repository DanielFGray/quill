import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  Succeed,
  Fail,
  Die,
  Interrupt,
  FlatMap,
  Callback,
  OnInterrupt,
  NewDeferred,
  CombineCause,
  FailCause,
  InterruptCause,
  Run,
  Scheduler,
  Sequential,
  Bounded,
  Unbounded,
  Inherit,
  WithConcurrency,
  ForEach,
  ForEachResults,
  All,
  AllResults,
  ZipWith,
  Race,
  RaceAll,
  RaceFirst,
  OrDie,
  Sync,
  Ok,
  ForkDetach,
  YieldNow,
  InterruptFibers,
} from './index.js';
import { invalid, value, cause, mustExit, eventLog } from './fixture.js';

test('forEach of Succeed completes without forking or parking', async () => {
  const values = value(assert, await Run(ForEach(Bounded(2), [1, 2, 3, 4], (n) => Succeed(n * 10))));
  assert.deepEqual(values, [10, 20, 30, 40]);
});

test('forEach of a sync FlatMap chain completes on this turn', async () => {
  const values = value(assert, await Run(ForEach(Bounded(2), [1, 2, 3], (n) =>
    FlatMap(Succeed(n), (x) => Succeed(x + 1)))));
  assert.deepEqual(values, [2, 3, 4]);
});

test('forEach failFast of a sync Fail never starts later items', async () => {
  const started = [];
  const failed = cause(assert, await Run(ForEach(Bounded(4), [0, 1, 2], (item) => {
    started.push(item);
    return item === 0 ? Fail(invalid('stop')) : Succeed(item);
  })));
  assert.equal(failed.typed()[0].why, 'stop');
  assert.deepEqual(started, [0]);
});

test('bounded forEach starts only available work and preserves input order', () => {
  const scheduler = new Scheduler();
  const started = [];
  const done = new Map();
  const fiber = scheduler.Fork(ForEach(Bounded(2), [0, 1, 2, 3], (item) => Callback((resume) => {
    started.push(item);
    done.set(item, resume);
  })));
  scheduler.Run();
  assert.deepEqual(started, [0, 1]);

  done.get(1)(Succeed(10));
  scheduler.Run();
  assert.deepEqual(started, [0, 1, 2]);
  done.get(0)(Succeed(0));
  scheduler.Run();
  done.get(2)(Succeed(20));
  scheduler.Run();
  done.get(3)(Succeed(30));
  scheduler.Run();
  assert.deepEqual(value(assert, mustExit(assert, fiber)), [0, 10, 20, 30]);
});

test('forEach failure interrupts started siblings and skips unstarted items', () => {
  const scheduler = new Scheduler();
  const started = [];
  let fail;
  let interrupted = 0;
  const fiber = scheduler.Fork(ForEach(Bounded(2), [0, 1, 2], (item) => {
    started.push(item);
    if (item === 0) return Callback((resume) => { fail = resume; });
    return OnInterrupt(Callback(() => {}), () => {
      interrupted++;
      return Die('cleanup');
    });
  }));
  scheduler.Run();
  assert.deepEqual(started, [0, 1]);
  fail(Fail(invalid('stop')));
  scheduler.Run();
  const failed = cause(assert, mustExit(assert, fiber));
  assert.deepEqual(failed.reasons().map((reason) => reason.tag), ['Fail', 'Die']);
  assert.equal(failed.reasons()[0].error.why, 'stop');
  assert.equal(failed.reasons()[1].defect, 'cleanup');
  assert.equal(interrupted, 1);
  assert.deepEqual(started, [0, 1]);
});

test('All preserves record labels including reserved names and empty records', async () => {
  const values = value(assert, await Run(All(Unbounded, {
    user: Succeed(1),
    constructor: Succeed('ok'),
    length: Succeed(true),
    ['__proto__']: Succeed('proto'),
  })));
  assert.deepStrictEqual(values, { user: 1, constructor: 'ok', length: true, ['__proto__']: 'proto' });
  assert.equal(Object.getPrototypeOf(values), Object.prototype);
  assert.deepEqual(value(assert, await Run(All(Sequential, {}))), {});
});

test('result mode collects each success, typed failure, defect and interruption', async () => {
  const exits = value(assert, await Run(AllResults(Unbounded, [Succeed(7), Fail(invalid('bad')), Die('bug'), Interrupt()])));
  assert.equal(exits.length, 4);
  assert.equal(value(assert, exits[0]), 7);
  assert.equal(cause(assert, exits[1]).typed()[0].why, 'bad');
  assert.equal(cause(assert, exits[2]).defect()[0], 'bug');
  assert.ok(cause(assert, exits[3]).isInterrupted());

  const mapped = value(assert, await Run(ForEachResults(Bounded(2), [1, 2], (n) => n === 1 ? Fail('no') : Succeed(n * 3))));
  assert.equal(mapped[0].cause()[0].typed()[0], 'no');
  assert.equal(value(assert, mapped[1]), 6);
});

test('Inherit uses WithConcurrency and zipWith combines concurrent values', () => {
  const scheduler = new Scheduler();
  const started = [];
  const done = new Map();
  const mapped = WithConcurrency(Bounded(2), ForEach(Inherit, [0, 1, 2], (item) => Callback((resume) => {
    started.push(item);
    done.set(item, resume);
  })));
  const fiber = scheduler.Fork(mapped);
  scheduler.Run();
  assert.deepEqual(started, [0, 1]);
  done.get(0)(Succeed(0));
  scheduler.Run();
  done.get(1)(Succeed(1));
  scheduler.Run();
  done.get(2)(Succeed(2));
  scheduler.Run();
  assert.deepEqual(value(assert, mustExit(assert, fiber)), [0, 1, 2]);

  let left;
  let right;
  const pair = new Scheduler();
  const paired = pair.Fork(ZipWith(Bounded(2), Callback((resume) => { left = resume; }), Callback((resume) => { right = resume; }), (a, b) => a + b));
  pair.Run();
  left(Succeed(33));
  pair.Run();
  right(Succeed(9));
  pair.Run();
  assert.equal(value(assert, mustExit(assert, paired)), 42);
});

test('WithConcurrency restores the outer default after its scope', () => {
  const scheduler = new Scheduler();
  const started = [];
  const done = new Map();
  const outer = FlatMap(WithConcurrency(Bounded(2), Succeed(null)), () =>
    ForEach(Inherit, [0, 1], (item) => Callback((resume) => {
      started.push(item);
      done.set(item, resume);
    })));
  const fiber = scheduler.Fork(outer);
  scheduler.Run();
  assert.deepEqual(started, [0]);
  done.get(0)(Succeed(0));
  scheduler.Run();
  assert.deepEqual(started, [0, 1]);
  done.get(1)(Succeed(1));
  scheduler.Run();
  assert.deepEqual(value(assert, mustExit(assert, fiber)), [0, 1]);
});

test('a forked forEach inherits its parent concurrency default', () => {
  const scheduler = new Scheduler();
  const started = [];
  const done = new Map();
  const program = WithConcurrency(Bounded(2), ForEach(Inherit, [0], () =>
    ForEach(Inherit, [10, 20], (item) => Callback((resume) => {
      started.push(item);
      done.set(item, resume);
    }))));
  const fiber = scheduler.Fork(program);
  scheduler.Run();
  assert.deepEqual(started, [10, 20]);
  done.get(20)(Succeed(20));
  scheduler.Run();
  done.get(10)(Succeed(10));
  scheduler.Run();
  assert.deepEqual(value(assert, mustExit(assert, fiber)), [[10, 20]]);
});

// Direct Quill ADT shapes (_tag + constructor names) are accepted. This does
// not claim a concurrency window; parked scheduling tests own that.
test('direct Quill-shaped concurrency tags are accepted', async () => {
  const values = value(assert, await Run(ForEach(
    { _tag: 'Bounded', limit: 2 },
    [1, 2, 3],
    (n) => Succeed(n * 10),
  )));
  assert.deepEqual(values, [10, 20, 30]);
  assert.deepEqual(
    value(assert, await Run(ForEach({ _tag: 'Sequential' }, [4], (n) => Succeed(n)))),
    [4],
  );
  assert.deepEqual(
    value(assert, await Run(ForEach({ _tag: 'Unbounded' }, [5, 6], (n) => Succeed(n)))),
    [5, 6],
  );
});

test('malformed Bounded limit fails instead of hanging', async () => {
  const zero = cause(assert, await Run(ForEach({ _tag: 'Bounded', limit: 0 }, [1], (n) => Succeed(n))));
  assert.equal(zero.isDefect(), true);
  assert.match(zero.defect()[0].message, /positive integer limit/);
  const negative = cause(assert, await Run(ForEach({ _tag: 'Bounded', limit: -2 }, [1], (n) => Succeed(n))));
  assert.match(negative.defect()[0].message, /positive integer limit/);
  assert.throws(() => Bounded(0), { name: 'RangeError', message: /positive integer limit/ });
});

test('unknown concurrency tag fails instead of becoming sequential', async () => {
  const legacy = cause(assert, await Run(ForEach({ _tag: 'sequential' }, [1], (n) => Succeed(n))));
  assert.equal(legacy.isDefect(), true);
  assert.match(legacy.defect()[0].message, /unknown concurrency policy/);
  const wrongField = cause(assert, await Run(ForEach({ tag: 'Sequential' }, [1], (n) => Succeed(n))));
  assert.match(wrongField.defect()[0].message, /unknown concurrency policy/);
});

test('race starts both sides and cancels a queued loser during startup', async () => {
  let loserStarted = false;
  const result = await Run(Race(Unbounded, Succeed(42), FlatMap(Succeed(null), () => {
    loserStarted = true;
    return Succeed(0);
  })));
  assert.equal(value(assert, result), 42);
  assert.equal(loserStarted, false);
});

test('raceAll waits for a success and retains all failures if none succeeds', async () => {
  assert.equal(value(assert, await Run(RaceAll(Unbounded, [Fail('early'), Succeed(9)]))), 9);
  const failed = cause(assert, await Run(RaceAll(Unbounded, [Fail('left'), Fail('right')])));
  assert.deepEqual(failed.reasons().map((reason) => reason.error), ['left', 'right']);
});

test('raceFirst selects the first failure and waits for the active loser finalizer', () => {
  const scheduler = new Scheduler();
  let fail;
  let interrupted = 0;
  const left = Callback((resume) => { fail = resume; });
  const right = OnInterrupt(Callback(() => {}), () => {
    interrupted++;
    return Succeed(null);
  });
  const fiber = scheduler.Fork(RaceFirst(Unbounded, left, right));
  scheduler.Run();
  fail(Fail(invalid('first')));
  scheduler.Run();
  assert.equal(cause(assert, mustExit(assert, fiber)).typed()[0].why, 'first');
  assert.equal(interrupted, 1);
});

test('orDie moves every typed failure reason to defects', async () => {
  const error = invalid('fatal');
  const failed = cause(assert, await Run(OrDie(Fail(error))));
  assert.equal(failed.isFailure(), false);
  assert.equal(failed.defect()[0], error);

  const combined = CombineCause(FailCause('first'), CombineCause(FailCause('second'), InterruptCause(9)));
  const cell = NewDeferred();
  const effect = FlatMap(cell.failCause(combined), () => cell.await());
  const converted = cause(assert, await Run(OrDie(effect)));
  assert.deepEqual(converted.reasons().map((reason) => reason.tag), ['Die', 'Die', 'Interrupt']);
  assert.deepEqual(converted.reasons().map((reason) => reason.tag === 'Die' ? reason.defect : reason.by), ['first', 'second', 9]);
});

test('InterruptFibers interrupts every fiber of an array and waits for their cleanup', async () => {
  const log = new eventLog();
  const parked = (name) => OnInterrupt(Callback(() => undefined), () => Sync(() => { log.note(name); return Ok(null); }));
  const exit = await Run(FlatMap(ForkDetach(parked('a')), (a) => FlatMap(ForkDetach(parked('b')), (b) =>
    FlatMap(YieldNow(), () => FlatMap(InterruptFibers([a, b]), () => Sync(() => { log.note('after'); return Ok(null); }))))));
  assert.equal(value(assert, exit), null);
  assert.equal(log.order(), 'a,b,after');
});
