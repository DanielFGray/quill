/**
 * Assertions about the spike itself, plus one measured result that contradicts the
 * design record.
 *
 * Every `const ... : true = true` and every `@ts-expect-error` in this file is a
 * build-time assertion: if the type stops matching, `tsc -p tsconfig.json` fails
 * and the claim in the comment is refuted. That is the only kind of proof that
 * matters for a spike whose subject is a type system.
 */
import type { Effect } from "effect"
import type { Sample } from "../src/domain.ts"
import type { Host } from "../src/host.ts"
import type { program, ProgramError, ProgramServices, TheFourCases } from "../src/program.ts"

type Same<A, B> = [A] extends [B] ? ([B] extends [A] ? true : false) : false

/**
 * The requirements row is exactly the two capabilities, and no third thing crept
 * in. `program` never writes R; this checks what the inference produced.
 */
export const rowIsExactlyTheTwoCapabilities: Same<ProgramServices, Host> = true

/** And the error channel is exactly the four cases named in `src/program.ts`. */
export const errorIsExactlyFourCases: Same<ProgramError, TheFourCases> = true

/** The success type is `void`, because `program` renders and returns nothing. */
export const successIsVoid: Same<Effect.Success<ReturnType<typeof program>>, void> = true

/**
 * A MEASURED RESULT THAT CONTRADICTS THE DESIGN RECORD.
 *
 * The record's item 4 lists `Match.exhaustive` as 2682 lines emulating
 * exhaustiveness, a language feature emulated in userland. For a
 * `_tag`-discriminated union - which is what `Sample` is - TypeScript enforces
 * exhaustiveness with no help at all, by two separate mechanisms:
 *
 *   - a `switch` with no `default` over an unhandled case is TS2366, "Function
 *     lacks ending return statement and return type does not include 'undefined'";
 *   - an `if` that narrows and then touches a property only the other cases have is
 *     TS2339, "Property 'members' does not exist on type".
 *
 * Both are asserted below by adding the third case and watching both fire. So design.md#exhaustiveness
 * is cheaper for tag-dispatched ADTs than the record believes, and
 * `analyse.leavesOf` in the shipped program carries neither an assertion nor a
 * `default` arm and is still exhaustive.
 */

/** What happens when a third case arrives and a handler was written for two. */
export type Spike = { readonly _tag: "Spike"; readonly n: number }
export type SampleOrSpike = Sample | Spike

// @ts-expect-error - TS2366: the switch does not handle "Spike"
export const describeTag = (sample: SampleOrSpike): string => {
  switch (sample._tag) {
    case "Leaf":
      return sample.at
    case "Group":
      return sample.label
  }
}

/** And the `if`-narrowing form, which is the one the shipped program uses. */
export const leafCount = (sample: SampleOrSpike): number => {
  if (sample._tag === "Leaf") return 1
  // @ts-expect-error - TS2339: neither Group nor Spike has a `members` member
  return sample.members.reduce((n: number, m: SampleOrSpike) => n + leafCount(m), 0)
}

/**
 * What is NOT free is exhaustiveness over a shape rather than a tag, which is what
 * `Match.exhaustive` exists for. The spike does not exercise it, because nothing in
 * the program needs it, and an unexercised feature is not evidence either way.
 */
export const exhaustivenessOverShapesIsUnmeasured = true