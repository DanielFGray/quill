import { performance } from "node:perf_hooks"

const iterations = 3_000_000
const base = { a: 1, b: 2, c: 3, x: 0 }
const closed = (record, value) => ({ a: record.a, b: record.b, c: record.c, x: value })
const spread = (record, value) => ({ ...record, x: value })

function sample(update) {
  let current = base
  const start = performance.now()
  for (let i = 0; i < iterations; i++) current = update(current, i)
  return { milliseconds: performance.now() - start, checksum: current.a + current.b + current.c + current.x }
}

function median(values) {
  values.sort((a, b) => a - b)
  return values[Math.floor(values.length / 2)]
}

for (let i = 0; i < 4; i++) {
  sample(closed)
  sample(spread)
}
const closedSamples = []
const spreadSamples = []
let checksum = 0
for (let i = 0; i < 9; i++) {
  const first = sample(closed)
  const second = sample(spread)
  closedSamples.push(first.milliseconds)
  spreadSamples.push(second.milliseconds)
  checksum += first.checksum + second.checksum
}
const closedMs = median(closedSamples)
const spreadMs = median(spreadSamples)
console.log(JSON.stringify({
  node: process.version,
  iterations,
  samples: closedSamples.length,
  closedLiteralMs: Number(closedMs.toFixed(2)),
  javascriptSpreadMs: Number(spreadMs.toFixed(2)),
  closedLiteralSpeedup: Number((spreadMs / closedMs).toFixed(2)),
  checksum,
}))
