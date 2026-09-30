'use strict';

// The pieces the tests in this package share, which the Go package's fixture file
// holds for the same reason. Everything here is test scaffolding: a value type or
// two, a log that records what happened, and the two or three assertions that read
// an exit without letting a test read a value out of a failure or a cause out of a
// success.

// The combinators the shared helpers below build with.
const { Succeed, Fail, Die, Interrupt } = require('./index.js');

// notFound and invalid are the two cases of the error union the catchTag tests pick
// from. A union of struct types is an interface in Go, and the method the cases
// share is what names them. Here a union of classes is nothing at all, so the
// method a value carries is the only thing that names it, and that is the whole of
// what a JavaScript error union has.
class NotFound {
  constructor(key) {
    this.key = key;
  }

  Tag() {
    return 'NotFound';
  }
}

class Invalid {
  constructor(why) {
    this.why = why;
  }

  Tag() {
    return 'Invalid';
  }
}

// clock is a host primitive, and a test host is a value the program asks for by the
// key "clock" rather than by a type. The Go test asks for the type clock and the
// row answers with the value of that type; everything else about the test is the
// same shape.
class Clock {
  constructor(hour) {
    this.hour = hour;
  }

  Now() {
    return this.hour;
  }
}

// value is the value of a successful exit, and it fails the test if the exit is a
// failure: a test that wanted a value must not read one out of a failure.
function value(assert, exit) {
  const [held, isSuccess] = exit.value();
  assert.ok(isSuccess, `want a value, got the failure ${exit.cause()[0]}`);
  return held;
}

// cause is the cause of a failed exit, and it fails the test if the exit is a
// success: a test that wanted a cause cannot read one out of a success.
function cause(assert, exit) {
  const [held, isFailure] = exit.cause();
  assert.ok(isFailure, `want a failure, got the value ${exit.value()[0]}`);
  return held;
}

// mustExit requires a finished fiber, so a test that wanted an exit cannot read one
// out of a fiber that is still runnable or parked.
function mustExit(assert, fiber) {
  const [exit, finished] = fiber.exit();
  assert.ok(finished, 'the fiber has no exit: it is still runnable or parked');
  return exit;
}

// eventLog records the order things happened in. Tests assert the order with it
// instead of waiting, so nothing in this package depends on time passing.
class eventLog {
  constructor() {
    this.entries = [];
  }

  note(name) {
    this.entries.push(name);
  }

  count(name) {
    let total = 0;
    for (const entry of this.entries) {
      if (entry === name) {
        total++;
      }
    }
    return total;
  }

  order() {
    return this.entries.join(',');
  }
}

// endingEffect is the use of a bracket, ending in the named way. The success case
// has a value worth asserting on, and the other three say only how they ended.
function endingEffect(assert, ending) {
  switch (ending) {
    case 'success':
      return Succeed('used');
    case 'typed failure':
      return Fail(new Invalid('use failed'));
    case 'defect':
      return Die('a bug');
    case 'interruption':
      return Interrupt();
  }
  assert.fail(`${JSON.stringify(ending)} is not a way for a computation to end`);
}

// stackDepth is how many frames deep the program is right now, read from the stack
// an Error carries. It is the measurement the Go package makes with debug.Stack,
// and it is the only way to tell a trampolined chain from a recursive one: both
// finish, and a recursive one finishes only because the language grew a stack for
// it. Go grows a stack to hold a million frames and JavaScript grows one to hold
// about ten thousand, so a test that only checks that a deep chain completes passes
// for a port that is wrong.
function stackDepth() {
  let frames = 0;
  for (const line of new Error().stack.split('\n')) {
    if (/^\s+at /.test(line)) {
      frames++;
    }
  }
  return frames;
}

// maxStackDepth is generous for a test that runs a computation through the
// interpreter. A trampolined chain or bracket measures about twenty frames whatever
// its depth, and a recursive one measures its depth.
const MAX_STACK_DEPTH = 200;

module.exports = {
  NotFound,
  Invalid,
  Clock,
  eventLog,
  value,
  cause,
  mustExit,
  endingEffect,
  stackDepth,
  MAX_STACK_DEPTH,
};
