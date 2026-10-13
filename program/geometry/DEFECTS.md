# Grammar defects found by porting the non-Euclidean geometry core

Program: `~/build/gametests/noneuclid` (read-only).
Port target surface: Klein / Lorentz math, `{4,5}` address enumeration, address-pure seed.
Excluded on purpose: MeshBuilder, WebGL, typed-array GPU paths (see D9).

A defect is a place where the source expresses something Quill cannot. For each:
the source construct, the closest expressible thing, and the cost. Placeholders in
`*.quill` keep the files parsing; they are not the algorithms.

## D1 — No transcendental or abs builtins

- **Source:** `Math.cosh`, `Math.sinh`, `Math.tanh`, `Math.acosh`, `Math.cos`,
  `Math.sin`, `Math.tan`, `Math.sqrt`, `Math.abs`, `Math.max`, `Math.round`,
  `Math.PI` in `lorentz.ts` / `tiling.ts` (`boost`, `fromKlein`, `hdist`,
  `tilingGeometry`, `coxeterMirrors`, `insideTile`, …).
- **Closest:** `+ - * /` and comparisons in P51; numeric constants pasted by hand
  (`tiling45` in `tiling.quill`).
- **Cost:** Hyperbolic translation, Klein lift, distance, and mirror frames cannot
  be written. `boost` / `frameOf` / `directStep` are identity placeholders
  (`lorentz.quill`, `tiling.quill`). A `{p,q}` other than `{4,5}` cannot be derived.

## D2 — No indexed buffers; `Float64Array` is the host shape

- **Source:** `type M4 = Float64Array`, `type V4 = Float64Array`, `m[i]`,
  `o.subarray(c*4, c*4+4)`, in-place column writes in `renormalize*`.
- **Closest:** Single-constructor ADTs with named float fields (`V4`, `M4` in
  `lorentz.quill`). Pure `mul` / `apply` expanded field-by-field.
- **Cost:** No views, no in-place Gram-Schmidt, no shared column aliases.
  `renormalizeLorentz` is unwritable as shaped in source (`lorentz.quill`).

## D3 — No mutation, no `while` / `for`

- **Source:** Mutable `Float64Array` updates; `while (!insideTile(...))` walks;
  `buildRegistry` mutates `Map` and an array queue.
- **Closest:** `let rec` + `match` over `List` / `Assoc`.
- **Cost:** Algorithms must be rewritten as structural recursion. The registry
  skeleton in `tiling.quill` returns only the origin tile; a faithful BFS still
  needs D5, D6, D7.

## D4 — No modules or imports

- **Source:** `import { … } from './lorentz'` across `space/*.ts`.
- **Closest:** Restate types and helpers in every `.quill` file.
- **Cost:** `List`, `V4`, `M4`, `TileAddress` duplicated in `lorentz.quill`,
  `tiling.quill`, `seed.quill`. Drift risk; no shared package surface.

## D5 — No `bigint` (exact Coxeter arithmetic)

- **Source:** `Exact = [bigint,bigint,bigint,bigint]`, `RootAction`,
  `exactNormalForm`, `signExact` in `tiling.ts` — canonical shortlex addresses.
- **Closest:** Nothing. `int` is not a substitute for unbounded exact coefficients.
- **Cost:** `addressFromCoxeterWord` cannot reduce; `childAddress` keys are wrong.
  Address-space enumeration and `addressOfPoint` stop here (`tiling.quill`).

## D6 — No bitwise ops, no `Math.imul`, no string character indexing

- **Source:** FNV-1a `seedOf` (`hash ^= charCodeAt; hash = imul(hash, …) >>> 0`);
  `mulberry32` in `hyperbolic.ts` (`|`, `^`, `>>>`, `imul`).
- **Closest:** A constant `seedOf` / constant RNG (`tiling.quill`, `seed.quill`).
- **Cost:** Tile content is no longer a pure function of the address in the source
  sense. This is the highest-cost gap for the *content* half of the port: the
  whole point of `seedOf(address)` is lost.

## D7 — No string formatting of numbers

- **Source:** `` `${Math.round(p[0]*1e5)},${Math.round(p[2]*1e5)}` `` (`tileCenterKey`).
- **Closest:** Empty placeholder string.
- **Cost:** Registry dedupe by centre key cannot be expressed; neighbour lookup
  cannot share the source's `byCenter` map.

## D8 — No `Map` / hash table

- **Source:** `ReadonlyMap<string, TileAddress>` on `TileRegistry`.
- **Closest:** `Assoc` association list (`tiling.quill`).
- **Cost:** Linear lookup; acceptable as a value representation, but still blocked
  in practice by D5–D7 for a working registry.

## D9 — Renderer / GPU / typed arrays (excluded)

- **Source:** `MeshBuilder`, `Float32Array` / `Float64Array` buffers, WebGL2 draws
  in `hyperbolic.ts` and `engine/geometry`.
- **Closest:** Do not port. The language has `bytes` but no float buffer reinterpret
  rule and no mutation.
- **Cost:** This slice produces no runnable mesh. Stated so a later host-binding
  slice owns it deliberately.

## D10 — Local `let` (resolved by ts-423958)

- **Source:** Locals inside `mul`, `renormalize*`, `mulberry32`'s closed mutable `a`.
- **Quill:** `let a = e, b = f a in body` adds sequential local values; `if c then x else y`
  provides expression branching. `mkFreshName` in `program/compiler/types/types.quill`
  exercises both.
- **Cost:** Local calculations can be named without expanding them or adding top-level
  helpers. Stateful PRNG still needs state threaded explicitly and remains blocked by D6.

## D11 — No modulo operator (resolved by ts-0150ba: `rem(a, b)` is a core function)

- **Source:** `tileSeed(address) % rule.oneIn === 0` (`WORLD_LANDMARK_RULE`).
- **Closest:** `worldwideLandmark` always `false` (`seed.quill`).
- **Cost:** Worldwide landmark density rule cannot fire.

## D12 — No type aliases / anonymous record values

- **Source:** `interface TileAddress { … }`, tuple returns (`toKlein`),
  `TileArmillary | null`.
- **Closest:** `type T = | T { … }` single-constructor ADTs; `V3` instead of
  `[number,number,number]`; `Armillary` ADT instead of `null`.
- **Cost:** Extra tags at every construction site; record *types* in annotations
  without constructors are not inhabitible (`o = { x: 1.0 }` does not parse).

## D13 — No numeric literal union types

- **Source:** `TileStep = 0 | 1 | 2 | 3`, `CoxeterGenerator = 0 | 1 | 2`,
  `boost(axis: 0|1|2, …)`.
- **Closest:** Named ADT constructors (`S0`…`S3`, `G0`…`G2`, `AxisX`…).
- **Cost:** Expressible, but not source-compatible; every call site matches or
  constructs tags instead of integers.

## D14 — No exceptions / `try`

- **Source:** `firstExitMove` throws; `trackTileFrameFromPoint` catches float dust.
- **Closest:** `Maybe` / explicit error ADT (not written; blocked earlier by D1/D5).
- **Cost:** Soft-fail edge case becomes a total function design, not a transliteration.

## D15 — Variadic `chain(...ms)` and optional array elements

- **Source:** `chain(...ms: M4[])`, `neighboursOf` → `(TileAddress | undefined)[]`.
- **Closest:** `List[M4]` fold; `MaybeAddress` list.
- **Cost:** Call sites allocate lists; optionality is an ADT, not a hole in an array.

## D16 — `true` / `false` are not expression atoms (resolved by ts-b753c2)

- **Source:** `return false`, `matches ? true : false`, any bool literal in value position.
- **Closest:** Comparisons (`0 == 0`, `0 == 1`, or the comparison the bool already is).
  Patterns may name `true`/`false` (P48); P44 Atom does not include them.
- **Cost:** A function that means "always false" cannot write `false`; it writes a
  comparison. Discovered while porting `worldwideLandmark` / `hasArmillary`
  (`seed.quill`).

---

## Which construct cost the most

**D6 (seed bitwise / char codes)** for the content half: without `seedOf`, the
program's thesis — tile content is a pure function of address — has no Quill
expression. **D5 (bigint Coxeter)** for the address half: without exact reduction,
enumeration cannot name tiles the way the engine does. **D1 (transcendentals)**
blocks every metric that makes the space hyperbolic rather than a formal algebra
of 4×4 records.

## What was ported

| Area | Status |
|------|--------|
| `V4` / `M4` ADTs, `identity`, `minkowski`, `apply`, `mul`, `lorentzInverse`, `transpose`, `toKlein`, `cross4`, `translate` | Written, parse-clean |
| `boost`, `boostTo`, `fromKlein`, `hdist`, `rotY`/`rotX`, `renormalizeLorentz` | Signatures + GAP placeholders |
| `TileAddress`, `TileStep`, `CoxeterGenerator`, `TilingGeometry`, `moveCoxeterWord`, `compareWords`, `keyOf`, `{4,5}` constants | Written |
| `childAddress` / `addressFromCoxeterWord` / `buildRegistry` / `frameOf` / `seedOf` | Blocked (D5, D6, D8); stubs |
| `tileSeed`, `describeTile` shape, landmark ADTs | Shape written; RNG blocked |
| Mesh / WebGL / buffers | Excluded (D9) |
