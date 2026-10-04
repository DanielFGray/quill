import * as E from '../playground/node_modules/effect/dist/index.js';
import * as Q from '../runtime/js/index.js';
import { median, range } from './profile-support.mjs';

const { Effect } = E;
const count = 10_000;
const limit = 16;
const items = Array.from({ length: count }, (_, index) => index);
const expected = count * (count + 1) / 2;

async function runQuill() {
  const exit = await Q.Run(Q.ForEach(Q.Bounded(limit), items, (value) => Q.Succeed(value + 1)));
  const [values, succeeded] = exit.value();
  if (!succeeded || values.reduce((sum, value) => sum + value, 0) !== expected) {
    throw new Error('Quill forEach returned an incorrect result');
  }
}

function runEffect() {
  const values = Effect.runSync(Effect.forEach(items, (value) => Effect.succeed(value + 1), { concurrency: limit }));
  if (values.reduce((sum, value) => sum + value, 0) !== expected) {
    throw new Error('Effect forEach returned an incorrect result');
  }
}

const variants = [
  ['Quill', runQuill, []],
  ['Effect 4', runEffect, []],
];
for (let warmup = 0; warmup < 5; warmup++) {
  await runQuill();
  runEffect();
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
  console.log(`${name}: ${median(samples).toFixed(2)} ms (${range(samples)}), forEach ${count} effects, Bounded ${limit}`);
}
