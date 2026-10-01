/**
 * A hand-written JSON reader.
 *
 * There is no Schema here, deliberately. This is the parser a person writes when
 * there is no decoder to derive one from, and it is the first place the program
 * has to be recursive rather than merely nested.
 */
import { Data, Effect } from "effect"

export type Json =
  | null
  | boolean
  | number
  | string
  | ReadonlyArray<Json>
  | { readonly [key: string]: Json }

export class JsonSyntaxError extends Data.TaggedError("JsonSyntaxError")<{
  readonly detail: string
  readonly offset: number
  readonly line: number
  readonly column: number
}> {}

/** Thrown by the reader and converted at the top, so the recursion stays plain. */
class Malformed {
  constructor(readonly detail: string, readonly offset: number) {}
}

const isObject = (u: unknown): u is { readonly [key: string]: Json } =>
  typeof u === "object" && u !== null && !Array.isArray(u)

class Reader {
  pos = 0
  constructor(readonly text: string) {}

  fail(detail: string): never {
    throw new Malformed(detail, this.pos)
  }

  peek(): string | undefined {
    return this.text[this.pos]
  }

  skipSpace(): void {
    while (this.pos < this.text.length) {
      const c = this.text[this.pos]!
      if (c === " " || c === "\t" || c === "\n" || c === "\r") this.pos++
      else break
    }
  }

  expect(c: string): void {
    if (this.text[this.pos] !== c) this.fail(`expected ${JSON.stringify(c)}`)
    this.pos++
  }

  value(): Json {
    this.skipSpace()
    const c = this.peek()
    if (c === undefined) this.fail("unexpected end of input")
    switch (c) {
      case "{":
        return this.object()
      case "[":
        return this.array()
      case `"`:
        return this.string()
      case "t":
        return this.keyword("true", true)
      case "f":
        return this.keyword("false", false)
      case "n":
        return this.keyword("null", null)
      default:
        return this.number()
    }
  }

  keyword(word: string, result: Json): Json {
    if (this.text.startsWith(word, this.pos)) {
      this.pos += word.length
      return result
    }
    this.fail(`expected ${word}`)
  }

  object(): Json {
    this.expect("{")
    const out: { [key: string]: Json } = {}
    this.skipSpace()
    if (this.peek() === "}") {
      this.pos++
      return out
    }
    for (;;) {
      this.skipSpace()
      const key = this.string()
      this.skipSpace()
      this.expect(":")
      out[key] = this.value()
      this.skipSpace()
      const c = this.peek()
      if (c === ",") {
        this.pos++
        continue
      }
      if (c === "}") {
        this.pos++
        return out
      }
      this.fail("expected , or } in object")
    }
  }

  array(): Json {
    this.expect("[")
    const out: Array<Json> = []
    this.skipSpace()
    if (this.peek() === "]") {
      this.pos++
      return out
    }
    for (;;) {
      out.push(this.value())
      this.skipSpace()
      const c = this.peek()
      if (c === ",") {
        this.pos++
        continue
      }
      if (c === "]") {
        this.pos++
        return out
      }
      this.fail("expected , or ] in array")
    }
  }

  string(): string {
    this.expect(`"`)
    let out = ""
    for (;;) {
      const c = this.peek()
      if (c === undefined) this.fail("unterminated string")
      this.pos++
      if (c === `"`) return out
      if (c !== "\\") {
        out += c
        continue
      }
      const esc = this.peek()
      if (esc === undefined) this.fail("unterminated escape")
      this.pos++
      switch (esc) {
        case `"`:
          out += `"`
          break
        case "\\":
          out += "\\"
          break
        case "/":
          out += "/"
          break
        case "b":
          out += "\b"
          break
        case "f":
          out += "\f"
          break
        case "n":
          out += "\n"
          break
        case "r":
          out += "\r"
          break
        case "t":
          out += "\t"
          break
        case "u": {
          const hex = this.text.slice(this.pos, this.pos + 4)
          if (hex.length !== 4) this.fail("truncated \\u escape")
          const code = Number.parseInt(hex, 16)
          if (Number.isNaN(code)) this.fail("bad \\u escape")
          out += String.fromCharCode(code)
          this.pos += 4
          break
        }
        default:
          this.fail(`bad escape \\${esc}`)
      }
    }
  }

  number(): number {
    const start = this.pos
    if (this.peek() === "-") this.pos++
    while (this.pos < this.text.length && this.text[this.pos]! >= "0" && this.text[this.pos]! <= "9") {
      this.pos++
    }
    if (this.peek() === ".") {
      this.pos++
      while (this.pos < this.text.length && this.text[this.pos]! >= "0" && this.text[this.pos]! <= "9") {
        this.pos++
      }
    }
    if (this.peek() === "e" || this.peek() === "E") {
      this.pos++
      if (this.peek() === "+" || this.peek() === "-") this.pos++
      while (this.pos < this.text.length && this.text[this.pos]! >= "0" && this.text[this.pos]! <= "9") {
        this.pos++
      }
    }
    const raw = this.text.slice(start, this.pos)
    const value = Number(raw)
    if (raw === "" || Number.isNaN(value)) {
      this.pos = start
      this.fail("expected a value")
    }
    return value
  }
}

const locate = (text: string, offset: number): { line: number; column: number } => {
  let line = 1
  let column = 1
  for (let i = 0; i < offset && i < text.length; i++) {
    if (text[i] === "\n") {
      line++
      column = 1
    } else {
      column++
    }
  }
  return { line, column }
}

export const parseJson: (text: string) => Effect.Effect<Json, JsonSyntaxError> = Effect.fnUntraced(
  function* parseJson(text: string): Generator<Effect.Effect<any, any>, Json, any> {
    return yield* Effect.try({
      try: () => {
        const reader = new Reader(text)
        const value = reader.value()
        reader.skipSpace()
        if (reader.pos !== text.length) reader.fail("trailing characters after the value")
        return value
      },
      catch: (cause) => {
        if (cause instanceof Malformed) {
          const { line, column } = locate(text, cause.offset)
          return new JsonSyntaxError({ detail: cause.detail, offset: cause.offset, line, column })
        }
        return new JsonSyntaxError({ detail: String(cause), offset: 0, line: 1, column: 1 })
      }
    })
  }
)

export const isJsonObject = isObject