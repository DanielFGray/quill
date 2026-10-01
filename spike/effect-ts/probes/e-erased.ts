/**
 * WORKAROUND 4b - the E boundary is not checked.
 *
 * `Effect.ts:9030`:
 *
 *     export const runPromise: <A, E>(effect: Effect<A, E>) => Promise<A>
 *
 * `E` appears in the parameter and never in the result. Any `Effect<A, E>` is
 * accepted whatever `E` is, and a `Promise<A>` comes back, which cannot carry a
 * typed error. So a program leaves the typed world with its error channel erased
 * and reappears as a rejected promise whose reason is `unknown`.
 *
 * Nothing here is opt-in and nothing here is avoidable at the type level: the two
 * runners below are handed the SAME effect.
 */
import { Effect, Exit, Layer } from "effect"
import { DecodeError } from "../src/domain.ts"
import { IoFailure, NetFailure, Render, Source } from "../src/host.ts"
import { JsonSyntaxError } from "../src/json.ts"
import { program } from "../src/program.ts"

/** The spike's own four-case error channel, written out because nothing derives it. */
export type TheFourCases = NetFailure | IoFailure | JsonSyntaxError | DecodeError

/** An effect carrying all four, and nothing else. */
export const anyErrorChannel: Effect.Effect<void, TheFourCases> = Effect.fail(
  new NetFailure({ locator: "x", detail: "one of the four" })
)

/** The escape hatch. `E` is unconstrained, so this accepts ANY error channel. */
export const erased: Promise<void> = Effect.runPromise(anyErrorChannel)

/** The price of keeping E: an `Exit` the caller must now match on. */
export const kept: Promise<Exit.Exit<void, TheFourCases>> = Effect.runPromiseExit(anyErrorChannel)

/**
 * And there is no way back. Once a `Promise<void>` exists the four cases are
 * indistinguishable: `catch` hands over an `unknown` and nothing narrows it.
 */
export const recovered: Promise<string> = erased.then(
  () => "resolved",
  (cause: unknown) => `rejected with an untyped value: ${String(cause)} (typeof ${typeof cause})`
)

// --- the same fact, on the real program, at run time -------------------------

/** A host whose source always fails, so the boundary is crossed with a real error. */
const failing = Layer.mergeAll(
  Layer.succeed(Source)(
    Source.of({ load: (locator) => Effect.fail(new IoFailure({ locator, detail: "the disk is on fire" })) })
  ),
  Layer.succeed(Render)(Render.of({ writeLine: () => Effect.void }))
)

/** The one program, with its row discharged and its four-case channel intact. */
export const runnable = Effect.provide(program("data/nope.json"), failing)

/** ERASED. `Effect<void, TheFourCases>` in, `Promise<void>` out, no handler. */
export const erasedRun = await Effect.runPromise(runnable).then(
  () => "resolved",
  (cause: unknown) => `rejected with an untyped value: ${String(cause)} (typeof ${typeof cause})`
)

/** KEPT. The same effect, and the failure arrives with its tag intact. */
export const keptRun = await Effect.runPromiseExit(runnable)
export const keptSummary = Exit.isSuccess(keptRun)
  ? "resolved"
  : (() => {
    const found = Exit.findError(keptRun)
    return found._tag === "Failure"
      ? `_tag=${found.failure._tag}, and \`detail\` narrows to string`
      : "no typed error in the cause"
  })()

/**
 * The honest version, and the one the spike's entry points use: catch every case
 * by tag FIRST, so the effect handed to `runPromise` has an error channel of
 * `never` and there is nothing left to erase.
 */
export const discharged = runnable.pipe(
  Effect.catchTags({
    NetFailure: (e) => Effect.log(`net ${e.detail}`),
    IoFailure: (e) => Effect.log(`io ${e.detail}`),
    JsonSyntaxError: (e) => Effect.log(`parse ${e.detail}`),
    DecodeError: (e) => Effect.log(`bad ${e.path}`)
  })
)

/** `discharged` is `Effect<void>`. The compiler knows; nothing had to be trusted. */
export type _DischargedHasNoErrorChannel = Effect.Error<typeof discharged> extends never ? true : never
export const _dischargedIsChecked: _DischargedHasNoErrorChannel = true

await Effect.runPromise(discharged)