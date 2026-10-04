import { spawnSync } from "node:child_process";
import { readFile, writeFile } from "node:fs/promises";
import { mkdtempSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import os from "node:os";
import { cases } from "./programs.mjs";
import * as Q from "../runtime/js/index.js";

const root = fileURLToPath(new URL("../", import.meta.url));
const N = 9;
const WARMUPS = 2;
const BATCH = 4;
const median = (xs) => [...xs].sort((a, b) => a - b)[Math.floor(xs.length / 2)];
const range = (xs) => `${Math.min(...xs).toFixed(2)}–${Math.max(...xs).toFixed(2)}`;

const tempDir = mkdtempSync(join(tmpdir(), "quill-ts-f44477-"));
process.on("exit", () => rmSync(tempDir, { recursive: true, force: true }));
const currentSteps = 20_000;
const currentSource = ["main = do {", ...Array.from({ length: currentSteps }, (_, i) => `  x${i} <- succeed(${i}),`), `  succeed(${currentSteps})`, "}", ""].join("\n");
const sourcePath = join(tempDir, "current.quill");
const currentPath = join(tempDir, "current.mjs");
const runtimePath = fileURLToPath(new URL("../runtime/js/index.js", import.meta.url));
const runtimeSpecifier = runtimePath;
writeFileSync(sourcePath, currentSource);
let compile = spawnSync("go", ["run", "./bench/cmd/emit", sourcePath, currentPath, runtimeSpecifier], { cwd: root, encoding: "utf8", env: { ...process.env, GOCACHE: "/tmp/quill-bench-go-cache" } });
if (compile.status !== 0) throw new Error(compile.stderr);
let currentLoadError = null;
try {
  const current = await import(pathToFileURL(currentPath).href + "?run=" + Date.now());
  const currentExit = await Q.Run(current.main);
  if (currentExit.value()[0] !== currentSteps) throw new Error(`today-emitter result was ${currentExit.value()[0]}`);
} catch (error) {
  if (!(error instanceof RangeError)) throw error;
  currentLoadError = error;
}
const bundleEntry = join(tempDir, "bundle-current.mjs");
writeFileSync(bundleEntry, `import { main } from "./current.mjs";\nimport { Run } from ${JSON.stringify(runtimeSpecifier)};\nexport const run = () => Run(main);\n`);
const bundled = spawnSync("go", ["run", "./bench/cmd/bundle", bundleEntry], { cwd: root, encoding: "utf8", env: { ...process.env, GOCACHE: "/tmp/quill-bench-go-cache" } });
if (bundled.status !== 0) throw new Error(bundled.stderr);
const bundles = JSON.parse(bundled.stdout);

const output = [];
output.push(`# Runtime benchmark results\n\n`);
output.push(`Generated ${new Date().toISOString()}. Node ${process.version}; Effect ${JSON.parse(await readFile(new URL("../playground/node_modules/effect/package.json", import.meta.url), "utf8")).version}; CPU ${os.cpus()[0].model}; ${os.cpus().length} logical CPUs. Run with node --expose-gc bench/run.mjs.\n\n`);
output.push(`Each timed sample batches ${BATCH} full workloads and reports milliseconds per workload. The batch keeps timed intervals above 10 ms. It includes effect construction and execution; the concurrency case includes scheduler and fiber creation. ${WARMUPS} warmups, ${N} samples, median and min–max in ms; forced GC between samples. Heap is heapUsed growth during each batch before collection, divided by ${BATCH}; it can include garbage not reclaimed during the batch and is a noisy allocation proxy, not total allocated bytes.\n\n`);
output.push(`Parameters: sequence/loop/services N=100,000; tagged failures N=10,000; unmatched-handler failures N=500 through K=256 handlers; brackets N=8,000; concurrency M=256 fibers × K=256 steps; resolved host promises N=10,000; realistic pipeline N=10,000.\n\n`);
output.push(`| Program and shape | Parameters | Effect 4 ms (range) | Quill runtime ms (range) | Current emitter/runtime | HeapUsed growth bytes (Effect / Quill) |\n|---|---:|---:|---:|---:|---:|\n`);
const results = [];
for (const item of cases) {
  const variants = [
    ["Effect 4", item.effectEffect, item.effectRun],
    ["Quill runtime", item.effect, item.run],
  ];
  const row = [];
  for (let v = 0; v < variants.length; v++) {
    const [, make, run] = variants[v];
    if (typeof make !== "function") { row.push(null); continue; }
    const maker = make;
    const times = [];
    const heaps = [];
    for (let i = 0; i < WARMUPS + N; i++) {
      global.gc?.();
      const before = process.memoryUsage().heapUsed;
      const start = process.hrtime.bigint();
      for (let b = 0; b < BATCH; b++) {
        const result = await run(maker());
        if (!Object.is(result, item.expected)) throw new Error(`${item.name} returned ${String(result)}; expected ${item.expected}`);
      }
      const ms = Number(process.hrtime.bigint() - start) / 1e6 / BATCH;
      if (i >= WARMUPS) {
        times.push(ms);
        heaps.push((process.memoryUsage().heapUsed - before) / BATCH);
      }
      global.gc?.();
    }
    row.push({ median: median(times), range: range(times), heap: median(heaps) });
  }
  results.push({ name: item.name, parameters: item.n, row });
  let currentTime = null;
  if (item.name === "sequencing-flatmap") {
    if (currentLoadError) {
      currentTime = { median: null, range: `fails to load: ${currentLoadError.name} (stack overflow)` };
    } else {
      const times = [];
      for (let i = 0; i < WARMUPS + N; i++) {
        global.gc?.();
        const start = process.hrtime.bigint();
        const module = await import(pathToFileURL(currentPath).href + `?sample=${i}`);
        for (let b = 0; b < BATCH; b++) {
          const exit = await Q.Run(module.main);
          if (exit.value()[0] !== currentSteps) throw new Error(`current emitter returned ${exit.value()[0]}`);
        }
        if (i >= WARMUPS) times.push(Number(process.hrtime.bigint() - start) / 1e6 / BATCH);
      }
      currentTime = { median: median(times), range: range(times) };
    }
  }
  output.push(`| ${item.name} | ${item.n} | ${row[0].median.toFixed(2)} (${row[0].range}) | ${row[1].median.toFixed(2)} (${row[1].range}) | ${currentTime ? (currentTime.median === null ? currentTime.range : `${currentTime.median.toFixed(2)} (${currentTime.range})`) : "—"} | ${row.map((x) => x.heap).join(" / ")} |\n`);
}

output.push(`\n## Minified bundle size\n\n`);
output.push(`| Variant | Bytes | Gzip bytes |\n|---|---:|---:|\n`);
for (const [name, size] of Object.entries(bundles)) output.push(`| ${name} | ${size.bytes} | ${size.gzip} |\n`);
await writeFile(new URL("./RESULTS-run.md", import.meta.url), output.join(""));
console.log(output.join(""));
