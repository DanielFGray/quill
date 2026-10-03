// Turns a Quill value into a Display tree. Runs inside the Worker, next to the
// runtime, because only there can a Ref or a Map be told from a plain object.
//
// The shapes come from the runtime and the emitter, and nothing here may change them:
//   unit            null
//   string, number, bool   themselves
//   a constructed value    { _tag, ...user fields }, flat; every error, and a type with a
//                          field-carrying constructor
//   a constructor of an all-nullary type   its name as a string, so it shows as a string:
//                          a string value and a string-union value cannot be told apart at run time
//   a record               a plain object
//   a list                 an Array; bytes are a Uint8Array
//   a Ref                  { value }, known by runtime/js/ref.js's identity table
//   a Map                  a ValueMap (value_map.js) whose keys are stored as tokens
//   a function             opaque
import { Predicate } from "effect";
import type { Display, DisplayField } from "./protocol";

/** Reads the identity the runtime gave a Ref; `undefined` for anything that is not one. */
export type RefIdentity = (value: object) => number | undefined;

export const displayValue = (value: unknown, refIdentity: RefIdentity): Display =>
  new Displayer(refIdentity).show(value);

class Displayer {
  readonly #refIdentity: RefIdentity;
  // Refs on the path from the root to the value being shown. A Ref may hold a value
  // that reaches the Ref again, and a tree cannot show that, so the second visit is
  // shown as an opaque back-reference.
  readonly #open = new Set<number>();

  constructor(refIdentity: RefIdentity) {
    this.#refIdentity = refIdentity;
  }

  show(value: unknown): Display {
    if (value === null || value === undefined) return { _tag: "unit" };
    if (Predicate.isString(value)) return { _tag: "string", value };
    if (Predicate.isNumber(value)) return { _tag: "number", value };
    if (Predicate.isBoolean(value)) return { _tag: "bool", value };
    if (Predicate.isBigInt(value)) return { _tag: "opaque", description: `${value}n` };
    if (Predicate.isFunction(value)) return { _tag: "function", name: value.name };
    if (!Predicate.isObjectKeyword(value)) return { _tag: "opaque", description: typeof value };
    return this.showObject(value);
  }

  private showObject(value: object): Display {
    const id = this.#refIdentity(value);
    if (id !== undefined) return this.showRef(value, id);
    if (value instanceof Uint8Array) return { _tag: "bytes", value: Array.from(value) };
    if (Array.isArray(value)) return { _tag: "list", items: value.map((item) => this.show(item)) };
    if (value instanceof Error) return { _tag: "string", value: `${value.name}: ${value.message}` };
    if (Predicate.hasProperty(value, "program")) return { _tag: "opaque", description: "effect" };
    if (Predicate.hasProperty(value, "buckets") && value.buckets instanceof Map) {
      return this.showMap(value.buckets);
    }
    if (Predicate.hasProperty(value, "_tag") && Predicate.isString(value._tag)) {
      const { _tag, ...own } = value;
      return { _tag: "tagged", tag: _tag, fields: this.fields(own) };
    }
    return { _tag: "record", fields: this.fields(value) };
  }

  private fields(value: object): ReadonlyArray<DisplayField> {
    return Object.entries(value)
      .filter(([, field]) => !Predicate.isFunction(field))
      .map(([name, field]) => ({ name, value: this.show(field) }));
  }

  private showRef(ref: object, id: number): Display {
    if (this.#open.has(id)) return { _tag: "opaque", description: `ref #${id} (cycle)` };
    this.#open.add(id);
    try {
      return {
        _tag: "ref",
        id,
        value: this.show(Predicate.hasProperty(ref, "value") ? ref.value : null),
      };
    } finally {
      this.#open.delete(id);
    }
  }

  // A ValueMap stores each key as the token list data.js made of it, not as the key.
  // The tokens are a pre-order walk, so the key is read back by walking them again.
  private showMap(buckets: Map<unknown, unknown>): Display {
    const entries = [...buckets.values()]
      .flatMap((bucket) => (Array.isArray(bucket) ? bucket : []))
      .map((entry) => ({
        key: Predicate.hasProperty(entry, "key")
          ? this.keyFromTokens(entry.key)
          : { _tag: "unit" as const },
        value: this.show(Predicate.hasProperty(entry, "value") ? entry.value : null),
      }));
    return { _tag: "map", entries };
  }

  private keyFromTokens(tokens: unknown): Display {
    if (!Array.isArray(tokens)) return { _tag: "opaque", description: "unreadable key" };
    return new TokenReader(tokens, this).read();
  }
}

// Reads one value from a token list. Tokens are [kind, payload]: u unit, b bool,
// s string, n number, r ref (payload is the Ref), a array of N values, o object of N
// fields each written as an [f, name] token then the value.
class TokenReader {
  #at = 0;
  readonly #tokens: ReadonlyArray<unknown>;
  readonly #owner: Displayer;

  constructor(tokens: ReadonlyArray<unknown>, owner: Displayer) {
    this.#tokens = tokens;
    this.#owner = owner;
  }

  read(): Display {
    const token = this.#tokens[this.#at++];
    if (!Array.isArray(token)) return { _tag: "opaque", description: "unreadable key" };
    const [kind, payload] = token;
    if (kind === "u") return { _tag: "unit" };
    if (kind === "b" || kind === "s" || kind === "n" || kind === "r")
      return this.#owner.show(payload);
    if (kind === "a" && Predicate.isNumber(payload)) {
      return { _tag: "list", items: Array.from({ length: payload }, () => this.read()) };
    }
    if (kind === "o" && Predicate.isNumber(payload)) {
      const fields = Array.from({ length: payload }, () => {
        const name = this.#tokens[this.#at++];
        const value = this.read();
        return { name: Array.isArray(name) ? String(name[1]) : "?", value };
      });
      return { _tag: "record", fields };
    }
    return { _tag: "opaque", description: "unreadable key" };
  }
}
