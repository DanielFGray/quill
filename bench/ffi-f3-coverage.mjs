// What the F2/F3 rules cover in the corpus. Run: node bench/ffi-f3-coverage.mjs
// Part 1 compiles every .quill under program/ and examples/ with HEAD's
// `quill check -json` and counts the F1, F2 and F3 diagnostics. Part 2 lists the
// host members those files declare whose result is neither unit nor a Promise:
// F3 does not look at them, so a side effect among them is the trust hole of
// design.md#foreign-purity. Whether a member has a side effect is a reading of its
// JavaScript, recorded in EFFECT below; the script fails when a member has no entry.
import { spawnSync } from "node:child_process";
import { readFileSync, readdirSync, statSync } from "node:fs";
import { join, relative } from "node:path";
import { machineLine, root, scratch } from "./ffi-support.mjs";

// Reading of each non-unit, non-Promise member's JavaScript.
//   effect: changes host state, or returns a new host object on each call.
//           getContext is here for its first call only: it creates the canvas's
//           context, and a later call with the same type returns that same context.
//   read:   reads host state that other code can change
//   pure:   a function of its arguments, or a constant
const EFFECT = {
  getContext: "effect", createShader: "effect", createProgram: "effect", createVertexArray: "effect", createBuffer: "effect",
  canvas: "read", getParameter: "read", getShaderParameter: "read", getProgramParameter: "read", getUniformLocation: "read",
};
const PURE = new Set([
  "showFloat", "show", "isNull", "asInt", "asArray", "showUnknown", "showInt", "toFloat", "isDateString", "isUrl",
  "stencilBits", "indexBufferLength", "arrayBuffer", "elementArrayBuffer", "staticDraw", "floatType", "triangles",
  "unsignedInt", "colorBufferBit", "vertexShaderType", "fragmentShaderType", "compileStatus", "linkStatus",
  "makeVertices", "makeIndices",
]);

const dir = scratch("quill-ffi-f3-");
const bin = join(dir, "quill");
const build = spawnSync("go", ["build", "-o", bin, "./cmd/quill"], { cwd: root, encoding: "utf8", env: { ...process.env, GOCACHE: "/tmp/quill-bench-go-cache" } });
if (build.status !== 0) throw new Error(build.stderr);

const files = [];
const walk = (d) => {
  for (const name of readdirSync(d).sort()) {
    const p = join(d, name);
    if (statSync(p).isDirectory()) walk(p);
    else if (name.endsWith(".quill")) files.push(p);
  }
};
walk(join(root, "program"));
walk(join(root, "examples"));

const codes = new Map();
const sites = [];
let filesWithDiagnostics = 0;
for (const file of files) {
  const r = spawnSync(bin, ["check", "-json", file], { cwd: root, encoding: "utf8", maxBuffer: 1 << 26 });
  const out = r.stdout.trim();
  const diagnostics = out === "" ? [] : JSON.parse(out).diagnostics;
  if (diagnostics.length > 0) filesWithDiagnostics++;
  for (const d of diagnostics) {
    const code = d.message.match(/^(F\d|S\d+|P\d+[a-z]?)\b/)?.[1] ?? "other";
    codes.set(code, (codes.get(code) ?? 0) + 1);
    if (/^F[123]$/.test(code)) sites.push(`${relative(root, d.file)}:${d.span.start.line}: ${d.message}`);
  }
}

console.log(machineLine());
console.log(`\nPart 1. ${files.length} .quill files under program/ and examples/; ${filesWithDiagnostics} have a diagnostic of any kind (known-rejected examples and files written ahead of the language).`);
console.log(`F1: ${codes.get("F1") ?? 0}, F2: ${codes.get("F2") ?? 0}, F3: ${codes.get("F3") ?? 0}.`);
for (const s of sites) console.log(`  ${s}`);

// Part 2.
const members = [];
for (const file of files) {
  const text = readFileSync(file, "utf8").replace(/--[^\n]*/g, "");
  for (const m of text.matchAll(/import foreign js\b[^{]*\{/g)) {
    let depth = 1;
    let i = m.index + m[0].length;
    const start = i;
    while (depth > 0) {
      if (text[i] === "{") depth++;
      else if (text[i] === "}") depth--;
      i++;
    }
    const body = text.slice(start, i - 1);
    let level = 0;
    let piece = "";
    const pieces = [];
    for (const ch of body) {
      if ("({[".includes(ch)) level++;
      if (")}]".includes(ch)) level--;
      if (ch === "," && level === 0) { pieces.push(piece); piece = ""; } else piece += ch;
    }
    pieces.push(piece);
    for (const p of pieces.map((x) => x.trim()).filter((x) => x !== "" && !x.startsWith("type "))) {
      const match = p.match(/^(?:method |property |default )?(\w+)\s*:\s*([\s\S]*?)(?:\s+as\s+"[^"]*")?$/);
      if (!match) throw new Error(`cannot read member: ${p}`);
      let level2 = 0;
      let arrow = -1;
      const type = match[2];
      for (let k = 0; k < type.length; k++) {
        if ("({[".includes(type[k])) level2++;
        if (")}]".includes(type[k])) level2--;
        if (level2 === 0 && type.startsWith("->", k)) arrow = k;
      }
      const result = (arrow < 0 ? type : type.slice(arrow + 2)).trim();
      members.push({ file: relative(root, file), name: match[1], result });
    }
  }
}
const kind = (m) => (m.result === "unit" ? "unit" : m.result.startsWith("Promise<") ? "promise" : "other");
const other = members.filter((m) => kind(m) === "other");
for (const m of other) if (!(m.name in EFFECT) && !PURE.has(m.name)) throw new Error(`no reading recorded for ${m.file}: ${m.name}`);
const tally = (k) => other.filter((m) => (EFFECT[m.name] ?? "pure") === k);
console.log(`\nPart 2. ${members.length} host members declared: ${members.filter((m) => kind(m) === "unit").length} return unit (F3), ${members.filter((m) => kind(m) === "promise").length} return a Promise (F2), ${other.length} return something else (unchecked).`);
console.log(`Of the ${other.length}: ${tally("effect").length} have a side effect, ${tally("read").length} read changeable host state, ${tally("pure").length} are pure or constant.\n`);
console.log("| Member | File | Result | Reading |\n|---|---|---|---|");
for (const m of other.filter((x) => x.name in EFFECT)) console.log(`| ${m.name} | ${m.file} | \`${m.result}\` | ${EFFECT[m.name]} |`);
