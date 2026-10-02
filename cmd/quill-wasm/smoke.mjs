// Smoke test: load quill.wasm under node, compile one example, print its bindings, and decode
// the source map that came back.
//   GOOS=js GOARCH=wasm go build -o /tmp/quill.wasm ./cmd/quill-wasm
//   node cmd/quill-wasm/smoke.mjs /tmp/quill.wasm examples/e-error-row-partial.quill
// The map is decoded with @jridgewell/trace-mapping, which the playground installs (run
// `bun install` in playground/ first); the compiler's own encoder is not trusted to check itself.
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
const { TraceMap, originalPositionFor } = await import(
  new URL("../../playground/node_modules/@jridgewell/trace-mapping/dist/trace-mapping.mjs", import.meta.url)
);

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

// One map decodes: the first `Fail(` call in the emitted module maps to a `fail(` in the source.
const file = result.files[0];
if (file.emitted !== undefined) {
  if (file.sourceMap === undefined) throw new Error("emitted module has no source map");
  const map = new TraceMap(file.sourceMap);
  const lines = file.emitted.split("\n");
  const line = lines.findIndex((l, i) => i > 0 && /\bFail\(/.test(l) && !l.startsWith("import"));
  if (line < 0) {
    console.log("sourceMap: version", map.version, "(no Fail call to trace)");
  } else {
    const column = lines[line].search(/\bFail\(/);
    const o = originalPositionFor(map, { line: line + 1, column });
    const text = JSON.parse(file.sourceMap).sourcesContent[0].split("\n")[o.line - 1].slice(o.column);
    if (o.source !== name || !text.startsWith("fail(")) throw new Error(`Fail at ${line + 1}:${column} maps to ${o.source}:${o.line}:${o.column} "${text}"`);
    console.log(`sourceMap: Fail at js ${line + 1}:${column} -> ${o.source}:${o.line}:${o.column} "${text.slice(0, 20)}"`);
  }
}
process.exit(0);
