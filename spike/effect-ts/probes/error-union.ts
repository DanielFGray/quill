/**
 * THE FIFTH COST - constructing a heterogeneous error union. R2's sharp edge.
 *
 * The spike needs four error types at once: two the host can raise, one the parser
 * raises, one the decoder raises. This file is what that costs when there is no
 * Schema to construct it with, plus the two places a program can silently lose the
 * guarantee that all four are handled.
 *
 * Effect's answer is `Schema.TaggedError`, and `Schema.ts` is 15463 lines. This
 * file is 88.
 */
import { Effect } from "effect"
import { DecodeError } from "../src/domain.ts"
import { IoFailure, NetFailure } from "../src/host.ts"
import { JsonSyntaxError } from "../src/json.ts"

/** The whole cost of declaring the union by hand: one line per case. */
export type ProgramError = NetFailure | IoFailure | JsonSyntaxError | DecodeError

/** Nothing derives this. It is written here, and it can go stale. */
export const programError: Effect.Effect<void, ProgramError> = Effect.void

/**
 * COST 1. Exhaustiveness is a type-level assertion inside a combinator.
 *
 * `Effect.catchTags` (Effect.ts:2843) reconstructs completeness with
 *
 *     { [K in Exclude<keyof Cases, Extract<E, { _tag: string }>["_tag"]>]: never }
 *
 * which is a mapped type over a conditional type over the error union. It works -
 * and it is how the entry points in `src/` handle all four cases - but the
 * guarantee lives in a library, per call site, not in the language. Move the
 * handler somewhere without `catchTags` and it is gone, which is the next block.
 */
export const handledByTag = Effect.catchTags(programError, {
  NetFailure: (e) => Effect.log(`net ${e.detail}`),
  IoFailure: (e) => Effect.log(`io ${e.detail}`),
  JsonSyntaxError: (e) => Effect.log(`parse ${e.line}:${e.column}`),
  DecodeError: (e) => Effect.log(`bad field ${e.path}`)
})

/**
 * COST 2. A plain handler on `_tag` is not checked for completeness at all.
 *
 * TypeScript narrows a union on `_tag`, but a `switch` with no `default` over a
 * union it does not know is a union of is not an error, so a fifth error type -
 * added by one person, in one decoder - reaches this function and is silently
 * dropped. There is no `_` arm below and nothing requires one.
 */
export const handledBySwitch = (error: ProgramError): string => {
  switch (error._tag) {
    case "NetFailure":
      return `net ${error.detail}`
    case "IoFailure":
      return `io ${error.detail}`
    case "JsonSyntaxError":
      return `parse ${error.line}:${error.column}`
    case "DecodeError":
      return `bad field ${error.path}`
  }
}

/**
 * The assertion a person adds by hand to recover what the language does not give.
 * Delete the `default` arm and the file still compiles; keep it and `error` is
 * `never`, which is the only evidence the function is complete.
 *
 * This is the shape design.md#exhaustiveness makes a language feature. Here it is four lines a person
 * remembers to write, in every handler, forever.
 */
export const handledBySwitchAsserted = (error: ProgramError): string => {
  switch (error._tag) {
    case "NetFailure":
      return `net ${error.detail}`
    case "IoFailure":
      return `io ${error.detail}`
    case "JsonSyntaxError":
      return `parse ${error.line}:${error.column}`
    case "DecodeError":
      return `bad field ${error.path}`
    default:
      return assertNever(error)
  }
}

const assertNever = (error: never): never => {
  throw new Error(`unhandled error ${JSON.stringify(error)}`)
}

/**
 * COST 3. A fifth case is one class and nothing else. This is the good news, and
 * it is worth stating because it is the part Effect gets right: a tagged error is
 * ordinary data, `Effect.fail` needs no ceremony, and the union widens by
 * inference through every function above it. Quill does not need to beat this.
 */
export class Cancelled extends Error {
  readonly _tag = "Cancelled"
}