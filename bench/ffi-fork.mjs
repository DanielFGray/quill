// A requestAnimationFrame-shaped host callback: HEAD's `forkWith` against the
// baseline commit's dispatcher. Run: node --expose-gc bench/ffi-fork.mjs
// The host is node with a fake requestAnimationFrame (a microtask), because node
// has none. It calls the registered callback once per frame, N frames in a row;
// each call runs a small Effect (one bound step and one host call). The host
// module is identical for both trees, and counts the completed Effects so a
// dropped run fails the sample.
import { pathToFileURL } from "node:url";
import { buildCompilers, compile, formatPaired, interleave, machineLine, median, paired, range, scratch, SAMPLES, WARMUPS } from "./ffi-support.mjs";

const N = 10_000;
const host = `let done = 0;
const raf = (cb) => queueMicrotask(() => cb(performance.now()));
export const bump = (x) => { done += 1; };
export const start = (callback, n) => new Promise((resolve) => {
  done = 0;
  let frames = 0;
  const frame = (t) => {
    callback(frames);
    if (++frames < n) raf(frame);
    else setImmediate(() => resolve(done));
  };
  raf(frame);
});
`;
const sources = {
  head: `import "quill/prelude"
import foreign js "./host.js" {
  bump : int -> unit,
  start : ((int -> unit), int) -> Promise<int>
}

tick : int -> Effect<never, never, unit>
tick = t -> do {
  a <- ok(t),
  sync(() -> bump(a))
}

main = do {
  runner <- makeRunner(()),
  promise(() -> start(t -> forkWith(runner, tick(t)), ${N}))
}
`,
  baseline: `import "quill/prelude"
import foreign js "./host.js" {
  bump : int -> Effect<never, never, unit>,
  start : ((int -> Effect<never, never, unit>), int) -> Effect<never, (JsError), int>
}

tick : int -> Effect<never, never, unit>
tick = t -> do {
  a <- ok(t),
  bump(a)
}

main = match start(tick, ${N}) { JsError { message: why } -> ok(0) }
`,
};

const dir = scratch("quill-ffi-fork-");
const compilers = buildCompilers(dir);
const variants = [];
for (const [name, compiler, key] of [
  ["0ce4f63 dispatcher", compilers.baseline, "baseline"],
  ["HEAD `forkWith`", compilers.head, "head"],
]) {
  const path = compile(compiler, dir, key, { "f.quill": sources[key], "host.js": host });
  const module = await import(pathToFileURL(path).href);
  variants.push({
    name,
    fn: async () => {
      const exit = await module.$run();
      if (exit.value()[0] !== N) throw new Error(`${name} completed ${JSON.stringify(exit.value())} of ${N} Effects`);
    },
  });
}

const times = await interleave(variants);
console.log(machineLine());
console.log(`${N.toLocaleString("en")} callback calls per sample from a fake requestAnimationFrame in node; ${WARMUPS} warm-up and ${SAMPLES} timed samples; variant order alternates each sample.\n`);
console.log("| Variant | Median ms (range) | Per call, µs |\n|---|---:|---:|");
for (const v of variants) console.log(`| ${v.name} | ${median(times[v.name]).toFixed(2)} (${range(times[v.name])}) | ${((median(times[v.name]) * 1000) / N).toFixed(2)} |`);
const gap = paired(times[variants[0].name], times[variants[1].name]);
console.log(`\nDispatcher minus \`forkWith\`, µs per call, per-sample paired: ${formatPaired(gap, 1000 / N, 2)}.`);
console.log(gap.resolved ? "The difference resolved." : "No difference resolved.");
