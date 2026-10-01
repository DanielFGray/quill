# Exhaustiveness over a shape

Question from the brief: TypeScript already enforces exhaustiveness for **tagged**
unions with library help (`Match.exhaustive`). What is not free is exhaustiveness
over a **shape** — and a portal graph is a graph traversal, not a fixed set of
constructors. Where in this engine is exhaustiveness over a shape actually needed?

## Method

- Listed every `Match.exhaustive` in application `src/` (tagged exhaustiveness).
- Read the portal graph and its traversals (`world.ts`, `renderer.ts`, `tiling.ts`).
- Searched for shape-style "must cover every node / every field / every cell"
  patterns; confirmed search patterns against known hits.

Commands:

```text
rg -n 'Match\.exhaustive' ~/build/gametests/noneuclid/src --type ts -g '!*.test.ts'
# → 34 hits (tagged unions)

rg -n 'satisfies never|assertNever|exhaustive.*cell|all cells|every portal' \
  ~/build/gametests/noneuclid/src --type ts -g '!*.test.ts'
# → one comment hit in sim/nav/gate.ts about "every portal mouth" as a nav-graph
#   construction description — not a type exhaustiveness check

rg -n 'for \(.*of.*cells|visit|traverse|BFS|reachable' \
  ~/build/gametests/noneuclid/src --type ts -g '!*.test.ts'
# → positive hits (iteration / BFS), used as control that the search matches code
```

## What the program does use: tagged exhaustiveness

Thirty-four `Match.exhaustive` sites in non-test `src/`. Examples read in full:

| Site | Union | Kind |
|------|-------|------|
| `main.ts:106` | `UpdateDecision` (`Apply` / `Ignore` / `Hold`) | tagged |
| `server-updates.ts:43,51,63` | `ServerUpdate` / same | tagged |
| `space.ts:417–421` | `SpaceSpec` via `discriminatorsExhaustive('kind')` | tagged |
| `renderer.ts:162–169` | `Surface` (`Glass`) | tagged |
| `save.ts:30–37` | `SaveError` tags | tagged |
| many `devtool/editor/*` | editor ADTs / events | tagged |

These are exactly the case the prior spike said TypeScript + Effect Match already
covers. Making exhaustiveness a language feature is not measured as a win *here*
for tags; this document does not reopen that.

## Portal graph: traversal, not exhaustiveness

The portal graph is an open-ended linked structure (`world.ts` `Portal.link: Link |
null`, cells hold `Portal[]`). Rendering:

```350:397:~/build/gametests/noneuclid/src/engine/renderer.ts
  private renderLevel(
    cell: RenderCell,
    …
    level: number,
    portalDepth: number,
    …
  ): void {
    …
    if (level < portalDepth) {
      for (const [opening, sight, inner] of this.visibleOpenings(…)) {
        …
        if (level + 1 < portalDepth) {
          this.renderLevel(sight.cell, child, proj, inner, level + 1, portalDepth, …)
        } else {
          this.drawCellView(sight.cell, child, proj, inner)
        }
        …
      }
    }
```

Termination condition: **depth budget** (`portalDepth`), not "every cell / every
portal constructor covered". The same cell can appear on multiple paths. There is
no type that becomes `never` when a portal kind is forgotten, because portal
identity is runtime data.

Collision / residency walks (`world.ts` `TriBalls.walk`, `StreamedCell` tile
selection, `tiling.ts` BFS registry) are likewise algorithmic: visit until radius /
tree null / queue empty. Completeness is tested by geometry and budgets, not by
exhaustiveness checking.

## Closest lookalikes (still not shape exhaustiveness)

1. **`Space` interface** (`space.ts:65–148`) — a large closed *record of methods*.
   Callers do not match on shape; they call methods. Adding a method is an
   interface edit, not an exhaustiveness proof. The *construction* of `Space` from
   `SpaceSpec` is tagged exhaustiveness (two kinds), already covered above.

2. **`TileStep = 0 | 1 | 2 | 3`** (`tiling.ts:66`) — a finite numeric union.
   Used via tables (`MOVES: readonly TileStep[] = [0,1,2,3]`) and branching on
   computed moves, not via `Match.exhaustive` on a shape. If Quill forced named
   ADT constructors, *tagged* exhaustiveness could apply; that is still tag
   exhaustiveness, not graph-shape exhaustiveness.

3. **Nav comment** `sim/nav/gate.ts:56` — prose that the nav graph includes every
   portal mouth. Implementation builds a graph from the level's portals; it does
   not ask the typechecker to prove coverage of an abstract shape.

## Answer

**Nowhere in this program is exhaustiveness over a shape needed.**

The load-bearing non-Euclidean structure (portal graph + tiling walks) is dynamic
traversal with budgets. The exhaustiveness the codebase actually pays for is
tagged-union exhaustiveness (34 sites), which TypeScript + Effect Match already
supplies.

File/line anchors for the negative claim:

- Portal recursion stops on depth, not coverage: `src/engine/renderer.ts:350–397`.
- Graph edges are nullable runtime links: `src/engine/world.ts:124–183` (`link:
  Link | null`, `linkTo`).
- Search for shape-exhaustiveness sentinels (`assertNever` / `satisfies never` as
  coverage of cells) returned no type-level uses; the same `rg` corpus still finds
  the 34 `Match.exhaustive` hits (positive control).

## Consequence for Quill

If this engine is representative, a language feature for "exhaustiveness over a
shape" (proving a traversal or a structural fold covered an open graph / an
open record) is **not demanded by the measured program**. Tag exhaustiveness is
demanded constantly; graph completeness is tested at runtime.

Weak / unverified: other Effect programs might need shape exhaustiveness even if
this one does not. This slice only claims **this** codebase.
