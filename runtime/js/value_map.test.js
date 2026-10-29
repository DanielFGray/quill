import assert from 'node:assert/strict';
import { test } from 'node:test';
import * as rt from './index.js';
import { dataTokens, equalTokens, hashTokens } from './data.js';

test('structural keys, absent lookup, overwrite, and stored zero', () => {
  const table = rt.MapNew();
  const key = { tag: 'Pair', left: 1, right: 'x' };
  const equal = { right: 'x', left: 1, tag: 'Pair' };
  const different = { tag: 'Pair', left: 2, right: 'x' };
  assert.equal(rt.MapHas(table, key), false);
  assert.equal(rt.MapGet(table, key, -1), -1);
  rt.MapSet(table, key, 7);
  assert.equal(rt.MapHas(table, equal), true);
  assert.equal(rt.MapGet(table, equal, -1), 7);
  assert.equal(rt.MapHas(table, different), false);
  assert.equal(rt.MapGet(table, different, -1), -1);
  rt.MapSet(table, equal, 9);
  assert.equal(rt.MapGet(table, key, -1), 9);
  rt.MapSet(table, key, 0);
  assert.equal(rt.MapHas(table, equal), true);
  assert.equal(rt.MapGet(table, equal, -1), 0);
  assert.equal(rt.DataEqual(key, equal), true);
  assert.equal(rt.DataEqual(key, different), false);
  assert.equal(hashTokens(dataTokens(key)), hashTokens(dataTokens(equal)));
});

test('cyclic Ref keys stay findable after mutation and distinguish cells', () => {
  const cell = rt.RefNew(null);
  const key = { tag: 'Node', cell };
  rt.RefSet(cell, key);
  const table = rt.MapNew();
  rt.MapSet(table, key, 'found');
  const before = hashTokens(dataTokens(key));
  rt.RefSet(cell, 42);
  const equal = { cell, tag: 'Node' };
  const different = { cell: rt.RefNew(42), tag: 'Node' };
  assert.equal(hashTokens(dataTokens(equal)), before);
  assert.equal(rt.DataEqual(key, equal), true);
  assert.equal(rt.DataEqual(key, different), false);
  assert.equal(rt.MapGet(table, equal, 'absent'), 'found');
  assert.equal(rt.MapHas(table, different), false);
});

test('the printer is never used as a key', () => {
  const key = value => Object.defineProperty({ value }, 'toString', { value() { throw new Error('printer called'); } });
  const table = rt.MapNew();
  rt.MapSet(table, key(1), 7);
  assert.equal(rt.MapGet(table, key(1), -1), 7);
  assert.equal(rt.MapHas(table, key(2)), false);
});

test('hash and equality agree, including NaN and Ref leaves', () => {
  const cell = rt.RefNew(7);
  for (const [left, right] of [[null, null], [NaN, NaN], [[1, 'x', cell], [1, 'x', cell]], [{ a: 1, b: cell }, { b: cell, a: 1 }]]) {
    assert.equal(rt.DataEqual(left, right), true);
    assert.equal(hashTokens(dataTokens(left)), hashTokens(dataTokens(right)));
  }
  assert.equal(rt.DataEqual([1, 2], [2, 1]), false);
  assert.equal(rt.DataEqual(1, '1'), false);
  // == on data is identity: -0 differs from 0, though they hash alike and are one map key.
  assert.equal(rt.DataEqual(-0, 0), false);
  assert.equal(rt.DataEqual({ a: -0 }, { a: 0 }), false);
  assert.equal(hashTokens(dataTokens([-0])), hashTokens(dataTokens([0])));
  assert.equal(equalTokens(dataTokens([-0]), dataTokens([0])), true);
  assert.equal(rt.DataEqual(cell, rt.RefNew(7)), false);
});

test('depth-20000 structural keys use an iterative walk', () => {
  let left = 0, right = 0;
  for (let i = 0; i < 20000; i++) { left = { next: left }; right = { next: right }; }
  const table = rt.MapNew();
  rt.MapSet(table, left, 7);
  assert.equal(rt.MapGet(table, right, -1), 7);
});

test('hash collisions do not imply equality', () => {
  const table = rt.MapNew();
  table.buckets.set(hashTokens(dataTokens(2)), [{ key: dataTokens(1), value: 'wrong' }]);
  assert.equal(rt.MapHas(table, 2), false);
  assert.equal(rt.MapGet(table, 2, 'absent'), 'absent');
  rt.MapSet(table, 2, 'found');
  assert.equal(rt.MapGet(table, 2, 'absent'), 'found');
});

test('unsupported keys fail explicitly instead of using unstable identity', () => {
  const table = rt.MapNew();
  const cycle = {};
  cycle.self = cycle;
  assert.throws(() => rt.MapSet(table, () => 1, 7), /map key must be data or a Ref/);
  assert.throws(() => rt.MapSet(table, cycle, 7), /data cycle must pass through a Ref/);
});

test('flat tagged values are structural data: equal fields are equal, a different _tag is not', () => {
  const rect = () => ({ _tag: 'Rect', width: 2, height: 3 });
  const table = rt.MapNew();
  assert.equal(rt.DataEqual(rect(), rect()), true);
  assert.equal(hashTokens(dataTokens(rect())), hashTokens(dataTokens(rect())));
  assert.equal(rt.DataEqual(rect(), { _tag: 'Rect', width: 2, height: 4 }), false);
  assert.equal(rt.DataEqual({ _tag: 'Circle', side: 2 }, { _tag: 'Square', side: 2 }), false);
  assert.equal(rt.DataEqual({ _tag: 'None' }, { _tag: 'None' }), true);
  rt.MapSet(table, rect(), 'rect');
  assert.equal(rt.MapGet(table, rect(), 'absent'), 'rect');
  assert.equal(rt.MapHas(table, { _tag: 'Square', width: 2, height: 3 }), false);
});

test('data equality and map keys treat class instances and host errors as opaque identities', () => {
  class Failure {
    constructor(why) { this.why = why; }
  }
  const left = new Failure('same');
  assert.equal(rt.DataEqual(left, left), true);
  assert.equal(rt.DataEqual(left, new Failure('same')), false);
  const table = rt.MapNew();
  rt.MapSet(table, left, 'record');
  assert.equal(rt.MapGet(table, left, 'absent'), 'record');
  assert.equal(rt.MapHas(table, new Failure('same')), false);
  const first = new Error('same'), second = new Error('same');
  assert.equal(rt.DataEqual(first, first), true);
  assert.equal(rt.DataEqual(first, second), false);
  rt.MapSet(table, first, 'opaque');
  assert.equal(rt.MapGet(table, first, 'absent'), 'opaque');
  assert.equal(rt.MapHas(table, second), false);
});

test('remove reports presence, drops the entry and its emptied bucket', () => {
  const table = rt.MapNew();
  const key = { tag: 'Pair', left: 1, right: 'x' };
  assert.equal(rt.MapRemove(table, key), false);
  rt.MapSet(table, key, 7);
  assert.equal(rt.MapRemove(table, { right: 'x', left: 1, tag: 'Pair' }), true);
  assert.equal(rt.MapHas(table, key), false);
  assert.equal(rt.MapRemove(table, key), false);
  assert.equal(table.buckets.size, 0);
});

test('values lists first-insertion order, across hash collisions too', () => {
  const table = rt.MapNew();
  const keys = Array.from({ length: 50 }, (_, n) => ({ tag: 'K', n }));
  keys.forEach((key, n) => rt.MapSet(table, key, n));
  rt.MapSet(table, keys[0], 'again');
  rt.MapRemove(table, keys[1]);
  rt.MapSet(table, keys[1], 'back');
  assert.deepEqual(rt.MapValues(table), ['again', ...keys.slice(2).map((_, n) => n + 2), 'back']);
});
