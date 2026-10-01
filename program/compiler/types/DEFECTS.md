# Port defects — self-hosting step two (algorithms)

The data model and algorithms now live under `program/compiler/types/`. Ref
unblocked node identity and the undo trail. What follows is what remains
unwritable or deliberately approximated, with costs.

## Addressed since step one

1. **Node identity.** Go `nodeKey` (slice address) is `Ref.eq` on `parts` /
   `args` Refs. Cycles and sharing terminate in Equal and Print.
2. **Mutable trail.** Go `trail []func()` is `Ref[List[Undo]]` with an Undo ADT
   (`UndoClearBound`, …). Failure rewinds by applying undos then truncating.
3. **Execution path.** `spike/typegen`'s check → emit → node path runs
   `run_cases.quill`. The old “no harness” defect is obsolete for this slice.

## Remaining defects

### D1 — No lexicographic string ordering

- **Go:** `slices.Sort` / `strings.Compare` on row labels in `flattenRow`,
  `splitRow`, Print.
- **Closest:** multiset membership for Equal / unify (`entriesMatch` /
  `removeMatching`); Print emits members in spine order.
- **Cost:** Print is not label-sorted. Cases that require sorted pretty-printing
  must construct rows already in label order. Equal still ignores order.

### D2 — `true` / `false` / `unit` are not expression atoms

- **Go:** boolean and unit literals.
- **Closest:** `yes = 0 == 0`, `no = 0 == 1`; `seq = ignored -> result -> result`
  to sequence `Ref.set` (which returns unit).
- **Cost:** every boolean result and every mutation sequence uses these idioms.

### D3 — Type and constructor names share one namespace (S7)

- **Go:** `type Param struct` with constructor-like helpers.
- **Closest:** `type Param = | MkParam { … }` (distinct constructor name).
- **Cost:** names diverge from Go; callable surface is `MkParam` / `TyPrim` / ….

### D4 — No local `let`; no Maps; trail closures → Undo ADT

- **Go:** undo closures; `map[string]*variable`; nested locals.
- **Closest:** `List[VarCell]` + `getVar`; top-level `let rec`; Undo ADT interpreted
  by `applyUndo`.
- **Cost:** O(n) var lookup; invented vars are not deleted on rewind (only
  bindings cleared) — enough for the rollback negative control, weaker than Go’s
  `forget`.

### D5 — Dual Equal-in-one-process Go harness

- **Go:** a test importing both `internal/types` and a Quill-side evaluator.
- **Closest:** Quill cases in `run_cases.quill` assert the same oracle outcomes as
  Go’s Equal/Unify/Print tests.
- **Cost:** cannot call Quill `equal` and Go `Equal` on one shared value in-process
  without a `.go` file outside owned `*.quill` paths. Reported as a wall for the
  coordinator, not a language gap.

### D6 — Unifier incomplete vs Go

- **Go:** full row merge/grow, lacks propagation, level lowering, path-aware
  `MismatchError`, `AtLevel`, pathological deep chains.
- **Closest:** var/primitive/func/apply unify; open-row bind; equal-based closed
  row compare; Instantiate with a `FreshMap` Ref; fresh names via `stones`.
- **Cost:** several unify_test.go cases (deep chains, lacks-only, shared-tail
  grow) are not yet ported as runnable Quill. The rollback negative control and
  basic Effect/var cases are.

### D7 — Printer undertested guesses

- Go Print sorts members and leaves visiting maps on leave so siblings reprint.
  This port keeps visiting keys for the recursive call only (no delete-on-leave),
  which matches Go for trees and cycles; shared-but-not-cyclic reprint was not
  separately stressed beyond `sharedOk` on a shared Apply args Ref.
