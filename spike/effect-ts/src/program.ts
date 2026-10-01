/**
 * The program. One source, two hosts.
 *
 * Nothing here names a host. `Source` and `Render` are yielded from the
 * environment, so the requirements row - and the error channel - are inferred
 * rather than written, exactly as a person would write it.
 */
import { Effect } from "effect"
import { renderRun, summarise } from "./analyse.ts"
import { DecodeError, decodeRun } from "./domain.ts"
import { type Host, type IoFailure, type NetFailure, Render, Source } from "./host.ts"
import { type JsonSyntaxError, parseJson } from "./json.ts"

/**
 * The error channel is inferred and comes out as four cases:
 *
 *   NetFailure | IoFailure | JsonSyntaxError | DecodeError
 *
 * Nothing above this line has to name that union, and nothing above this line
 * could add a fifth case without this signature changing.
 */
export const program = Effect.fn("program")((locator: string) =>
  Effect.gen(function*() {
    const source = yield* Source
    const render = yield* Render

    const text = yield* source.load(locator)
    const json = yield* parseJson(text)
    const run = yield* decodeRun(json)
    const summary = summarise(run)

    for (const line of renderRun(summary)) {
      yield* render.writeLine(line)
    }
  }))

/** The row, spelled out. Nothing above needs this; `probes/assertions.ts` checks it. */
export type ProgramError = Effect.Error<ReturnType<typeof program>>
export type ProgramServices = Effect.Services<ReturnType<typeof program>>

/** The four cases the inference above produced, named so they can be checked. */
export type TheFourCases = NetFailure | IoFailure | JsonSyntaxError | DecodeError

export type { Host }