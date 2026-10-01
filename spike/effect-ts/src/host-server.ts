/**
 * The server host: `file` and `render`.
 *
 * Both capabilities are built from Node built-ins. Turning a Node failure into a
 * typed failure is the whole cost of this file.
 */
import { Effect, Layer } from "effect"
import { IoFailure, Render, Source } from "./host.ts"

const ioCode = (cause: unknown): string => {
  if (typeof cause === "object" && cause !== null && "code" in cause) return String(cause.code)
  return "UNKNOWN"
}

/** `file` - read a document off the filesystem. */
export const file = Layer.succeed(Source)(
  Source.of({
    load: (locator) =>
      Effect.tryPromise({
        try: async () => {
          const fs = await import("node:fs/promises")
          return await fs.readFile(locator, "utf8")
        },
        catch: (cause) =>
          new IoFailure({ locator, detail: `filesystem refused ${locator}: ${ioCode(cause)}` })
      })
  })
)

/** `render` - write a line to standard output. */
export const stdout = Layer.succeed(Render)(
  Render.of({
    writeLine: (line) => Effect.sync(() => void process.stdout.write(`${line}\n`))
  })
)

/** The whole server host, as one layer. */
export const serverHost = Layer.mergeAll(file, stdout)