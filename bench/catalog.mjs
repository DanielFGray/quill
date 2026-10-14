// Run from the repository root: node bench/catalog.mjs
import { spawnSync } from "node:child_process";
import { mkdtempSync, readFileSync, writeFileSync, copyFileSync, rmSync } from "node:fs";
import { tmpdir, cpus } from "node:os";
import { join } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { performance } from "node:perf_hooks";
import { decodeProduct as effectDecode, decodeCatalogJson } from "./catalog-schema.mjs";

const root = fileURLToPath(new URL("../", import.meta.url));
const temp = mkdtempSync(join(tmpdir(), "quill-catalog-bench-"));
process.on("exit", () => rmSync(temp, { recursive: true, force: true }));
const runtime = join(root, "runtime/js/index.js");
const current = join(temp, "catalog.mjs");
const compiled = spawnSync("go", ["run", "./bench/cmd/emit", "program/catalog/catalog.quill", current, runtime], { cwd: root, encoding: "utf8" });
if (compiled.status !== 0) {
  process.stderr.write(compiled.stderr);
  process.exit(1);
}
copyFileSync(join(root, "program/catalog/decode.mjs"), join(temp, "decode.mjs"));
const { decodeProduct } = await import(pathToFileURL(current).href);
const valid = decodeCatalogJson(readFileSync(join(root, "program/catalog/testdata/good.json"), "utf8"))[0];
const invalid = { ...valid, title: "", price: "wrong", images: [{ ...valid.images[0], type: "gif" }] };
const decoders = [
  ["Quill", decodeProduct, result => result._tag === "Ok"],
  ["Effect 4.0.2", effectDecode, result => result._tag === "Success"],
];
for (const [name, decode, succeeded] of decoders) {
  if (!succeeded(decode(valid)) || succeeded(decode(invalid)) || succeeded(decode({ ...valid, discount: undefined }))) {
    process.stderr.write(`${name} failed the benchmark input controls\n`);
    process.exit(1);
  }
}

const iterations = 20_000;
const rounds = 9;
let checksum = 0;
function sample(decode, value, succeeded) {
  const start = performance.now();
  for (let i = 0; i < iterations; i++) checksum += succeeded(decode(value)) ? 1 : 0;
  return (performance.now() - start) * 1000 / iterations;
}
const results = Object.fromEntries(decoders.map(([name]) => [name, { valid: [], invalid: [] }]));
for (let round = -3; round < rounds; round++) {
  for (const [name, decode, succeeded] of round % 2 === 0 ? decoders : [...decoders].reverse()) {
    for (const [kind, value] of [["valid", valid], ["invalid", invalid]]) {
      const microseconds = sample(decode, value, succeeded);
      if (round >= 0) results[name][kind].push(microseconds);
    }
  }
}
const median = values => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];
for (const [name, data] of Object.entries(results)) {
  const entry = join(temp, `${name.startsWith("Quill") ? "quill" : "effect"}-entry.mjs`);
  const module = name.startsWith("Quill") ? current : join(root, "bench/catalog-schema.mjs");
  writeFileSync(entry, `export { decodeProduct } from ${JSON.stringify(module)};\n`);
  const bundled = spawnSync("go", ["run", "./bench/cmd/bundle", entry], { cwd: root, encoding: "utf8" });
  if (bundled.status !== 0) {
    process.stderr.write(bundled.stderr);
    process.exit(1);
  }
  data.bundle = JSON.parse(bundled.stdout)["current emitter"];
  data.validMedianUs = median(data.valid);
  data.invalidMedianUs = median(data.invalid);
}
console.log(JSON.stringify({ node: process.version, cpu: cpus()[0].model, iterations, rounds, checksum, results }, null, 2));
