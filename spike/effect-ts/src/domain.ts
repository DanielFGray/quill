/**
 * The domain and its decoders, hand written.
 *
 * The structure is genuinely recursive: a `Sample` is either a `Leaf` or a
 * `Group` of further `Sample`s, so the decoder for `Sample` calls itself and no
 * fixed depth is derivable from the type. Nesting is three levels deep before
 * anything else happens - Run -> Window -> Group -> Group -> Leaf - and a list
 * appears at two of them.
 *
 * There is no Schema. Every field is read, checked and named by hand, and the
 * repetition that costs is recorded in WORKAROUNDS.md under workaround 3.
 */
import { Data, Effect } from "effect"
import { isJsonObject, type Json } from "./json.ts"

export class DecodeError extends Data.TaggedError("DecodeError")<{
  /** Where in the document, e.g. `windows[0].samples[1].members[0].value`. */
  readonly path: string
  readonly detail: string
}> {}

// --- the shapes ------------------------------------------------------------

export type Sample =
  | { readonly _tag: "Leaf"; readonly at: string; readonly value: number }
  | { readonly _tag: "Group"; readonly label: string; readonly members: ReadonlyArray<Sample> }

export interface Bounds {
  readonly lo: number
  readonly hi: number
}

export interface Window {
  readonly name: string
  readonly bounds: Bounds
  readonly samples: ReadonlyArray<Sample>
}

export interface Run {
  readonly id: string
  readonly windows: ReadonlyArray<Window>
}

// --- field readers ---------------------------------------------------------

const kindOf = (json: Json): string => {
  if (json === null) return "null"
  if (Array.isArray(json)) return "an array"
  return `a ${typeof json}`
}

const field = (json: Json, key: string, path: string): Effect.Effect<Json, DecodeError> =>
  Effect.suspend(() => {
    if (!isJsonObject(json)) {
      return Effect.fail(new DecodeError({ path, detail: `expected an object, found ${kindOf(json)}` }))
    }
    if (!(key in json)) {
      return Effect.fail(new DecodeError({ path: `${path}.${key}`, detail: "field is missing" }))
    }
    return Effect.succeed(json[key] as Json)
  })

/** The same shape check, for a position that is already inside an array. */
const asNumber = (value: Json, path: string): Effect.Effect<number, DecodeError> =>
  typeof value === "number"
    ? Effect.succeed(value)
    : Effect.fail(new DecodeError({ path, detail: `expected a number, found ${kindOf(value)}` }))

const asString = (value: Json, path: string): Effect.Effect<string, DecodeError> =>
  typeof value === "string"
    ? Effect.succeed(value)
    : Effect.fail(new DecodeError({ path, detail: `expected a string, found ${kindOf(value)}` }))

const stringField = (json: Json, key: string, path: string): Effect.Effect<string, DecodeError> =>
  Effect.flatMap(field(json, key, path), (value) => asString(value, `${path}.${key}`))

const numberField = (json: Json, key: string, path: string): Effect.Effect<number, DecodeError> =>
  Effect.flatMap(field(json, key, path), (value) => asNumber(value, `${path}.${key}`))

const arrayField = (
  json: Json,
  key: string,
  path: string
): Effect.Effect<ReadonlyArray<Json>, DecodeError> =>
  Effect.flatMap(field(json, key, path), (value) =>
    Array.isArray(value)
      ? Effect.succeed(value as ReadonlyArray<Json>)
      : Effect.fail(
        new DecodeError({ path: `${path}.${key}`, detail: `expected an array, found ${kindOf(value)}` })
      ))

// --- rules, not just types -------------------------------------------------

const TIMESTAMP = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/

const checkTimestamp = (value: string, path: string): Effect.Effect<string, DecodeError> =>
  TIMESTAMP.test(value)
    ? Effect.succeed(value)
    : Effect.fail(
      new DecodeError({
        path,
        detail: `expected an ISO-8601 UTC timestamp like 2026-09-30T10:00:00Z, found ${JSON.stringify(value)}`
      })
    )

const checkNonEmpty = (value: string, path: string, what: string): Effect.Effect<string, DecodeError> =>
  value.trim().length > 0
    ? Effect.succeed(value)
    : Effect.fail(new DecodeError({ path, detail: `${what} must not be empty` }))

const checkInBounds = (
  value: number,
  bounds: Bounds,
  path: string
): Effect.Effect<number, DecodeError> =>
  Number.isFinite(value) && value >= bounds.lo && value <= bounds.hi
    ? Effect.succeed(value)
    : Effect.fail(
      new DecodeError({
        path,
        detail: `value ${value} is outside the window's range [${bounds.lo}, ${bounds.hi}]`
      })
    )

// --- the recursive decoder -------------------------------------------------

/**
 * `Sample` decoding is recursive, and it takes the enclosing window's bounds, so
 * a value deep inside a nested group is still checked against a range declared
 * three levels up. Nothing here knows how deep the document goes.
 *
 * The generator is anonymous on purpose. A named function expression binds its
 * own name inside its own body, so `function* decodeSample` would shadow the
 * exported `decodeSample` and the recursive call would return the generator
 * instead of the Effect.
 */
export const decodeSample: (
  json: Json,
  path: string,
  bounds: Bounds
) => Effect.Effect<Sample, DecodeError> = Effect.fnUntraced(function* (
  json: Json,
  path: string,
  bounds: Bounds
): Generator<Effect.Effect<any, any>, Sample, any> {
  const kind = yield* stringField(json, "kind", path)
  if (kind === "leaf") {
    const at = yield* checkTimestamp(yield* stringField(json, "at", path), `${path}.at`)
    const value = yield* checkInBounds(yield* numberField(json, "value", path), bounds, `${path}.value`)
    return { _tag: "Leaf", at, value } as const
  }
  if (kind === "group") {
    const label = yield* checkNonEmpty(
      yield* stringField(json, "label", path),
      `${path}.label`,
      "group label"
    )
    const raw = yield* arrayField(json, "members", path)
    if (raw.length === 0) {
      return yield* new DecodeError({ path: `${path}.members`, detail: "a group must have members" })
    }
    const members = yield* Effect.forEach(
      raw,
      (member, i): Effect.Effect<Sample, DecodeError> => decodeSample(member, `${path}.members[${i}]`, bounds)
    )
    return { _tag: "Group", label, members } as const
  }
  return yield* new DecodeError({
    path: `${path}.kind`,
    detail: `expected "leaf" or "group", found ${JSON.stringify(kind)}`
  })
})

const decodeWindow: (json: Json, path: string) => Effect.Effect<Window, DecodeError> = Effect
  .fnUntraced(function* decodeWindow(json: Json, path: string): Generator<Effect.Effect<any, any>, Window, any> {
    const name = yield* checkNonEmpty(yield* stringField(json, "name", path), `${path}.name`, "window name")

    const rangePath = `${path}.range`
    const range = yield* arrayField(json, "range", path)
    if (range.length !== 2) {
      return yield* new DecodeError({ path: rangePath, detail: "range must be exactly two numbers" })
    }
    const lo = yield* asNumber(range[0]!, `${rangePath}[0]`)
    const hi = yield* asNumber(range[1]!, `${rangePath}[1]`)
    if (!(lo < hi)) {
      return yield* new DecodeError({
        path: rangePath,
        detail: `range must be ascending, found [${lo}, ${hi}]`
      })
    }
    const bounds: Bounds = { lo, hi }

    const raw = yield* arrayField(json, "samples", path)
    if (raw.length === 0) {
      return yield* new DecodeError({ path: `${path}.samples`, detail: "a window must have samples" })
    }
    const samples = yield* Effect.forEach(
      raw,
      (sample, i) => decodeSample(sample, `${path}.samples[${i}]`, bounds)
    )

    return { name, bounds, samples } as const
  })

export const decodeRun: (json: Json) => Effect.Effect<Run, DecodeError> = Effect.fnUntraced(function* decodeRun(
  json: Json
): Generator<Effect.Effect<any, any>, Run, any> {
  const id = yield* checkNonEmpty(yield* stringField(json, "run", ""), "run", "run id")
  const raw = yield* arrayField(json, "windows", "")
  if (raw.length === 0) {
    return yield* new DecodeError({ path: "windows", detail: "a run must have windows" })
  }
  const windows = yield* Effect.forEach(raw, (w, i) => decodeWindow(w, `windows[${i}]`))
  return { id, windows } as const
})