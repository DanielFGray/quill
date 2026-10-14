import * as E from '../playground/node_modules/effect/dist/index.js';
import * as Q from '../runtime/js/index.js';
import { median, range } from './profile-support.mjs';

const { Effect } = E;
const count = 10_000;
const limit = 16;
const items = Array.from({ length: count }, (_, index) => index);
const expected = count * (count + 1) / 2;

async function runQuillSync() {
  const exit = await Q.Run(Q.ForEach(Q.Bounded(limit), items, (value) => Q.Succeed(value + 1)));
  const [values, succeeded] = exit.value();
  if (!succeeded || values.reduce((sum, value) => sum + value, 0) !== expected) {
    throw new Error('Quill sync forEach returned an incorrect result');
  }
}

function runEffectSync() {
  const values = Effect.runSync(Effect.forEach(items, (value) => Effect.succeed(value + 1), { concurrency: limit }));
  if (values.reduce((sum, value) => sum + value, 0) !== expected) {
    throw new Error('Effect sync forEach returned an incorrect result');
  }
}

// Parked work: each item answers through a resolved Promise so both runtimes pay
// a real concurrent window. Effect.runPromise matches Quill's await Run.
async function runQuillParked() {
  const exit = await Q.Run(Q.ForEach(Q.Bounded(limit), items, (value) =>
    Q.Adopt(Promise.resolve(value + 1))));
  const [values, succeeded] = exit.value();
  if (!succeeded || values.reduce((sum, value) => sum + value, 0) !== expected) {
    throw new Error('Quill parked forEach returned an incorrect result');
  }
}

async function runEffectParked() {
  const values = await Effect.runPromise(Effect.forEach(
    items,
    (value) => Effect.promise(() => Promise.resolve(value + 1)),
    { concurrency: limit },
  ));
  if (values.reduce((sum, value) => sum + value, 0) !== expected) {
    throw new Error('Effect parked forEach returned an incorrect result');
  }
}

async function measure(label, variants) {
  for (let warmup = 0; warmup < 5; warmup++) {
    for (const [, run] of variants) await run();
  }
  for (let sample = 0; sample < 15; sample++) {
    const order = sample % 2 === 0 ? variants : [...variants].reverse();
    for (const [, run, samples] of order) {
      globalThis.gc?.();
      const start = process.hrtime.bigint();
      await run();
      samples.push(Number(process.hrtime.bigint() - start) / 1e6);
    }
  }
  for (const [name, , samples] of variants) {
    console.log(`${label} | ${name}: ${median(samples).toFixed(2)} ms (${range(samples)}), forEach ${count}, Bounded ${limit}`);
  }
}

await measure('sync Succeed', [
  ['Quill', runQuillSync, []],
  ['Effect 4', runEffectSync, []],
]);
await measure('parked Promise', [
  ['Quill', runQuillParked, []],
  ['Effect 4', runEffectParked, []],
]);
