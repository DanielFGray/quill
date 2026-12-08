# Visibility rules in Gleam and in Quill: which recorded bugs a compiler refuses

The deciding test of [beam-runtime.md](beam-runtime.md#recommendation), item 2. Measured
on 2026-12-08 with Gleam 1.19.2 (Erlang target, OTP 29) and this checkout's `quill`
(JS target). The verdicts on the two main programs come from
`spike/visibility/check.sh`, which applies each bug as a patch to a fresh copy of the
correct program and runs the checker. The Gleam layouts beyond the main program come
from `spike/visibility/probes/run.sh`.

## Summary

**Quill wins narrowly, on one kind of bug, and only where the programmer writes a
signature.** tavern's recorded access bugs fall into four kinds:

| Kind | Recorded in tavern | Gleam | Quill |
| --- | --- | --- | --- |
| K1 caller reads a row by id with no scope | H1, and 11 web call sites | refused | refused |
| K2 caller reads a store that several trusted modules share | 2 web call sites | **accepted** in one package; warned across packages | refused where the handler's signature states a closed row |
| K3 a write skips its decision | H2 | refused | refused |
| K4 the decision rule itself is wrong | H3 | accepted | accepted |

K1 and K3 tie, by the same mechanism: a trusted module owns the rows and the
decisions, and other modules cannot build the values that open them (an opaque
`Scope`, a private constructor, a fact only the trusted module introduces). Quill
states a decision as a fact (`requires canEdit(scope, id)`), and Gleam states it as an
opaque grant value. K4 ties the other way: neither compiler can see that a rule is
incomplete.

K2 is the difference. tavern's `Repo` is shared by several contexts, so its raw reads
are public. Idiomatic Gleam hands each handler the connection in a context record, as
Wisp's database example does, and a public raw read on that connection compiles. Quill
refuses the call where the handler states the closed row `{ visibility }`. Both
languages accept a handler that opens the store itself, and both accept a host call
that reads it. When the store is private to one trusted module, K2 ties.

The pass rule, fixed before either program was written, says Quill adds something
only if it refuses a recorded bug that the strongest Gleam layout does not, with a
trusted base no larger. K2 meets that rule: the trusted bases are the same size, and
Gleam's strongest layout (separate packages) only warns. The win is narrow: 2 of the
recorded call sites, conditional on a signature the checker does not demand, and
matched by a design rule ("the web layer never receives the store") that Gleam code
can keep by hand.

## The program

tavern is an Elixir and Phoenix chat server
([DanielFGray/tavern](https://github.com/DanielFGray/tavern)). Its design record
[docs/design/scoped-reads.md](https://github.com/DanielFGray/tavern/blob/develop/docs/design/scoped-reads.md)
requires that every read and write of chat data takes a `Scope`, and that one module
makes every access decision. Its "Why" section names the bugs that rule answers.

`spike/visibility/` writes the rules twice, with the same four modules:

| Module | Role | Gleam | Quill |
| --- | --- | --- | --- |
| model | ids and rows | `src/vis/model.gleam` | `model.quill` |
| visibility | holds the rows, makes every decision, builds `Scope` and proofs. Trusted | `src/vis/visibility.gleam` | `visibility.quill` |
| chat | domain operations. Untrusted | `src/vis/chat.gleam` | `chat.quill` |
| web | one function per event or request. Untrusted | `src/vis/web.gleam` | `web.quill` |

The rules: a member sees a channel when their roles allow View after the channel's
overwrites (and the parent's); a row the scope may not see answers as a missing row; an
edit needs the message to be visible and the actor not timed out; a bot role grant
needs Manage Roles, a role below the actor's top role, and no overwrite on that role
that allows more than the actor has in that channel.

Both programs pass the same eight behaviour checks (`gleam run` in `gleam/`; `quill test
-runtime runtime/js/index.js spike/visibility/quill/web_test.quill`).

Gleam keeps permissions as bits, as tavern does. Quill has no bitwise operators (task
"Int32, UInt32, BigInt, and the boolean, integer and bitwise operators"), so its
permissions are a union `View | Send | ManageRoles | ManageBots` in lists. No verdict
depends on the representation.

## The recorded bugs

From tavern's fix commits, not from the design record's summary:

- **H1** [cecdab1](https://github.com/DanielFGray/tavern/commit/cecdab1) "act only on
  messages in the open conversation": web message, reaction and thread events loaded a
  message by the client's id with no view check.
- **H2** [93322f7](https://github.com/DanielFGray/tavern/commit/93322f7) "require view
  access and no timeout to edit a message": `Chat.update_message` wrote with no check.
- **H3** [f630189](https://github.com/DanielFGray/tavern/commit/f630189) "refuse bot
  role grants whose channel overwrites exceed the actor": the grant rule ignored
  channel overwrites.
- **The inventory.** The design record counts 7 unscoped by-id call sites and 3 direct
  `Repo` calls in the web layer, with no method recorded. A recount with `rg` at
  [d301984](https://github.com/DanielFGray/tavern/commit/d301984) (the parent of the
  design commit) over `lib/rfchat_web` for `Repo.`, `get_*!(` and
  `get_message_in_channels` finds 11 unscoped reads and 2 `Repo` calls. That search
  misses reads whose names do not end in `!`.

These fall into four kinds. K1: a caller calls an unscoped read (H1 and the 11 sites).
K2: a caller reads the store directly (the 2 `Repo` calls). K3: a write skips its
decision (H2). K4: the decision rule is wrong (H3). Each kind is one variant per
language in `spike/visibility/bugs/<language>/`, written as the smallest diff that
reproduces it.

## Results

The pass rule was fixed before either program was written. A variant is **refused**
when the checker reports an error whose cause is the bug's mechanism. A Gleam warning
does not count as a refusal. An error for an unrelated reason does not count. Output of
`check.sh`:

| Variant | Gleam | Quill |
| --- | --- | --- |
| correct program | clean, 0 warnings | clean, 0 warnings |
| H1 (K1): the handler calls the raw by-id read | `Use of private value` (`raw_message`) | `S15: import names a binding that is not pub` (`rawMessage`) |
| K1: a context builds a scope that sees everything | `Use of private value` (the `Scope` constructor) | `Scope is opaque: only visibility builds or reads it` |
| K2 (all variants) | see "K2: the store" below: the two programs keep the store in different layouts, so the rows are set out by layout there | |
| H2 (K3): the edit writes with no decision | `Use of private value` (the `EditGrant` constructor) | `visibility.updateMessage requires canEdit(scope, id), which is not known here` |
| H3 (K4): the grant rule drops the overwrite check | **accepted**; warning `Unused private function` | **accepted** |

H3 fails the behaviour check in both languages ("grant of a role whose overwrite
exceeds the actor refused"), so a test finds it. No type finds it: the rule is code
inside the trusted module, and both languages trust that module to say what a grant
means.

### K2: the store

tavern's `Repo` is ambient: any module can call it, and several contexts do. The main
programs keep the rows private to the trusted module, where K2 ties. The shared store
is the recorded shape, and `probes/` compiles it in Gleam.

| Layout | Variant | Gleam | Quill |
| --- | --- | --- | --- |
| rows private to the trusted module | the handler reads the rows (main programs) | refused: `Unknown record field` (`Db` is opaque) | refused: a raw read cannot be imported (`S15`, as H1) |
| shared store, one package | the handler holds the store and reads it raw (Gleam `shared-handle`; Quill `K2`) | **accepted** | refused: `row labels differ: expected visibility; found store` |
| | as above, with no signature on the handler (Quill `K2open`) | — | **accepted** |
| | the handler opens the store itself (Gleam `shared-open`; Quill `K2provide`) | **accepted** | **accepted** |
| | the handler reads the rows through the host (`K2foreign`) | **accepted** (`@external` to `persistent_term:get`) | **accepted** (`import foreign` and `sync`) |
| shared store, separate packages | web depends only on the context package and imports the store anyway (`packages`) | warning `Transitive dependency imported`, exit 0 | — |

**Gleam.** A handler that holds the connection can call any public function that takes
it. That is the idiomatic layout: Wisp's database example puts the connection in a
`Context` record and its handlers call `tiny_database.list(ctx.db)`
([web.gleam](https://github.com/gleam-wisp/wisp/blob/ec49f3f4ef20beabf7340ecf97ce032b76dcc795/examples/src/using_a_database/app/web.gleam),
[people.gleam](https://github.com/gleam-wisp/wisp/blob/ec49f3f4ef20beabf7340ecf97ce032b76dcc795/examples/src/using_a_database/app/web/people.gleam)).
A layout that hands the web layer only closures removes the handle, but the public
`open()` is still one call away. Separate packages come closest: the import draws
"warning: Transitive dependency imported ... In a future version of Gleam this may
become a compile error". `gleam build --warnings-as-errors` exits 1 on a clean build
and 0 on the next one, because cached modules do not report their warnings again.
`gleam check` has no such flag. `internal_modules` is not enforced: the web package
imports `store/internal` with no error and no diagnostic of its own.

**Quill.** The store is a public service, and the handler's written row refuses a call
to it. The checker infers rows for a function with no signature, so the refusal holds
only where the signature is written. A handler that can name the store's layer can
provide it locally and call it: the local `provide` discharges the label, and the
closed row still holds. A host call adds no label.

Each escape has a twin: Gleam's public `open()` and Quill's local `provide`; Gleam's
`@external` and Quill's `import foreign`. tavern's `rg 'Repo\.'` test is the
baseline both still need for the escapes.

### Probes outside the record

Not counted in the verdict.

| Probe | Gleam | Quill |
| --- | --- | --- |
| P2: a decision made for one message used to edit another | not expressible: `update_message` takes the grant and no id, and the grant carries the message. Not compiled | refused: `requires canEdit(scope, MessageIdOf { value: 101 })`; known here is only `canEdit(scope, id)` |
| H3 with the rule split into stages, each minting a proof the grant consumes (`probes/gleam-staged`) | the grant skips the overwrite stage: `Incorrect arity`. The overwrite stage ignores its rule: accepted | not written; a second required fact gives the same split |

The staged layout refuses "a stage was not called", not "a stage is incomplete". H3 was
a rule written without the overwrite stage, so the knowledge the bug lacked is the
knowledge the stage list would need. It moves the bug; it does not refuse it.

## Cost

Code lines (no blanks, no comments) and words, from `spike/visibility/`:

| Module | Gleam lines | Gleam words | Quill lines | Quill words |
| --- | --- | --- | --- | --- |
| model | 34 | 117 | 13 | 137 |
| visibility (trusted) | 194 | 678 | 109 | 747 |
| chat | 37 | 108 | 17 | 135 |
| web | 38 | 129 | 24 | 223 |

The Gleam program passes `db: Db` into each web function, as Wisp passes its
context. Its verdicts hold because `Db` is opaque and no raw read is public.

`gleam format` puts one argument on a line, which accounts for most of the line gap;
Quill takes 10 to 73% more words in every module. Quill's
extra words are mostly the 9 closed-row signatures in chat and web.

The trusted base is the same size. Quill: one `assume` layer, whose two decisions
(`mayEdit`, `mayGrant`) are the obligations `quill check` lists, and one place that
builds a `Scope`. Gleam: two functions that build a grant (`authorize_edit`,
`authorize_bot_roles`) and one that builds a `Scope`. Quill lists its obligations
itself; in Gleam a reader finds them by searching the trusted module for the
constructors.

## The baseline: tavern's Elixir today

tavern's "Enforcement" section, at the design commit
[0ee4f60](https://github.com/DanielFGray/tavern/commit/0ee4f60) (the web folder was
`lib/rfchat_web` then):

| Kind | tavern |
| --- | --- |
| K1 | runtime: each domain operation pattern-matches `%Scope{}`, so a missing scope crashes. Any module can build a `%Scope{}` literal, so a forged scope is not caught |
| K2 | a test runs `rg 'Repo\.'` over the web folder and expects no match |
| K3 | the per-surface tests (a row the actor cannot view never appears in any response) |
| K4 | the same tests, and only for the cases they send |

Both typed versions move K1 and K3 from tests to the compiler. Quill moves K2 too,
where signatures are written. Neither moves K4.

## What the program found in Quill

- A pure function's refined result does not narrow, for `bool where b -> b => P` or for
  an `Option` payload (task "A pure function's refined result does not narrow"). The
  program had to put each decision behind a service member bound with `<-`, where
  narrowing works.
- A refinement on an `Option` payload is lost in a match (task "A refinement on an
  Option payload is lost in a match").
- No bitwise operators (task "Int32, UInt32, BigInt, and the boolean, integer and
  bitwise operators").
- No `Array.contains` and no `Option.filter`; a missing namespace member is reported as
  "record has no such field" (task "Prelude: Array.contains and Option.filter").
- `_ <- e` in a do block is a parse error that names the capture rule; a bare `e;` step
  is the form (task "Do block: `_ <- e` is a parse error that names the capture rule").
