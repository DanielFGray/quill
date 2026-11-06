# Finding inputs

Each file is a fuzz input for `FuzzGeneratedProgramsRun` that the current compiler
fails. `go test` does not read this folder, so the gate stays green. Feed one to the
fuzz target with `go test ./internal/gen -run 'FuzzGeneratedProgramsRun/<name>'` after
copying it to `testdata/fuzz/FuzzGeneratedProgramsRun/`, or print its program with
`Generate`.

A file moves into `testdata/fuzz/FuzzGeneratedProgramsRun/` when the bug it shows is
fixed. It then guards the fix. A file whose program passes after a generator change
no longer shows its bug: delete it.

Inputs are bytes read by the generator, so a change to the generator changes the
program a file gives. The classes below were checked against the generator in the
same commit as this file.

## Emitter drops parentheses (ts-45a434)

Class `mismatch` unless noted. Operands lose the parentheses JavaScript precedence
needs: a ternary used as an operand, a receiver or a condition; `not` over a binary
expression; unary minus over a binary expression; a comparison inside `==`.

- `seed-00`, `seed-14`, `seed-19`, `seed-21`, `seed-22`, `seed-24`, `seed-30`,
  `seed-36`, `seed-37`, `seed-44`, `seed-46`, `seed-56`, `seed-59`
- `seed-16`, `seed-40`: class `node-error` (a ternary as a receiver or condition
  gives a value where an Effect is required)
- `neg-of-binary-3fb73e0c9110a077`: `-((-10) + (-10))`
- `nested-ternary-condition-8bdedb5b03b9be35`: `if (if true then false else false) then ...`
- `arrow-body-starts-with-record-literal-seed615`: class `emit-failed`. A function
  whose body is `if ({ c: false }).c then ...` is emitted as `(p) => { c: false}.c ? ...`,
  which JavaScript reads as a block (SyntaxError: Unexpected token '.').

## Checker rejects a program the language accepts (ts-21dafb)

Class `rejected-by-checker`.

- `ambiguous-append-after-err-seed1741` moved to `testdata/fuzz/FuzzGeneratedProgramsRun/`
  when the diagnostic stopped naming unifier variables (holes instead of `a1`).

## Checker accepts an ill-typed mutant (ts-398b14)

These are inputs for `FuzzMutantsRejected`: two byte strings (the program and the
choices that pick the mutation site) and one byte, the index of the operator in
`Operators` (`byte('\x00')` is `wrong-type`). Copy one to `testdata/fuzz/FuzzMutantsRejected/`
when the bug is fixed.

- `handler-success-type-not-unified-bf1aa4e8a6c5494b` (found by the fuzz run), `handler-success-type-not-unified-seed32`, `handler-success-type-not-unified-seed140`, `handler-success-type-not-unified-seed09` (fuzz corpus seed 9 after round 1), `handler-success-type-not-unified-fc97abd24da77aac` (fuzz run, round 1):
  operator `wrong-type` replaces a payload inside the effect a handler guards, and
  the checker accepts a handler whose success type differs from the guarded effect's.

## Fuzz byte inputs from before the effects generator

The byte inputs listed in the sections above were recorded against the generator of
round 1. Round 2 (full effects) changes how bytes become programs, so most of them
no longer give the program that showed the bug. Each file stays until a fuzz run
shows it passes; the sections' `.quill` and named files with a source line in the
section are the reliable records.


## Refinement demands the checker cannot prove (ts-d4269f)

Class `completeness-gap`: the generator writes a call that meets a refined parameter or
a `requires` by the facts of an `if` condition, and the checker rejects it.

The four inputs of ts-44eb4b, ts-861faa and ts-1bb131 (a refined argument under a strict
bound, a refined argument under chained facts, a refined variable giving no fact, a
refined variable passed as a refined argument) moved to
`testdata/fuzz/FuzzGeneratedProgramsRun/` when the checker began to prove a refined
argument as it proves a `requires` (design.md#precondition-discharge).

`refined-variable-as-refined-arg-seed993` (the fourth) no longer shows that finding. The
generator now gives a body the predicate of each refined parameter as a fact, so the
call it makes sits in a branch those facts make dead, and the regress cases
`refined-arg-strict-bound-accepted`, `refined-arg-chained-facts-accepted` and
`refined-parameter-gives-fact-accepted` guard the original gap. The seed stays for
coverage: it is the one block (`checker/checker.go:876`, a refined value of another
refined type accepted once its predicate is proven) that no other seed of
`FuzzGeneratedProgramsRun` covers, measured 2026-11-05.

The class `rejected-by-checker` on a refined variable in a record field (ts-d480a1) has
no input: the generator keeps refined variables out of that position.

## Lemma classes (ts-18daf4)

Class `lemma-unsound`: the checker accepted a lemma whose claim the reference evaluator
finds false on the arguments of a call the program makes, and the checked run refuses
the same lemma. The prover proved a false claim.

Class `lemma-oracle-disagree`: the reference evaluator and the checked run disagree
about whether an accepted lemma holds on a call. One of the two is wrong.

Class `lemma-mutant-accepted` (found by `FuzzMutantsRejected`, operators `false-claim`
and `drop-requires`, indexes 11 and 12 of `Operators`): the checker accepted a lemma that
the operator made false, with a counterexample the reference evaluator found. The prover
proved a claim that fails for an argument the requires clause admits. The failure message
names the class and the operator, and prints the shrunk program.

A lemma the checker rejects, and a program whose only rejection is a lemma, are not
findings. A rejection that no lemma explains (an entry-site `requires` message, for
example) is a `completeness-gap`.

No input of these classes exists yet: the standard sweep below found none, and a 2 minute `FuzzMutantsRejected` run (11709 execs) found none for the lemma operators.

## Refinement mutants (ts-cd5351)

Five operators (`weaken-guard`, `widen-offset`, `drop-conjunct`, `drop-narrowing`,
`strengthen-requires`, indexes 13 to 17 of `Operators`) edit a fact a guarded call relies
on. They break the rule "a call meets the demands of a guarded function from the facts in
scope" (design.md#narrowing, design.md#refinement-decider). The class of an accepted
mutant is the same as for the lemma operators: a decider soundness finding, reported with
the operator's name in the failure message. No such class exists yet: 600 seeds of 512
bytes made 378 mutants and the checker rejected all of them, and a 110 second
`FuzzMutantsRejected` run (22505 execs) found none.

The first sweep did keep seven mutants the checker accepted. None was a finding: in each
the mutated call was dead code or its demand followed from a fact that `Validate` did not
model, and the checker was right. `Validate` now models those facts (a refined parameter's
predicate in the body, the negation of a comparison in the else-branch of an `if`, an arm
of a `match` on a constructor literal that names another constructor). A new accepted
mutant of this kind is a gap in `Validate` until a hand check of its demand says
otherwise: look for another fact the checker uses before reporting a finding.

## The refinement sweep standard (ts-eb49cd)

`TestSweep` in `internal/gen/sweep_test.go` counts the oracle's classes over seeded
inputs and prints each input that is not ok. A plain `go test` skips it (it compiles
and runs 1500 programs under node, about 200 seconds); set `QUILL_SWEEP=1`:

    QUILL_SWEEP=1 SWEEP_OUT=/tmp/sweep nice -n 19 go test ./internal/gen -run '^TestSweep$' -v -parallel 1 -timeout 0

`SWEEP_FIRST`, `SWEEP_SEEDS`, `SWEEP_BYTES` (a number, or `mixed`) and `SWEEP_OUT`
(writes each non-ok input as a fuzz corpus file) are described in the test's comment.

(the defaults). Result with lemmas (ts-18daf4): ok 1500, no non-ok seed; 403 programs write a lemma and 121 of them (8.1%) keep an accepted lemma call; 193.3 s against 192.5 s without lemmas.
(the defaults). Result after ts-bdb622: ok 1500, no non-ok seed (ok 1495, discarded 5 before it; ok 1490, rejected-by-checker 5, discarded 5 at 0b77c1b).
(the defaults). Result after ts-176a35 and ts-e8be2d: ok 1495, discarded 5 (ok 1490, rejected-by-checker 5, discarded 5 at 0b77c1b).
The earlier form, **`mixed`** (120+(seed%100)*3 bytes), gives ok 1500: the short
inputs never reach the gaps below, so keep it only as a check that a change did not
break the easy cases. The 512-byte form reaches deeper nesting and is the one to report.

Every non-ok seed of the standard, minimised and classified:

- `branch-join-refined-vs-int-field-seed824`, `-seed869`, `-seed1308` and
  `constructor-arg-literal-refined-field-seed1445`, `-seed1468` (ts-176a35, ts-e8be2d)
  moved to `testdata/fuzz/FuzzGeneratedProgramsRun/` when the join began to use flow's
  relation (design.md#union-joins) and a constructor field became the expected type of
  its literal. Their smallest programs are regress cases `refined-join-record-field-accepted`
  and `refined-constructor-nested-literal-accepted`.
- `validate-refuses-call-under-contradictory-facts-seed668`, `-seed820`, `-seed1165`,
  `-seed1291`, `-seed1436` (ts-bdb622) moved to `testdata/fuzz/FuzzGeneratedProgramsRun/`
  when `Program.Validate` began to read facts that no int satisfies as entailing every
  demand (design.md#implication), as the checker does. A call sat under nested
  conditions that cannot both hold (`p0 <= -4`, then `p0 >= 7`).
