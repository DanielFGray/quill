/**
 * The transform, and the rendering of its result.
 *
 * Both halves are pure functions of the decoded run. The host decides where the
 * lines go; nothing here knows that. That split is what lets one program serve
 * a browser and a server.
 */
import type { Run, Sample } from "./domain.ts"

export interface Leaf {
  readonly path: string
  readonly at: string
  readonly value: number
  readonly depth: number
}

export interface WindowSummary {
  readonly name: string
  readonly range: string
  readonly leafCount: number
  readonly groupCount: number
  readonly maxDepth: number
  readonly min: number
  readonly max: number
  readonly mean: number
  readonly leaves: ReadonlyArray<Leaf>
}

export interface RunSummary {
  readonly id: string
  readonly windows: ReadonlyArray<WindowSummary>
  readonly totalLeaves: number
  readonly totalPoints: number
  readonly deepest: number
}

/** Walks the recursive `Sample` tree, emitting one entry per leaf. */
export const leavesOf = (
  samples: ReadonlyArray<Sample>,
  prefix: string
): ReadonlyArray<Leaf> => {
  const out: Array<Leaf> = []
  const walk = (node: Sample, path: string, depth: number): void => {
    if (node._tag === "Leaf") {
      out.push({ path, at: node.at, value: node.value, depth })
      return
    }
    node.members.forEach((member, i) => walk(member, `${path}.members[${i}]`, depth + 1))
  }
  samples.forEach((sample, i) => walk(sample, `${prefix}[${i}]`, 0))
  return out
}

export const summarise = (run: Run): RunSummary => {
  const windows = run.windows.map((w): WindowSummary => {
    const leaves = leavesOf(w.samples, `${w.name}.samples`)
    const values = leaves.map((l) => l.value)
    const total = values.reduce((a, b) => a + b, 0)
    return {
      name: w.name,
      range: `[${w.bounds.lo}, ${w.bounds.hi}]`,
      leafCount: leaves.length,
      groupCount: w.samples.length,
      maxDepth: leaves.reduce((d, l) => Math.max(d, l.depth), 0),
      min: values.length === 0 ? NaN : Math.min(...values),
      max: values.length === 0 ? NaN : Math.max(...values),
      mean: values.length === 0 ? NaN : round(total / values.length),
      leaves
    }
  })
  const allLeaves = windows.reduce((n, w) => n + w.leafCount, 0)
  return {
    id: run.id,
    windows,
    totalLeaves: allLeaves,
    totalPoints: windows.reduce((n, w) => n + w.leafCount * (w.maxDepth + 1), 0),
    deepest: windows.reduce((d, w) => Math.max(d, w.maxDepth), 0)
  }
}

const round = (n: number): number => Math.round(n * 1000) / 1000
const fixed = (n: number): string => (Number.isNaN(n) ? "-" : n.toFixed(3))

/** The host-neutral rendering: lines of text, in order. */
export const renderRun = (summary: RunSummary): ReadonlyArray<string> => {
  const lines: Array<string> = []
  lines.push(`run ${summary.id}`)
  for (const w of summary.windows) {
    lines.push(
      `  window ${w.name}  range ${w.range}  leaves ${w.leafCount}  groups ${w.groupCount}  depth ${w.maxDepth}`
    )
    lines.push(`    min ${fixed(w.min)}  max ${fixed(w.max)}  mean ${fixed(w.mean)}`)
    for (const leaf of w.leaves) {
      lines.push(`    ${"  ".repeat(leaf.depth)}${leaf.at}  ${fixed(leaf.value)}  ${leaf.path}`)
    }
  }
  lines.push(
    `  total: ${summary.totalLeaves} leaves, ${summary.totalPoints} points, deepest nesting ${summary.deepest}`
  )
  return lines
}