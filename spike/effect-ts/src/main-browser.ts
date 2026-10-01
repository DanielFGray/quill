/**
 * The browser entry point: `net` + `render`.
 *
 * Identical to `main-server.ts` apart from the words that name the host. That is
 * the whole of the host duality: one program, two entry points, four lines of
 * difference that name no behaviour.
 *
 * Serve the data directory, then:
 *
 *   bun tools/serve.ts
 *   bun src/main-browser.ts http://localhost:8787/data/run.json
 */
import { Effect } from "effect"
import { browserHost } from "./host-browser.ts"
import { program } from "./program.ts"

const locator = process.argv[2] ?? "http://localhost:8787/data/run.json"

const say = (line: string): Effect.Effect<void> =>
  Effect.sync(() => void process.stderr.write(`${line}\n`))

let ok = false

const handled = Effect.provide(program(locator), browserHost).pipe(
  Effect.tap(() => Effect.sync(() => void (ok = true))),
  Effect.catchTags({
    NetFailure: (e) => say(`network: ${e.detail}`),
    IoFailure: (e) => say(`io: ${e.detail}`),
    JsonSyntaxError: (e) => say(`parse: ${e.detail} (line ${e.line}, column ${e.column})`),
    DecodeError: (e) => say(`validation: ${e.path}: ${e.detail}`)
  })
)

await Effect.runPromise(handled)
process.exitCode = ok ? 0 : 1