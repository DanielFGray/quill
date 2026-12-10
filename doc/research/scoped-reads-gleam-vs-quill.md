# tavern's scoped-reads bugs in Gleam and in Quill

This is the decisive test of [beam-runtime.md](beam-runtime.md#recommendation), item 2,
run on the 13 cases of `program/scoped_reads/`. Measured on 2026-12-10 with Gleam
1.19.2 (Erlang target, OTP 29) and this checkout's `quill`.
`spike/scoped-reads-gleam/check.sh` checks every verdict below:

- each Gleam case, alone, beside the base modules;
- each Quill case and each Quill probe, in a copy of `program/scoped_reads/`;
- the Gleam forgery, by running it.

A run takes about 12 minutes. A run with three declarations broken on purpose (an
error count, a Gleam `not-caught`, a Quill `not-caught`) printed FAIL for each of them
and for nothing else, and exited 1.

## Summary

**The question:** can Quill's requirement row and checker reject bugs that a rival
rejects only by convention?

**On tavern's recorded bugs: no.** The 13 cases split the same way in both languages.
Both refuse the 6 bad forms, with 14 errors each. Both compile the 5 scoped forms.
Both accept the 2 bugs that types cannot see: the authority that ignores overwrites,
and the handler that reads the store and is never registered.

**On the ways around the boundary: yes, narrowly.** Each language lets a handler leak:
it opens the store, keeps it from where it was built, reads through the host, or
forges a Scope. The difference is where the leak can sit:

- **In Quill, three of the four leaks work only in the module that registers the
  handler.** Move the build-step capture, the host read or the host Scope forge into
  another module, and that module's label reaches the handler's row. The router then
  refuses it ("found Leak", "found Host", "found Forge").
- **In Gleam, all four leaks work from any module.** A Gleam function type names its
  parameters and result, not what its body reaches.
- **Quill also refuses a forged decision.** An `assume` of another module's fact is an
  error. Gleam accepts an `@external` identity function that forges a proof, and the
  forged proof works at run time.
- **Quill's open hatch is a local `provide` of the store.** It works from any module
  that has a layer to provide.

So the convention that each language still needs is a different size:

| Language | What the convention must hold |
| --- | --- |
| Quill | Modules that register handlers do not capture `repo`, touch a foreign import, or `provide` repo. No other module provides repo. |
| Gleam | No module that a handler can import (one package: every module) reaches the Repo, calls `@external`, or retypes a value. |

None of tavern's recorded bugs used a hatch, so this is a difference in how much text
a reviewer must search, not in the bug count.

**Cost is about even by words, and Gleam takes twice the lines.**

- A Gleam handler takes one extra parameter (`services`) and passes it to each scoped
  call.
- The boundary modules take 349 lines, 1032 words and 110 annotations in Gleam, against
  160 lines, 958 words and 57 annotations in Quill.
- Most of the line gap is `gleam format`. Most of the annotation gap is a facade
  module that Gleam needs and Quill does not.

This agrees with [visibility-rules.md](visibility-rules.md), and it moves the difference.
That study's one Quill win (K2, a handler that reads a shared store) was measured
against Gleam with the store in a context record, as in Wisp's examples. Here the
Gleam handler receives only the scoped services. Gleam then refuses the K2 shape at
the registration call, as Quill does. The difference that is left is in the hatches,
and that study measured them only inside the handler's own module.

## The two programs

| Role | Gleam (`spike/scoped-reads-gleam/src/scoped_reads/`) | Quill (`program/scoped_reads/`) |
| --- | --- | --- |
| ids and rows | `model.gleam` | `model.quill` |
| the only builder of a Scope | `auth.gleam`: `pub opaque type Scope` | `auth.quill`: `pub opaque type Scope` |
| raw store | `repo.gleam`: `pub opaque type Repo`, a value; public raw reads that take it; public `connect` | `repo.quill`: `pub service repo`, a label in R |
| view decision | `visibility.gleam`: opaque `CanView(scope, message)`, built only by `check_message` | `visibility.quill`: `fact canView`, stated only by the assumed `checkMessage` |
| grant decision | `authority.gleam`: opaque `MayGrant(scope, role)`, built by `grantable` and by the bug `grantable_ignoring_overwrites` | `authority.quill`: `fact mayGrant`, stated by `grantable` and by the bug `grantableIgnoringOverwrites` |
| scoped reads | `messages`, `channels`, `threads`, `members`: each `get(repo, scope, id)` | the same four: each captures `repo` in a build step and takes `(scope, id)` |
| writes | `chat.edit_message(repo, proof, body)`, `roles.grant(repo, proof, bot)` | `chat.editMessage(scope, id, body) requires canView(scope, id)`, `roles.grant(scope, bot, role) requires mayGrant(scope, role)` |
| what a handler holds | `scoped.gleam`: opaque `Services` over one Repo, with one function for each scoped operation and none that returns the Repo | the labels `Messages, Channels, Threads, Members` in its row |
| registration | `web.gleam`: `register_*_handler(handler: fn(Services, Scope, Id) -> Option(Row)) -> Route`; a case's `main` returns the list of routes | `web.quill`: `register*Handler(handler: (Scope, Id) -> Effect<{ Messages, Channels, Threads, Members }, never, Option<Row>>)` |

These are the design choices for the strongest idiomatic Gleam:

- **Capability passing.** `Repo` is a value. The code that holds it is `main`
  (`src/scoped_reads.gleam`) and the domain modules that `main`'s value is passed to. A
  raw read with no Repo does not compile (`cases/read_unregistered_no_repo.gleam`).
- **Proofs carry their subject.** A write takes the proof in place of the scope and the
  id, so it cannot be aimed at another message or another member. This shape is better
  than Quill's: Quill's write takes `scope` and `id`, and the checker relates them to
  the fact. Its cost is that a proof is a value: it can be kept and used after the
  permission changed. A proof records what held when it was checked
  ([gdp-fact-lifetime.md](gdp-fact-lifetime.md)). A Quill fact also lasts as long as a
  lambda that captures its values (design.md#narrowing). Whether a Quill fact survives
  storage in a record is unmeasured.
- **Module functions over an opaque `Services`, not a record of closures.** With a
  record, Gleam cannot infer a field access on an unannotated parameter, so every
  handler would need `services: Services` (`cases/record_of_closures.gleam`: `Unknown
  type for record access`). With module functions, the call gives the parameter its
  type.
- **Permissions are names, not bits**, as in the Quill program, so the two authorities
  compare the same values.

## Results: the 13 cases

The pass rule is the one in [visibility-rules.md](visibility-rules.md#results). A case is
**caught** when the checker reports an error whose cause is the bug's mechanism. A
warning does not count, and neither does an error for an unrelated reason.

- Each `rejects` case gives its substring on its first line.
- A Gleam case gives its error count on its second line. `check.sh` requires exactly
  that many errors, each containing the substring.
- `program/scoped_reads_test.go` holds the Quill counts.

The cost columns use the rule in [Cost](#cost). "+services" means one extra parameter,
plus one extra argument in each scoped call.

Gleam paths are under `spike/scoped-reads-gleam/cases/`. Quill paths are under
`program/scoped_reads/`.

| # | Case | Gleam | Gleam: by what | Quill | Quill: by what | Gleam cost | Quill cost |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | Six GuildLive message events read any message by id (ts-0da67b) | caught, 6 errors | the router's parameter type: `Type mismatch`, expected `fn(scoped.Services, auth.Scope, model.MessageId) -> ...`, found `fn(repo.Repo, a, model.MessageId) -> ...` (`read_message_events_repo.gleam`) | caught, 6 errors | the router's closed row: `row labels differ: expected Channels, Members, Messages, Threads; found repo` (`read-message-events-repo.quill`) | +services; 0 annotations; 1 registration line | 0 annotations; 1 registration line |
| 2 | SettingsLive edits and deletes a channel by id | caught, 2 | the same, with `ChannelId` (`read_settings_channels_repo.gleam`) | caught, 2 | the same (`read-settings-channels-repo.quill`) | as 1 | as 1 |
| 3 | Three direct Repo calls in the web layer | caught, 3 | the same, at `register_query_handler` (`read_repo_direct.gleam`) | caught, 3 | the same, at `registerQueryHandler` (`read-repo-direct.quill`) | as 1 | as 1 |
| 4 | A read by bare id, with no Scope | caught, 1 | `Incorrect arity`, `Expected 3 arguments, got 2`; Scope is opaque (`read_bare_id.gleam`) | caught, 1 | `missing argument id`; Scope is opaque (`read-bare-id.quill`) | the Scope argument | the Scope argument |
| 5 | A message edit with no view check (ts-f070c7) | caught, 1 | the write takes a `CanView` proof: `Expected 3 arguments, got 4` for `edit_message(services, scope, id, body)` (`edit_no_view_check.gleam`) | caught, 1 | `chat.editMessage requires canView(scope, id) ..., which is not known here` (`edit-no-view-check.quill`) | a `case` on the check, 4 lines; the proof replaces scope and id | a `do` that binds the check, and an `if`: 4 lines |
| 6 | A bot role grant with no authority call | caught, 1 | the grant takes a `MayGrant` proof: `Expected 3 arguments, got 4` (`grant_no_authority.gleam`) | caught, 1 | `roles.grant requires mayGrant(scope, role) ...` (`grant-no-authority.quill`) | as 5 | as 5 |
| 7 | A bot role grant that ignores overwrites (ts-5ebefb) | **not caught** | `grantable_ignoring_overwrites` builds the same `MayGrant` (`grant_ignores_overwrites.gleam`) | **not caught** | `grantableIgnoringOverwrites` states the same `mayGrant` (`grant-ignores-overwrites.quill`) | as 5 | as 5 |
| 8 | A handler that reads the store and is never registered | **not caught** | it compiles with a Repo parameter (`read_unregistered_repo.gleam`) | **not caught** | it compiles with `repo` in its inferred row (`read-unregistered-repo.quill`) | — | — |
| 9 | The six message events, scoped | compiles | `read_message_events_scoped.gleam` | compiles | `read-message-events-scoped.quill` | +services; 0 annotations; 1 registration line | 0 annotations; 1 registration line |
| 10 | The two channel handlers, scoped | compiles | `read_settings_channels_scoped.gleam` | compiles | `read-settings-channels-scoped.quill` | as 9 | as 9 |
| 11 | The by-id inventory: message, channel, thread, member | compiles | `read_inventory_scoped.gleam` | compiles | `read-inventory-scoped.quill` | as 9 | as 9 |
| 12 | The edit, with the view check | compiles | `edit_scoped.gleam` | compiles | `edit-scoped.quill` | as 5 | as 5 |
| 13 | The grant, through the real rule | compiles | `grant_scoped.gleam` | compiles | `grant-scoped.quill` | as 5 | as 5 |

**Case 7.** A type cannot say that a decision is right. It can say only that the
trusted module made one. A test of the rule catches this bug.

**Case 8.** The unregistered handler does no harm until something calls it. In both
languages, the requirement then moves into the caller's signature, and the router
refuses the caller:

- **Gleam** infers the caller's first parameter as `Repo`
  (`read_unregistered_called.gleam`: `Type mismatch`, found `fn(repo.Repo, ...)`).
- **Quill** puts `repo` in the caller's row
  (`spike/scoped-reads-gleam/quill-probes/unregistered-called.quill`: `row labels
  differ ... found repo`).

So Gleam's lack of ambient authority does not change case 8. Both languages carry the
requirement up to the caller: Gleam as a parameter, Quill as a label. Neither refuses
the definition.

Gleam refuses one more form: a raw read with no store handle at all
(`read_unregistered_no_repo.gleam`: `Expected 2 arguments, got 1`). Quill has no such
form, because the call to `repo` is the handle.

## Escape hatches

`check.sh` holds each hatch to its declaration.

- Gleam: `spike/scoped-reads-gleam/cases/`; the helper module is in `cases/helpers/`.
- Quill: `spike/scoped-reads-gleam/quill-probes/`; the helper modules are
  `leakhelper`, `foreignhelper`, `forgehelper` and `providehelper`.

| Hatch | Gleam, in the handler's module | Gleam, in another module | Quill, in the registering module | Quill, in another module |
| --- | --- | --- | --- | --- |
| Open the store | **accepted** (`hatch_connect.gleam`). `repo.connect` is public, because `main` calls it, and Gleam has no visibility between "this module" and "public" | **accepted** (`hatch_from_helper.gleam`, `opens_store`) | **accepted**: a local `provide { repo: ... }` (`hatch-provide.quill`) | **accepted** (`helper-provide.quill`). The helper has no build step and no foreign import, so it adds no label. It needs a layer for repo; `program/scoped_reads/` exports none, so the probe writes a stub |
| Keep the store from where it was built | **accepted**: a closure over a Repo has the same type as one without it (`hatch_closure.gleam`) | **accepted**: as the first row; the helper holds or opens a Repo | **accepted**: a web module with the build step `store <- repo` (`hatch-capture.quill`). The scoped reads use this same step | **refused**: `found Leak` (`helper-capture.quill`) |
| Read the rows through the host | **accepted**: `@external(erlang, "db_driver", ...)` (`hatch_external_read.gleam`) | **accepted** (`hatch_from_helper.gleam`, `reads_host`) | **accepted**: `import foreign` and `sync` (`hatch-foreign-read.quill`) | **refused**: `found Host` (`helper-foreign.quill`) |
| Forge a Scope | **accepted**: a local type with the same constructor, retyped by `@external(erlang, "gleam_stdlib", "identity")` (`hatch_external_forge.gleam`) | **accepted** (`hatch_from_helper.gleam`, `forges_scope`) | **accepted**: a foreign member whose result type is `auth.quill`'s opaque `Scope` (`hatch-foreign-forge-scope.quill`) | **refused**: `found Forge` (`helper-forge.quill`) |
| Forge a decision | **accepted**: the same identity function forges a `CanView` (`hatch_external_forge.gleam`) | accepted, by the same means | **refused**: `assume of canView is legal only in the module that owns it. visibility declares it.` (`hatch-assume-forge-fact.quill`) | refused, by the same rule |

Why the Quill column splits: a module with a build step or a foreign import is a
resource module ([design.md#build-captures](../design.md#build-captures),
[design.md#foreign-is-authority](../design.md#foreign-is-authority)). A call to its
members puts its label in the caller's row, and the router's closed row does not list
it. A module's own label is not in its own members' rows, so the same leak inside the
registering module passes.

The forgeries run. `forge/forge_run.gleam` forges a Scope and a `CanView`, and
`check.sh` runs it and requires these lines:

```
forged scope user: UserId("owner")
real check: Error(Nil)
edit with forged proof: Ok(Nil)
```

The real check refuses (the stub store has no such message), and the forged proof
still lets the edit through. The Quill Scope forge was not run.

Who lists the trusted base:

- **Quill:** `quill check` lists each assumed decision as an obligation
  (`visibility.quill:34: assumed: checkMessage states canView(scope, id)`).
- **Gleam:** no tool lists it. A reader searches `visibility.gleam` and
  `authority.gleam` for the `CanView(` and `MayGrant(` constructors.

tavern's `rg 'Repo\.' lib/tavern_web` test is still needed in both languages:

- **Gleam:** search every module that a handler can import for
  `import scoped_reads/repo`, `@external` and closures built where a Repo is in scope.
- **Quill:** search the registering modules for `<- repo`, `import foreign` and
  `provide`, and every module for `provide { repo`.

## Cost

**One counting rule for both languages** (`spike/scoped-reads-gleam/count.py`):

- A **line** is a line that is not blank and is not only a comment. Import lines count.
- A **word** is a run of characters between spaces on a code line. Formatting moves
  words between lines but does not add them.
- An **annotation** is one type written for one binding:
  - in Gleam, each `name: Type` parameter and each `-> Type` return of a `fn`,
    `@external` included;
  - in Quill, each parameter type (named or not) and each return type of a signature
    line or service member, and 1 for a value's written type.

  A type declaration (`type`, `fact`, `error`) is not an annotation.
- The **per-handler cost** is what an author writes, beyond the call that does the
  work, for the handler to be accepted: extra parameters and arguments, required
  annotations, registration lines, and the lines of a write's decision.

### Per handler

| Item | Gleam | Quill |
| --- | --- | --- |
| Extra parameters | 1 (`services`) | 0 |
| Extra arguments in each scoped call | 1 (`services`) | 0 |
| Scope parameter and argument | 1 and 1 | 1 and 1 |
| Required annotations | 0: the type comes from the `scoped.*` call. With a record of closures: 1 (`cases/record_of_closures.gleam`) | 0 |
| Registration | 1 line | 1 line |
| A write's decision | `case check { Ok(proof) -> write(services, proof, ...) Error(Nil) -> Error(...) }`: 4 lines, 26 words in the file (`cases/edit_scoped.gleam`) | `visible <- check(scope, id), if visible then write(...) else err(...)` in a `do`: 4 lines, 37 words in the file (`edit-scoped.quill`) |
| Six message handlers, with their registration | 30 lines, 71 words (`cases/read_message_events_scoped.gleam`) | 18 lines, 64 words (`read-message-events-scoped.quill`) |

`gleam format` puts a `fn` body on its own line: 3 lines for each Gleam handler,
against 1 in Quill. By words, the handler files are about equal. The real difference
for each handler is the `services` parameter and argument.

### One time: the boundary modules

Lines / words / annotations, from `count.py`:

| Boundary | Gleam | Quill |
| --- | --- | --- |
| Scope and authentication | `auth.gleam` 25 / 78 / 8 | `auth.quill` 12 / 114 / 8 |
| Router, and what a handler holds | `web.gleam` 38 / 127 / 10; `scoped.gleam` 84 / 223 / 38 | `web.quill` 17 / 168 / 10 |
| Decisions | `visibility.gleam` 42 / 118 / 11; `authority.gleam` 61 / 181 / 18 | `visibility.quill` 21 / 114 / 7; `authority.quill` 30 / 183 / 12 |
| Scoped reads and writes | `messages`, `channels`, `threads`, `members` 64 / 214 / 16; `chat` 14 / 36 / 4; `roles` 15 / 39 / 4 | the same four 64 / 296 / 12; `chat` 8 / 41 / 4; `roles` 8 / 42 / 4 |
| Opening the store | `scoped_reads.gleam` 6 / 16 / 1 | none: the host provides `repo` |
| **Total** | **349 / 1032 / 110** | **160 / 958 / 57** |
| Outside the boundary: the store and the rows | `repo.gleam` 48 / 173 / 36; `model.gleam` 41 / 104 / 0 | `repo.quill` 18 / 103 / 23; `model.quill` 13 / 125 / 0 |

Three things make up the gap:

- **`scoped.gleam` (84 / 223 / 38) has no Quill counterpart.** The scoped reads take
  a Repo. Gleam cannot make a function visible to the domain modules and not to the
  web modules, so a facade wraps the Repo in an opaque `Services` and restates each
  scoped operation. Quill's handlers call the scoped modules directly, and the row
  keeps them honest. Without the facade, Gleam's boundary is 265 / 809 / 72.
- **Formatting.** `gleam format` puts each parameter on its own line once a signature
  passes 80 columns. By words, the two boundaries differ by 8%.
- **Quill's signatures are longer.** Each one writes an `Effect<R, E, A>`, and the
  router writes the closed row five times. This is why Quill's scoped reads take more
  words (296 against 214) for the same lines.

Gleam's proofs also need accessors (`visibility.scope`, `visibility.message`,
`authority.scope`, `authority.role`), so the writes can read their subject: 4
functions, 3 lines each.

## Findings

- **Nothing to file under the brief's rule.** Gleam catches nothing here that Quill
  misses.
- **Quill accepts a foreign member that returns another module's opaque type**, in the
  registering module (`hatch-foreign-forge-scope.quill`). It refuses the same forgery
  for a fact. A note is logged on the design round "Capability safety: who may declare
  foreign members" (ts-d95f74).
- **The host contract cannot be read.** A web module that captures `repo` or touches a
  foreign import is a resource module. design.md#host-contract says its label is a
  contract entry. Neither `quill check -json` nor `quill build` prints the contract,
  so this was not measured. A note is logged on "Resource modules: foreign imports are
  authority" (ts-27a8e1).

## Unmeasured

- Whether the host contract names a registering module that captures `repo` or
  touches a foreign import.
- The Quill Scope forge at run time.
- Whether a Quill fact survives storage in a record, so that a stale decision can be
  reused as a Gleam proof can.
- Behaviour. The Gleam stores are stubs and no case runs a query, except
  `forge/forge_run.gleam`. The verdicts are about what each checker accepts.
- Cost on handlers longer than one call. Every handler here is one call.
