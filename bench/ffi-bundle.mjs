// Bundle size of compiled programs, baseline commit against HEAD: the webgl
// example and one small foreign program (a 1,000-iteration loop with one host call per iteration).
// Run: node bench/ffi-bundle.mjs
// Method as bench/cmd/bundle: esbuild, minified ES2022 module for node, gzip at the
// default level. Each entry re-exports only `$run`, so the bundle holds what the
// program uses of the runtime and the standard library.
import { spawnSync } from "node:child_process";
import { readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { buildCompilers, compile, machineLine, root, scratch } from "./ffi-support.mjs";

const dir = scratch("quill-ffi-bundle-");
const compilers = buildCompilers(dir);
const smallProgram = (member, call) => `import "quill/prelude"
import foreign js "./host.js" { bump : ${member} }

loop : (int, int) -> Effect<{}, never, int>
loop = (i, acc) -> if i == 0 then ok(acc) else do {
  v <- ${call},
  loop(i - 1, acc + v)
}

main = loop(1000, 0)
`;
const small = {
  head: smallProgram("int -> int", "sync(() -> bump(i))"),
  baseline: smallProgram("int -> Effect<{}, never, int>", "bump(i)"),
};
const hostJs = "export const bump = (x) => x;\n";

const entries = [];
for (const [key, compiler] of [["0ce4f63", compilers.baseline], ["HEAD", compilers.head]]) {
  const webglOut = compile(compiler, dir, `webgl-${key}`, Object.fromEntries(
    ["main.quill", "bindings.quill", "animation.js", "mesh.js"].map((f) => [f, readFileSync(join(compiler.root, "examples/webgl", f), "utf8")]),
  ));
  const smallOut = compile(compiler, dir, `small-${key}`, { "small.quill": small[key === "HEAD" ? "head" : "baseline"], "host.js": hostJs });
  for (const [program, out] of [["webgl example", webglOut], ["small foreign program", smallOut]]) {
    const entry = out.replace(/\.js$/, ".entry.mjs");
    writeFileSync(entry, `export { $run as run } from ${JSON.stringify(out)};\n`);
    entries.push({ key, program, entry });
  }
}

const bundled = spawnSync("go", ["run", "./bench/cmd/bundle", ...entries.map((e) => `${e.key} ${e.program}=${e.entry}`)], { cwd: root, encoding: "utf8", env: { ...process.env, GOCACHE: "/tmp/quill-bench-go-cache" } });
if (bundled.status !== 0) throw new Error(bundled.stderr);
const sizes = JSON.parse(bundled.stdout);
const size = (key, program) => sizes[`${key} ${program}`];
console.log(machineLine());
console.log("| Program | Tree | Minified bytes | Gzip bytes |\n|---|---|---:|---:|");
for (const program of ["webgl example", "small foreign program"]) {
  for (const key of ["0ce4f63", "HEAD"]) {
    const s = size(key, program);
    console.log(`| ${program} | ${key} | ${s.bytes.toLocaleString("en")} | ${s.gzip.toLocaleString("en")} |`);
  }
}
