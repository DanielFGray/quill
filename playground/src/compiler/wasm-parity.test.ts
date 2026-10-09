// The real quillCompile export, end to end: the wasm built from this checkout, called directly
// the way a page calls it, decoded with the contract schema, and compared with the native
// inspect.Compile for the same input. The two .native.json fixtures beside this file are that
// native output over the fixture .quill sources, so a change to either side of the contract
// that the other does not follow fails here. compiler.test.ts drives the same module through
// the Compiler service; this test pins the export itself.
//
// Regenerating the fixtures: run inspect.Compile over parity/{clean,failing}.quill with
// Runtime "/quill-runtime/index.js" (the same code path cmd/quill/parity_test.go exercises
// natively) and write the JSON back.
import { readFileSync } from "node:fs";
import { runInThisContext } from "node:vm";
import { Effect, Schema } from "effect";
import { beforeAll, describe, expect, it } from "vitest";
import { buildQuillWasm } from "./build";
import { Response } from "@quill/runner-core/contract";

const runtime = "/quill-runtime/index.js";
const decode = Schema.decodeUnknownEffect(Schema.fromJsonString(Response));
const fixture = (name: string) => readFileSync(new URL(`parity/${name}`, import.meta.url), "utf8");

let call: (inputJSON: string) => string;

beforeAll(async () => {
  const { wasm, glue } = buildQuillWasm();
  runInThisContext(glue);
  const go = new Go();
  const { instance } = await WebAssembly.instantiate(wasm.slice(), go.importObject);
  // Never resolves: main blocks so quillCompile stays callable.
  void go.run(instance);
  // main registers the export on the first scheduler turn.
  await new Promise((resolve) => setTimeout(resolve, 0));
  if (typeof globalThis.quillCompile !== "function") {
    throw new Error("quillCompile was not registered");
  }
  call = globalThis.quillCompile;
}, 120_000);

const compiled = async (name: string) => {
  const source = fixture(`${name}.quill`);
  const input = { files: [{ name: `${name}.quill`, source }], runtime };
  const response = await Effect.runPromise(decode(call(JSON.stringify(input))));
  if ("error" in response) throw new Error(`quillCompile failed: ${response.error}`);
  return response;
};

const native = async (name: string) => {
  const response = await Effect.runPromise(decode(fixture(`${name}.native.json`)));
  if ("error" in response) throw new Error(`the fixture is a Failure, not a Result`);
  return response;
};

describe("quillCompile", () => {
  it("returns the native inspect.Compile for a clean source", async () => {
    const result = await compiled("clean");
    expect(result.diagnostics).toEqual([]);
    expect(result.files[0]?.emitted).toBeDefined();
    expect(result.files[0]?.sourceMap).toBeDefined();
    expect(result).toEqual(await native("clean"));
  });

  it("returns the native inspect.Compile for a failing source", async () => {
    const result = await compiled("failing");
    expect(result.diagnostics).toHaveLength(1);
    expect(result.diagnostics[0]?.phase).toBe("parse");
    expect(result.files[0]?.emitted).toBeUndefined();
    expect(result).toEqual(await native("failing"));
  });
});
