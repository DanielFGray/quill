import { join } from "node:path";
import { pathToFileURL } from "node:url";
import os from "node:os";
import * as E from "../playground/node_modules/effect/dist/index.js";
import * as Q from "../runtime/js/index.js";

const snapshot = process.env.QUILL_HEAD_RUNTIME;
if (!snapshot) throw new Error("set QUILL_HEAD_RUNTIME to a git archive of HEAD/runtime/js");
const beforeQ = await import(pathToFileURL(join(snapshot, "runtime/js/index.js")).href);
const beforeEffect = await import(pathToFileURL(join(snapshot, "runtime/js/effect.js")).href);
import { gen as workingGen } from "../runtime/js/effect.js";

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
const tagged = { _tag: "BenchError", value: 1 };
const qError = { _tag: "BenchError", value: 1 };
const K = 256;
const quillGenOf = (runtime) => runtime === beforeQ ? beforeEffect.gen : workingGen;
const genChain = (runtime, n) => {
  if (runtime === E.Effect) {
    return E.Effect.gen(function* () {
      let value = 0;
      for (let i = 0; i < n; i++) value = yield* E.Effect.succeed(value + 1);
      return value;
    });
  }
  const gen = quillGenOf(runtime);
  return gen(function* () {
    let value = 0;
    for (let i = 0; i < n; i++) value = yield* runtime.Succeed(value + 1);
    return runtime.Succeed(value);
  });
};
const bracketChain = (runtime, n) => {
  if (runtime === E.Effect) {
    let effect = E.Effect.succeed(0);
    for (let i = 0; i < n; i++) effect = E.Effect.flatMap(effect, () => E.Effect.acquireUseRelease(E.Effect.succeed(i), (x) => E.Effect.succeed(x), () => E.Effect.succeed(undefined)));
    return E.Effect.scoped(effect);
  }
  let effect = runtime.Succeed(0);
  for (let i = 0; i < n; i++) effect = runtime.FlatMap(effect, () => runtime.AcquireUseRelease(runtime.Succeed(i), (x) => runtime.Succeed(x), (_resource, _exit) => runtime.Succeed(null)));
  return effect;
};
const failThrough = (runtime, n, misses) => {  if (runtime === E.Effect) {
    let effect = E.Effect.succeed(0);
    for (let i = 0; i < n; i++) {
      let failed = E.Effect.fail(tagged);
      for (let k = 0; k < misses; k++) failed = E.Effect.catchTag(failed, `Miss${k}`, () => E.Effect.succeed(0));
      effect = E.Effect.flatMap(effect, (count) => E.Effect.catchTag(failed, "BenchError", () => E.Effect.succeed(count + 1)));
    }
    return effect;
  }
  let effect = runtime.Succeed(0);
  for (let i = 0; i < n; i++) {
    let failed = runtime.Fail(qError);
    for (let k = 0; k < misses; k++) failed = runtime.CatchTag(failed, [`Miss${k}`], () => runtime.Succeed(0));
    effect = runtime.FlatMap(effect, (count) => runtime.CatchTag(failed, ["BenchError"], () => runtime.Succeed(count + 1)));
  }
  return effect;
};
// The shape the emitter builds for Quill's acquireRelease: a fresh scope per
// iteration, with the use inside it. No emitted program calls AcquireUseRelease.
const bracketScopedChain = (runtime, n) => {
  if (runtime === E.Effect) {
    let effect = E.Effect.succeed(0);
    for (let i = 0; i < n; i++) effect = E.Effect.flatMap(effect, () => E.Effect.scoped(E.Effect.flatMap(E.Effect.acquireRelease(E.Effect.succeed(i), () => E.Effect.succeed(undefined)), (x) => E.Effect.succeed(x))));
    return effect;
  }
  let effect = runtime.Succeed(0);
  for (let i = 0; i < n; i++) effect = runtime.FlatMap(effect, () => runtime.Scoped(runtime.FlatMap(runtime.AcquireRelease(runtime.Succeed(i), (_resource, _exit) => runtime.Succeed(null)), (x) => runtime.Succeed(x))));
  return effect;
};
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
  "sequencing-generator": [N, (runtime) => genChain(runtime, N), (runtime, effect) => runtime === E.Effect ? E.Effect.runSync(effect) : qValue(runtime, effect), N],
  "acquire-release": [8_000, (runtime) => bracketChain(runtime, 8_000), (runtime, effect) => runtime === E.Effect ? E.Effect.runSync(effect) : qValue(runtime, effect), 7_999],
  "acquire-release-scoped": [8_000, (runtime) => bracketScopedChain(runtime, 8_000), (runtime, effect) => runtime === E.Effect ? E.Effect.runSync(effect) : qValue(runtime, effect), 7_999],
  "failure-through-handlers": [`N=500; K=${K}`, (runtime) => failThrough(runtime, 500, K), (runtime, effect) => runtime === E.Effect ? E.Effect.runSync(effect) : qValue(runtime, effect), 500],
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
        : name === "acquire-release" || name === "acquire-release-scoped"
          ? (() => { let value = 0; for (let i = 0; i < 8_000; i++) value = i; return value; })()
          : name === "failure-through-handlers"
            ? (() => { let value = 0; for (let i = 0; i < 500; i++) { try { throw tagged; } catch (e) { if (e._tag === "BenchError") value++; } } return value; })()
            : (() => { let value = 0; for (let i = 0; i < n; i++) value++; return value; })();
    const elapsed = ms(start);
    if (!Object.is(control, expected)) throw new Error(`${name}/host-control returned ${control}; expected ${expected}`);
    controlTimes.push(elapsed);
  }
  console.log(JSON.stringify({ name, n, results: Object.fromEntries([...times].map(([variant, values]) => [variant, { medianMs: median(values), rangeMs: range(values) }])), hostControl: { medianMs: median(controlTimes), rangeMs: range(controlTimes) } }));
}
