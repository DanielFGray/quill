// AbortNew, AbortSignalOf and AbortRun give a program an AbortController it can
// hand to a host call and fire. The cases that matter are that a signal belongs to
// one controller, that firing it reaches a fetch-like host call, and that firing
// twice is harmless.
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { Run, FlatMap, Succeed, OnInterrupt, Perform, Race, Unbounded, YieldNow, AbortNew, AbortSignalOf, AbortRun } from './index.js';
import { value } from './fixture.js';

test('a new controller has not aborted, and its signal is the same object each time', async () => {
  const controller = value(assert, await Run(AbortNew()));
  assert.equal(AbortSignalOf(controller).aborted, false);
  assert.equal(AbortSignalOf(controller), AbortSignalOf(controller));
});

test('two controllers have signals of their own', async () => {
  const [first, second] = value(assert, await Run(FlatMap(AbortNew(), (a) => FlatMap(AbortNew(), (b) => Succeed([a, b])))));
  await Run(AbortRun(first));
  assert.equal(AbortSignalOf(first).aborted, true);
  assert.equal(AbortSignalOf(second).aborted, false);
});

test('AbortRun aborts the signal, and a second AbortRun does nothing more', async () => {
  const controller = value(assert, await Run(AbortNew()));
  let fired = 0;
  AbortSignalOf(controller).addEventListener('abort', () => fired++);
  value(assert, await Run(AbortRun(controller)));
  value(assert, await Run(AbortRun(controller)));
  assert.equal(AbortSignalOf(controller).aborted, true);
  assert.equal(fired, 1);
});

test('a send that loses a race aborts the host call it waits on through OnInterrupt', async () => {
  // The host call waits until its signal aborts, as fetch does with no answer.
  const hostCall = (signal) => new Promise((resolve, reject) => {
    signal.addEventListener('abort', () => reject(new Error('aborted')));
  });
  const program = FlatMap(AbortNew(), (controller) => {
    const waiting = OnInterrupt(
      Perform(() => hostCall(AbortSignalOf(controller))),
      () => AbortRun(controller),
    );
    const quick = FlatMap(YieldNow(), () => Succeed('won'));
    return FlatMap(Race(Unbounded, waiting, quick), (winner) =>
      Succeed([winner, AbortSignalOf(controller).aborted]));
  });
  assert.deepEqual(value(assert, await Run(program)), ['won', true]);
});

test('a host call that answers is not aborted by OnInterrupt', async () => {
  const program = FlatMap(AbortNew(), (controller) =>
    FlatMap(OnInterrupt(Perform(() => Promise.resolve('answer')), () => AbortRun(controller)), (answer) =>
      Succeed([answer, AbortSignalOf(controller).aborted])));
  assert.deepEqual(value(assert, await Run(program)), ['answer', false]);
});
