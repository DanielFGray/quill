# Repeated unfolding in the checker

Measurements of how the checker repeats unfolding work, what was changed, and why a cache
shared across demands was not built. The current rule is in
[design.md#implication](../design.md#implication) and its unfolding paragraph. This file
changes none of it. Prior art is in [unfold-caching-prior-art.md](unfold-caching-prior-art.md).

## The cost

Proof-heavy files dominate checking time. The 13 `program/compiler/types/lemmas/ordered_map*.quill`
files are 14.4 s of the 14.7 s it takes to check the 258 accepted corpus files once. Inside
them, `unfoldEntailment` is about 42% of CPU (CPU profile of `BenchmarkCheckLemmaFiles`,
`internal/checker/lemma_bench_test.go`).

## Where the repeats are

`unfoldEntailment` starts a new fact base for each demand, so a first guess is that two
demands repeat each other's unfoldings. A temporary counter in `unfoldCall` (not committed)
separated a repeat inside one demand from a repeat across demands. A call is keyed by its
definition and `structuralExprKey` of the call. Counters were reset for each root file.

| Root file | `unfoldCall` | first sight of a call | repeat in the same demand | of those, no new fact since the last try | repeat across demands |
|---|---:|---:|---:|---:|---:|
| `ordered_map_laws` | 73,173 | 27,970 | 43,479 | 27,422 | 1,724 |
| `ordered_map_remove` | 41,807 | 17,312 | 23,975 | 15,999 | 520 |
| `ordered_map_insert` | 29,320 | 12,023 | 17,059 | 11,964 | 238 |
| `ordered_map_lookup` | 26,838 | 11,803 | 14,700 | 8,271 | 335 |
| `ordered_map_avl_remove` | 25,172 | 10,147 | 14,750 | 7,537 | 275 |

Nearly every repeat is a retry inside one demand. A call whose walk stops at a branch the
facts do not decide is not recorded as unfolded, so each later round tries it again. In
`ordered_map_laws`, 37% of all `unfoldCall` invocations are such a retry with no new fact in
the base since the previous try. Across demands, 2.4% of invocations repeat. Of the 1,640
demands in that file, 1,639 have different known facts.

## What was built

`undecidedOrUnfold` in `internal/checker/unfold.go`. When a walk stops at an undecided
branch, it stores the discoveries and the steps it spent, with the number of facts in the
base. A retry with the same number of facts returns the stored discoveries and charges the
stored steps. The budget, the `-explain-unfold` trace and the round structure are what a
repeated walk would give. A budget that cannot cover the stored steps runs the walk.

Evidence that a skipped retry equals a real one: a temporary check ran the real walk on a
copy of the budget for every skipped retry, and compared the result and the steps. Over the
checker and program test packages, 1,093,422 skipped retries had no difference. That check is
not committed.

Measured, `BenchmarkCheckLemmaFiles` (five lemma files): allocation 4.38 GB to 3.94 GB per
run, 61.7 to 54.5 million allocations. `hyperfine` on built binaries:
`ordered_map_laws.quill` 2.88 s to 2.62 s (-9%), `ordered_map_avl_remove.quill` 1.33 s to
1.22 s (-8.6%). A skipped retry is cheap, so skipping 37% of the invocations saves about a
tenth of the time.

## What was not built

A cache shared across demands, keyed by the decisions the facts made. The table bounds its gain at the 2.4% of invocations that repeat
across demands, and the demands share no fact set. It is not worth the added state and the
soundness argument.

Two things the design would have had to include, if the numbers had supported it:

- The decision list records the matched constructor or array literal, not only its name.
  An unfolded `match` copies that term's fields into the result, so two walks that agree on
  the constructor name but match different terms give different results.
- A hit charges the stored steps. The 128-step budget decides which proofs succeed.

## What is left

Allocation profile of `BenchmarkCheckLemmaFiles` before the retry skip. No function is above
about 4% of allocation:

| Lever | Share of allocation | Note |
|---|---:|---|
| A visitor in place of the child slices `syntaxChildren` builds | about 6% | no change to behaviour |
| A smaller `cterm` | about 4% | `newTerm` |
| Fewer `Unifier.Resolve` copies per unfolded body | about 8% | needs a check that a shared type is never mutated |

The enumeration test spends most of its time in the same files (13 proof files at up to 40
variants each). A cost-aware variant cap for those files is a larger gain for test time than
any checker change here, and does not touch the checker.
