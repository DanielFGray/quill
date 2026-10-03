import { tagged } from './emitter.js';
import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  Cause,
  CombineCause,
  FailCause,
  DieCause,
  InterruptCause,
  Succeeded,
  Failed,
} from './index.js';
import { value, cause } from './fixture.js';

test('a die is a defect and not a typed failure', () => {
  const exit = Failed(DieCause('index out of range'));
  assert.ok(!exit.isSuccess(), 'a defect reported a value');

  const c = cause(assert, exit);
  assert.ok(c.isDefect(), `want a defect, got ${c}`);
  assert.ok(!c.isFailure(), 'a defect reported itself as a typed failure');
  assert.ok(!c.isInterrupted(), 'a defect reported itself as an interruption');

  const [held, isTyped] = c.typed();
  assert.ok(!isTyped, 'a defect carried a typed error value');
  const [defect, isDefect] = c.defect();
  assert.ok(isDefect, 'a defect carried no value');
  assert.equal(defect, 'index out of range');
});

test('a fail is a typed failure and not a defect', () => {
  const exit = Failed(FailCause('no such key'));
  assert.ok(!exit.isSuccess(), 'a typed failure reported a value');

  const c = cause(assert, exit);
  assert.ok(c.isFailure(), `want a typed failure, got ${c}`);
  assert.ok(!c.isDefect(), 'a typed failure reported itself as a defect');
  assert.ok(!c.isInterrupted(), 'a typed failure reported itself as an interruption');

  const [held, isTyped] = c.typed();
  assert.ok(isTyped, 'a typed failure carried no value');
  assert.equal(held, 'no such key');
  const [, isDefect] = c.defect();
  assert.ok(!isDefect, 'a typed failure carried a defect value');
});

test('an interruption names a fiber and is in no other channel', () => {
  const c = InterruptCause(7);
  assert.ok(c.isInterrupted(), `want an interruption, got ${c}`);
  assert.ok(!c.isFailure(), 'an interruption reported itself as a typed failure');
  assert.ok(!c.isDefect(), 'an interruption reported itself as a defect');

  const [by, named] = c.interruptedBy();
  assert.ok(named, 'an interruption named no fiber');
  assert.equal(by, 7);
  const [, isTyped] = c.typed();
  assert.ok(!isTyped, 'an interruption carried a typed error value');
});

test('the cause names the channel it is on', () => {
  assert.equal(String(FailCause('nope')), 'typed failure: nope');
  assert.equal(String(DieCause('a bug')), 'defect: a bug');
  assert.equal(String(InterruptCause(7)), 'interrupted: fiber 7');
});

// The three constructors are the only way to build a cause, which is what makes the
// accessors above honest: a cause carries a value for its own channel and nothing
// for the other two. A Go cause gets that from an unexported field and a lowercase
// constructor; here the fields are closed and the constructor refuses a caller who
// is not one of the three.
test('a cause is built by its own constructors and by nothing else', () => {
  assert.throws(
    () => new Cause('typed-failure', 'nope'),
    /built by FailCause, DieCause or InterruptCause/,
    'a cause was built directly, so it could carry a value for a channel it is not on',
  );
});

test('a successful exit has a value and no cause, and a failed one has neither', () => {
  const succeeded = Succeeded(42);
  assert.ok(succeeded.isSuccess());
  assert.equal(value(assert, succeeded), 42);
  const [, hasCause] = succeeded.cause();
  assert.ok(!hasCause, 'a success reported a cause');

  // A pair and not a bare value, because a computation that succeeded with nothing
  // and a computation that failed have to be told apart.
  const failed = Failed(FailCause('nope'));
  const [held, isSuccess] = failed.value();
  assert.ok(!isSuccess, 'a failed exit handed out a value');
  assert.equal(held, undefined);
  assert.ok(!failed.isSuccess());
  assert.ok(cause(assert, failed).isFailure());
});

test('a successful exit and a failed one are told apart even when the value is nothing', () => {
  const nothing = Succeeded(null);
  assert.ok(nothing.isSuccess(), 'a success with no value read as a failure');
  assert.equal(value(assert, nothing), null);
  assert.ok(!Failed(DieCause('a bug')).isSuccess());
});

test('cause union deduplicates emitted tagged values and array data', () => {
  const error = () => tagged('Invalid', { why: 'same' });
  const c = CombineCause(FailCause(error()), FailCause(error()));
  assert.equal(c.reasons().length, 1);
  assert.deepEqual(c.typed()[0].fields, { why: 'same' });
  assert.equal(CombineCause(FailCause([1, 2]), FailCause([1, 2])).reasons().length, 1);
  assert.equal(CombineCause(FailCause([1, 2]), FailCause([1, 3])).reasons().length, 2);
});
