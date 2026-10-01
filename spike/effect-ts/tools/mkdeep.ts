/**
 * Builds a document nested `depth` deep, so the recursion can be shown to have no
 * limit rather than asserted not to have one.
 *
 *   bun tools/mkdeep.ts 25 > data/deep.json
 *   bun src/main-server.ts data/deep.json
 */
const depth = Number(process.argv[2] ?? 25)

const leaf = (i: number) => ({
  kind: "leaf",
  at: `2026-09-30T10:${String(i % 60).padStart(2, "0")}:00Z`,
  value: 20 + (i % 40) / 10
})

const nest = (n: number): unknown =>
  n === 0 ? leaf(0) : { kind: "group", label: `level-${n}`, members: [leaf(n), nest(n - 1)] }

console.log(
  JSON.stringify(
    { run: `depth-${depth}`, windows: [{ name: "deep", range: [0, 100], samples: [nest(depth)] }] },
    null,
    1
  )
)