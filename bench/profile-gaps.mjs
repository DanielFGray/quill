import v8 from "node:v8";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import * as E from "../playground/node_modules/effect/dist/index.js";
import * as Q from "../runtime/js/index.js";
import { gen as workingGen } from "../runtime/js/effect.js";

const snapshot = process.env.QUILL_HEAD_RUNTIME;
if (!snapshot) throw new Error("set QUILL_HEAD_RUNTIME to a git archive of HEAD/runtime/js");
const beforeQ = await import(pathToFileURL(join(snapshot, "runtime/js/index.js")).href);
const beforeEffect = await import(pathToFileURL(join(snapshot, "runtime/js/effect.js")).href);

const summarize = (profileText) => {
  const profile = JSON.parse(profileText);
  const byID = new Map();
  const visit = (node) => {
    byID.set(node.id, node);
    for (const child of node.children ?? []) visit(child);
  };
  visit(profile.head);
  const sites = new Map();
  for (const sample of profile.samples) {
    const frame = byID.get(sample.nodeId)?.callFrame;
    if (!frame) continue;
    const label = `${frame.functionName || "(anonymous)"} ${frame.url}:${frame.lineNumber + 1}`;
    const item = sites.get(label) ?? { objects: 0, bytes: 0 };
    item.objects++;
    item.bytes += sample.size;
    sites.set(label, item);
  }
  return {
    samples: profile.samples.length,
    bytes: profile.samples.reduce((sum, sample) => sum + sample.size, 0),
    sites: [...sites].sort((a, b) => b[1].bytes - a[1].bytes).slice(0, 10)
      .map(([site, values]) => ({ site, ...values })),
  };
};

const N_GEN = 100_000;
const N_BRACKET = 8_000;
const tagged = { _tag: "BenchError", value: 1 };
const qError = { _tag: "BenchError", value: 1 };

const workloads = {
  "sequencing-generator": {
    n: N_GEN,
    expected: N_GEN,
    make: {
      HEAD: () => beforeEffect.gen(function* () {
        let value = 0;
        for (let i = 0; i < N_GEN; i++) value = yield* beforeQ.Succeed(value + 1);
        return beforeQ.Succeed(value);
      }),
      "working-tree": () => workingGen(function* () {
        let value = 0;
        for (let i = 0; i < N_GEN; i++) value = yield* Q.Succeed(value + 1);
        return Q.Succeed(value);
      }),
      "Effect 4": () => E.Effect.gen(function* () {
        let value = 0;
        for (let i = 0; i < N_GEN; i++) value = yield* E.Effect.succeed(value + 1);
        return value;
      }),
    },
    run: {
      HEAD: async (effect) => (await beforeQ.Run(effect)).value()[0],
      "working-tree": async (effect) => (await Q.Run(effect)).value()[0],
      "Effect 4": (effect) => E.Effect.runSync(effect),
    },
  },
  "acquire-release": {
    n: N_BRACKET,
    expected: N_BRACKET - 1,
    make: {
      HEAD: () => {
        let effect = beforeQ.Succeed(0);
        for (let i = 0; i < N_BRACKET; i++) effect = beforeQ.FlatMap(effect, () => beforeQ.AcquireUseRelease(beforeQ.Succeed(i), (x) => beforeQ.Succeed(x), () => beforeQ.Succeed(null)));
        return effect;
      },
      "working-tree": () => {
        let effect = Q.Succeed(0);
        for (let i = 0; i < N_BRACKET; i++) effect = Q.FlatMap(effect, () => Q.AcquireUseRelease(Q.Succeed(i), (x) => Q.Succeed(x), () => Q.Succeed(null)));
        return effect;
      },
      "Effect 4": () => {
        let effect = E.Effect.succeed(0);
        for (let i = 0; i < N_BRACKET; i++) effect = E.Effect.flatMap(effect, () => E.Effect.acquireUseRelease(E.Effect.succeed(i), (x) => E.Effect.succeed(x), () => E.Effect.succeed(undefined)));
        return E.Effect.scoped(effect);
      },
    },
    run: {
      HEAD: async (effect) => (await beforeQ.Run(effect)).value()[0],
      "working-tree": async (effect) => (await Q.Run(effect)).value()[0],
      "Effect 4": (effect) => E.Effect.runSync(effect),
    },
  },
};

const selected = process.env.QUILL_BENCH_CASE;
console.log(JSON.stringify({ node: process.version, loadavg: process.platform === "linux" ? (await import("node:os")).loadavg() : [], sampleInterval: 256 }));
for (const [name, workload] of Object.entries(workloads).filter(([n]) => !selected || n === selected)) {
  for (const variant of ["HEAD", "working-tree", "Effect 4"]) {
    global.gc?.();
    const profile = v8.startHeapProfile({ sampleInterval: 256, stackDepth: 32 });
    const effect = workloads[name].make[variant]();
    const value = await workloads[name].run[variant](effect);
    if (!Object.is(value, workloads[name].expected)) throw new Error(`${name}/${variant} returned ${value}; expected ${workloads[name].expected}`);
    const summary = summarize(profile.stop());
    console.log(JSON.stringify({ name, variant, n: workload.n, value, samples: summary.samples, sampledBytes: summary.bytes, sampledBytesPerStep: summary.bytes / workload.n, sites: summary.sites }));
  }
}
