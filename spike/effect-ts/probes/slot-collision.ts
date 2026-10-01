/**
 * WORKAROUND 2 - string-keyed Context, and what it costs when two things collide.
 *
 * `Context.Key` carries `readonly key: string` (Context.ts:68) and the runtime
 * context is `readonly mapUnsafe: ReadonlyMap<string, any>` (Context.ts:472). The
 * type-level row is the service key's own type, so two capabilities DO stay
 * distinct to the compiler; the runtime slot is the string, and nothing connects
 * the two.
 *
 * Effect's documentation states the consequence at Context.ts:161-163: "Reusing
 * the same key string for unrelated services makes them occupy the same slot in a
 * Context." These two capabilities are unrelated in every way a type system can
 * see - different shapes, different result types, different error channels - and
 * they are identified by the same string.
 *
 * Everything below compiles without a cast, and the last two lines run.
 */
import { Context, Data, Effect, Layer } from "effect"

export class NetFailure extends Data.TaggedError("NetFailure")<{
  readonly detail: string
}> {}

export class IoFailure extends Data.TaggedError("IoFailure")<{
  readonly detail: string
}> {}

/** Requires the capability identified by the string `"spike/Source"`. */
export class NetSource extends Context.Service<NetSource, {
  readonly kind: "net"
  readonly load: (locator: string) => Effect.Effect<string, NetFailure>
}>()("spike/Source") {}

/** Unrelated in every way, and identified by the very same string. */
export class FileSource extends Context.Service<FileSource, {
  readonly kind: "file"
  readonly load: (locator: string) => Effect.Effect<string, IoFailure>
}>()("spike/Source") {}

const netImpl = NetSource.of({ kind: "net", load: (locator) => Effect.succeed(`net:${locator}`) })
const fileImpl = FileSource.of({ kind: "file", load: (locator) => Effect.succeed(`file:${locator}`) })

/**
 * The hole. `Context.get` constrains the key to one the context type already
 * mentions; `Context.getUnsafe` (Context.ts:988) does not, and neither does the
 * `mapUnsafe` lookup underneath it. So this line hands back an object whose `kind`
 * is `"file"`, typed as the shape whose `kind` is `"net"`.
 */
export const stolen = Context.getUnsafe(Context.make(FileSource, fileImpl), NetSource)

/** What `stolen` claims to be, and what it is. Run `probes/run.ts` to see both. */
export const stolenClaimedKind: string = stolen.kind

/** Both layers in one context. Same key string, so one of them is discarded. */
export const collided = Layer.mergeAll(Layer.succeed(NetSource)(netImpl), Layer.succeed(FileSource)(fileImpl))

/** Which one survives is decided by map insertion order, not by the type system. */
export const survivingKind = Effect.runSync(Effect.provide(Effect.map(NetSource, (s) => s.kind), collided))

/**
 * The safe accessor refuses at the TYPE level - `@ts-expect-error` is an assertion,
 * and this file stops compiling if Effect ever stops refusing - but the RUNTIME does
 * not refuse at all. It looks the string up and hands back the file object, with no
 * error and no complaint. So the guarantee here is a type-level fiction that the
 * string map at Context.ts:472 does not enforce.
 */
export const safeRefusal = (() => {
  try {
    // @ts-expect-error - the row constraint of Context.get is what refuses this
    Context.get(Context.make(FileSource, fileImpl), NetSource)
    return "no runtime error: the type checker refused and the runtime did not"
  } catch (error) {
    return `threw: ${error instanceof Error ? error.message : String(error)}`
  }
})()

/**
 * The two keys are the same STRING, which is the only thing the runtime knows:
 * both `NetSource.key` and `FileSource.key` are `"spike/Source"`. Renaming the
 * class changes nothing; only the string is load-bearing.
 */
export const keyStrings = [NetSource.key, FileSource.key]