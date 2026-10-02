import { cases } from "./programs.mjs";
import { median, range, sampleRun } from "./profile-support.mjs";

const generator = cases.find((item) => item.name === "sequencing-generator");
const samples = 31;
const warmups = 5;
for (const [name, make, run] of [
  ["Effect.gen", generator.effectEffect, generator.effectRun],
  ["Quill generator driver", generator.effect, generator.run],
]) {
  const times = [];
  for (let i = 0; i < samples + warmups; i++) {
    global.gc?.();
    const elapsed = await sampleRun(make, run, generator.expected);
    if (i >= warmups) times.push(elapsed);
  }
  const sorted = [...times].sort((a, b) => a - b);
  console.log(JSON.stringify({
    name,
    samples,
    medianMs: median(times),
    minMaxMs: range(times),
    iqrMs: `${sorted[Math.floor(samples * 0.25)].toFixed(2)}–${sorted[Math.floor(samples * 0.75)].toFixed(2)}`,
  }));
}
