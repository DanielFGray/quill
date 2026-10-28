// Runs today.quill under node against four fake hosts: a missing file, a locked
// file, an unparseable file and a good one.
//
//   quill build -runtime $PWD/runtime/js/index.js [-checked] -o /tmp/cf program/config-fallback/today.quill
//   node program/config-fallback/run.mjs /tmp/cf/today.js
//
// Expected: ["default, no app.conf","locked by ops","cannot parse bad","port 8080"]
const { $run } = await import(new URL(process.argv[2], `file://${process.cwd()}/`).href);
const cases = [["", 0], ["locked", 0], ["bad", -1], ["8080", 8080]];
const lines = [];
for (const [text, port] of cases) {
  const host = new Map([
    ["disk", { read: () => text }],
    ["codec", { port: () => port }],
    ["out", { printLine: (line) => lines.push(line) }],
  ]);
  const [, ok] = (await $run(host)).value();
  if (!ok) throw new Error("the program failed on " + JSON.stringify(text));
}
console.log(JSON.stringify(lines));
