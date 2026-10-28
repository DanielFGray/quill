// Compiles each program in bench/union/ with the checker and emitter, then builds and
// matches N values through the emitted `make` and `score`: a value union (dispatch by
// typeof and _tag, design.md#value-unions) beside the equivalent ADT (every case a tagged
// object). Bytes are the emitted source of `score` and of the whole module; bytes per
// value are retained heap after a forced collection, divided by N, and include the
// 8-byte array slot.
// Run: node --expose-gc bench/union.mjs
import { spawnSync } from "node:child_process"
import { mkdtempSync, readFileSync, rmSync } from "node:fs"
import { tmpdir } from "node:os"
import { join } from "node:path"
import { performance } from "node:perf_hooks"
import { fileURLToPath, pathToFileURL } from "node:url"

const root = fileURLToPath(new URL("../", import.meta.url))
const runtime = fileURLToPath(new URL("../runtime/js/index.js", import.meta.url))
const n = 1_000_000
const out = mkdtempSync(join(tmpdir(), "quill-union-bench-"))
process.on("exit", () => rmSync(out, { recursive: true, force: true }))

async function load(name) {
  const dir = join(out, name)
  const built = spawnSync("go", ["run", "./cmd/quill", "build", "-runtime", runtime, "-o", dir, `bench/union/${name}.quill`], { cwd: root, encoding: "utf8" })
  if (built.status !== 0) throw new Error(built.stderr)
  const file = join(dir, `${name}.js`)
  const source = readFileSync(file, "utf8")
  const score = /export const score = [\s\S]*?\n};\n/.exec(source)
  if (!score) throw new Error(`${name}: no score function in the emitted module`)
  const body = source.split("\n").filter((line) => !line.startsWith("import ") && !line.startsWith("//")).join("\n")
  return { module: await import(pathToFileURL(file)), scoreBytes: score[0].length, moduleBytes: body.length }
}

function sample(program, cases, args) {
  globalThis.gc()
  const before = process.memoryUsage().heapUsed
  const start = performance.now()
  const values = new Array(n)
  for (let i = 0; i < n; i++) values[i] = program.module.make(...args(i, i % cases))
  const built = performance.now()
  globalThis.gc()
  const retained = process.memoryUsage().heapUsed - before
  // The match timer starts after the collection above, so it times only the scoring loop.
  const matchStart = performance.now()
  let sum = 0
  for (let i = 0; i < n; i++) sum += program.module.score(values[i])
  const end = performance.now()
  return { buildMs: built - start, matchMs: end - matchStart, bytesPerValue: retained / n, sum }
}

const median = (values) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)]

async function measure(label, name, cases, args) {
  const program = await load(name)
  for (let i = 0; i < 2; i++) sample(program, cases, args)
  const samples = Array.from({ length: 9 }, () => sample(program, cases, args))
  return {
    label,
    scoreBytes: program.scoreBytes,
    moduleBytes: program.moduleBytes,
    buildMs: Number(median(samples.map((s) => s.buildMs)).toFixed(1)),
    matchMs: Number(median(samples.map((s) => s.matchMs)).toFixed(1)),
    matchMsRange: [Math.min(...samples.map((s) => s.matchMs)), Math.max(...samples.map((s) => s.matchMs))].map((ms) => Number(ms.toFixed(1))),
    bytesPerValue: Number(median(samples.map((s) => s.bytesPerValue)).toFixed(1)),
    checksum: samples[0].sum,
  }
}

const caseAndNumber = (i, k) => [k, i]
const rows = [
  await measure("string and tagged cases: union", "mixed-union", 3, (_, k) => [k]),
  await measure("string and tagged cases: ADT", "adt-mixed", 3, (_, k) => [k]),
  await measure("int and string cases: union", "primitive-union", 2, caseAndNumber),
  await measure("int and string cases: ADT", "adt-primitive", 2, caseAndNumber),
]
console.log(JSON.stringify({ node: process.version, n, rows }, null, 2))
