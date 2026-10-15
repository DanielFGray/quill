import { test } from 'node:test';
import assert from 'node:assert/strict';

import { ModuleStarted, WatchEvaluation } from './index.js';

test('no module body has started until ModuleStarted is called', () => {
  const started = WatchEvaluation();
  assert.equal(started(), false);
  ModuleStarted();
  assert.equal(started(), true);
});

test('WatchEvaluation clears the record of an earlier run', () => {
  ModuleStarted();
  const started = WatchEvaluation();
  assert.equal(started(), false);
});
