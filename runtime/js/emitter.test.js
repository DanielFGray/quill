import assert from 'node:assert/strict';
import { test } from 'node:test';
import { array, deep, deepGen } from './emitter.js';
import { stackDepth, MAX_STACK_DEPTH } from './fixture.js';

// The conformance corpus holds shared runtime contracts. These direct helper
// tests also cover host argument and stack limits without large literal fixtures.

test('fold walks left to right and leaves the array alone', () => {
  assert.equal(array.fold([1, 2, 3], 0, (a, x) => a + x), 6);
  assert.equal(array.fold(['a', 'b'], '', (a, x) => a + x), 'ab');
  assert.equal(array.fold([], 7, (a, x) => a + 1), 7);
  // The accumulator and the element may differ in type, so one call each.
  assert.equal(array.fold([1, 2], '', (a, x) => a + String(x)), '12');
  const xs = [1, 2, 3];
  array.fold(xs, 0, (a, x) => a);
  assert.deepEqual(xs, [1, 2, 3]);
});

test('map builds a new array of the mapped elements', () => {
  assert.deepEqual(array.map([1, 2, 3], (x) => x * 2), [2, 4, 6]);
  assert.deepEqual(array.map([1], (x) => String(x)), ['1']);
  assert.deepEqual(array.map([], (x) => x), []);
  const xs = [1, 2];
  const mapped = array.map(xs, (x) => x + 1);
  assert.notEqual(mapped, xs);
  assert.deepEqual(xs, [1, 2]);
});

test('flatMap handles a chunk larger than the host argument limit', () => {
  const large = Object.freeze(new Array(150000).fill(7));
  const flattened = array.flatMap(Object.freeze([large]), xs => xs);
  assert.equal(flattened.length, large.length);
  assert.equal(flattened[149999], 7);
  assert.notEqual(flattened, large);
});

test('length reads the number of elements', () => {
  assert.equal(array.length([]), 0);
  assert.equal(array.length([1, 2, 3]), 3);
});

test('get is a bounds check with no index below zero counted from the end', () => {
  assert.deepEqual(array.get([7, 8], 0), { _tag: 'Some', value: 7 });
  assert.deepEqual(array.get([7, 8], 1), { _tag: 'Some', value: 8 });
  assert.deepEqual(array.get([7, 8], 2), { _tag: 'None' });
  assert.deepEqual(array.get([7, 8], -1), { _tag: 'None' });
  assert.deepEqual(array.get([], 0), { _tag: 'None' });
});

test('at reads an index with no check, because the precondition was proved at the call site', () => {
  assert.equal(array.at([7, 8], 0), 7);
  assert.equal(array.at([7, 8], 1), 8);
});

// fold is a loop, so a long array must finish where a recursion would overflow
// the JavaScript stack. The length is a constant here because the test is about
// the loop and not about memory use.
test('fold over a million elements finishes in constant stack', () => {
  const million = new Array(1000000);
  for (let i = 0; i < million.length; i++) million[i] = i;
  assert.equal(array.fold(million, 0, (a, x) => a + x), 999999 * 1000000 / 2);
});
// The deep driver runs a chain of marked generators with the nesting on a heap
// array. Each level adds its own work after the callee returns, so the sum is
// wrong if a parent resumes with a stale value or twice. The stack depth is
// measured at the deepest level only, because reading it is slow: a driver that recursed would show the chain.
test('deep runs a chain of generators in constant host stack', () => {
  let deepest = 0;
  const count = deepGen(function* (n) {
    if (n === 0) deepest = stackDepth();
    return n === 0 ? 0 : 1 + (yield count(n - 1));
  });
  assert.equal(deep(count(100000)), 100000);
  assert.ok(deepest <= MAX_STACK_DEPTH, `host stack reached ${deepest} frames`);
});

test('deep resumes a caller with an unbranded yielded value as it is', () => {
  const plain = function* () {
    const value = yield 41;
    return value + 1;
  };
  assert.equal(deep(plain()), 42);
});

test('deep lets an exception leave the driver', () => {
  const boom = deepGen(function* () {
    throw new Error('boom');
  });
  const outer = deepGen(function* () {
    return yield boom();
  });
  assert.throws(() => deep(outer()), /boom/);
});
