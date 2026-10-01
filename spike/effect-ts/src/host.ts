/**
 * The target-neutral host contract.
 *
 * A host supplies two capabilities and nothing else:
 *
 *   Source  - given a locator, produce the document's text
 *   Render  - given a line, put it somewhere a person can see
 *
 * Nothing in this file names a browser, a server, a socket, a file system, or a
 * terminal. The two hosts that exist are `host-browser.ts` and `host-server.ts`,
 * and they differ only in how they build these two values.
 *
 * The error channel is the interesting part. `Source.load` is declared over the
 * UNION of both hosts' failures, not over one of them, because a boundary that
 * is honest for two implementations has to admit every failure either can
 * produce. The browser host can only ever raise `NetFailure`; the server host
 * can only ever raise `IoFailure`; the type says both, and neither host pays for
 * the other's case.
 */
import { Context, Data, Effect } from "effect"

// The two failure kinds a host can raise while loading a document.

export class NetFailure extends Data.TaggedError("NetFailure")<{
  readonly locator: string
  readonly detail: string
}> {}

export class IoFailure extends Data.TaggedError("IoFailure")<{
  readonly locator: string
  readonly detail: string
}> {}

export type SourceFailure = NetFailure | IoFailure

// The capability shapes.

export interface SourceShape {
  readonly load: (locator: string) => Effect.Effect<string, SourceFailure>
}

export interface RenderShape {
  readonly writeLine: (line: string) => Effect.Effect<void>
}

/**
 * The runtime identity of a service is its string key. `Context.Service`
 * documents the consequence itself: "Reusing the same key string for unrelated
 * services makes them occupy the same slot in a Context."
 */
export class Source extends Context.Service<Source, SourceShape>()("spike/Source") {}

export class Render extends Context.Service<Render, RenderShape>()("spike/Render") {}

/** The whole host, as one requirements row. */
export type Host = Source | Render