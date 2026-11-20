// Cost of one host call across the FFI boundary: `sync` at HEAD against the
// marked call (Perform) at the baseline commit. Run: node --expose-gc bench/ffi-host-call.mjs
// Each loop iteration binds K host calls in a row, so the calls are most of the
// work. The control is the same loop with a pure Quill call (`id(i)`) in place of
// each host call. Every figure is a per-sample paired difference: the call loop
// minus the control loop of the same sample and tree, and then Perform minus `sync`
// within a sample. A difference counts as resolved only when all samples agree in sign.
import { pathToFileURL } from "node:url";
import { buildCompilers, compile, formatPaired, interleave, machineLine, median, paired, range, scratch, SAMPLES, WARMUPS } from "./ffi-support.mjs";

const K = 10;
const ITERATIONS = 10_000;
const CALLS = K * ITERATIONS;
const host = `let calls = 0;
export const bump = (x) => { calls += 1; return x; };
export const reset = () => { calls = 0; };
export const count = () => calls;
`;
const names = Array.from({ length: K }, (_, k) => `a${k}`);
const program = (member, bind) => `import "quill/prelude"
${member}
id : int -> int
id = x -> x

loop : (int, int) -> Effect<never, never, int>
loop = (i, acc) -> if i == 0 then ok(acc) else do {
${names.map((n) => `  ${n} <- ${bind},`).join("\n")}
  loop(i - 1, acc + ${names.join(" + ")})
}

main = loop(${ITERATIONS}, 0)
`;
const sources = {
  head: program(`import foreign js "./host.js" { bump : int -> int }`, "sync(() -> bump(i))"),
  baseline: program(`import foreign js "./host.js" { bump : int -> Effect<never, never, int> }`, "bump(i)"),
  control: program("", "ok(id(i))"),
};
const expected = K * (ITERATIONS * (ITERATIONS + 1)) / 2;

const dir = scratch("quill-ffi-host-call-");
const compilers = buildCompilers(dir);
const check = (label, exit) => {
  if (exit.value()[0] !== expected) throw new Error(`${label} returned ${JSON.stringify(exit.value())}`);
};
const variants = [];
for (const [key, compiler] of [["baseline", compilers.baseline], ["head", compilers.head]]) {
  const callPath = compile(compiler, dir, `${key}-call`, { "call.quill": sources[key], "host.js": host });
  const controlPath = compile(compiler, dir, `${key}-control`, { "control.quill": sources.control });
  const hostModule = await import(pathToFileURL(callPath.replace(/call\.js$/, "host.js")).href);
  const callModule = await import(pathToFileURL(callPath).href);
  const controlModule = await import(pathToFileURL(controlPath).href);
  variants.push({ name: `${key}-call`, fn: async () => { hostModule.reset(); check(key, await callModule.$run()); if (hostModule.count() !== CALLS) throw new Error(`${key}: ${hostModule.count()} host calls`); } });
  variants.push({ name: `${key}-control`, fn: async () => check(`${key} control`, await controlModule.$run()) });
}

const times = await interleave(variants);
const perCall = (key) => paired(times[`${key}-call`], times[`${key}-control`]);
console.log(machineLine());
console.log(`${CALLS.toLocaleString("en")} host calls per sample (${ITERATIONS.toLocaleString("en")} iterations of ${K}); ${WARMUPS} warm-up and ${SAMPLES} timed samples; variant order alternates each sample.\n`);
console.log("| Tree | Form | Call loop, ms (range) | Control loop, ms (range) | Per call, ns: paired difference to the control |\n|---|---|---:|---:|---|");
for (const [key, form] of [["baseline", "marked call (Perform)"], ["head", "`sync`"]]) {
  const p = perCall(key);
  console.log(`| ${key === "head" ? "HEAD" : "0ce4f63"} | ${form} | ${median(times[`${key}-call`]).toFixed(2)} (${range(times[`${key}-call`])}) | ${median(times[`${key}-control`]).toFixed(2)} (${range(times[`${key}-control`])}) | ${formatPaired(p, 1e6 / CALLS, 0)} |`);
}
const gap = paired(perCall("baseline").diffs, perCall("head").diffs);
console.log(`\nPerform minus \`sync\`, ns per call, per-sample paired: ${formatPaired(gap, 1e6 / CALLS, 0)}.`);
console.log(gap.resolved ? "The difference resolved." : "No difference resolved.");
