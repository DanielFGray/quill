/**
 * WORKAROUND 4a - R is declared covariant, and it is an input.
 *
 * `Effect.ts:117`:
 *
 *     export interface Effect<out A, out E = never, out R = never> ...
 *
 * `A` and `E` are covariant, which is right. `R` is the row of requirements, and a
 * requirement is CONSUMED by the computation, so `R` belongs on the contravariant
 * side - which is what `Context<in Services>` does at Context.ts:467. It is
 * declared `out`.
 *
 * The two consequences below are the ones that matter to a program, and both of
 * them are visible here as ordinary compiling TypeScript. Nothing needs a cast.
 */
import { Context, Effect, Layer } from "effect"

/** A capability. */
export class Nothing extends Context.Service<Nothing, { readonly tag: "nothing" }>()("spike/Nothing") {}

/** Needs `Nothing`, and says so. */
export const genuinelyNeeds = Effect.map(Nothing, (n) => n.tag)

/** Needs nothing at all. */
export const needsNothing = Effect.succeed("nothing required")

/**
 * CONSEQUENCE 1. A requirements row is not a dependency.
 *
 * Under `out R`, the empty row `never` is a subtype of every row, so an effect
 * that requires nothing is accepted wherever a consumer of `Nothing` is expected.
 * The value below claims to need `Nothing` and provably does not. It compiles.
 */
export const impostor: Effect.Effect<string, never, typeof Nothing> = needsNothing

/**
 * So `provide` discharges requirements that were never met. Both of these end with
 * a row of `never` and both type-check identically, and in the second case the
 * layer was built, memoised and thrown away.
 */
const nothingLayer = Layer.succeed(Nothing)(Nothing.of({ tag: "nothing" }))

export const afterHonestProvide = Effect.provide(genuinelyNeeds, nothingLayer)
export const afterEmptyProvide = Effect.provide(impostor, nothingLayer)

/** The runtime join is a string map, which is where the unsoundness is absorbed. */
export const rowIsAStringUnion: Effect.Services<typeof genuinelyNeeds> = Nothing

/**
 * CONSEQUENCE 2. The requirement is a string at run time and the type is not
 * consulted. Renaming the class changes nothing; only the string is load-bearing,
 * and `Context.getUnsafe` (Context.ts:988) will hand back any value stored under
 * that string. See `slot-collision.ts`, which runs that hole.
 */

/**
 * A NEGATIVE RESULT about `Layer`, recorded because the design record asserts the
 * opposite and this is the probe that checked it.
 *
 * `Layer.ts:54` declares `in ROut, out E = never, out RIn = never`. design.md#row-entry-variance calls that
 * backwards on both row arguments. The substitution a program actually performs -
 * "this layer stands in for that one" - is REFUSED. If Effect ever starts
 * accepting it, the `@ts-expect-error` below stops being an error and this file
 * fails to build, which is the point of writing it down.
 */
// @ts-expect-error - the compiler does refuse; this line asserts that it keeps refusing
export const emptyLayerWhereACapabilityIsWanted: Layer.Layer<typeof Nothing, never, never> = Layer.empty

/**
 * And the substitution that is sound is accepted. A layer that requires more can
 * stand in for one that requires less, and a layer that produces more can stand in
 * for one that produces less, which is what `in ROut` plus a contravariant
 * `Context<in Services>` (Context.ts:467) buys.
 */
export const richerLayerStandsInForPoorer: Layer.Layer<never, never, never> = Layer.mergeAll(
  Layer.succeed(Nothing)(Nothing.of({ tag: "nothing" }))
)