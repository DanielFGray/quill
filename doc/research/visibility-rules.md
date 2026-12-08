# Visibility rules in Gleam and in Quill: which recorded bugs a compiler refuses

The deciding test of [beam-runtime.md](beam-runtime.md#recommendation), item 2. Measured
on 2026-12-08 with Gleam 1.19.2 (Erlang target, OTP 29) and this checkout's `quill`
(JS target). Every verdict below comes from `spike/visibility/check.sh`, which applies
each bug as a patch to a fresh copy of the correct program and runs the checker.

## Summary

**Both languages refuse the same recorded bugs, by the same mechanism.** tavern's recorded
access bugs fall into four kinds. Each language refuses three at compile time and
accepts the fourth:

| Kind | Recorded in tavern | Gleam | Quill |
| --- | --- | --- | --- |
| K1 caller reads a row by id with no scope | H1, and 11 web call sites | refused | refused |
| K2 caller reads the store directly | 2 web call sites | refused while the rows are a value only the trusted module holds | refused while the handler's signature states a closed row |
| K3 a write skips its decision | H2 | refused | refused |
| K4 the decision rule itself is wrong | H3 | accepted | accepted |

Every refusal in both columns rests on one idea: a trusted module owns the rows and
the decisions, and other modules cannot build the values that open them (an opaque
`Scope`, a private constructor, a fact only the trusted module introduces). Quill
states a decision as a fact (`requires canEdit(scope, id)`), and Gleam states it as an
opaque grant value. On these bugs the two are the same strength.

K2 is the one place the two differ, and neither refusal is complete. Each language
refuses the direct call under one discipline the programmer must keep, and each accepts
two ways round it (see "K2: the store" below). A read-only reviewer tried to strengthen
the Gleam side before the count; its findings are folded in below.

**Verdict for beam-runtime.md: the test does not favour Quill.** Gleam refuses every
recorded bug that Quill refuses, at about the same cost and with a trusted base of the
same size. The capability row's only edge is K2 on tavern's exact shape, an ambient
store in one package: Quill refuses it where a handler states a closed row, and Gleam
refuses it only by a design that never hands the web layer the store, which is
idiomatic Gleam anyway. Both accept two escapes round K2 and both accept H3. Claim (a)
of the counter-argument, "the capability row turns tavern's rule into a type error",
holds, and Gleam meets the same rule with tools it ships today.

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
| K2: a handler reads the token rows | `Unknown record field` (`Db` is opaque) | `row labels differ: expected visibility; found store` |
| K2open: as K2, with no signature on the handler | — | **accepted** |
| K2provide: the handler provides the store layer itself | — | **accepted** |
| K2foreign: the handler reads the rows through the host | **accepted** (`@external(erlang, "persistent_term", "get")`) | **accepted** (`import foreign` and `sync`) |
| H2 (K3): the edit writes with no decision | `Use of private value` (the `EditGrant` constructor) | `visibility.updateMessage requires canEdit(scope, id), which is not known here` |
| H3 (K4): the grant rule drops the overwrite check | **accepted**; warning `Unused private function` | **accepted** |

H3 fails the behaviour check in both languages ("grant of a role whose overwrite
exceeds the actor refused"), so a test finds it. No type finds it: the rule is code
inside the trusted module, and both languages trust that module to say what a grant
means.

### K2: the store

tavern's `Repo` is ambient: any module can call it, and several contexts do. The two
programs answer K2 in different ways.

**Gleam: never hand the web layer the store.** The rows live inside the trusted module
behind the opaque `Db`, so web code that holds a `Db` cannot read it (K2). The refusal
needs no annotation. It holds only while the store is a value and no public function
reads it raw. The reviewer compiled the shapes that break it:

- A shared store (several trusted modules read raw rows, as tavern's contexts do) makes
  the raw reads public. A phantom parameter (`Db(Trusted)` against `Db(Web)`) refuses
  a web call on a demoted handle ("Expected Db(Trusted), Found Db(Web)"), but any module
  can call the public `open()` and get a trusted one.
- An ambient store is out of reach of the type system: `@external` to
  `persistent_term:get` compiles in a web module (K2foreign).
- Separate packages, with web depending only on the context package: `import store`
  in web gives "warning: Transitive dependency imported ... In a future version of
  Gleam this may become a compile error". `gleam build --warnings-as-errors` exits 1 on
  a clean build, and exits 0 on the next build, because cached modules do not report
  their warnings again. `gleam check` has no such flag.
- `internal_modules` is not enforced: another package that imports an internal module
  compiles with no error and no warning.

**Quill: a closed row on every public handler.** The store is a public service, as
`Repo` is, and the handler's written row `{ visibility }` refuses a call to it (K2).
The checker infers rows for a function with no signature, so the refusal holds only
where the signature is written (K2open). A handler that can name the store's layer can
provide it locally and call it (K2provide): the local `provide` discharges the label,
and the closed row still holds. A host call through `import foreign` and `sync` adds
no label (K2foreign).

Each escape has a twin: Gleam's public `open()` and Quill's local `provide`; Gleam's
`@external` and Quill's `import foreign`. Each language's discipline is one rule a
reviewer must check by eye or by a text search, as tavern's `rg 'Repo\.'` test does:
"web never receives the store" in Gleam, "every public handler states its row" in
Quill. On tavern's own shape, one package with an ambient store, Quill's rule is the
one a compiler checks, but only where the programmer wrote it.

### Probes outside the record

Not counted in the verdict.

| Probe | Gleam | Quill |
| --- | --- | --- |
| P2: a decision made for one message used to edit another | refused by construction: the grant carries the message, so the edit cannot name a different one | refused: `requires canEdit(scope, MessageIdOf { value: 101 })`; known here is only `canEdit(scope, id)` |
| H3 with the rule split into stages, each minting a proof the grant consumes | dropping the overwrite stage: "Incorrect arity, Expected 3 arguments, got 2". A stage whose body ignores overwrites: accepted | not written; a second required fact gives the same split |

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

The Gleam program passes `db: Db` into each web function. Idiomatic Gleam would hand
the web layer a record of closures and no handle; the verdicts do not change, because
`Db` is opaque either way.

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

tavern's "Enforcement" section, at the design commit:

| Kind | tavern |
| --- | --- |
| K1 | runtime: each domain operation pattern-matches `%Scope{}`, so a missing scope crashes. Any module can build a `%Scope{}` literal, so a forged scope is not caught |
| K2 | a test runs `rg 'Repo\.' lib/tavern_web` and expects no match |
| K3 | the per-surface tests (a row the actor cannot view never appears in any response) |
| K4 | the same tests, and only for the cases they send |

Both typed versions move K1, K2 and K3 from tests and a text search to the compiler.
Neither moves K4.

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
- `_ <- e` in a do block is a parse error; a bare `e;` step is the form.
