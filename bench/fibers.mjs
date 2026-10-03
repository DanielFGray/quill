import { cases } from './programs.mjs';
import { median, range } from './profile-support.mjs';

const workload = cases.find((c) => c.name === 'concurrency-fibers');
for (const [name, make, run] of [
  ['Quill', workload.effect, workload.run],
  ['Effect', workload.effectEffect, workload.effectRun],
]) {
  const samples = [];
  for (let sample = -2; sample < 9; sample++) {
    globalThis.gc();
    const start = process.hrtime.bigint();
    for (let batch = 0; batch < 4; batch++) {
      const value = await run(make());
      if (value !== 65536) throw new Error(`${name}: got ${value}, expected 65536`);
    }
    const elapsed = Number(process.hrtime.bigint() - start) / 1e6 / 4;
    if (sample >= 0) samples.push(elapsed);
  }
  console.log(`${name}: ${median(samples).toFixed(2)} ms (${range(samples)}), 256 fibers x 256 steps`);
}
