# internal/gen

A generator of typed Quill programs, and the oracles that run them. This file says how
to run the two fuzz targets for a long time and what to do with a finding. The
generator and operators are described in the code; `testdata/findings/README.md`
lists the known findings.

## The two targets

| Target | One input is | One exec does | Cost of an exec |
| --- | --- | --- | --- |
| `FuzzGeneratedProgramsRun` | bytes the generator reads | generate, compile in checked mode, run under node, compare with the reference evaluator | about 100 ms, 45 ms of it node start-up |
| `FuzzMutantsRejected` | program bytes, choice bytes, one operator byte | generate, apply one operator, compile, expect a rejection (a base with lemmas costs one more compile) | about 4 ms to 40 ms, no node |

`go test ./internal/gen/...` runs only the checked-in seeds
(`testdata/fuzz/<Target>/`): 30 for the first target, 24 for the second (the second holds one for each
operator and the fixed findings). That takes about 18 seconds, most of it node start-up in the first. A seed stays in the corpus when it adds
coverage of the compiler (checker, emitter, syntax, types, decider) that the other
seeds do not, or when it guards a fixed finding. To check this, run each seed with
`-coverprofile -coverpkg=...` and keep the greedy cover.
Measured 2026-11-05 against the other seeds of the same target (blocks of `checker`,
`decider`, `emit`, `syntax` and `types` that only this seed covers):
`lemma-induction-with-case-split-seed8` has an accepted induction lemma whose arm splits
on a condition (`if (v83 <= 1)`); it covers 6 more blocks (2 each in `checker/unfold.go`,
`checker/totality.go`, `checker/checker.go`). It covered 224 before the generator stopped writing false
claims; the cause of the drop is not measured.
`lemma-split-on-call-result-seed4` is the seed whose lemma proof splits on a condition
that reads a call's result (`if (f3(v50) == 1)`, from a `let` in an induction arm's
body); it covers 29 more blocks (8 in `decider/decider.go`, 7 in `emit/derive_decode.go`,
7 in `checker/unfold.go`).
`false-claim` is the seed whose mutant makes the checker reject a lemma claim; it covers
41 more blocks of the mutants target (15 in `checker/checker.go`, 13 in `emit/emit.go`,
7 in `emit/derive_decode.go`). The five refinement seeds were chosen by the same greedy
cover on 2026-11-05, in the order `weaken-guard`, `widen-offset`, `drop-conjunct`,
`drop-narrowing`, `strengthen-requires`; against the 18 earlier seeds the first adds 194
blocks (programs with a refined block cover the decider's refinement paths that no earlier
seed reaches), and the others add 25, 50, 21 and 22 given the ones before them. `drop-requires` is the seed whose mutant leaves a lemma's
proof without its hypothesis; it covers 93 more blocks (35 in `emit/emit.go`, 32 in
`decider/decider.go`, 10 in `decider/linear.go`, 5 in `checker/unfold.go`).

## Lemmas

About one program in four also declares lemmas (design.md#lemmas), written by the same
generator after everything else, so a program without lemmas keeps its text. A lemma is
in `Program.Lemmas`; its claim, written over the program's plain pure functions
(`lemma_gen.go`), is a predicate, because `Proof<...>` takes nothing else. A lemma is
one of three shapes: an unfold (a function equals its body, or a ground value, under a
requires clause), an induction (two folds over a recursive type agree) or a restatement
of an earlier lemma. The generator writes claims meant to be true. `main` calls each lemma on
generated arguments, one call per entry.

A lemma's proof follows the subject body the prover unfolds (`generator.split`). Where the
body branches, at any depth (under an operator, in a `let` value), the proof branches the
same way, on the condition or the value written in the lemma's terms: a `let` name is
replaced by the value it was bound to, so a condition on a call's result reads
`if (f3(v50) == 1)`. A condition the proof cannot name, or a lambda, ends the split.

The checker accepts or rejects each lemma, and the generator does not know which. The
oracle drops a rejected lemma and the entries that call it (`build`, which places a diagnostic by the line ranges the printer reports,
`SourceDeclarations`) and builds again, so a rejected lemma is not a finding. For an accepted lemma two oracles run: the
checked run, which refuses a false claim with `<lemma> claims <P>`, and the reference
evaluator (`LemmaViolation`), which evaluates the requires clause and the claim on the
call's arguments. A false claim that the checker accepted is `lemma-unsound`; the two
oracles disagreeing is `lemma-oracle-disagree`. `TestSweep` prints how many programs
write a lemma and how many keep an accepted call.

## Lemma mutants

The mutation targets start from `generateAccepted`: the program with the lemmas the
checker rejects dropped (`keepAccepted`, the same loop as `build`). A mutant of a base
that the checker rejects for any other reason is skipped; the first target reports it.
The shrinker drops a lemma with the entries that call it (`WithoutLemmas`).

Two operators edit an accepted lemma (`mutate_lemma.go`). They break one rule, "a lemma's
claim holds for every argument its requires admits" (design.md#lemmas), and their
judgement is the reference evaluator, not `Validate`: a mutant is kept only when the
evaluator finds an argument tuple that meets the requires clause and makes the claim
false. The search is bounded: every int from -10 to 10, the literals of the requires
clause and their neighbours, and 6 closed values for any other type, at most 1200
tuples. An edit with no counterexample in that space is `Discarded`, so a perturbation
that leaves the claim true is never a mutant.

- `false-claim` changes one literal or operator (`swapped`) in the claim, or in the body
  of a function the claim calls, to another of the same type. Editing the called body
  keeps the false claims the generator once wrote by perturbing the twin of a recursive
  function.
- `drop-requires` removes one conjunct of the requires clause, or the whole clause. A call
  that met the clause meets the weaker one, so no entry changes. Its site is the claim.

A judged mutant is rejected when a diagnostic lies in the declaration of the lemma it
falsified (`Mutant.Lemma`). An accepted one is class `lemma-mutant-accepted`, a
soundness finding (`testdata/findings/README.md`).

The other operators run on programs that hold accepted lemmas too. No lemma body, claim
or requires clause is one of their sites (`collectSites` lists functions, entries and
main), so none is excluded by name. They edit a function a lemma unfolds, and the lemma
may then be rejected as a consequence. For that reason `judge` takes a diagnostic inside
a lemma's declaration as no rejection of an edit made elsewhere: the checker must reject
the edited node at its own declaration.

There is no operator that drops a case split from a lemma's proof. The claim stays true,
and the decider may still prove it without the split, so an accepted mutant would not be
a checker bug: no evaluator can say the proof is missing a case.

## Refinement mutants

Five operators edit the facts a call of a guarded function relies on (`mutate_refine.go`).
Their judgement is `Validate`, as for the typing operators: it runs the generator's own
difference-bound closure (`refine.go`), so a mutant is kept exactly when a demand no
longer follows from the facts in scope, and an edit that leaves every demand following
is `Discarded`. No operator has a second judgement. The checker must reject a kept
mutant; one it accepts is a decider soundness finding.

- `weaken-guard`: `<` to `<=` or `>` to `>=` in a narrowing condition.
- `widen-offset`: an int literal of a narrowing condition moves one step toward the
  weaker fact (`x + 2 >= y` to `x + 3 >= y`).
- `drop-conjunct`: a narrowing condition with several conjuncts loses one.
- `drop-narrowing`: a narrowing `if` is replaced by its then-branch.
- `strengthen-requires`: a guarded function's requires clause gets stricter (`<=` to `<`,
  or a literal one step stricter). A requires clause is no node of a declaration body, so
  the site is a call of that function, and the clause changes in place for every call.

A narrowing `if` is one whose condition lies wholly in the decided fragment and whose
then-branch calls a guarded function. The sites are keyed by the node each operator
returns (the comparison, the literal, the `if`, the call), so `MutateAt` and the shrinker
find the same edit again.

`Validate` has to know every fact the checker uses, or it would call a sound accept a
finding. It knows these: a `requires` clause and the predicate of each refined parameter
(`bodyFacts`), the condition of an enclosing `if` or bool `match` in its then-branch or
`true` arm, the negation of a comparison, or of each side of an `or`, in its else-branch
or `false` arm (`refuting`), `not e` as the other branch's fact of `e`, and a dead branch
(`unreachable`): the arm of a `match` on a constructor literal that names another
constructor, and a branch whose facts evaluate to false (`deadIfTrue`, `deadIfFalse`): a
fact with no free name has one value, so the checker and `Validate` both decide it by
evaluating it (design.md#implication), through `not`, `and` and `or` (an `or` is dead
when both sides are, a refuted `or` when either side is). A closed condition under a `let`
or a lambda application is not evaluated by either. A `let` of an int term in the
fragment knows `name == term` (`scope.bound`, design.md#let-equations).
`TestValidateAgreesWithTheCheckerOnAClosedBranch` holds `Validate` and the compiler to the
same verdict on each closed form, so a drift between them fails the gate. The first mutant sweep
(`TestMutationTable` seeds, 512 bytes) kept seven mutants that the checker accepted; each
was dead code or a fact of one of the last three kinds, and the checker was right. The
generator, `Validate` and lemma validation all read `bodyFacts`, one set, so a program
is written against the facts the checker is given. Moving the generator to this set
changed 56 of the first 1500 generated programs and two checked-in run seeds (a lambda body now starts with no facts in the generator, as in Validate).

## Long run

`scripts/nightly` searches with both targets for a short time each night. For a longer
search:

```sh
# from the repository root; run one target at a time, each uses every core
export QUILL_FUZZ_FINDINGS=/tmp/quill-findings
go test ./internal/gen -run '^$' -fuzz FuzzGeneratedProgramsRun -fuzztime 8h -fuzzminimizetime 0
go test ./internal/gen -run '^$' -fuzz FuzzMutantsRejected      -fuzztime 8h -fuzzminimizetime 0
```

`-fuzzminimizetime 0` turns off the engine's byte minimiser. The target shrinks a
finding itself, at the tree level (`Shrink`), and the engine's minimiser would only
run the slow exec again.

Wrap the command in `flock /tmp/quill-gate.lock` when other agents share the machine.

### Keep going past a finding

The engine ends a run at the first failed exec. With `QUILL_FUZZ_FINDINGS` set to a
directory, a target records a finding there and returns without failing, so the run
goes on until `-fuzztime`. Without it, a finding fails the target as before, and
`go test` with the checked-in seeds is unchanged. Both targets record through
`reportFinding` (`findings_test.go`). Its files use the corpus format that `TestSweep`
writes for `SWEEP_OUT` (`corpusBody`).

Under `$QUILL_FUZZ_FINDINGS/<Target>/`:

- `<class>-<hash>` is the input, in the fuzz corpus format. Copy it to
  `testdata/fuzz/<Target>/` as in "Promote a finding". The hash is of the input, so
  one input found twice is one file.
- `<class>-<hash>.txt` is the message: class, detail and program.
- `summary.txt` lists each class with its count of findings, repeats included. The
  count is the size in bytes of `<class>.count`.

Shrinking is the slow part (up to `shrinkBudget` compile attempts). A target shrinks
the first `shrinkFirst` (3) findings of each class and records later ones as the
engine found them, marked "not minimised". Shrink one of those by hand: copy it to
`testdata/fuzz/<Target>/` and run `go test` on it.

A generator defect (`generator-defect`) is recorded the same way.

### Re-judge a findings run

After a fix to the checker or the judgement, `TestRejudge` (`rejudge_test.go`) says
which recorded findings are still findings. `QUILL_REJUDGE` names the findings
directory of a long run; the test only reads it. Each `<class>-<hash>` input goes
through its own target (`rejudgeTargets`) with `QUILL_FUZZ_FINDINGS` pointed at a
fresh temporary directory, so the recorder writes what is still a finding, under the
class the tree gives it now. The target shrinks the first `shrinkFirst` findings of
each class, as in a long run.

```sh
QUILL_REJUDGE=/tmp/quill-findings \
  flock /tmp/quill-gate.lock nice -n 19 script/safe-go-test.sh ./internal/gen/ -run TestRejudge -v -parallel 4 | tee rejudge.log
```

The log ends with a table per target: for each recorded class, the inputs recorded,
the inputs still a finding, and the inputs now passing. It lists an input whose class
changed, and prints the message of the first still-present input of each class.
Inputs run as parallel subtests, so `-parallel` bounds the workers (default
GOMAXPROCS). The time is dominated by shrinking, which costs about 20 s for a
`completeness-gap`; the later inputs of a class cost one check each. The full
directory of 17,695 inputs took 9 minutes with `-parallel 4`.

### Restart

The engine keeps the inputs that reached new coverage in its cache (see "Where
state goes"). A restart reads that cache, so it resumes from it and runs the cached
inputs once for baseline coverage before it mutates. The `testing` package says that
"the fuzzing engine uses that instrumentation to find and cache inputs that expand
coverage" (`go doc testing`, section "Fuzzing"), and `go help testflag` for `-fuzz`
says that fuzzing occurs after the seed corpora have run
([go.dev/doc/fuzz](https://go.dev/doc/fuzz) describes the same cache).

The cache holds byte strings, not programs. After a change to the generator or to a
mutation operator, the same bytes make other programs, so the old coverage no longer
applies. Clear the cache then, and only for these targets:
`rm -r "$(go env GOCACHE)/fuzz/quill/internal/gen"`. A finding directory from before
the change holds inputs that may now pass; delete it.

## Where state goes

- **The cache.** The engine keeps every input that reached new coverage in
  `$(go env GOCACHE)/fuzz/quill/internal/gen/<Target>/`. It is a local cache and is
  not checked in. A 60 second run adds about 1400 entries to `FuzzMutantsRejected`
  and about 640 to `FuzzGeneratedProgramsRun`.
- **The baseline pass.** At the start of a run the engine executes every cached input
  once, before it mutates any. On 2026-10-28 the mutants cache held 924 inputs at
  about 12 execs/s, so a 60 second run finished 732 of 943 and explored nothing new.
  If a short run only prints `gathering baseline coverage`, the cache is too big for
  the run time. Start with an empty cache for a short run:
  `GOCACHE=$(mktemp -d) go test ...` (the build then compiles from cold, about
  a minute), or `go clean -fuzzcache` (this empties the cache for every Go project).
  A long run does not need this.
- **A finding.** When an exec fails, the engine writes the input to
  `testdata/fuzz/<Target>/<hash>` in this directory and prints the failure. The
  message names the oracle, the operator (for mutants) and the program, shrunk to
  the nodes that the failure needs. `go test` now fails on that file.

## Promote a finding

1. Read the shrunk program in the failure message and file a task for the compiler
   bug (a prog task with the program in the description).
2. Rename the new file under `testdata/fuzz/<Target>/` to say what it shows, for
   example `refinement-of-bound-bool-seed167`.
3. While the bug is open, move the file to `testdata/findings/` and list it in
   `testdata/findings/README.md`, so the gate stays green.
4. When the bug is fixed, move it back to `testdata/fuzz/<Target>/`. It then guards
   the fix and stays in the corpus.
5. A generator change can change which program a byte string gives. A finding file
   whose program passes after a generator change no longer shows its bug. Delete it.

## Measured on 2026-10-28 (8 cores)

| | Before | After |
| --- | --- | --- |
| `FuzzMutantsRejected` seeds | 20, each runs 11 operators | 11, each runs 1 operator |
| `FuzzMutantsRejected` baseline (empty cache) | not reached in 60 s with 943 cached inputs | under 3 s (11 inputs) |
| `FuzzMutantsRejected` execs in 60 s | 732 of 943 baseline, none new | 15772, 1419 new interesting |
| `FuzzGeneratedProgramsRun` seeds | 22 | 10 |
| `FuzzGeneratedProgramsRun` execs in 60 s | 1622 with 31 cached | 1297 with 10 seeds, 636 new interesting |
| gate run of both seed sets | 7.9 s | 1.9 s |

Where an exec spends its time: the checker takes 30 ms to 45 ms for a program of
about 100 nodes (5 ms for a trivial one), and node start-up takes 45 ms of a
73 ms run. The checker cost is outside this package (see the prog task on checker
cost). Running one node process for many programs would save at most the 45 ms
start-up and needs a worker process with timeouts; it is not done.
