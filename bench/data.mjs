// Builds and matches N constructor values in the old emitted shape ({ tag, fields, Tag() },
// one outer object, one nested fields object and one closure per value) and in the flat
// shape design.md#flat-data describes ({ _tag, ...fields }; an all-nullary type is a string, design.md#string-literal-unions).
// Run: node --expose-gc bench/data.mjs
import { performance } from "node:perf_hooks"

const n = 1_000_000

const oldTagged = (tag, fields = {}) => ({ tag, fields, Tag() { return tag } })
const buildOld = (i) => {
  switch (i % 3) {
    case 0: return oldTagged("Circle", { radius: i })
    case 1: return oldTagged("Square", { side: i })
    default: return oldTagged("Rect", { width: i, height: 2 })
  }
}
const matchOld = (shape) => {
  if (shape.tag === "Circle") return shape.fields.radius
  if (shape.tag === "Square") return shape.fields.side
  return shape.fields.width * shape.fields.height
}

const buildNew = (i) => {
  switch (i % 3) {
    case 0: return { _tag: "Circle", radius: i }
    case 1: return { _tag: "Square", side: i }
    default: return { _tag: "Rect", width: i, height: 2 }
  }
}
const matchNew = (shape) => {
  switch (shape._tag) {
    case "Circle": return shape.radius
    case "Square": return shape.side
    default: return shape.width * shape.height
  }
}

const colorsOld = ["Red", "Green", "Blue"].map((tag) => () => oldTagged(tag))
const buildOldColor = (i) => colorsOld[i % 3]()
const matchOldColor = (c) => (c.tag === "Red" ? 1 : c.tag === "Green" ? 2 : 3)
const colors = ["Red", "Green", "Blue"]
const buildNewColor = (i) => colors[i % 3]
const matchNewColor = (c) => { switch (c) { case "Red": return 1; case "Green": return 2; default: return 3 } }

function sample(build, match) {
  globalThis.gc()
  const before = process.memoryUsage().heapUsed
  const start = performance.now()
  const values = new Array(n)
  for (let i = 0; i < n; i++) values[i] = build(i)
  const built = performance.now()
  globalThis.gc()
  const retained = process.memoryUsage().heapUsed - before
  let sum = 0
  for (let i = 0; i < n; i++) sum += match(values[i])
  const end = performance.now()
  return { buildMs: built - start, matchMs: end - built, bytesPerValue: retained / n, sum }
}

const median = (values) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)]

function measure(name, build, match) {
  for (let i = 0; i < 2; i++) sample(build, match)
  const samples = Array.from({ length: 9 }, () => sample(build, match))
  return {
    name,
    buildMs: Number(median(samples.map((s) => s.buildMs)).toFixed(1)),
    matchMs: Number(median(samples.map((s) => s.matchMs)).toFixed(1)),
    bytesPerValue: Number(median(samples.map((s) => s.bytesPerValue)).toFixed(1)),
    checksum: samples[0].sum,
  }
}

const rows = [
  measure("mixed fields, old shape", buildOld, matchOld),
  measure("mixed fields, flat", buildNew, matchNew),
  measure("all nullary, old shape", buildOldColor, matchOldColor),
  measure("all nullary, string union", buildNewColor, matchNewColor),
]
console.log(JSON.stringify({ node: process.version, n, rows }, null, 2))
