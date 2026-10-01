# Geometry core, and Quill signatures

Program: `~/build/gametests/noneuclid`. Read-only. Signatures only — no Quill
implementation.

## What "the geometry core" is

The non-Euclidean product surface is not one file. It is:

1. **Portal graph + cells** — `src/engine/world.ts` (854 lines). Header states it:
   "The non-Euclidean topology lives here." `Cell` / `StreamedCell`, `Portal`,
   `Opening`, `Link`, `Mirror`, `Panel`, collision query entry points.
2. **Projective portal maps** — `src/engine/space/portal.ts` (100 lines).
   `projectiveLink`, `transferFrame`, `reflectionAcross`.
3. **Per-cell metric** — `src/engine/space/space.ts` (435 lines). `Space` interface,
   flat + hyperbolic implementations, `spaceFrom`.
4. **Linear algebra** — `src/engine/space/lorentz.ts` (372 lines). `M4` / `V4` as
   `Float64Array`, mul/chain/boost/inverses.
5. **Hyperbolic tiling inside a streamed cell** — `src/engine/space/tiling.ts`
   (663 lines). `TileAddress`, Coxeter words, BFS registry, neighbour steps.
6. **Barrel** — `src/engine/space/index.ts` (42 lines).

Line counts from `wc -l` on those paths (2026-10-01 read):

| Path | Lines |
|------|------:|
| `world.ts` | 854 |
| `space/portal.ts` | 100 |
| `space/space.ts` | 435 |
| `space/lorentz.ts` | 372 |
| `space/tiling.ts` | 663 |
| `space/index.ts` | 42 |
| **sum (portal graph + space)** | **2466** |

Consumers (not counted in the core sum, but they exercise the recursion):

| Path | Lines | Role |
|------|------:|------|
| `renderer.ts` | 1003 | Depth-limited portal stencil recursion |
| `geometry.ts` | 1044 | Mesh / chunk builders |
| `collide.ts` | 454 | Collision using `Space` |
| `math.ts` | 461 | float32 `Mat4` / `Vec3` for GPU |
| `entity.ts` | 262 | Portal-straddle presents |

## Data shapes

### Portal graph (runtime, mutable)

From `world.ts` (read):

- `Cell`: `portals: Portal[]`, `openings: Opening[]`, `panels: Panel[]`, `space: Space`,
  chunk/collision soup. Class with mutable fields.
- `Portal`: owns an `Opening`; `link: Link | null`. `linkTo(dest)` writes both the
  projective map and the render `Sight`.
- `Link`: `{ dest: Portal, projective: M4, sight: Sight, tint, label }`.
- `Sight`: `{ cell, transform: M4, exit: M4 }` — what the renderer recurses into.
- `Opening`: rectangle + covector + optional `Surface` (tagged union, currently
  only `Glass`).

The graph is an arbitrary directed link structure over portals. Cells do not share
a global frame (`world.ts` lines 3–5). Unlinked portals are holes; bidirectional
travel is two one-way `linkTo` calls (meadow arch comment, lines 7–11).

### Space (interface = closed record of operations)

`Space` (`space.ts:65–148`) is one shape for every cell metric: `dot`,
`pointFromChart`, `translate`, `distance`, `frameAt`, `projective` helpers,
`inverseFrame`, fog/collision radii, etc. Two implementations (`flat`,
`hyperbolic(R)`). Construction is tagged:

```416:422:~/build/gametests/noneuclid/src/engine/space/space.ts
export function spaceFrom(spec: SpaceSpec): Space {
  return Match.value(spec).pipe(
    Match.discriminatorsExhaustive('kind')({
      flat: () => flat,
      hyperbolic: (s) => hyperbolic(s.R),
    }),
  )
}
```

`SpaceSpec` is a two-constructor tagged union on `kind` (`flat` | `hyperbolic`).

### Matrices / points

- `M4` / `V4` = `Float64Array` (`lorentz.ts`).
- GPU path uses float32 `Mat4` (`math.ts`) via `m4FromM4` / `m4ToM4`.

### Tiling addresses

```77:81:~/build/gametests/noneuclid/src/engine/space/tiling.ts
export interface TileAddress {
  readonly steps: ReadonlyArray<CoxeterGenerator>
  readonly key: string
}
```

`CoxeterGenerator = 0 | 1 | 2`. `TileStep = 0 | 1 | 2 | 3`. Addresses are variable-length
words — a list.

## Recursion structure

Four different recursions, none of which is "match every constructor of the graph":

1. **Portal render recursion** — `renderer.ts` `renderLevel` (~350–397). Follows
   `Opening.sight` into `sight.cell` with stencil depth `level`, stops when
   `level + 1 >= portalDepth`. Same cell may be visited many times
   (`gl.ts` comment on portal recursion). Depth budget, not graph coverage.
2. **Tile address walk** — `tiling.ts` `addressOfPoint` / `trackTileFrameFromPoint`:
   while outside the fundamental domain, take an exit move and rebase. Loop on
   geometry, not on an ADT.
3. **Tile registry BFS** — `buildRegistry` (comment at `tiling.ts:592`: BFS order,
   each tile once within radius). Algorithmic completeness inside a radius, not
   type exhaustiveness.
4. **TriBalls tree** — `world.ts` `TriBalls` (~581–659): binary spatial tree over
   triangles; `walk` recurses left/right. Ordinary tree recursion.

The portal **data** structure is not recursive in the ADT sense: it is a heap of
objects with nullable forward links.

## Is a generic container required?

Yes, for any faithful typing of this core:

- `TileAddress.steps` is a variable-length sequence → needs `List[a]` (or equivalent).
- `Cell.portals` / `openings` / triangle soups are sequences → same.
- `Schedule`-style / ECS code elsewhere also needs lists; the geometry core alone
  already forces parametric lists.

Quill now has `type List[a] = | Nil | Cons { head: a, tail: List[a] }` (grammar /
parser tests). Without that, `TileAddress` has no expressible type.

## Quill signatures (not implementations)

Assumptions from `doc/grammar.md`: ADTs with named fields, records, `List[a]`,
`float` / `int` / `string` / `bytes`, `Effect[…]`, `foreign` capability records.
No classes, no mutation, no tuples, no `Float64Array`, no null.

### Fits the current grammar

```quill
-- Cell geometry params (level JSON discriminant).
type SpaceSpec =
  | Flat {}
  | Hyperbolic { r: float }

type Chart = { x: float, y: float, z: float }

-- Opaque 4-vector / 4x4 as lists of float (see "does not fit" for the real host type).
type V4 = List[float]
type M4 = List[float]

type CoxeterGenerator =
  | G0 {}
  | G1 {}
  | G2 {}

type TileAddress = { steps: List[CoxeterGenerator], key: string }

type TileStep =
  | S0 {}
  | S1 {}
  | S2 {}
  | S3 {}

-- Space as a record of functions (the TS interface, made explicit).
type Space = {
  kind: SpaceKind,
  r: float,
  dot: V4 -> V4 -> float,
  pointFromChart: Chart -> V4,
  chartFromPoint: V4 -> Chart,
  translate: float -> float -> float -> M4,
  distance: V4 -> V4 -> float,
  height: V4 -> float,
  renormalizeFrame: M4 -> M4,
  frameAt: Chart -> float -> M4,
  positionAt: V4 -> Chart,
  interpolateFrame: M4 -> M4 -> float -> M4,
  transportTo: M4 -> V4 -> M4,
  chartDerivative: V4 -> V4 -> Chart,
  pointFromProjective: V4 -> V4,
  tangentFromChart: V4 -> Chart -> V4,
  chartRadialGeodesic: float -> float,
  planeCovector: M4 -> V4,
  planeThrough: V4 -> V4 -> V4 -> V4,
  planeSide: V4 -> V4 -> float,
  tangentFromCovector: V4 -> V4 -> V4,
  inverseFrame: M4 -> M4,
  chartEmbed: unit -> M4,
  chartInv: unit -> M4,
  fogMode: int,
  collisionTriRadius: float,
  chunkRadius: float,
  frameFromPoint: V4 -> M4,
}

type SpaceKind = | KindFlat {} | KindHyperbolic {}

spaceFrom : SpaceSpec -> Space

projectiveLink : M4 -> Space -> M4 -> Space -> M4
transferFrame : Space -> M4 -> M4 -> M4
reflectionAcross : Space -> M4 -> M4
reversesOrientation : M4 -> bool

childAddress : TileAddress -> TileStep -> TileAddress
addressOfPoint : V4 -> TilingGeometry -> TileAddress
frameOf : TileAddress -> TilingGeometry -> M4
neighboursOf : TileAddress -> TileRegistry -> List[TileAddress]
```

Portal **links** as immutable data (replacing `link: Link | null` mutation):

```quill
type Sight = { cell: CellId, transform: M4, exit: M4 }

type Link = {
  dest: PortalId,
  projective: M4,
  sight: Sight,
  tint: { r: float, g: float, b: float },
  label: string,
}

type Portal = {
  id: PortalId,
  cell: CellId,
  frame: M4,
  width: float,
  height: float,
  link: (Link | NoLink {}),
}

type Cell = {
  id: CellId,
  name: string,
  space: Space,
  portals: List[PortalId],
}
```

`(Link | NoLink {})` stands for a small ADT; Quill unions are named cases (S13), so
prefer:

```quill
type PortalLink = | Linked { link: Link } | Unlinked {}
```

### Does not fit the current grammar (stated plainly)

1. **`Float64Array` / typed arrays / in-place matrix ops.** Grammar reserved types
   are `int | string | bool | float | unit | bytes | Effect | never`. There is no
   fixed-length float buffer, no `bytes` reinterpretation rule for matrices, and
   no mutation. Porting `mul` / `chain` as pure `List[float]` is expressible but
   is not the program's shape; the program is written against mutable `Float64Array`.
   A faithful host binding needs either a new builtin or a `foreign` opaque handle
   type the grammar does not yet describe beyond function records.

2. **Classes and mutable object graphs.** `Portal.linkTo` mutates `this.link`.
   Quill has no mutation and no classes. An immutable `Map[PortalId, Portal]` rebuild
   (or a free-monad command log) is a different program. The signatures above replace
   mutation with values; that is a redesign, not a transliteration.

3. **`null` and optional class fields.** Replaced by ADT cases; fine, but every
   call site that writes `portal.link` changes.

4. **Numeric literal unions (`0 | 1 | 2 | 3`).** Quill ADTs use named constructors.
   `TileStep` / `CoxeterGenerator` must become tagged constructors (as sketched),
   not integers. That is expressible; it is not source-compatible.

5. **Variance / `out E` on containers.** Geometry itself does not need Effect rows.
   Unrelated but nearby: `Schedule<out E, out R>` in ECS uses TS variance
   annotations Quill explicitly omits ("No variance annotation on a parameter").

6. **Higher-kinded "Space as type class".** Not required — the program already uses
   a record of functions (`Space` interface). That maps cleanly to a Quill record.
   No HKT needed for the geometry core.

## Finding for the language

The portal graph's **interesting** types (SpaceSpec, Space-as-record, projective
maps, TileAddress via `List`) fit once lists and records exist. What does not fit
is the **host representation** the engine actually runs on: mutable typed arrays
and a mutable linked object graph. That is a finding about Quill's surface relative
to a real engine, not about whether hyperbolic geometry is inexpressible.
