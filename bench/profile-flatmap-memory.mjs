import v8 from "node:v8";
import { join } from "node:path";
import { pathToFileURL } from "node:url";
import * as E from "../playground/node_modules/effect/dist/index.js";
import * as Q from "../runtime/js/index.js";

const snapshot = process.env.QUILL_HEAD_RUNTIME;
if (!snapshot) throw new Error("set QUILL_HEAD_RUNTIME to a git archive of HEAD/runtime/js");
const beforeQ = await import(pathToFileURL(join(snapshot, "runtime/js/index.js")).href);
const N = 100_000;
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
    sites: [...sites].sort((a, b) => b[1].bytes - a[1].bytes).slice(0, 8)
      .map(([site, values]) => ({ site, ...values })),
  };
};
const headChain = () => {
  let effect = beforeQ.Succeed(0);
  for (let i = 0; i < N; i++) effect = beforeQ.FlatMap(effect, (value) => beforeQ.Succeed(value + 1));
  return effect;
};
const currentChain = () => {
  let effect = Q.Succeed(0);
  for (let i = 0; i < N; i++) effect = Q.FlatMap(effect, (value) => Q.Succeed(value + 1));
  return effect;
};
const effectChain = () => {
  let effect = E.Effect.succeed(0);
  for (let i = 0; i < N; i++) effect = E.Effect.flatMap(effect, (value) => E.Effect.succeed(value + 1));
  return effect;
};

console.log(JSON.stringify({ node: process.version, loadavg: process.platform === "linux" ? (await import("node:os")).loadavg() : [], N, sampleInterval: 256 }));
for (const [name, runtime, make] of [
  ["HEAD", beforeQ, headChain],
  ["working-tree", Q, currentChain],
  ["Effect 4", E.Effect, effectChain],
]) {
  global.gc?.();
  const profile = v8.startHeapProfile({ sampleInterval: 256, stackDepth: 32 });
  const effect = make();
  const value = runtime === E.Effect
    ? runtime.runSync(effect)
    : (await runtime.Run(effect)).value()[0];
  if (value !== N) throw new Error(`${name} returned ${value}; expected ${N}`);
  const summary = summarize(profile.stop());
  console.log(JSON.stringify({ name, value, samples: summary.samples, sampledBytes: summary.bytes, sampledBytesPerStep: summary.bytes / N, sites: summary.sites }));
}
