// Times a quill/stream run over 1e6 elements against a hand-written recursive
// Effect loop that does the same work (design.md#stream, bench/RESULTS.md).
// Each sample is a fresh node process that runs one variant once and reports the
// run's own milliseconds, so start-up and compilation are not counted. The order of
// the variants alternates on every sample.
//
//   node bench/stream.mjs [elements]
import { execFileSync } from "node:child_process";
import { writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import os from "node:os";
import { median, scratch } from "./support.mjs";

const root = resolve(import.meta.dirname, "..");
const dir = scratch("quill-stream-");
const runtime = resolve(root, "runtime/js/index.js");
const elements = Number(process.argv[2] ?? 1_000_000);
const variants = ["handLoop", "streamPerElement", "streamChunked"];
const warmups = 1;
const samples = 5;

execFileSync("go", ["run", "./cmd/quill", "build", "-runtime", runtime, "-o", dir, "bench/stream.quill"], { cwd: root, stdio: "inherit" });

const script = join(dir, "run.mjs");
writeFileSync(script, `
globalThis.range = n => Array.from({ length: n }, (_, i) => i + 1);
const { Run } = await import(${JSON.stringify(runtime)});
const mod = await import(${JSON.stringify(join(dir, "stream.js"))});
const n = Number(process.argv[3]);
const effect = mod[process.argv[2]](n);
const start = performance.now();
const exit = await Run(effect);
const ms = performance.now() - start;
const [value, ok] = exit.value();
if (!ok || value !== n * (n + 1) / 2) { console.error("wrong answer", value); process.exit(1); }
console.log(ms);
`);

const timings = Object.fromEntries(variants.map((name) => [name, []]));
const load = os.loadavg();
for (let i = 0; i < warmups + samples; i++) {
  const order = i % 2 === 0 ? variants : [...variants].reverse();
  for (const name of order) {
    const ms = Number(execFileSync(process.execPath, [script, name, String(elements)], { cwd: root, stdio: ["ignore", "pipe", "inherit"] }).toString());
    if (i >= warmups) timings[name].push(ms);
  }
}

console.log(JSON.stringify({
  node: process.version,
  machine: os.cpus()[0]?.model ?? "unknown",
  loadBefore: load,
  loadAfter: os.loadavg(),
  elements,
  warmups,
  samples,
  timings: Object.fromEntries(variants.map((name) => [name, {
    medianMs: median(timings[name]),
    minMs: Math.min(...timings[name]),
    maxMs: Math.max(...timings[name]),
  }])),
}, null, 2));
