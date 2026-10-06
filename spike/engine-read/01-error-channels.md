# Error channels at their use sites

Program: `~/build/gametests/noneuclid`. Scope for "the engine": `src/` (application).
Tools and `vendor/` are noted separately and are not treated as product boundaries.

## Inventory (commands)

Tagged errors declared in `src/` (eighteen):

```text
rg -n 'Schema\.TaggedError' ~/build/gametests/noneuclid/src --type ts | wc -l
# → 18
```

Files: `src/ecs/entity.ts` (3), `src/api/schema.ts` (11), `src/shell/errors.ts` (3),
`src/build/bundle.ts` (1).

`catchTag` call sites in `src/` (eight — every line was read in full):

```text
rg -n 'catchTag' ~/build/gametests/noneuclid/src --type ts
```

| # | File:line | API | Tag(s) | Role |
|---|-----------|-----|--------|------|
| 1 | `src/main.ts:160` | `Effect.catchTag` | `BootPayloadInvalid`, `WebGL2Unavailable` (array) | Discharge to DOM fatal UI |
| 2 | `src/main.ts:166` | `Effect.catchTag` | `AppMissing` | Discharge to `document.body` |
| 3 | `src/server/store.ts:204` | `Effect.catchTag` | `SqlError` | Remap → `StoreFailed` |
| 4 | `src/server/store.ts:340` | `Effect.catchTag` | `SqlError` | Remap → `StoreFailed` |
| 5 | `src/server/store.ts:383` | `Effect.catchTag` | `SqlError` | Remap → `StoreFailed` |
| 6 | `src/shell/server-updates.ts:111` | `Stream.catchTag` | `LevelNotFound` | Log + drain; leave other stream errors for retry |
| 7 | `src/devtool/editor/save.ts:22` | `Effect.catchTag` | `RpcClientError` | Remap → `SaveRequestFailed` |
| 8 | `src/devtool/editor/save-tunables.ts:22` | `Effect.catchTag` | `RpcClientError` | Remap → `SaveRequestFailed` |

That is more than the six known as of 2026-10-01: this read finds eight in `src/`.
No site was skipped.

Also present, and read, but not `catchTag`: broad `Effect.catch` at
`src/devtool/layer.ts:31`, `src/devtool/editor/editor.ts:1058`,
`src/devtool/editor/editor.ts:1069`, and `src/build/main.ts:80`. These matter for
the "checked row" question even though they are not tag catches.

Outside `src/` (not counted above): `tools/e2e.ts:126`, `tools/pre-push-gate.ts:160`,
`vendor/effect-machine/src/actor-host.ts:156`.

### Negative claims (with positive control)

- `catchTags` (plural) in `src/`: `rg -n 'catchTags' …/src --type ts` → exit 1, no hits.
  Same command family returns hits for `catchTag` (eight lines above). Claim: **absent**.
- `dual(` in `src/`: `rg -n '\bdual\b' …/src --type ts` → exit 1.
  Same pattern hits `vendor/effect-machine/src/internal/runtime.ts` (`dual(2, …)`).
  Claim: **absent from application src**; present in vendored machine runtime.

## How channels are built (not only caught)

Read in full: `src/ecs/schedule.ts`, `src/ecs/entity.ts`.

- `Schedule.build(): Effect.Effect<Schedule<E, R>, DuplicateStepName>` — precise single-tag E.
- `applyDeferred(): Schedule<E | EntityExists, R>` — unioned into the schedule's E parameter.
- `system<E2, R2>(…): Schedule<E | E2, R | R2>` — generic threading.

These tags are **constructed and threaded**; they are not discharged by `catchTag` in
`src/`. Tests flip them (`src/ecs/ecs.test.ts`). The product UI boundaries catch a
different set (shell + store + RPC).

## Each boundary site under a checked error row

Premise: the handler may only name cases present in the residual error row (Quill design.md#checked-error-boundary /
checked catch). Judgement: clearer / the same / worse.

### 1–2. `main.ts:160` and `main.ts:166` — page entry

Read in full. Session is provided under `SessionLive`; mount is outside it.

```155:171:~/build/gametests/noneuclid/src/main.ts
const program = Effect.scoped(
  Effect.gen(function* () {
    const app = yield* AppMount
    yield* runSession(app).pipe(
      Effect.provide(SessionLive),
      Effect.catchTag(['BootPayloadInvalid', 'WebGL2Unavailable'], (error) =>
        Effect.sync(() => renderFatal(app, error.message)),
      ),
    )
  }).pipe(Effect.provide(AppMountLive)),
).pipe(
  Effect.catchTag('AppMissing', (error: AppMissing) =>
    Effect.sync(() => {
      document.body.textContent = error.message
    }),
  ),
)
```

- Line 160 already names both residual session-boot tags and shares one handler
  (`error.message` → fatal `<pre>`). Under a checked row: **the same** (possibly
  slightly clearer if the type forbids a third unnamed tag). The shared body is
  intentional: both are "show message on `#app`".
- Line 166 is a separate catch because `AppMissing` is produced by `AppMountLive`
  before `#app` exists, so the handler cannot use `renderFatal(app, …)`. Under a
  checked row: **clearer** — the split is forced by where the value lives, and the
  row makes that residual visible.

### 3–5. `store.ts:204`, `:340`, `:383` — SqlError remapped three times

Read in full around each site. Pattern:

```text
sql.withTransaction(…).pipe(
  Effect.catchTag('SqlError', (error) => Effect.fail(mapSql(dbPath)(error)))
)
```

Inner SQL already uses `Effect.mapError(mapSql(dbPath))` on most statements
(`rg -n 'mapSql|catchTag' store.ts` shows ~18 `mapError` uses plus these three
`catchTag`s). The outer `catchTag` covers `SqlError` that still escapes from
`withTransaction` itself (library combinator), not from the mapped statements.

Under a checked row: **the same**. Remapping is domain translation
(`SqlError` → `StoreFailed`), not UI discharge. Naming `SqlError` once per
transaction boundary is exactly what a checked catch wants. Forcing four named
arms would not apply — there is only one tag.

The triplicate is not accidental duplication of logic; it is the same adapter at
three transaction exits (`migrateLevels`, `saveLevel`, `saveTunables`). A language
with rows does not remove the need for that adapter.

### 6. `server-updates.ts:111` — Stream.catchTag LevelNotFound

Read in full. Watch stream maps levels to `ServerUpdate`; if the level is deleted,
`LevelNotFound` is logged and drained; other errors hit `tapError` + `retry`.

Under a checked row: **clearer**. The residual stream error row after this catch
should still contain transport/store failures that retry cares about. Naming only
`LevelNotFound` documents the intentional "delete is not fatal to the session"
policy. Today that policy is a string tag; with a row it is a type fact.

### 7–8. `save.ts:22` / `save-tunables.ts:22` — RpcClientError remap

Read in full. Transport failure becomes `SaveRequestFailed` so the save error union
stays domain-shaped (`SaveError` / `TunablesSaveError` in `api/schema.ts`).

Under a checked row: **the same** as the SqlError remaps — one tag in, one tag out.

### Broad `Effect.catch` after saves — the site where the row is worse

Read in full: `editor.ts:1050–1072` and `layer.ts:26–33`.

```1052:1071:~/build/gametests/noneuclid/src/devtool/editor/editor.ts
        const level = yield* saveLevel(…).pipe(
          Effect.map((version): SaveStatus => { … }),
          Effect.catch((error): Effect.Effect<SaveStatus> =>
            Effect.succeed({ ok: false, message: formatSaveError(error) }),
          ),
        )
        // … same shape for saveTunables + formatTunablesSaveError
```

```26:33:~/build/gametests/noneuclid/src/devtool/layer.ts
const toSaveOutcome = <E extends SaveOutcomeError, R>(
  effect: Effect.Effect<number, E, R>,
): Effect.Effect<SaveOutcomeEncoded, never, R> =>
  effect.pipe(
    Effect.map((version): SaveOutcome => Saved.make({ version })),
    Effect.catch((error): Effect.Effect<SaveOutcome> => Effect.succeed(error)),
    …
  )
```

These sites discharge an **entire residual row** into a success value without naming
tags. Discrimination happens later (`formatSaveError` / `formatTunablesSaveError`
use `Match.exhaustive` on the union) or not at all (`toSaveOutcome` reifies the
error as a `SaveOutcome` member).

If a checked handler may only name cases in the row, each of these becomes either:

- N identical arms (`StaleVersion` / `StoreFailed` / `LevelInvalid` /
  `SaveRequestFailed`, …) that all `succeed(error)` or all format a message, or
- a language feature that catches "the rest of the row" as a value (which Effect's
  `catch` is, and which a strict named-only catch forbids).

Verdict: **worse with the row** at `layer.ts:31` and the two `editor.ts` catches.
The interesting product move here is "error row → success union" / "error row →
status string", not per-tag recovery. Named-only catch adds noise without safety,
because the safety already lives in `Match.exhaustive` on the formatted union
(`save.ts:30–37`, `save-tunables.ts:30–37`) or in the `SaveOutcome` schema itself.

A uniformly "clearer" answer across sites would be dishonest: the remap and page
fatal sites are neutral-to-better; the save-outcome collapses are worse.

## Settled vs weak

- Settled: eight `catchTag` sites in `src/`, all read; eighteen `Schema.TaggedError`
  declarations in `src/`; at least one site judged **worse** and several **the same**.
- Weak: whether Quill would allow a "catch residual row as value" form (Effect's
  `catch`) — that is a language decision, not measured here. The finding is that
  this program needs that shape at the editor bridge.
- Unverified: dynamic residual types at each catch (exact inferred `E` after
  `provide`) — would need the TypeScript language service; not run. Tags named in
  source were verified by reading the call sites.
