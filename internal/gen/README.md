# internal/gen

A generator of typed Quill programs, and the oracles that run them. This file says how
to run the two fuzz targets for a long time and what to do with a finding. The
generator and operators are described in the code; `testdata/findings/README.md`
lists the known findings.

## The two targets

| Target | One input is | One exec does | Cost of an exec |
| --- | --- | --- | --- |
| `FuzzGeneratedProgramsRun` | bytes the generator reads | generate, compile in checked mode, run under node, compare with the reference evaluator | about 100 ms, 45 ms of it node start-up |
| `FuzzMutantsRejected` | program bytes, choice bytes, one operator byte | generate, apply one operator, compile, expect a rejection | about 4 ms to 40 ms, no node |

`go test ./internal/gen/...` runs only the checked-in seeds
(`testdata/fuzz/<Target>/`): 30 for the first target, 16 for the second (the second holds one for each
operator and the fixed findings). That takes about 18 seconds, most of it node start-up in the first. A seed stays in the corpus when it adds
coverage of the compiler (checker, emitter, syntax, types, decider) that the other
seeds do not, or when it guards a fixed finding. To check this, run each seed with
`-coverprofile -coverpkg=...` and keep the greedy cover.
`lemma-induction-with-case-split-seed8` is the seed with an accepted lemma call: against
the other seeds it covers 224 more blocks of the checker, decider, emitter, parser and types
(67 in `checker/unfold.go`, 49 in `checker/totality.go`, 48 in `emit/boundary.go`).
`lemma-split-on-call-result-seed4` is the seed whose lemma proof splits on a condition
that reads a call's result (`if (f3(v50) == 1)`, from a `let` in an induction arm's
body): against the other seeds it covers 28 more blocks (9 in `decider/decider.go`, 7 in
`checker/unfold.go`, 7 in `emit/derive_decode.go`).

## Lemmas

About one program in four also declares lemmas (design.md#lemmas), written by the same
generator after everything else, so a program without lemmas keeps its text. A lemma is
in `Program.Lemmas`; its claim, written over the program's plain pure functions
(`lemma_gen.go`), is a predicate, because `Proof<...>` takes nothing else. A lemma is
one of three shapes: an unfold (a function equals its body, or a ground value, under a
requires clause), an induction (two folds over a recursive type agree) or a restatement
of an earlier lemma. A claim is false about one time in four. `main` calls each lemma on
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

Mutation tests use `generateWithoutLemmas`: they expect one named diagnostic, and a
rejected lemma would add another. The shrinker drops a lemma with the entries that call
it (`WithoutLemmas`).

## Long run

```sh
# from the repository root; run one target at a time, each uses every core
go test ./internal/gen -run '^$' -fuzz FuzzGeneratedProgramsRun -fuzztime 8h -fuzzminimizetime 0
go test ./internal/gen -run '^$' -fuzz FuzzMutantsRejected      -fuzztime 8h -fuzzminimizetime 0
```

`-fuzzminimizetime 0` turns off the engine's byte minimiser. The target shrinks a
finding itself, at the tree level (`Shrink`), and the engine's minimiser would only
run the slow exec again.

Wrap the command in `flock /tmp/quill-gate.lock` when other agents share the machine.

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
