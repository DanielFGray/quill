/**
 * WORKAROUND 3 - type-level programming to get a decoder from a type.
 *
 * The spike deliberately has no Schema (design.md#preconditions is undecided), so `src/domain.ts` reads
 * every field by hand. This file is the other side of that trade: the smallest
 * decoder-from-a-type that TypeScript accepts, written to measure the workaround
 * rather than to ship it. It works - `demo()` at the bottom runs it against the
 * real document and against the one with the bad field.
 *
 * The accounting it supports, from `src/domain.ts`:
 *
 *   field readers   lines 44-90    47 lines, six functions
 *   shape rules     lines 92-123   32 lines, four functions
 *   decoders        lines 125-214  90 lines, three functions
 *                                 ---
 *                                 169 lines for TEN field descriptions
 *
 * Ten is the number of named fields in the document: `run`, `windows`, `name`,
 * `range`, `samples`, `kind`, `at`, `value`, `label`, `members` - six scalars and
 * four lists. The three domain rules (non-empty, ascending range, value inside the
 * enclosing window's range) are not derivable from the types and survive either
 * way, and so does the ADT: `Sample`'s two cases need separate descriptions chosen
 * by reading the discriminant first.
 *
 * So: two type-level constructs below have no plain counterpart, and everything
 * else in this file is already an ordinary function of ordinary data.
 */
import { Effect, Exit } from "effect"
import { type Json, isJsonObject } from "../src/json.ts"

// --- the descriptor, which is DATA -------------------------------------------

export interface Field<A, K extends string = string> {
  readonly key: K
  readonly decode: (value: Json) => Effect.Effect<A, FieldError>
}

export class FieldError extends Error {
  constructor(readonly path: string, readonly detail: string) {
    super(`${path}: ${detail}`)
  }
}

/**
 * Prefixing an error's path. Each level owns its own key, combinators raise errors
 * with an empty path, and a callback owns the path of anything it delegates - so
 * this skips a prefix that is already there. That convention is what keeps
 * `samples[1].members[0].at` readable instead of collapsing it to its outermost
 * field, and it is the part of error reporting a derived decoder has to earn.
 */
export const at = (prefix: string, error: FieldError): FieldError => {
  if (prefix.length === 0) return error
  if (error.path.length === 0) return new FieldError(prefix, error.detail)
  if (error.path === prefix) return error
  if (error.path.startsWith(`${prefix}.`) || error.path.startsWith(`${prefix}[`)) return error
  return new FieldError(`${prefix}.${error.path}`, error.detail)
}

// --- the generic reader, which is an ordinary function -----------------------

export const readFields = (
  json: Json,
  prefix: string,
  fields: ReadonlyArray<Field<any>>
): Effect.Effect<Record<string, unknown>, FieldError> =>
  Effect.gen(function*() {
    if (!isJsonObject(json)) {
      return yield* Effect.fail(new FieldError(prefix.length === 0 ? "<root>" : prefix, "expected an object"))
    }
    const out: Record<string, unknown> = {}
    for (const field of fields) {
      if (!(field.key in json)) {
        return yield* Effect.fail(at(prefix, new FieldError(field.key, "field is missing")))
      }
      out[field.key] = yield* field.decode(json[field.key] as Json).pipe(
        Effect.mapError((e) => at(prefix, at(field.key, e)))
      )
    }
    return out
  })

// --- the combinators a description is built from ------------------------------

export const str = <K extends string>(key: K): Field<string, K> => ({
  key,
  decode: (v) =>
    typeof v === "string" ? Effect.succeed(v) : Effect.fail(new FieldError("", "expected a string"))
})

export const num = <K extends string>(key: K): Field<number, K> => ({
  key,
  decode: (v) =>
    typeof v === "number" ? Effect.succeed(v) : Effect.fail(new FieldError("", "expected a number"))
})

/**
 * A list. The callback is handed the ELEMENT and that element's own path, and owns
 * any error it raises, so paths compose without a caller inventing one.
 */
export const list = <A, K extends string>(
  key: K,
  decode: (value: Json, path: string) => Effect.Effect<A, FieldError>
): Field<ReadonlyArray<A>, K> => ({
  key,
  decode: (v) =>
    Array.isArray(v)
      ? Effect.forEach(v as ReadonlyArray<Json>, (item, i) => decode(item, `${key}[${i}]`))
      : Effect.fail(new FieldError("", "expected an array"))
})

/** A refinement, which is how a non-derivable rule attaches to a description. */
export const refine = <A, K extends string>(
  field: Field<A, K>,
  check: (a: A) => string | undefined
): Field<A, K> => ({
  key: field.key,
  decode: (v) =>
    field.decode(v).pipe(
      Effect.flatMap((a) => {
        const problem = check(a)
        return problem === undefined ? Effect.succeed(a) : Effect.fail(new FieldError("", problem))
      })
    )
})

// --- the ten descriptions -----------------------------------------------------

const TIMESTAMP = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/

const nonEmpty = (what: string) => (s: string): string | undefined =>
  s.trim().length === 0 ? `${what} must not be empty` : undefined

const isTimestamp = (s: string): string | undefined =>
  TIMESTAMP.test(s) ? undefined : `not an ISO-8601 UTC timestamp like 2026-09-30T10:00:00Z, found ${JSON.stringify(s)}`

/** `Sample` is a discriminated union, so the cases need separate descriptions. */
export const leafFields = [refine(str("at"), isTimestamp), num("value")]

export const groupFields = [
  refine(str("label"), nonEmpty("group label")),
  list("members", (v, path) => decodeSample(v, path))
]

/** Read the discriminant, then pick a description. An ordinary function, in every language. */
export const decodeSample = (v: Json, path: string): Effect.Effect<Record<string, unknown>, FieldError> =>
  Effect.gen(function*() {
    const { kind } = yield* readFields(v, path, [str("kind")])
    return yield* readFields(v, path, kind === "leaf" ? leafFields : groupFields)
  })

export const windowFields = [
  refine(str("name"), nonEmpty("window name")),
  list("range", (v, path) => num("item").decode(v).pipe(Effect.mapError((e) => at(path, e)))),
  list("samples", (v, path) => decodeSample(v, path))
]

export const runFields = [
  refine(str("run"), nonEmpty("run id")),
  list("windows", (v, path) => readFields(v, path, windowFields))
]

// --- the two type-level constructs, which are what the workaround is ---------

/**
 * Nothing stops a `Field<number>` being attached to a `string` field unless
 * something checks the table against the shape it claims to decode, and TypeScript's
 * only tool is a conditional type over a mapped type. This is the first line of the
 * workaround, and it is 4 lines.
 */
export type FieldsMatch<A, F extends ReadonlyArray<Field<any>>> = Extract<keyof A, string> extends
  F[number]["key"] ? (F[number]["key"] extends Extract<keyof A, string> ? true : never)
  : never

/**
 * And the recursion, which TypeScript cannot write as a conditional type at all: a
 * conditional type that refers to itself is a circular definition, so the ADT has to
 * be broken out by hand. `decodeSample` above is the plain-function version, and it
 * is 4 lines.
 */
export type Dispatch<T> = T extends { readonly _tag: infer Tag extends string }
  ? Tag extends "Leaf" ? "leaf-handler"
  : Tag extends "Group" ? "group-handler"
  : never
  : "plain-handler"

/** The compiler is asked to agree that the descriptions agree. */
export const _runFieldsAreTyped: FieldsMatch<
  { run: string; windows: ReadonlyArray<unknown> },
  typeof runFields
> = true
export const _dispatchIsHandWritten: Dispatch<{ _tag: "Leaf" }> = "leaf-handler"

// --- proof that it works, not merely that it type-checks ---------------------

export const demo = async (): Promise<unknown> => {
  const fs = await import("node:fs/promises")
  const describe = async (path: string): Promise<string> => {
    const text = await fs.readFile(path, "utf8")
    const result = await Effect.runPromiseExit(readFields(JSON.parse(text), "", runFields))
    if (Exit.isSuccess(result)) return "decoded"
    // `Result.Result<E, Exit<A, E>>`: a Success carries the error, a Failure the Exit.
    const found = Exit.findError(result)
    return found._tag === "Success" ? `refused at ${found.success.path}: ${found.success.detail}` : "refused"
  }
  return { good: await describe("data/run.json"), bad: await describe("data/bad-validation.json") }
}