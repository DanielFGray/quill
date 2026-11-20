// The cost of binding 10,000 serial resolved Promises, separated from the loop around
// them. Run: node --expose-gc bench/ffi-promise.mjs
// Every variant has a matched control that is the same program with the Promise
// step replaced by a value step, timed in the same sample. The figure is the paired
// difference, per Promise. Pairs: Effect 4 and the Quill runtime's Adopt chain
// (bench/programs.mjs qAsync/eAsync, the figures design.md#host-drives-scheduler
// cites), and compiled Quill loops using `promise` and `tryPromise` at HEAD and the
// marked call at the baseline commit.
import { pathToFileURL } from "node:url";
import { Effect } from "../playground/node_modules/effect/dist/index.js";
import * as Q from "../runtime/js/index.js";
import { qAsync, eAsync } from "./programs.mjs";
import { buildCompilers, compile, formatPaired, interleave, machineLine, median, paired, range, scratch, SAMPLES, WARMUPS } from "./ffi-support.mjs";

const N = 10_000;
const host = `export const resolved = (x) => Promise.resolve(x);\n`;
const loop = (member, call, error) => `import "quill/prelude"
${member}
loop : (int, int) -> Effect<never, ${error}, int>
loop = (i, acc) -> if i == 0 then ok(acc) else do {
  v <- ${call},
  loop(i - 1, acc + v)
}

main = ${error === "never" ? `loop(${N}, 0)` : `match loop(${N}, 0) { JsError { message: why } -> ok(0) }`}
`;
const sources = {
  "head-promise": loop(`import foreign js "./host.js" { resolved : int -> Promise<int> }`, "promise(() -> resolved(i))", "never"),
  "head-tryPromise": loop(`import foreign js "./host.js" { resolved : int -> Promise<int> }`, "tryPromise(() -> resolved(i))", "(JsError)"),
  baseline: loop(`import foreign js "./host.js" { resolved : int -> Effect<never, (JsError), int> }`, "resolved(i)", "(JsError)"),
  "control-never": loop("", "ok(i)", "never"),
  "control-js": loop("", "ok(i)", "(JsError)"),
};
const expected = (N * (N + 1)) / 2;

const qValue = () => {
  let effect = Q.Succeed(0);
  for (let i = 0; i < N; i++) effect = Q.FlatMap(effect, () => Q.Succeed(i + 1));
  return effect;
};
const eValue = () => {
  let effect = Effect.succeed(0);
  for (let i = 0; i < N; i++) effect = Effect.flatMap(effect, () => Effect.succeed(i + 1));
  return effect;
};
const runQ = async (make) => { const exit = await Q.Run(make(N)); if (exit.value()[0] !== N) throw new Error("runtime chain"); };
const runE = async (make) => { if ((await Effect.runPromise(make(N))) !== N) throw new Error("effect chain"); };

const dir = scratch("quill-ffi-promise-");
const compilers = buildCompilers(dir);
const compiled = (label, compiler, key) => {
  const module = import(pathToFileURL(compile(compiler, dir, `${label}-${key}`, { "p.quill": sources[key], "host.js": host })).href);
  return async () => {
    const exit = await (await module).$run();
    if (exit.value()[0] !== expected) throw new Error(`${label} returned ${JSON.stringify(exit.value())}`);
  };
};
// [row label, promise variant, value control]
const pairs = [
  ["Effect 4 (`Effect.promise`)", () => runE(eAsync), () => runE(eValue)],
  ["Quill runtime (`Adopt`)", () => runQ(qAsync), () => runQ(qValue)],
  ["HEAD `promise`", compiled("head-promise", compilers.head, "head-promise"), compiled("head-control", compilers.head, "control-never")],
  ["HEAD `tryPromise`", compiled("head-tryPromise", compilers.head, "head-tryPromise"), compiled("head-control-js", compilers.head, "control-js")],
  ["0ce4f63 marked call", compiled("baseline", compilers.baseline, "baseline"), compiled("baseline-control", compilers.baseline, "control-js")],
];
const variants = pairs.flatMap(([label, promise, control]) => [{ name: `${label}|promise`, fn: promise }, { name: `${label}|control`, fn: control }]);

const times = await interleave(variants);
console.log(machineLine());
console.log(`${N.toLocaleString("en")} serial resolved Promises per sample; ${WARMUPS} warm-up and ${SAMPLES} timed samples; variant order alternates each sample.\n`);
console.log("| Variant | Promise loop, ms (range) | Value-step control, ms (range) | Per Promise, µs: paired difference |\n|---|---:|---:|---|");
const per = {};
for (const [label] of pairs) {
  const p = paired(times[`${label}|promise`], times[`${label}|control`]);
  per[label] = p;
  console.log(`| ${label} | ${median(times[`${label}|promise`]).toFixed(2)} (${range(times[`${label}|promise`])}) | ${median(times[`${label}|control`]).toFixed(2)} (${range(times[`${label}|control`])}) | ${formatPaired(p, 1000 / N, 3)} |`);
}
const gap = (a, b) => paired(per[a].diffs, per[b].diffs);
console.log(`\nQuill runtime minus Effect 4, µs per Promise: ${formatPaired(gap("Quill runtime (`Adopt`)", "Effect 4 (`Effect.promise`)"), 1000 / N, 3)}.`);
console.log(`HEAD \`promise\` minus 0ce4f63 marked call, µs per Promise: ${formatPaired(gap("HEAD `promise`", "0ce4f63 marked call"), 1000 / N, 3)}.`);
console.log(`HEAD \`tryPromise\` minus 0ce4f63 marked call, µs per Promise: ${formatPaired(gap("HEAD `tryPromise`", "0ce4f63 marked call"), 1000 / N, 3)}.`);
console.log(`HEAD \`tryPromise\` minus HEAD \`promise\`, µs per Promise: ${formatPaired(paired(per["HEAD `tryPromise`"].diffs, per["HEAD `promise`"].diffs), 1000 / N, 3)}.`);
