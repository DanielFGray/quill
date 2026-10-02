// Smoke test: load quill.wasm under node, compile one example, print its bindings.
//   GOOS=js GOARCH=wasm go build -o /tmp/quill.wasm ./cmd/quill-wasm
//   node cmd/quill-wasm/smoke.mjs /tmp/quill.wasm examples/e-error-row-partial.quill
import { readFileSync } from "node:fs";
import { execFileSync } from "node:child_process";
import { createRequire } from "node:module";

const [wasmPath, examplePath] = process.argv.slice(2);
if (!wasmPath || !examplePath) {
  console.error("usage: node smoke.mjs <quill.wasm> <example.quill>");
  process.exit(2);
}
const goroot = execFileSync("go", ["env", "GOROOT"]).toString().trim();
createRequire(import.meta.url)(`${goroot}/lib/wasm/wasm_exec.js`);

const go = new Go();
const { instance } = await WebAssembly.instantiate(readFileSync(wasmPath), go.importObject);
go.run(instance); // never resolves: main blocks so quillCompile stays callable
await new Promise((resolve) => setTimeout(resolve, 0));

const name = examplePath.split("/").pop();
const input = { runtime: "./runtime.js", files: [{ name, source: readFileSync(examplePath, "utf8") }] };
const result = JSON.parse(globalThis.quillCompile(JSON.stringify(input)));
if (result.error) throw new Error(result.error);

for (const b of result.files[0].bindings) {
  const e = b.effect ? `  E=[${b.effect.e.tags}]${b.effect.e.tail ? "+" + b.effect.e.tail : ""} R=[${b.effect.r.capabilities.map((c) => c.label)}]` : "";
  console.log(`${b.public ? "pub " : ""}${b.name} : ${b.type}${e}`);
}
console.log("diagnostics:", result.diagnostics.length);
process.exit(0);
