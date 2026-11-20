// Source size of the webgl example before and after the explicit FFI boundary.
// Run: node bench/ffi-webgl-lines.mjs
// Both trees are read with `git show`, so the checkout is never switched. A line
// counts when it holds something other than whitespace and a `--` comment.
import { spawnSync } from "node:child_process";
import { BASELINE, machineLine, root } from "./ffi-support.mjs";

const files = ["examples/webgl/main.quill", "examples/webgl/bindings.quill"];
const git = (...args) => {
  const r = spawnSync("git", args, { cwd: root, encoding: "utf8", maxBuffer: 1 << 26 });
  if (r.status !== 0) throw new Error(r.stderr);
  return r.stdout;
};
const codeLines = (text) => text.split("\n").filter((l) => l.replace(/--.*$/, "").trim() !== "");

console.log(machineLine());
console.log("| File | Tree | Physical lines | Code lines | Bytes |\n|---|---|---:|---:|---:|");
for (const file of files) {
  for (const [label, rev] of [[BASELINE, BASELINE], ["HEAD", "HEAD"]]) {
    const text = git("show", `${rev}:${file}`);
    console.log(`| ${file.split("/").pop()} | ${label} | ${text.replace(/\n$/, "").split("\n").length} | ${codeLines(text).length} | ${Buffer.byteLength(text)} |`);
  }
}

// What each changed line is for, from the zero-context diff.
const purpose = (file, line) => {
  if (/\bsync\(\(\) ->/.test(line)) return "wrapped in `sync`";
  if (/\bpromise\(\(\) ->/.test(line)) return "wrapped in `promise`";
  if (/\bpropert|\bmethod /.test(line) || file.endsWith("bindings.quill")) return "binding signature: the `Effect<never, never, ...>` wrapper removed";
  return "other (the closing line of a wrapped multi-line call)";
};
const counts = new Map();
let added = 0;
let deleted = 0;
for (const file of files) {
  const diff = git("diff", "-U0", BASELINE, "HEAD", "--", file).split("\n");
  for (const l of diff) {
    if (l.startsWith("+") && !l.startsWith("+++")) {
      added++;
      const key = `${file.split("/").pop()}: ${purpose(file, l)}`;
      counts.set(key, (counts.get(key) ?? 0) + 1);
    } else if (l.startsWith("-") && !l.startsWith("---")) deleted++;
  }
}
console.log(`\nLines added: ${added}; lines deleted: ${deleted}.\n`);
console.log("| Added line is | Lines |\n|---|---:|");
for (const [k, v] of counts) console.log(`| ${k} | ${v} |`);
const runners = git("show", "HEAD:examples/webgl/main.quill").split("\n").filter((l) => /makeRunner|runWith|forkWith/.test(l)).length;
console.log(`\nLines using a run form (makeRunner, runWith, forkWith): ${runners}.`);
