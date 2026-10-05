// Item H, checked on the emitted module rather than through a Quill test: the
// removeMatching worker's base case is the rest itself, and every use of that
// rest travels as an offset, so the worker must hold no copy of the tail. A
// slice here would make the function quadratic on the elements it keeps, which
// is the whole cost the worker exists to remove.
//
// Run against a module emitted from regress/linear-array-workers.quill:
//   node bench/linear/check-remove-matching.mjs <module.mjs>

import { pathToFileURL } from "node:url";
import { readFileSync } from "node:fs";

const modulePath = process.argv[2];
if (!modulePath) {
  process.stderr.write("usage: node check-remove-matching.mjs <module.mjs>\n");
  process.exit(2);
}

const module = await import(pathToFileURL(modulePath));

// Read the worker's own text, so the check is about the emitted code.
const js = readFileSync(modulePath, "utf8");
const start = js.indexOf("export const removeMatching");
const end = js.indexOf("\n};", start);
const worker = start >= 0 && end > start ? js.slice(start, end) : "";

const failures = [];
if (!worker) {
  failures.push("no removeMatching worker in the emitted module");
} else {
  if (worker.includes(".slice(")) failures.push("worker holds a slice, so it copies the rest each step");
  if (/const (rest|t)\b/.test(worker)) failures.push("worker binds its rest, so the binding is dead weight");
}

// The base case must push the tail from the offset, not read a copied array.
if (!/for \(let \$item\d+ = \$offset\d+ \+ 1;/.test(worker)) {
  failures.push("worker does not push the base case from its offset");
}

for (const failure of failures) process.stderr.write(`FAIL ${failure}\n`);
if (failures.length > 0) process.exit(1);

// The result must be the source's, at a size where a quadratic copy shows. A
// module that still slices runs out of heap here, which is the defect itself and
// not a reason to skip the check.
const values = Array.from({ length: 100000 }, (_, i) => i);
const drop = (v) => v === 50000;
const got = module.removeMatching(drop, values);
const at = values.indexOf(50000);
const want = values.slice(0, at).concat(values.slice(at + 1));
if (got.length !== want.length || !got.every((v, i) => v === want[i])) {
  process.stderr.write(`FAIL at 100000 the result is ${got.length} elements, want ${want.length}\n`);
  process.exit(1);
}
process.stdout.write(`ok: no slice in the worker; 100000 elements match the source (${got.length} elements)\n`);