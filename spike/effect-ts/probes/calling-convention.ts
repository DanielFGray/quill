/**
 * WORKAROUND 1 - a second calling convention, forced by the host.
 *
 * Effect v4 has largely retired `Dual` as a separate construct: `Effect.ts` and the
 * other modules no longer import it. What remains is `Function.dual`
 * (Function.ts:102), used in HashSet, MutableHashSet and MutableRef, and - more
 * widely - the shape is inlined into the declared overloads of the combinators
 * themselves. `Effect.forEach` (Effect.ts:777) is the clearest example: two
 * overloads, one data-last `(f) => (self)`, one data-first `(self, f)`.
 *
 * This file records three things a program actually pays.
 */
import { Effect, Function } from "effect"

/**
 * The arity that CANNOT be dual. `Function.dual` throws a RangeError for arity 0
 * and 1 (Function.ts:120-124), because one argument is ambiguous: `f(x)` and
 * `f(self, x)` are the same call. So for every single-argument combinator the
 * second convention does not exist and the API has to pick one.
 */
export const arityOneImpossible = (() => {
  try {
    Function.dual(1, (self: string) => self.length)
    return "accepted, which would mean the ambiguity is solvable"
  } catch (error) {
    return error instanceof Error ? `${error.constructor.name}: ${error.message}` : String(error)
  }
})()

/** What that forces. This one is data-last only, so a call must use `.pipe`. */
export const dataLastOnly = (n: number): Effect.Effect<number> => Effect.succeed(n * 2)

/** And this one is data-first only, so it composes by argument, not by pipe. */
export const dataFirstOnly = (n: Effect.Effect<number>): Effect.Effect<number> =>
  Effect.map(n, (x) => x * 2)

/**
 * THE COST, in the shape of the spike's own code. `analyse.leavesOf` takes two
 * arguments, so it COULD be dual and would be a natural `.pipe` target, and it is
 * not, because making it dual means writing a wrapper by hand or importing a
 * helper whose entire purpose is to work around the host's single convention.
 * `domain.decodeSample` takes three arguments and has the same story.
 */
export const twoArgumentFunctionsInThisSpike = ["analyse.leavesOf", "domain.decodeSample"]

/**
 * And the same shape inside Effect itself. `Effect.forEach` is called in
 * `src/domain.ts` at three places; each one is written data-first because the
 * callback needs the index, and the compiler picks between two overloads to say so.
 */
export const dualOverloadsIActuallyWentThrough = [
  "Effect.forEach (Effect.ts:777)",
  "Effect.provide (Effect.ts:5882)",
  "Effect.catchTags (Effect.ts:2843)",
  "Effect.map (Effect.ts:2426)",
  "Context.get (Context.ts:1033)"
]