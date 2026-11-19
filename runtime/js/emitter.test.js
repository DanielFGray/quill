import assert from 'node:assert/strict';
import { test } from 'node:test';
import { array, option, deep, deepGen, deepWrap } from './emitter.js';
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

test('filter, find, any and all over a hundred thousand elements finish in constant stack', () => {
  const big = Array.from({ length: 100000 }, (_, i) => i);
  assert.equal(array.filter(big, (x) => x % 2 === 0).length, 50000);
  assert.deepEqual(array.find(big, (x) => x === 99999), { _tag: 'Some', value: 99999 });
  assert.equal(array.any(big, (x) => x === 99999), true);
  assert.equal(array.all(big, (x) => x >= 0), true);
});

test('filter, find, any and all on an empty array and on the first decisive element', () => {
  const seen = [];
  assert.deepEqual(array.filter([], () => true), []);
  assert.deepEqual(array.find([], () => true), { _tag: 'None' });
  assert.equal(array.any([], () => true), false);
  assert.equal(array.all([], () => false), true);
  assert.equal(array.any([1, 2, 3], (x) => (seen.push(x), x === 2)), true);
  assert.deepEqual(seen, [1, 2]);
  assert.equal(array.all([1, 2, 3], (x) => x < 2), false);
});

test('the predicate D forms match the plain forms, pass the next depth and continue past the limit', () => {
  const even = (x) => x % 2 === 0;
  assert.deepEqual(array.filterD([1, 2, 3, 4], even, 0), [2, 4]);
  assert.deepEqual(array.findD([1, 2, 3, 4], even, 0), { _tag: 'Some', value: 2 });
  assert.equal(array.anyD([1, 3], even, 0), false);
  assert.equal(array.allD([2, 4], even, 0), true);
  const seen = [];
  const note = (x, d) => (seen.push(d), true);
  array.filterD([1], note, 7); array.findD([1], note, 7); array.anyD([1], note, 7); array.allD([1], note, 7);
  assert.deepEqual(seen, [8, 8, 8, 8]);
  const deepEven = deepGen(function* (x) { return x % 2 === 0; });
  const callback = (x, d) => (d === INF ? deepEven(x) : even(x));
  assert.deepEqual(array.filterD([1, 2, 3, 4], callback, 5000), [2, 4]);
  assert.deepEqual(array.findD([1, 2, 3, 4], callback, 5000), { _tag: 'Some', value: 2 });
  assert.equal(array.anyD([1, 3], callback, 5000), false);
  assert.equal(array.allD([2, 4], callback, 5000), true);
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

// The D forms take the depth and hand it on. A callback that is a deep function
// returns its generator for $S, as a marked function does; each helper must give
// the driver a generator then, and the same answer as the plain form otherwise.
const INF = Infinity;

test('foldD, mapD and flatMapD match fold, map and flatMap below the limit', () => {
  const add = (acc, x) => acc + x;
  assert.equal(array.foldD([1, 2, 3], 10, add, 0), array.fold([1, 2, 3], 10, add));
  assert.deepEqual(array.mapD([1, 2], (x) => x * 3, 0), [3, 6]);
  assert.deepEqual(array.flatMapD([1, 2], (x, i) => [x, i], 0), [1, 0, 2, 1]);
});

test('the D forms pass the next depth to each callback', () => {
  const seen = [];
  array.foldD([1, 2], 0, (acc, x, d) => (seen.push(d), acc), 7);
  array.mapD([1], (x, d) => seen.push(d), 7);
  array.flatMapD([1], (x, i, d) => (seen.push(d), []), 7);
  assert.deepEqual(seen, [8, 8, 8, 8]);
});

test('the D forms continue under the driver past the limit', () => {
  // A deep callback: a generator for $S, a value otherwise.
  const twice = deepGen(function* (x) { return x * 2; });
  const callback = (x, d) => (d === INF ? twice(x) : x * 2);
  assert.deepEqual(array.mapD([1, 2, 3], callback, 5000), [2, 4, 6]);
  assert.equal(array.foldD([1, 2, 3], 0, (acc, x, d) => acc + x, 5000), 6);
  assert.deepEqual(array.flatMapD([1, 2], (x, i, d) => [x, i], 5000), [1, 0, 2, 1]);
});

test('a D form called with $S returns a generator for the driver to run', () => {
  const generator = array.mapD([1, 2], (x) => x + 1, INF);
  assert.equal(typeof generator.next, 'function');
  assert.deepEqual(deep(generator), [2, 3]);
});

test('foldD over a chain nested 100000 deep stays in constant host stack', () => {
  // As a marked function and a deep lambda would write them: the plain form below
  // the limit, a generator copy past it.
  const depth = (n, d) => {
    if (d > 1000) return d === INF ? depthGen(n) : deep(depthGen(n));
    return n === 0 ? 0 : 1 + array.foldD([n - 1], 0, (acc, k, d2) => step(acc, k, d2), d + 1 | 0);
  };
  const depthGen = deepGen(function* (n) {
    if (n === 0) return 0;
    return 1 + (yield array.foldD([n - 1], 0, (acc, k, d2) => step(acc, k, d2), INF));
  });
  const step = (acc, k, d) => {
    if (d > 1000) return d === INF ? stepGen(acc, k) : deep(stepGen(acc, k));
    return acc + depth(k, d + 1 | 0);
  };
  const stepGen = deepGen(function* (acc, k) {
    return acc + (yield depth(k, INF));
  });
  assert.equal(depth(100000, 0), 100000);
});

test('deepWrap forwards the yields and result of the generator it wraps', () => {
  const inner = function* () { return (yield 5) + 1; };
  assert.equal(deep(deepWrap(inner())), 6);
});

test('Option mapD and andThenD match map and andThen below the limit and pass the next depth', () => {
  const seen = [];
  const f = (x, d) => (seen.push(d), { _tag: 'Some', value: x + 1 });
  assert.deepEqual(option.mapD({ _tag: 'Some', value: 1 }, (x) => x + 1, 0), option.map({ _tag: 'Some', value: 1 }, (x) => x + 1));
  assert.deepEqual(option.andThenD({ _tag: 'Some', value: 1 }, f, 7), { _tag: 'Some', value: 2 });
  assert.deepEqual(option.mapD({ _tag: 'None' }, f, 7), { _tag: 'None' });
  assert.deepEqual(seen, [8]);
});

test('Option mapD and andThenD continue under the driver past the limit', () => {
  const some = { _tag: 'Some', value: 1 };
  assert.deepEqual(option.mapD(some, (x) => x + 1, 5000), { _tag: 'Some', value: 2 });
  assert.deepEqual(option.andThenD(some, (x) => ({ _tag: 'Some', value: x + 1 }), 5000), { _tag: 'Some', value: 2 });
  assert.deepEqual(deep(option.mapD(some, (x) => x + 1, INF)), { _tag: 'Some', value: 2 });
});
