# Working in this checkout

Several agents share this checkout at once. Read this before you touch a file.

## Find the state, do not read it here

This file is constitution and procedure. It holds no status: no task table, no list of
open questions, no record of what landed. That information goes stale, and an agent
that trusts a stale document is worse off than one that never read it.

```bash
prog -p quill ready              # unblocked work
prog -p quill list               # everything, including blocked
prog show <id>                   # goal, scope, decisions, definition of done
prog show ep-03875b              # the design record: D1..Dn, amendments, risks, S1, S2
herdr agent list                 # who else is working right now
git log --oneline                # what landed, and where to revert to
```

`prog ready` over-reports. prog cannot tell an unauthorised idea from an authorised
slice, so a filed proposal appears beside real work. Each such task says so in its first
line. Read it before you claim it.

To learn what a package is, read its code and its tests. To learn why it is that way,
read the decision record and `git log` on the file.

## Roles, and which one you are

Your task in prog says which.

**Worker.** Do the work, run the gate, end with `prog log <id>` and a report. Stop
there. The report is what makes the work reviewable, so it states what you built, what
you verified and how, what you decided and why, and what you know is weak.

**Orchestrator.** Review the diff *before* it becomes a snapshot, not after. Read every
line — the value of a snapshot is that something looked at it. Run the full gate once,
serially, with results teed. Then commit and `prog done` the task.

A commit is a **snapshot**: a named point we can diff against, measure against, or
revert to. That is worth more than a tidy diff, so the message says what changed and
why, not what the diff already shows.

In a shared checkout, scope the commit to your own paths — `jj commit <paths>`, or
`git add <paths> && git commit`. Another agent's work is incomplete by definition, and a
snapshot containing it is not a point anyone can revert to.

## The one relationship the directory names hide

`internal/runtime/` is the Go runtime and it is the **specification**. `runtime/js/` is
the shipped JavaScript port of it, held to the spec by a differential corpus in
`runtime/conformance/`. Changing the Go side changes the contract; the JS side follows
or the corpus goes red.

Everything else is named for what it holds. Your task in prog names the paths you own,
and everything outside them belongs to another agent. If you need something from a
package you do not own, define what you need in your own package and say so in your
report.

## Design for the long game

This project is built over many weeks by many agents. Judge a design by whether it is
right, not by how long it takes to land.

**Decompose, do not shrink.** Cutting work into slices is how many agents work in
parallel without colliding, and it is good. Reducing the *target* so a slice fits in a
session is a different act, and it is a failure this project has made.

**A feature nobody has stress-tested is not load-bearing.** However central it looks
in the design document. Build it, use it on a real program, and find where it costs
something. If dropping it buys significant performance, dropping it is a decision to
make deliberately with the cost stated, not a compromise to drift into while the
schedule is tight. Everything in the design record is provisional on this basis, and
D12 curried-canonical is the standing example: settled by argument, never measured,
and the prior art says it is expensive.

**A feature needs a program that uses it.** Exercised only by a test written beside it,
a feature has not been measured. Write the program first and let the feature prove
itself, or say plainly that it is unvalidated.

**Borrow, and cite the number.** The design draws on published work and on other
languages' implementations, and it is meant to compile to more than one host. Read the
prior art before inventing: a design that ignores it has to be wrong in the ways the
prior art was wrong, plus the new ones. Record the citation and the measurement, so the
next reader can check it rather than trust it.

## Rules for this codebase

- **A parser is not a checker.** A file with a semantic error still parses.
  Exhaustiveness, the `main` boundary, and the union rules belong to the checker, and a
  test should fail if a parser enforces them.
- **`prog` uses SQLite and concurrent writers collide.** `SQLITE_BUSY`, "failed to enable
  WAL mode" and "unable to open database file" are contention, not a wall: run the same
  command again, immediately, as many times as it takes. Do not report it as a blocker, do
  not wait, and do not let it cost you your report — an agent once lost a finished report
  to this and had it reconstructed from a pane transcript.
- **Prose with backticks, `$`, or `<` goes through a file or stdin**, never a shell
  substitution. `prog log <id> -` reads the report from stdin.
- **No subagents.** You do the work yourself.
- **A grammar that is too NARROW is invisible to verification.** Holding one test case
  per production proves each production is exercised, not that the language is big enough
  to write real code in. That gap has produced a defect already: a function type in
  argument position cannot be written, because parentheses belong to the union production.
  Coverage cannot see it, mutation cannot see it, and no differential against a generated
  parser would see it. Writing real code is the only technique that found it, and it has
  found most of them.

## Go specifics

- `gofmt -l <pkg>` prints nothing, and `go vet ./...` passes, before you report.
- Tests run through `script/safe-go-test.sh`, which explains why in its header.
- `go.mod` is shared. Create it once; if it exists, leave it. It is four lines.
