import { cases } from "./programs.mjs";
import { median, range, sampleRun } from "./profile-support.mjs";

const samples = 31;
const warmups = 5;
for (const name of ["sequencing-generator", "sequencing-flatmap", "recursive-effect-loop"]) {
  const workload = cases.find((item) => item.name === name);
  for (const [runtime, make, run] of [
    ["Effect 4", workload.effectEffect, workload.effectRun],
    ["Quill", workload.effect, workload.run],
  ]) {
    const times = [];
    for (let i = 0; i < samples + warmups; i++) {
      global.gc?.();
      const elapsed = await sampleRun(make, run, workload.expected);
      if (i >= warmups) times.push(elapsed);
    }
    const sorted = [...times].sort((a, b) => a - b);
    console.log(JSON.stringify({
      workload: name,
      runtime,
      samples,
      medianMs: median(times),
      minMaxMs: range(times),
      iqrMs: `${sorted[Math.floor(samples * 0.25)].toFixed(2)}–${sorted[Math.floor(samples * 0.75)].toFixed(2)}`,
    }));
  }
}
