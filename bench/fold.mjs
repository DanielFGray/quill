import { gzipSync } from "node:zlib";
import { mkdtempSync, readFileSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join, resolve } from "node:path";
import { execFileSync } from "node:child_process";
import os from "node:os";

const root = resolve(import.meta.dirname, "..");
const dir = mkdtempSync(join(tmpdir(), "quill-fold-"));
const runtime = resolve(root, "runtime/js/index.js");
const variants = [
  ["builtin", "fold-builtin"],
  ["generic dispatch", "fold-generic"],
  ["structural recursion", "fold-structural"],
];
const samples = 9;
const warmups = 2;
const elements = 4000;

for (const [, stem] of variants) {
  execFileSync("go", ["run", "./cmd/quill", "build", "-runtime", runtime, "-o", join(dir, stem), `bench/${stem}.quill`], { cwd: root, stdio: "inherit" });
}

function runner(stem, n = elements) {
  return `globalThis.range = n => Array.from({length: n}, (_, i) => i + 1);\nconst { fold } = await import(${JSON.stringify(join(dir, stem, `${stem}.js`))});\nconst result = fold(${n});\nif (result !== ${n * (n + 1) / 2}) process.exit(1);\n`;
}

function median(values) {
  const sorted = [...values].sort((a, b) => a - b);
  return sorted[Math.floor(sorted.length / 2)];
}

function spread(values) {
  return { minMs: Math.min(...values), maxMs: Math.max(...values) };
}

const timings = new Map(variants.map(([name]) => [name, []]));
const scripts = new Map();
for (const [name, stem] of variants) {
  const script = join(dir, `${stem}-run.mjs`);
  writeFileSync(script, runner(stem));
  scripts.set(name, script);
}
for (let i = 0; i < warmups + samples; i++) {
  const order = i % 2 === 0 ? variants : [...variants].reverse();
  for (const [name] of order) {
    const start = process.hrtime.bigint();
    execFileSync(process.execPath, [scripts.get(name)], { cwd: root, stdio: "ignore" });
    const elapsed = Number(process.hrtime.bigint() - start) / 1e6;
    if (i >= warmups) timings.get(name).push(elapsed);
  }
}

// The structural-recursion claim in RESULTS.md ("overflows the host stack at
// 10,000 elements") must be reproducible from this harness, so probe it here.
const structural10k = (() => {
  const [name, stem] = variants.find(([name]) => name === "structural recursion");
  const script = join(dir, `${stem}-10k.mjs`);
  writeFileSync(script, runner(stem, 10000));
  try {
    execFileSync(process.execPath, [script], { cwd: root, stdio: ["ignore", "ignore", "pipe"] });
    return "completed";
  } catch (error) {
    const stderr = String(error.stderr ?? "");
    return stderr.includes("Maximum call stack size exceeded") ? "stack-overflow" : "failed: " + (stderr || String(error.message ?? "")).slice(0, 80);
  }
})();

console.log(JSON.stringify({
  node: process.version,
  machine: os.cpus()[0]?.model ?? "unknown",
  load: os.loadavg(),
  elements,
  samples,
  warmups,
  timings: Object.fromEntries([...timings].map(([name, values]) => [name, { medianMs: median(values), ...spread(values), values }])),
  sizes: Object.fromEntries(variants.map(([name, stem]) => {
    const bytes = readFileSync(join(dir, stem, `${stem}.js`));
    return [name, { emittedBytes: bytes.byteLength, gzipBytes: gzipSync(bytes).byteLength }];
  })),
  structural10k,
}));
