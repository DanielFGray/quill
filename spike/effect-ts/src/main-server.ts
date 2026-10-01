/**
 * The server entry point: `file` + `render`.
 *
 * Every typed failure is handled here by tag, so what reaches `runPromise` has an
 * error channel of `never` and there is nothing left to erase. Compare with
 * `probes/e-erased.ts`, which is the same program handed straight to
 * `Effect.runPromise` - a one-word difference that throws away all four cases.
 */
import { Effect } from "effect"
import { serverHost } from "./host-server.ts"
import { program } from "./program.ts"

const locator = process.argv[2] ?? "data/run.json"

const say = (line: string): Effect.Effect<void> =>
  Effect.sync(() => void process.stderr.write(`${line}\n`))

let ok = false

const handled = Effect.provide(program(locator), serverHost).pipe(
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