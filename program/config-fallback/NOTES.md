# config-fallback: a value union used end to end

A stress test for value unions (design.md#value-unions). Loading a config can
fail three ways. A missing file falls back to a default, a value of another type
than the config. A parse error and a lock are kept as values. A `match` takes
the union apart, and a helper receives only the failures that remain.

- `main.quill` is the program as the design says it should check. **It does not
  check today.** Each line the checker refuses stays in it, with the wall below.
- `today.quill` is the same union, built and taken apart in ways that check. It
  runs under node, in release and checked builds, with `run.mjs`.

Both files use `error` for `Loaded` and `Defaulted`: a union tells its cases
apart by a run-time test, and a one-constructor `type` has none. Both write
`show` and `++` where the checker needs a concrete `string`.

## Walls in main.quill

Output of `quill check program/config-fallback/main.quill`.

1. **A handler returns a value of another type than the guarded effect.**
   `NoSuchFile { path: p } -> ok(Defaulted { reason: p })` against a guarded
   effect that succeeds with `Loaded`:
   `Loaded and Defaulted do not unify`.
   Answered by the Effect-match join, ts-cc2f5b
   (design.md#union-joins, item 2).
2. **`ok(rest)` joins the binder with the guarded success type.**
   `rest -> ok(rest)`:
   `Loaded and (Locked | ParseError | r17) do not unify: row labels differ: expected Locked, ParseError; found Loaded`.
   The catch-all binder itself is right (it is `Locked | ParseError`, committed
   in e16ccec). The refusal is the same join as wall 1, ts-cc2f5b.
3. **A catch-all binder of a value match holds the whole scrutinee type, not the
   remainder.** After `l : Loaded` and `d : Defaulted`, `rest -> explain(rest)`:
   `explain expects (Locked | ParseError) for argument 1, but rest has type (Defaulted | Loaded | Locked | ParseError)`.
   design.md#catch-all-binder gives this narrowing to an Effect match only. No
   slice answers it: filed as a proposed task, "Value match: a catch-all binder
   holds the union minus the cases the earlier arms took".

`today.quill` meets the same joins in its own `if` branches
(`Defaulted and Locked do not unify` and the like, for an `if` whose branches are
different cases). The join of ts-cc2f5b covers an `if` too
(design.md#union-joins), so the four `defaulted`/`locked`/`unparsed`/`loaded`
identity functions in `today.quill` go when it lands: they exist only to give
each branch the declared union type. `today.quill` also names each case in
`describe` instead of using a catch-all, for wall 3.

## What this program does not show

An XState-style machine, where an event is accepted only in the states that
handle it, is not delivered by value unions. Its per-state event sets are indexed
by the state, and indexing a type by a value is what GADTs give (ts-0cd63c). A
union says "one of these cases" and cannot say "these cases, in this state".

## Seeds

The migrated pins of ts-398b14 and the fuzz findings
`internal/gen/testdata/findings/handler-success-type-not-unified-seed{32,140}`
are the same fault: a handler whose success type differs from the guarded
effect's. Wall 1 is that fault, now a join instead of a mismatch.
