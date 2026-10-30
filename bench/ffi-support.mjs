// Shared by the bench/ffi-*.mjs scripts: builds the compiler at the baseline
// commit (the tree before the explicit FFI boundary) and at HEAD, compiles Quill
// sources with either, and reports medians in the form bench/RESULTS.md uses.
import { spawnSync } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";
import { cpus, loadavg, type, release } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";

export const root = fileURLToPath(new URL("../", import.meta.url));
export const BASELINE = "0ce4f63";
export const WARMUPS = 3;
export const SAMPLES = 21;

import { median, range, scratch } from "./support.mjs";
export { median, range, scratch };

export function machineLine() {
  const [one, five, fifteen] = loadavg().map((x) => x.toFixed(2));
  return `Machine: ${cpus()[0].model}, ${type()} ${release()}, Node ${process.version}. Load average at start ${one}, ${five}, ${fifteen}.`;
}

function run(cmd, args, options) {
  const result = spawnSync(cmd, args, { encoding: "utf8", env: { ...process.env, GOCACHE: "/tmp/quill-bench-go-cache" }, ...options });
  if (result.status !== 0) throw new Error(`${cmd} ${args.join(" ")} failed:\n${result.stderr}${result.stdout}`);
  return result.stdout;
}

// Both compilers, each with its own tree: the baseline is extracted with git
// archive, so the shared checkout is never switched.
export function buildCompilers(dir) {
  const baseRoot = join(dir, "baseline");
  mkdirSync(baseRoot);
  run("sh", ["-c", `git archive ${BASELINE} | tar -x -C ${JSON.stringify(baseRoot)}`], { cwd: root });
  const baseBin = join(dir, "quill-baseline");
  const headBin = join(dir, "quill-head");
  run("go", ["build", "-o", baseBin, "./cmd/quill"], { cwd: baseRoot });
  run("go", ["build", "-o", headBin, "./cmd/quill"], { cwd: root });
  return {
    baseline: { name: "baseline", root: baseRoot, bin: baseBin, runtime: join(baseRoot, "runtime/js/index.js") },
    head: { name: "HEAD", root, bin: headBin, runtime: join(root, "runtime/js/index.js") },
  };
}

// Compiles `files` (name -> text) into dir/<id>; the entry is the first file
// named *.quill. A .js or .mjs file is written beside the output so the
// program's relative host imports resolve. Returns the module path of the entry.
export function compile(compiler, dir, id, files) {
  const src = join(dir, `${id}-src`);
  const out = join(dir, `${id}-out`);
  mkdirSync(src, { recursive: true });
  mkdirSync(out, { recursive: true });
  let entry;
  for (const [name, text] of Object.entries(files)) {
    writeFileSync(join(src, name), text);
    if (/\.m?js$/.test(name)) writeFileSync(join(out, name), text);
    else entry ??= name;
  }
  run(compiler.bin, ["build", "-runtime", compiler.runtime, "-o", out, join(src, entry)], { cwd: compiler.root });
  return join(out, entry.replace(/\.quill$/, ".js"));
}

// Times fn once per sample, alternating the order of the variants so neither
// always runs first. `variants` is [{name, fn}]; returns name -> samples (ms).
export async function interleave(variants, { warmups = WARMUPS, samples = SAMPLES } = {}) {
  const times = Object.fromEntries(variants.map((v) => [v.name, []]));
  for (let i = 0; i < warmups + samples; i++) {
    const order = i % 2 === 0 ? variants : [...variants].reverse();
    for (const v of order) {
      global.gc?.();
      const start = process.hrtime.bigint();
      await v.fn();
      const ms = Number(process.hrtime.bigint() - start) / 1e6;
      if (i >= warmups) times[v.name].push(ms);
    }
  }
  return times;
}

// Per-sample paired difference a[i] - b[i]. A difference is resolved only when
// every sample has the same sign; otherwise the samples do not show which is larger.
export function paired(a, b) {
  const d = a.map((x, i) => x - b[i]);
  const above = d.filter((x) => x > 0).length;
  return { diffs: d, median: median(d), min: Math.min(...d), max: Math.max(...d), above, n: d.length, resolved: above === 0 || above === d.length };
}

// "median (min–max; k of n samples above zero)", scaled by `scale` and printed with `digits` decimals.
export function formatPaired(p, scale = 1, digits = 2) {
  const f = (x) => (x * scale).toFixed(digits);
  return `${f(p.median)} (${f(p.min)}–${f(p.max)}; ${p.above} of ${p.n} above zero)${p.resolved ? "" : ", not resolved"}`;
}
