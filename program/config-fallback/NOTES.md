# config-fallback: a value union used end to end

A stress test for value unions (design.md#value-unions). Loading a config can
fail three ways. A missing file falls back to a default, a value of another type
than the config. A parse error and a lock are kept as values. A `match` takes
the union apart, and a helper receives only the failures that remain.

- `main.quill` is the program as the design says it should check. **It does not
  check today.** The one line the checker refuses stays in it, with the wall below.
- `today.quill` is the same union, built and taken apart in ways that check. It
  runs under node, in release and checked builds, with `run.mjs`.

Both files use `error` for `Loaded` and `Defaulted`: a union tells its cases
apart by a run-time test, and a one-constructor `type` has none. Both write
`show` and `++` where the checker needs a concrete `string`.

## The wall in main.quill

Output of `quill check program/config-fallback/main.quill`.

Two lines of main.quill were joins, and the join of design.md#union-joins removed
them. A handler that returns a value of another type than the guarded effect
(`NoSuchFile { path: p } -> ok(Defaulted { reason: p })` against `Loaded`) gives a
success type that is the union of the two. `rest -> ok(rest)` adds the binder's
`Locked | ParseError` to that union, so `withFallback` meets its declared
`Loaded | Defaulted | ParseError | Locked`.

**A catch-all binder of a value match holds the whole scrutinee type, not the
remainder.** After `l : Loaded` and `d : Defaulted`, `rest -> explain(rest)`:
`explain expects (Locked | ParseError) for argument 1, but rest has type (Defaulted | Loaded | Locked | ParseError)`.
design.md#catch-all-binder gives this narrowing to an Effect match only. No
slice answers it: filed as a proposed task, "Value match: a catch-all binder
holds the union minus the cases the earlier arms took".

`today.quill` builds the union in an `if` whose branches are different cases. The
join covers an `if` too (design.md#union-joins), so the four identity functions
that once gave each branch the declared union type are gone. `today.quill` names
each case in `describe` instead of using a catch-all, for that wall.

## What this program does not show

An XState-style machine, where an event is accepted only in the states that
handle it, is not delivered by value unions. Its per-state event sets are indexed
by the state, and indexing a type by a value is what GADTs give (ts-0cd63c). A
union says "one of these cases" and cannot say "these cases, in this state".

## Seeds

The migrated pins of ts-398b14 and the fuzz findings
`internal/gen/testdata/findings/handler-success-type-not-unified-seed{32,140}`
are the same fault: a handler whose success type differs from the guarded
effect's. That fault is now a join instead of a mismatch: a program that declares
the plain success type refuses the union at the declaration, and one that does
not declare it infers the union.
