import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  Succeed,
  Fail,
  Die,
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
} from './index.js';
import { Clock, Invalid, value, cause, mustExit } from './fixture.js';

const host = (entries) => new Map(entries);

// Two provided values of the same name must resolve to the innermost one, because a
// row is a stack and the inner declaration shadows the outer. Reading the row by a
// key, with no type to fall back on, still has to get this right or provide is
// useless.
test('the innermost provide shadows an outer one of the same primitive', () => {
  const read = () => FlatMap(Service('clock'), (c) => Succeed(c.Now()));
  const exit = Run(Provide(Provide(read(), 'clock', new Clock(2)), 'clock', new Clock(1)), host([['clock', new Clock(9)]]));
  assert.equal(value(assert, exit), 2);
});

test('a provide supplies a primitive to the effect it wraps and to nothing else', () => {
  const read = () => FlatMap(Service('clock'), (c) => Succeed(c.Now()));
  const row = host([['clock', new Clock(9)]]);
  assert.equal(value(assert, Run(Provide(read(), 'clock', new Clock(3)), row)), 3);
  assert.equal(value(assert, Run(read(), row)), 9, "want the host's clock outside the provide");
});

// A provided value must not outlive the scope that pushed it. The row is a stack, so
// a leak is a value still visible after the scope that provided it is gone.
//
// A provided scope that ends in a defect or an interruption cannot be read from
// outside, because nothing in the API continues past either. The pop on those two
// paths is the same release the scope tests count.
test('a provided value does not outlive its scope', () => {
  for (const ending of ['success', 'typed failure']) {
    const read = () => FlatMap(Service('clock'), (c) => Succeed(c.Now()));
    const row = host([['clock', new Clock(9)]]);
    // The provided scope has to end before the read after it, or the read is still
    // inside the scope and the row is still the provided one.
    const use = () => (ending === 'success' ? read() : Fail(new Invalid('failed')));
    const provided = Provide(FlatMap(read(), () => use()), 'clock', new Clock(7));
    if (ending === 'success') {
      const exit = Run(FlatMap(provided, () => read()), row);
      assert.equal(value(assert, exit), 9, `${ending}: want the host's clock after the provided scope`);
      continue;
    }
    // A typed failure is catchable, so a read after the scope still runs and the row
    // it finds is the host's.
    const recovered = Run(Catch(provided, () => read()), row);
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
test('a host operation that finishes without parking does not park', () => {
  let woken = false;
  const exit = Run(Callback((done) => {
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
test('a provided scope that ends in a cause still ends on that cause', () => {
  const endings = [[Die('a bug'), 'isDefect'], [Interrupt(), 'isInterrupted'], [Fail(new Invalid('nope')), 'isFailure']];
  for (const [effect, channel] of endings) {
    const exit = Run(Provide(effect, 'clock', new Clock(7)));
    assert.ok(!exit.isSuccess(), 'the provided scope reported a value');
    assert.ok(cause(assert, exit)[channel](), `want the ${channel} to survive the provide`);
  }
});
