/**
 * The browser host: `net` and `render`.
 *
 * Same two capabilities, built from `fetch` and the DOM. The only line that
 * differs in meaning from the server host is the one that turns an HTTP status
 * into a typed failure.
 */
import { Effect, Layer } from "effect"
import { NetFailure, Render, Source } from "./host.ts"

/** `net` - fetch a document over HTTP. */
export const net = Layer.succeed(Source)(
  Source.of({
    load: (locator) =>
      Effect.gen(function*() {
        const response = yield* Effect.tryPromise({
          try: () => fetch(locator),
          catch: (cause) => new NetFailure({ locator, detail: `request to ${locator} failed: ${String(cause)}` })
        })
        if (!response.ok) {
          return yield* new NetFailure({
            locator,
            detail: `${locator} answered ${response.status} ${response.statusText}`
          })
        }
        return yield* Effect.tryPromise({
          try: () => response.text(),
          catch: (cause) =>
            new NetFailure({ locator, detail: `body of ${locator} could not be read: ${String(cause)}` })
        })
      })
  })
)

/** `render` - put a line into the document. Falls back to the console. */
export const dom = Layer.succeed(Render)(
  Render.of({
    writeLine: (line) =>
      Effect.sync(() => {
        const target = typeof document === "undefined" ? undefined : document.body
        if (target === undefined) console.log(line)
        else {
          const p = document.createElement("pre")
          p.textContent = line
          target.appendChild(p)
        }
      })
  })
)

/** The whole browser host, as one layer. */
export const browserHost = Layer.mergeAll(net, dom)