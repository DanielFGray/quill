import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  Succeed,
  Fail,
  Die,
  OrDie,
  Interrupt,
  Catch,
  FlatMap,
  Sync,
  Ok,
  Run,
  Scheduler,
  Callback,
  Service,
  Provide,
  AcquireUseRelease,
  AcquireRelease,
  Scoped,
  ForkChild,
} from './index.js';
import { Clock, invalid, value, cause, mustExit } from './fixture.js';

const host = (entries) => new Map(entries);

// Two provided values of the same name must resolve to the innermost one, because a
// row is a stack and the inner declaration shadows the outer. Reading the row by a
// key, with no type to fall back on, still has to get this right or provide is
// useless.
test('the innermost provide shadows an outer one of the same primitive', async () => {
  const read = () => FlatMap(Service('clock'), (c) => Succeed(c.Now()));
  const exit = await Run(Provide(Provide(read(), 'clock', new Clock(2)), 'clock', new Clock(1)), host([['clock', new Clock(9)]]));
  assert.equal(value(assert, exit), 2);
});

test('a provide supplies a primitive to the effect it wraps and to nothing else', async () => {
  const read = () => FlatMap(Service('clock'), (c) => Succeed(c.Now()));
  const row = host([['clock', new Clock(9)]]);
  assert.equal(value(assert, await Run(Provide(read(), 'clock', new Clock(3)), row)), 3);
  assert.equal(value(assert, await Run(read(), row)), 9, "want the host's clock outside the provide");
});

// A provided value must not outlive the scope that pushed it. The row is a stack, so
// a leak is a value still visible after the scope that provided it is gone.
//
// A provided scope that ends in a defect or an interruption cannot be read from
// outside, because nothing in the API continues past either. The pop on those two
// paths is the same release the scope tests count.
test('a provided value does not outlive its scope', async () => {
  for (const ending of ['success', 'typed failure']) {
    const read = () => FlatMap(Service('clock'), (c) => Succeed(c.Now()));
    const row = host([['clock', new Clock(9)]]);
    // The provided scope has to end before the read after it, or the read is still
    // inside the scope and the row is still the provided one.
    const use = () => (ending === 'success' ? read() : Fail(invalid('failed')));
    const provided = Provide(FlatMap(read(), () => use()), 'clock', new Clock(7));
    if (ending === 'success') {
      const exit = await Run(FlatMap(provided, () => read()), row);
      assert.equal(value(assert, exit), 9, `${ending}: want the host's clock after the provided scope`);
      continue;
    }
    // A typed failure is catchable, so a read after the scope still runs and the row
    // it finds is the host's.
    const recovered = await Run(Catch(provided, () => read()), row);
    assert.equal(value(assert, recovered), 9, `${ending}: want the host's clock after a provided scope that failed`);
  }
});

// A scope released twice runs somebody's cleanup twice, so the count is the assertion
// for a bracket whose release itself parks and is then woken. That is the shape in
// which a double release is easiest to introduce.
test('a release that parks and is woken runs once', () => {
  let released = 0;
  let wake = null;
  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(AcquireUseRelease(Succeed('resource'),
    () => Succeed('used'),
    (_resource, _exit) => FlatMap(Callback((done) => {
      wake = done;
    }), () => {
      released++;
      return Succeed(null);
    })));
  scheduler.Run();
  assert.equal(released, 0, 'the release ran before the use finished');
  assert.ok(wake !== null, 'the release never parked on its host operation');

  wake(Succeed(null));
  scheduler.Run();
  assert.equal(released, 1, `want the release once, it ran ${released} times`);

  // A second done from the same operation must not run the release again.
  wake(Succeed(null));
  scheduler.Run();
  assert.equal(released, 1, `the second done ran the release again: ${released} times`);
  assert.equal(value(assert, mustExit(assert, fiber)), 'used');
});

// A host operation that calls its done before it returns has already finished, so the
// fiber must not park. If it parked, the operation's result would be lost and the
// fiber would wait for a done that had already been given.
test('a host operation that finishes without parking does not park', async () => {
  let woken = false;
  const exit = await Run(Callback((done) => {
    done(Succeed(7));
    woken = true;
  }));
  assert.ok(woken, 'the operation never called done');
  assert.equal(value(assert, exit), 7);
});

// A done called twice is a host operation that reported twice. The fiber has moved on
// after the first, and the second result would reopen it, so the second call must be
// dropped.
test('a second done from the same operation is dropped', () => {
  let done = null;
  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(FlatMap(Callback((d) => {
    done = d;
  }), (n) => Succeed(n * 2)));
  scheduler.Run();

  const [, finished] = fiber.exit();
  assert.ok(!finished, 'the fiber finished although the host operation had not called done');
  done(Succeed(21));
  scheduler.Run();
  assert.equal(value(assert, mustExit(assert, fiber)), 42);

  done(Succeed(1000));
  scheduler.Run();
  assert.equal(value(assert, mustExit(assert, fiber)), 42, "the second done changed a finished fiber's result");
});

// A provided scope is a bracket over the row, so it releases on every path, and the
// cause it was holding is the exit. The pop on the failure and interruption paths is
// the same release the scope tests count, so this only says the channel survives.
test('a provided scope that ends in a cause still ends on that cause', async () => {
  const endings = [[Die('a bug'), 'isDefect'], [Interrupt(), 'isInterrupted'], [Fail(invalid('nope')), 'isFailure']];
  for (const [effect, channel] of endings) {
    const exit = await Run(Provide(effect, 'clock', new Clock(7)));
    assert.ok(!exit.isSuccess(), 'the provided scope reported a value');
    assert.ok(cause(assert, exit)[channel](), `want the ${channel} to survive the provide`);
  }
});

test('a default is built once on a lookup miss', async () => {
  let builds = 0;
  const build = FlatMap(Succeed(null), () => {
    builds++;
    return Succeed(new Clock(4));
  });
  const defaults = new Map([['clock', { build, pick: null }]]);
  const read = () => FlatMap(Service('clock'), (c) => Succeed(c.Now()));
  const exit = await Run(FlatMap(read(), () => read()), new Map(), defaults);
  assert.equal(value(assert, exit), 4);
  assert.equal(builds, 1);
});

test('a default that uses orDie exposes its typed build failure as a defect', async () => {
  const failure = invalid('default build failed');
  const defaults = new Map([['clock', { build: OrDie(Fail(failure)), pick: null }]]);
  const exit = await Run(Service('clock'), new Map(), defaults);
  const defect = cause(assert, exit);
  assert.equal(defect.isFailure(), false);
  assert.equal(defect.defect()[0], failure);
});

test('one default layer that provides two services builds once', async () => {
  let builds = 0;
  const layer = Sync(() => {
    builds++;
    return Ok({ clock: new Clock(4), logger: { writeLog() { return null; } } });
  });
  const defaults = new Map([
    ['clock', { build: layer, pick: 'clock' }],
    ['logger', { build: layer, pick: 'logger' }],
  ]);
  const program = FlatMap(Service('clock'), (clock) => FlatMap(Service('logger'), () => Succeed(clock.Now())));
  assert.equal(value(assert, await Run(program, new Map(), defaults)), 4);
  assert.equal(builds, 1);
});

test('concurrent first reads share one default build', () => {
  let builds = 0;
  let wake = null;
  const build = Callback((done) => {
    builds++;
    wake = done;
  });
  const defaults = new Map([['clock', { build: FlatMap(build, () => Succeed(new Clock(4))), pick: null }]]);
  const read = () => FlatMap(Service('clock'), (c) => Succeed(c.Now()));
  const scheduler = new Scheduler(new Map(), defaults);
  const fiber = scheduler.Fork(FlatMap(ForkChild(read()), (a) => FlatMap(ForkChild(read()), (b) => FlatMap(a.join(), (x) => FlatMap(b.join(), (y) => Succeed([x, y]))))));
  scheduler.Run();
  assert.equal(builds, 1, 'the first reader starts one build');
  assert.ok(wake !== null, 'the default build never parked');
  wake(Succeed(null));
  scheduler.Run();
  assert.deepEqual(value(assert, mustExit(assert, fiber)), [4, 4]);
  assert.equal(builds, 1, 'concurrent readers shared the build');
});

test('interrupting the first reader leaves the run default build available', () => {
  let builds = 0;
  let wakeBuild = null;
  let wakeGate = null;
  const build = Callback((done) => {
    builds++;
    wakeBuild = done;
  });
  const defaults = new Map([['clock', { build, pick: null }]]);
  const read = () => FlatMap(Service('clock'), (clock) => Succeed(clock.Now()));
  let first = null;
  const program = FlatMap(ForkChild(read()), (reader) => {
    first = reader;
    return FlatMap(Callback((done) => { wakeGate = done; }), () => FlatMap(
      reader.interrupt(),
      () => FlatMap(ForkChild(read()), (next) => FlatMap(next.join(), (value) => Succeed(value))),
    ));
  });
  const scheduler = new Scheduler(new Map(), defaults);
  const parent = scheduler.Fork(program);
  scheduler.Run();
  assert.equal(builds, 1, 'the first reader started one parked layer build');
  assert.ok(wakeGate !== null, 'the main fiber did not park at the gate');
  assert.ok(wakeBuild !== null, 'the layer build did not park');

  wakeGate(Succeed(null));
  scheduler.Run();
  assert.ok(first !== null, 'the first reader did not start');
  const [firstExit, firstFinished] = first.exit();
  assert.ok(firstFinished, 'the interrupted first reader did not finish');
  assert.ok(cause(assert, firstExit).isInterrupted(), 'the first reader was not interrupted');
  assert.equal(builds, 1, 'interrupting the reader restarted or cancelled the layer build');

  wakeBuild(Succeed(new Clock(4)));
  scheduler.Run();
  assert.equal(value(assert, mustExit(assert, parent)), 4, 'the second reader did not receive the built service');
  assert.equal(builds, 1);
});

test('an explicit provide shadows the default', async () => {
  let builds = 0;
  const build = FlatMap(Succeed(null), () => {
    builds++;
    return Succeed(new Clock(4));
  });
  const defaults = new Map([['clock', { build, pick: null }]]);
  const read = () => FlatMap(Service('clock'), (c) => Succeed(c.Now()));
  const exit = await Run(Provide(read(), 'clock', new Clock(7)), new Map(), defaults);
  assert.equal(value(assert, exit), 7);
  assert.equal(builds, 0, 'the shadowed default still built');
});

test('a failing default build fails later readers without retry', async () => {
  let builds = 0;
  const build = FlatMap(Succeed(null), () => {
    builds++;
    return Fail(invalid('no clock'));
  });
  const defaults = new Map([['clock', { build, pick: null }]]);
  const read = Catch(Service('clock'), () => Catch(Service('clock'), () => Succeed(builds)));
  const exit = await Run(read, new Map(), defaults);
  assert.equal(value(assert, exit), 1);
});

test('a default resource is released after the root scope body', async () => {
  const events = [];
  const build = FlatMap(AcquireRelease(Succeed('res'), (_resource, _exit) => {
    events.push('release');
    return Succeed(null);
  }), () => Succeed(new Clock(1)));
  const defaults = new Map([['clock', { build, pick: null }]]);
  const program = Scoped(FlatMap(Service('clock'), () => {
    events.push('body');
    return Succeed(1);
  }));
  assert.equal(value(assert, await Run(program, new Map(), defaults)), 1);
  assert.deepEqual(events, ['body', 'release']);
});
