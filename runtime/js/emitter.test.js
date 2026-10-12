import assert from 'node:assert/strict';
import { test } from 'node:test';
import { array, int } from './emitter.js';

// The prelude helpers the emitter calls by name. They are compiler conventions
// rather than part of the runtime's semantic surface, so what is pinned here is
// the behaviour an emitted program depends on: the value each one returns, and
// the fact that none of them changes the array it is given.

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
test('int division truncates, the remainder keeps the dividend sign, and neither yields a negative zero', () => {
  assert.equal(int.div(-7, 2), -3);
  assert.equal(int.rem(-7, 2), -1);
  assert.ok(Object.is(int.div(-1, 2), 0));
  assert.ok(Object.is(int.rem(-2, 2), 0));
});
