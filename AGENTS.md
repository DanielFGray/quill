# Working in this checkout

## Find the state, do not read it here

This file is constitution and procedure. It holds no status: no task table, no list of
open questions, no record of what landed. That information goes stale, and an agent that
trusts a stale document is worse off than one that never read it.

```bash
tasks -p quill ready             # unblocked work
tasks -p quill list              # everything, including blocked
tasks show <id>                  # goal, scope, decisions, definition of done
git log --oneline                # what landed, and where to revert to
```

To read one field of a task, use `--json` and `jq`, not `sed` or `rg` on the printed
form: `tasks show <id> --json | jq -r '.description'`, `.status`, `.logs[-1].message`
(the newest log entry), or `tasks -p quill list --json | jq -r '.[] | select(.status ==
"open") | .id'`.

The design record is `doc/design.md`: the current design, one entry per decision, each
with a name anchor. A change rewrites the entry into its new current state, and
`git log doc/design.md` says why it changed. Cite an entry as `design.md#name`.

Durable knowledge goes where the next agent will see it: a rule every session needs goes
in this file, a design decision goes in `doc/design.md`, and a finding about one piece of
work goes in a note on its task (`tasks log <id> -`). Not in an agent's private memory,
which no other agent can read.

To learn what a package is, read its code and its tests. To learn why it is that way,
read the decision record and `git log` on the file.

## The runtime and its contract

`runtime/js/` is the runtime: both the specification and the shipped code. Its
contract is `runtime/conformance/cases.json`. `runner.js` runs each case and checks
the case's literal expected result, and a Go test runs the runner, so `script/safe-go-
test.sh` gates the corpus. A change to runtime behaviour updates the expected results
it changes, in the same commit.

Everything else is named for what it holds.

## Design for the long game

This project is built over many weeks by many agents. Judge a design by whether it is
right, not by how long it takes to land.

**Decompose, do not shrink.** Cutting work into slices is how many agents work in
parallel without colliding, and it is good. Reducing the _target_ so a slice fits in
a session is a different act, and it is a failure this project has made.

**A feature nobody has stress-tested is not load-bearing.** However central it looks
in a plan. Build it, use it on a real program, and find where it costs something. If
dropping it buys significant performance, dropping it is a decision to make
deliberately with the cost stated. Everything in a design is provisional on this
basis.

**A feature needs a program that uses it.** Exercised only by a test written beside
it, a feature has not been measured. Write the program first and let the feature
prove itself, or say plainly that it is unvalidated.

**Borrow, and cite the number.** The design draws on published work and on other
languages' implementations. Read the prior art before inventing: a design that
ignores it has to be wrong in the ways the prior art was wrong, plus the new ones.
Record the citation and the measurement, so the next reader can check it rather than
trust it. A citation is a link the reader follows — the paper's arXiv or DOI page, an
official PDF, or the project's homepage or repository — never a bare title, a bare
`arXiv NNNN` id, or a venue alone.

**Credit what you borrow, by kind.** Code copied or translated from another project
names the project, file and version in a comment, and the project gets an entry in
`THIRD_PARTY_NOTICES.md` with its license text, in the same commit. An algorithm or a
design taken from a paper or a language is cited in the decision that uses it and
listed in
the Acknowledgements of `README.md`.

## Rules for this codebase

**Delete first, then build the replacement.** When a change replaces a form, a path or
a function, delete the old one before writing the new one, and let the build and tests
show every caller to migrate. Do not keep the old form as an alias, a deprecation, or a
second path: that is legacy code, and the project keeps none.

**"A parser is not a checker."** A file with a semantic error still parses;
exhaustiveness, the `main` boundary, and the union rules belong to the checker.
`ts-795b24`'s test list names this rule.

**"Prose with backticks, `$`, or `<` goes through a file or stdin,"** never a shell
substitution. Every brief that files a report relies on it.

**A grammar that is too NARROW is invisible to verification.** Holding one test
case per production proves each production is exercised, not that the language is big
enough to write real code in. Coverage cannot see it, mutation cannot see it, and no
differential against a generated parser would see it. Writing real code is the only
technique that found it, and it has found most of them.

**Emitted code optimises for speed and size first.** Runtime speed and bundle size
come first, then readable and writable Quill source. Readable emitted code is an
ideal, given up whenever it costs speed or size; a WebAssembly target is open where
it measurably serves those two (design.md#speed-and-size-first).

## Go specifics

- `gofmt -l <pkg>` prints nothing, and `go vet ./...` passes, before you report.
- After adding a regress case, run `go run ./cmd/quill-features -o doc/features.md`, then `script/safe-go-test.sh ./cmd/quill-features/...` (under 2 seconds) to confirm the table is current before the full gate.
- After a change that alters a gap count, run `go run ./cmd/quill-gaps -o doc/gaps.md`, and say in the commit body which counts changed and why.
- Tests run through `script/safe-go-test.sh`, which explains why in its header.
- `go.mod` is shared. Create it once; if it exists, leave it. It is four lines.

## Playground specifics

- `bun run test` in `playground/` runs the unit tests of the playground and of
  `runner-core/`. It is part of the full gate: run it with output teed, after the Go
  tests and before `bun run e2e`.
- `bun run e2e` in `playground/` runs the curated examples against a production
  build, in the browsers `e2e/playwright.config.ts` lists. It is part of the full gate:
  run it once, serially, with output teed, after the Go tests.
