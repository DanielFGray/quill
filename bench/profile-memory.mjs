import v8 from "node:v8";
import { cases } from "./programs.mjs";

const selected = ["sequencing-flatmap", "realistic-pipeline-shape"];
const summarize = (profileText) => {
  const profile = JSON.parse(profileText);
  const byID = new Map();
  const visit = (node, parents) => {
    byID.set(node.id, { node, parents });
    for (const child of node.children ?? []) visit(child, [...parents, node]);
  };
  visit(profile.head, []);
  const bySite = new Map();
  for (const sample of profile.samples) {
    const entry = byID.get(sample.nodeId);
    const leaf = entry?.node;
    if (!leaf) continue;
    const frame = leaf.callFrame;
    const label = `${frame.functionName || "(anonymous)"} ${frame.url}:${frame.lineNumber + 1}`;
    const item = bySite.get(label) ?? { sampledObjects: 0, sampledBytes: 0 };
    item.sampledObjects++;
    item.sampledBytes += sample.size;
    bySite.set(label, item);
  }
  return {
    totalSamples: profile.samples.length,
    sampledBytes: profile.samples.reduce((sum, sample) => sum + sample.size, 0),
    sites: [...bySite.entries()].sort((a, b) => b[1].sampledBytes - a[1].sampledBytes).slice(0, 12)
      .map(([site, sizes]) => ({ site, ...sizes })),
  };
};

for (const caseName of selected) {
  const item = cases.find((candidate) => candidate.name === caseName);
  for (const [name, make, run] of [
    ["Effect 4", item.effectEffect, item.effectRun],
    ["Quill runtime", item.effect, item.run],
  ]) {
    global.gc?.();
    const profile = v8.startHeapProfile({ sampleInterval: 256, stackDepth: 32 });
    const value = await run(make());
    if (!Object.is(value, item.expected)) throw new Error(`${caseName}/${name}: ${String(value)}`);
    const stopped = profile.stop();
    const summary = summarize(stopped);
    const steps = Number(String(item.n).replaceAll(",", "").match(/\d+/)?.[0]);
    console.log(JSON.stringify({ caseName, name, n: steps, samples: summary.totalSamples, sampledBytes: summary.sampledBytes, sampledBytesPerStep: summary.sampledBytes / steps, sites: summary.sites }));
  }
}
