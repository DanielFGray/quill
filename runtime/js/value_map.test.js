import assert from 'node:assert/strict';
import { tagged } from './emitter.js';
import { test } from 'node:test';
import * as rt from './index.js';
import { dataTokens, hashTokens } from './data.js';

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

test('hash and equality agree, including zero, NaN and Ref leaves', () => {
  const cell = rt.RefNew(7);
  for (const [left, right] of [[null, null], [0, -0], [NaN, NaN], [[1, 'x', cell], [1, 'x', cell]], [{ a: 1, b: cell }, { b: cell, a: 1 }]]) {
    assert.equal(rt.DataEqual(left, right), true);
    assert.equal(hashTokens(dataTokens(left)), hashTokens(dataTokens(right)));
  }
  assert.equal(rt.DataEqual([1, 2], [2, 1]), false);
  assert.equal(rt.DataEqual(1, '1'), false);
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

test('data equality and map keys support tagged class records and opaque errors', () => {
  class Failure {
    constructor(why, cell) { this.why = why; this.cell = cell; }
    Tag() { throw new Error('equality must not call a constructor method'); }
  }
  class OtherFailure extends Failure {}
  const emitted = () => tagged('Invalid', { why: 'same' });
  assert.equal(rt.DataEqual(emitted(), emitted()), true);
  assert.equal(rt.DataEqual(emitted(), tagged('Other', { why: 'same' })), false);
  const cell = rt.RefNew(7);
  const left = new Failure('same', cell);
  const right = new Failure('same', cell);
  assert.equal(rt.DataEqual(left, right), true);
  assert.equal(rt.DataEqual(left, new OtherFailure('same', cell)), false);
  assert.equal(rt.DataEqual(left, new Failure('different', cell)), false);
  assert.equal(rt.DataEqual(left, new Failure('same', rt.RefNew(7))), false);
  const table = rt.MapNew();
  rt.MapSet(table, left, 'record');
  assert.equal(rt.MapGet(table, right, 'absent'), 'record');
  rt.MapSet(table, emitted(), 'emitted');
  assert.equal(rt.MapGet(table, emitted(), 'absent'), 'emitted');
  assert.equal(rt.MapHas(table, tagged('Other', { why: 'same' })), false);
  const first = new Error('same'), second = new Error('same');
  assert.equal(rt.DataEqual(first, first), true);
  assert.equal(rt.DataEqual(first, second), false);
  rt.MapSet(table, first, 'opaque');
  assert.equal(rt.MapGet(table, first, 'absent'), 'opaque');
  assert.equal(rt.MapHas(table, second), false);
});
