# Type algorithm port defects

The library is `types.quill`. The Go harness compiles each case with that library.
`run_cases.quill` no longer holds a separate algorithm copy.

## Unifier corpus

The oracle is the 34 test functions in `internal/types/unify_test.go`.

- 33 functions have ported inputs. The current oracle table executes and passes
  29 of its 31 subtests. It skips `TestDeepChainUnifies` and
  `TestPathologicalDoesNotHang`. `run_cases.quill` covers two other functions.
  The unchanged skipped modules overflow the JavaScript stack: the pathological
  case in `deepType` at depth 20000, and the deep-chain case during input
  registration at depth 2000. Full-depth correctness is not restored.
- 1 function is not fully ported:
  - `TestUnifyChecksConstructorContract`. Its three malformed applications are
    tested in both operand forms. Its Go zero-value function and row nodes cannot
    be built with the current Quill `Type` representation.

The oracle table is `TestCompilerTypesUnifierOracle` (31 subtests). Run:

```sh
./script/safe-go-test.sh ./program/ -run TestCompilerTypesUnifierOracle -v
```

The Node process has a 60-second deadline. Input sizes and expected results are
unchanged. There is no current successful duration for the original pathological
case at depth 20000 and 2000 bindings. See "Stack-safe execution".

## Closed gaps

- A `KeyPair` metadata field named `tag` overwrote the emitter's constructor
  discriminant. This caused 27 of the 31 oracle-table functions to throw
  `non-exhaustive match`, and also broke the existing case module. The field is
  now `kind`, matching Go's `nodeIdentity.kind`. The current run has no such
  failures. The general emitter collision remains in `internal/emit/emit.go`:
  its generated helper returns `{ tag, ...fields, Tag() { return tag; } }`.
- Row unification merges shared members, checks both sets of unmatched labels,
  grows open tails, and unifies the resulting tails. It does not use Equal to
  decide whether closed rows unify.
- New input and fresh variables have `UndoForget` trail entries. Rewind removes
  their names. A test reuses both kinds of name as type variables after failure.
- Input registration reserves names before either Effect row can allocate tails.
  Fresh allocation checks for collisions. The collision case uses `rx`, the
  port's first fresh name, in place of Go's first fresh name `r1`.
- Row prefix constraints and declared lacks constraints propagate to tails.
  Row-variable aliases bind the younger variable to the older one.
- The occurs check lowers levels, records undo steps, and prunes older variables.
  Structural nodes and unification pairs are remembered within each walk.
- Resolve rebuilds structural nodes, preserves sharing, and trails compression.
- Mismatch paths name constructor arguments and row labels. Error text reads the
  original operand pair retained by the public unification call.
- Node keys include node form, row label, variance, and constructor claims as well
  as Ref identity. One child store under different headers is not one node.
- The rollback negative control and dual Go/Quill Equal harness still run.

## Remaining language and representation costs

### Stack-safe execution

Recursion that stays inside an Effect runs through the effect runtime's trampoline
(`FlatMap` and `Succeed` in `effect.js`, advanced by `fiber.js`), so an effectful
walk does not overflow the native stack. Pure recursion is emitted as plain
JavaScript (design.md#plain-js-for-pure-code), so a non-tail pure probe still
recurses on the host stack.

`TestCompilerTypesRecursionMeasurements` asserts the compiler property and reports
the machine property. At depth 20000 the tail loop and the `nodes` and `pairs`
probes pass, and the host control `uncurriedTail` overflows, which is what shows the
depth is real. The non-tail pure probes `build`, `descent`, `shared` and `deep`
overflow at a depth that moves with machine load (measured 8575, 8943, 543 and 543
on 2026-10-07), so their exact boundary is logged, not asserted. The effectful
probes `effectTail` and `effectBuild` pass at 20000.

```sh
./script/safe-go-test.sh ./program/ -run TestCompilerTypesRecursionMeasurements -v
```

The current oracle run passes 29 subtests and skips two. The diagnostic probes
above do not prove that the skipped cases pass. The restoration design and
measured builder costs are in
[design.md#stack-safe-recursion](../../../doc/design.md#stack-safe-recursion).
Accumulator builders survive full depth, but registration, unification, and
resolve still overflow on those constructed inputs. The proposed recursive
design needs compiler support for work after a recursive return. Constructor
transformation alone does not cover it. A source worklist rewrite is an
alternative whose whole-program cost remains unmeasured.

The performance results below describe earlier emitter implementations. They
are historical measurements, not evidence that the current pure emitter runs
the full-depth case.

The price of the trampoline is time, not stack. A pure loop
(`count(n - 1)(acc + 1)`, 3,000,000 iterations, one process) takes 3.07 s, about
1.0 million iterations per second. Each iteration builds and steps roughly six
`FlatMap`/`Succeed` nodes. The measurement is one run on Node v26.3.0 against
the emitter at the base commit; it is a cost, not a constant.

#### Where `TestPathologicalDoesNotHang` spent its time

Measured by running the case in a scratch module under `node --cpu-prof`,
varying one size at a time. Times are whole-process wall seconds, including
module evaluation, because the case runs at module load. `deep` is the type
depth; `many` is the count of `manyBindings`.

The profile at `deep=2000` had the fiber step loop on top and `keyEq` and
`seenHas` as the hottest emitted functions: the visited-sets were cons lists
scanned linearly, so each walk over a deep type was quadratic. Two
structures caused it:

1. The visited-sets in `adjust`, `collectEntries`, `collectRest`, and
   `splitRowSeen`.
2. The `resolve` memo, a list scanned by `resolvedLookup`.

| Size | Before | Visited-sets are Maps | Plus `resolve` memo is a Map |
| --- | ---: | ---: | ---: |
| deep 500, many 0 | 2.07 s | 0.50 s | |
| deep 2000, many 0 | 18.1 s | 0.62 s | |
| deep 4000, many 0 | 62.8 s | 0.80 s | |
| deep 500, many 400 | 4.50 s | | 2.26 s |
| deep 2000, many 400 | 12.3 s | 13.6 s | 2.70 s |
| deep 4000, many 400 | | 57.0 s | 3.24 s |
| deep 2000, many 800 | | | 5.47 s |
| deep 20000, many 2000 (the oracle size) | over 100 s, killed | | 35.4 s |

Converting only the visited-sets fixed the `many = 0` rows and left the
`many > 0` rows quadratic in depth, which is why the earlier Map conversion of
unify's seen-pairs did not move the number: `resolve` was the other scan.

The variable table (`vars`, read by `getVar`) was the next scan: a list searched
by name, growing with `many`. It is now a Map keyed by name. `Map` has no delete,
so the slot type `VarSlot` carries `NoVar`, and rewinding a new name
(`UndoForget`) writes `NoVar`.

Measured alone, whole-process wall time, on the emitter in the tree at that time.
That emitter ran the list version slower than the round-1 emitter, so "list"
here differs from the table above.

| Size | Variable table a list | Variable table a Map |
| --- | ---: | ---: |
| deep 500, many 400 | 6.7 s | 1.4 s |
| deep 2000, many 400 | 38.8 s | 2.1 s |
| deep 2000, many 800 | 46.0 s | 2.9 s |
| deep 20000, many 2000 (the oracle size) | over 110 s, killed | 12.8 s |

In that earlier full `./program/` run the case took 11.3 s against the 60-second
deadline. At the oracle size that profile showed `Map` key tokenization
(`compositeData`, `hashTokens`, about a third), fiber overhead, and garbage
collection. The printer's list does not appear in it.

### Maps and string ordering

Go keeps variables and visited nodes in maps and sorts row labels. Quill now
matches Go for every grow-only visited-set and memo: unify's seen-pairs, the
visited-sets in `adjust`, `collectEntries`, `collectRest`, and `splitRowSeen`,
and the `resolve` memo are `Map`s keyed by `nodeKey` through `markSeen`,
`memoLookup`, and `memoRemember`. A `NoKey` node has no identity and is never
recorded, as in `keyEq`. The variable table is a `Map` keyed by name.

Two structures are still lists, with a linear lookup:

- The printer's `visiting` list. It is path-scoped: an entry leaves when the
  walk returns. `Map` has no delete, so a grow-only map cannot express it. The
  printer is not on the unify path.
- `freshMap` in `Instantiate`, by name; it is bounded by the distinct variables
  in one type, not by depth.

Shared-member matching uses label lookup rather than Go's sorted two-pointer
merge. Growth sets and substitutions have the same meaning, but the cost and
first diagnostic for multiple bad members can differ.

Print retains spine order. Lacks constraints are sets without a sorted storage
order. Go's printer and lack lists are sorted. Exact sorted diagnostics are not
claimed. Fresh names use repeated `x` characters rather than decimal conversion.

### Missing children

Go's `Func{}`, `RowExtend{}`, and `RowCase{}` hold absent child slices. Quill's
`Ref[Pair]` holds exactly two `Type` values. The malformed states require a
representation decision, not replacement test inputs.

A one-field variant of `Pair` can express a node with one child. It cannot alone
express Go's zero-child nodes. A zero-field variant can express those. Quill
already supports these union variants, so this is a limitation of the port's
current representation, not proof of a language limitation. The cost of adding
them is updating every pair reader, mapper, printer, and validator to handle
missing children and checking that readers stay total while Unify refuses them.

### Other algorithms

Equal and Instantiate are not fully differential-tested. Equal still uses the
earlier left-key recursion memory rather than Go's complete persistent pair map.
Instantiate does not preserve shared structural nodes through a mapper memo and
does not use the unifier's collision-checked fresh allocation. These are separate
remaining gaps, not evidence that all type algorithms now match Go.

Boolean and unit expression atoms remain unavailable; `yes`, `no`, and `seq` are
the existing port conventions. Type and constructor names must differ under S7.
