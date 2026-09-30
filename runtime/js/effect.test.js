'use strict';

const { test } = require('node:test');
const assert = require('node:assert/strict');

const {
  Succeed,
  Fail,
  Die,
  FlatMap,
  Catch,
  CatchTag,
  Sync,
  Ok,
  Err,
  Run,
  Scheduler,
  Suspend,
  Interrupt,
  OnInterrupt,
  Service,
} = require('./index.js');
const {
  NotFound,
  Invalid,
  Clock,
  eventLog,
  value,
  cause,
  mustExit,
} = require('./fixture.js');

test('a succeed is a success with its value', () => {
  assert.equal(value(assert, Run(Succeed(42))), 42);
});

test('a step runs when the fiber reaches it and not when it is built', () => {
  let runs = 0;
  const effect = Sync(() => {
    runs++;
    return Ok(7);
  });
  assert.equal(runs, 0, 'the step ran while the effect was built');
  assert.equal(value(assert, Run(effect)), 7);
  assert.equal(runs, 1, `want the step to run once, it ran ${runs} times`);
});

test('a flatMap sequences the second effect on the value of the first', () => {
  const log = new eventLog();
  const exit = Run(FlatMap(Succeed(2), (n) => {
    log.note('second');
    return Sync(() => {
      log.note('third');
      return Ok(n * 3);
    });
  }));
  assert.equal(value(assert, exit), 6);
  assert.equal(log.order(), 'second,third');
});

test('a flatMap does not run the second effect when the first fails', () => {
  let second = 0;
  const c = cause(assert, Run(FlatMap(Fail(new Invalid('first failed')), () => {
    second++;
    return Succeed(1);
  })));
  assert.equal(second, 0, `the second effect ran ${second} times after a failure`);
  assert.ok(c.isFailure(), `want a typed failure, got ${c}`);
  const [held] = c.typed();
  assert.equal(held.why, 'first failed');
});

test('a catch handles a typed failure and leaves a defect alone', () => {
  const handled = Run(Catch(Fail(new Invalid('recoverable')), (e) => Succeed(`handled ${e.why}`)));
  assert.equal(value(assert, handled), 'handled recoverable');

  let called = false;
  const c = cause(assert, Run(Catch(Die('nil map'), () => {
    called = true;
    return Succeed(null);
  })));
  assert.ok(!called, 'catch handled a defect');
  assert.ok(c.isDefect(), `want the defect to pass through, got ${c}`);
  const [payload] = c.defect();
  assert.equal(payload, 'nil map');
});

// A multi-tag error is narrowed by the tag the case names. A tag in JavaScript is a
// method a value carries about itself, where Go has an interface the compiler
// checks: a value whose Tag lies about its case reaches the handler here, and the
// Go runtime would make that a defect. The conformance report says so, and the
// corpus carries the cases where the tags tell the truth on both sides.
test('a catchTag handles one tag of a union and leaves the others', () => {
  const handled = Run(CatchTag(Fail(new NotFound('quill')), 'NotFound', (missing) => Succeed(`no ${missing.key}`)));
  assert.equal(value(assert, handled), 'no quill');

  let called = false;
  const c = cause(assert, Run(CatchTag(Fail(new Invalid('empty')), 'NotFound', () => {
    called = true;
    return Succeed(null);
  })));
  assert.ok(!called, 'a catchTag for NotFound handled an Invalid failure');
  assert.ok(c.isFailure(), `want the Invalid failure to pass through, got ${c}`);
  const [held] = c.typed();
  assert.equal(held.why, 'empty');
});

// A failure whose error carries no tag is not a case of the union, so no tag names
// it and it is raised again untouched. Go reads that as a failed type assertion; a
// value with no Tag method in JavaScript is the same answer written out.
test('a catchTag leaves a failure whose error carries no tag alone', () => {
  let called = false;
  const c = cause(assert, Run(CatchTag(Fail('a bare string'), 'NotFound', () => {
    called = true;
    return Succeed(null);
  })));
  assert.ok(!called, 'a catchTag handled an error that carries no tag');
  assert.ok(c.isFailure(), `want the failure to pass through, got ${c}`);
  const [held] = c.typed();
  assert.equal(held, 'a bare string');
});

test('a catchTag leaves a defect and an interruption alone', () => {
  for (const ending of [Die('a bug'), Interrupt()]) {
    let called = false;
    const exit = Run(CatchTag(ending, 'NotFound', () => {
      called = true;
      return Succeed(null);
    }));
    assert.ok(!called, 'a catchTag handled a cause that is not a typed failure');
    assert.ok(!exit.isSuccess());
  }
});

test('a finalizer runs on an interruption and on nothing else', () => {
  const log = new eventLog();
  const finalizer = () => {
    log.note('finalizer');
    return Succeed(null);
  };

  assert.equal(value(assert, Run(OnInterrupt(Succeed('done'), finalizer))), 'done');
  assert.equal(log.count('finalizer'), 0, `the finalizer ran ${log.count('finalizer')} times on a success`);

  const failed = Run(OnInterrupt(Fail(new Invalid('typed')), finalizer));
  assert.ok(cause(assert, failed).isFailure());
  assert.equal(log.count('finalizer'), 0, 'the finalizer ran on a typed failure');

  const cancelled = Run(OnInterrupt(Interrupt(), finalizer));
  assert.ok(cause(assert, cancelled).isInterrupted());
  assert.equal(log.count('finalizer'), 1, `want the finalizer once on an interruption, it ran ${log.count('finalizer')} times`);
});

test('a host operation wakes the fiber it parked', () => {
  let parked = null;
  const effect = FlatMap(Suspend((done) => {
    parked = done;
  }), (name) => Succeed(name.length));

  const scheduler = new Scheduler();
  const fiber = scheduler.Fork(effect);
  scheduler.Run();
  const [, finished] = fiber.exit();
  assert.ok(!finished, 'the fiber finished although the host operation had not called done');
  assert.ok(parked !== null, 'the host operation was never handed a done');

  parked(Ok('quill'));
  scheduler.Run();
  assert.equal(value(assert, mustExit(assert, fiber)), 5);
});

test('a failing host operation is a typed failure', () => {
  const c = cause(assert, Run(Suspend((done) => done(Err(new Invalid('read failed'))))));
  assert.ok(c.isFailure(), `want a typed failure, got ${c}`);
  const [held] = c.typed();
  assert.equal(held.why, 'read failed');
});

test('a primitive is read from the row by the key the program asks for', () => {
  const read = () => FlatMap(Service('clock'), (c) => Succeed(c.Now()));
  assert.equal(value(assert, Run(read(), new Map([['clock', new Clock(9)]]))), 9);
});

test('a primitive the host does not supply is a defect and not a typed failure', () => {
  const c = cause(assert, Run(Service('clock')));
  assert.ok(c.isDefect(), `want a defect for a missing primitive, got ${c}`);
  assert.ok(!c.isFailure(), 'a missing primitive became a typed failure');
  const [payload] = c.defect();
  // The Go runtime names the type it found nothing of and this names the key it
  // found nothing under, because a key is all a JavaScript row can be read by. The
  // conformance corpus states both texts side by side rather than hiding this one
  // in the harness that compares them.
  assert.equal(payload, 'the row has no service named clock');
});
