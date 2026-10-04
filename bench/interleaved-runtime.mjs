import { join } from "node:path";
import { pathToFileURL } from "node:url";
import os from "node:os";
import * as E from "../playground/node_modules/effect/dist/index.js";
import * as Q from "../runtime/js/index.js";

const snapshot = process.env.QUILL_HEAD_RUNTIME;
if (!snapshot) throw new Error("set QUILL_HEAD_RUNTIME to a git archive of HEAD/runtime/js");
const beforeQ = await import(pathToFileURL(join(snapshot, "runtime/js/index.js")).href);

const samples = 9;
const median = (values) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];
const range = (values) => `${Math.min(...values).toFixed(2)}–${Math.max(...values).toFixed(2)}`;
const ms = (start) => Number(process.hrtime.bigint() - start) / 1e6;
const qValue = async (QRuntime, effect, host = new Map()) => {
  const [value, ok] = (await QRuntime.Run(effect, host)).value();
  if (!ok) throw new Error("Quill workload failed");
  return value;
};
const N = 100_000;
const chain = (runtime, n) => {
  const succeed = runtime === E.Effect ? runtime.succeed : runtime.Succeed;
  const flatMap = runtime === E.Effect ? runtime.flatMap : runtime.FlatMap;
  let effect = succeed(0);
  for (let i = 0; i < n; i++) effect = flatMap(effect, (value) => succeed(value + 1));
  return effect;
};
const serviceChain = (runtime, n) => {
  let effect = runtime.Succeed(0);
  for (let i = 0; i < n; i++) effect = runtime.FlatMap(effect, () => runtime.FlatMap(runtime.Service("svc"), (service) => runtime.Succeed(service.value)));
  return effect;
};
const eService = E.Context.Service("BenchService");
const effectWorkloads = {
  "sequencing-flatmap": [N, (runtime) => chain(runtime, N), (runtime, effect) => runtime === E.Effect ? E.Effect.runSync(effect) : qValue(runtime, effect), N],
  "service-lookups": [N, (runtime) => {
    if (runtime === E.Effect) {
      let effect = E.Effect.succeed(0);
      for (let i = 0; i < N; i++) effect = E.Effect.flatMap(effect, () => E.Effect.flatMap(eService, (service) => E.Effect.succeed(service.value)));
      return E.Effect.provideService(effect, eService, { value: 7 });
    }
    return serviceChain(runtime, N);
  }, (runtime, effect) => runtime === E.Effect ? E.Effect.runSync(effect) : qValue(runtime, effect, new Map([["svc", { value: 7 }]])), 7],
  "resolved-promises": [10_000, (runtime) => {
    let effect = runtime === E.Effect ? E.Effect.succeed(0) : runtime.Succeed(0);
    for (let i = 0; i < 10_000; i++) effect = runtime === E.Effect
      ? E.Effect.flatMap(effect, () => E.Effect.promise(() => Promise.resolve(i + 1)))
      : runtime.FlatMap(effect, () => runtime.Adopt(Promise.resolve(i + 1)));
    return effect;
  }, (runtime, effect) => runtime === E.Effect ? E.Effect.runPromise(effect) : qValue(runtime, effect), 10_000],
};
const allVariants = [["HEAD", beforeQ], ["working-tree", Q], ["Effect 4", E.Effect]];
const selectedVariants = process.env.QUILL_BENCH_VARIANT?.split(",");
const variants = selectedVariants ? allVariants.filter(([name]) => selectedVariants.includes(name)) : allVariants;
const selected = process.env.QUILL_BENCH_CASE;

console.log(JSON.stringify({ node: process.version, cpu: os.cpus()[0].model, loadavg: os.loadavg(), generated: new Date().toISOString(), samples, order: "alternating variant order per sample" }));
for (const [name, [n, make, run, expected]] of Object.entries(effectWorkloads).filter(([name]) => !selected || name === selected)) {
  const times = new Map(variants.map(([variant]) => [variant, []]));
  const controlTimes = [];
  for (let sample = 0; sample < samples; sample++) {
    const order = sample % 2 === 0 ? variants : [...variants].reverse();
    for (const [variant, runtime] of order) {
      global.gc?.();
      const start = process.hrtime.bigint();
      const value = await run(runtime, make(runtime));
      const elapsed = ms(start);
      if (!Object.is(value, expected)) throw new Error(`${name}/${variant} returned ${value}; expected ${expected}`);
      times.get(variant).push(elapsed);
    }
    const start = process.hrtime.bigint();
    const control = name === "service-lookups"
      ? (() => { const row = new Map([["svc", { value: 7 }]]); let value = 0; for (let i = 0; i < N; i++) value = row.get("svc").value; return value; })()
      : name === "resolved-promises"
        ? await (async () => { let value = 0; for (let i = 0; i < 10_000; i++) value = await Promise.resolve(i + 1); return value; })()
        : (() => { let value = 0; for (let i = 0; i < n; i++) value++; return value; })();
    const elapsed = ms(start);
    if (!Object.is(control, expected)) throw new Error(`${name}/host-control returned ${control}; expected ${expected}`);
    controlTimes.push(elapsed);
  }
  console.log(JSON.stringify({ name, n, results: Object.fromEntries([...times].map(([variant, values]) => [variant, { medianMs: median(values), rangeMs: range(values) }])), hostControl: { medianMs: median(controlTimes), rangeMs: range(controlTimes) } }));
}
