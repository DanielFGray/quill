import test from 'node:test';
import assert from 'node:assert/strict';
import { Unreachable } from './index.js';

test('Unreachable throws an Error carrying the message', () => {
  assert.throws(() => Unreachable('dead branch'), (error) => error instanceof Error && error.message === 'dead branch');
});
