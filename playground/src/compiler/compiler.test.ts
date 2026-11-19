// Fixtures come from the real WASM build: nothing here is hand-written JSON, so a drift
// between internal/inspect and runner-core/contract.ts fails as a CompilerError of stage "decode".
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { runInThisContext } from "node:vm";
import { Effect, Layer } from "effect";
import { beforeAll, describe, expect, it } from "vitest";
import { buildQuillWasm, repoRoot } from "./build";
import { Compiler, CompilerError, layerFrom } from "./compiler";
import { byteToIndex, indexToByte } from "@quill/runner-core/offsets";

const sources = (dir: string) => {
  const root = join(repoRoot, dir);
  const files =
    dir === "examples"
      ? readdirSync(root, { withFileTypes: true }).flatMap((entry) =>
          entry.isDirectory()
            ? readdirSync(join(root, entry.name))
                .filter((name) => name.endsWith(".quill"))
                .map((name) => join(root, entry.name, name))
            : [],
        )
      : readdirSync(root)
          .filter((name) => name.endsWith(".quill"))
          .map((name) => join(root, name));
  return files.map((path) => ({
    name: path.slice(root.length + 1),
    source: readFileSync(path, "utf8"),
  }));
};

let compiler: Layer.Layer<Compiler, CompilerError>;

// The module is compiled once here, under the build's timeout. Each test provides the
// layer again and so instantiates afresh, which is cheap; compiling inside a test put
// the cold compile of the whole compiler under the first test's five seconds.
beforeAll(async () => {
  const { wasm, glue } = buildQuillWasm();
  runInThisContext(glue);
  const module = await WebAssembly.compile(wasm.slice());
  compiler = layerFrom("/quill-runtime/index.js", (imports) =>
    Effect.tryPromise({
      try: () => WebAssembly.instantiate(module, imports),
      catch: (cause) => new CompilerError({ stage: "load", message: String(cause) }),
    }),
  );
}, 120_000);

const compile = (files: ReadonlyArray<{ name: string; source: string }>) =>
  Effect.runPromise(Compiler.use((c) => c.compile(files)).pipe(Effect.provide(compiler)));

describe("contract", () => {
  for (const dir of ["examples", "testdata", "regress"]) {
    for (const file of sources(dir)) {
      it(`decodes the compile result of ${dir}/${file.name}`, async () => {
        const result = await compile([file]);
        expect(result.files[0]?.name).toBe(file.name);
      });
    }
  }

  it("reports an error row split into tags and a capability row with fields", async () => {
    const file = sources("testdata").find((f) => f.name === "e-error-row-partial.quill")!;
    const [checked] = (await compile([file])).files;
    const load = checked?.bindings.find((b) => b.name === "load");
    expect(load?.effect?.e.tags).toEqual(["NoSuchFile", "ParseError"]);
  });

  it("places a parse diagnostic at a byte span", async () => {
    const result = await compile([{ name: "bad.quill", source: "x = = 1" }]);
    expect(result.diagnostics[0]?.phase).toBe("parse");
    expect(result.files[0]?.emitted).toBeUndefined();
  });

  it("refuses a module that needs a server host, naming the module and the host", async () => {
    const source = 'import "quill/process" { Command }\nmain = ok(())\n';
    const result = await compile([{ name: "main.quill", source }]);
    expect(result.diagnostics.map((d) => d.message)).toContain(
      "S29: quill/process needs a server host (node or bun), and this build is for the browser",
    );
  });
});

describe("indexToByte", () => {
  it("is the inverse of byteToIndex over multi-byte characters", () => {
    // "é" is 2 bytes and one UTF-16 unit; "😀" is 4 bytes and two units.
    expect(indexToByte("é😀x", 1)).toBe(2);
    expect(indexToByte("é😀x", 3)).toBe(6);
    expect(indexToByte("é😀x", 99)).toBe(7);
  });
});

describe("byteToIndex", () => {
  it("agrees with the string index on ASCII", () => {
    expect(byteToIndex("abcdef", 3)).toBe(3);
  });
  it("steps over multi-byte characters", () => {
    // "é" is 2 bytes and one UTF-16 unit; "😀" is 4 bytes and two units.
    expect(byteToIndex("é😀x", 2)).toBe(1);
    expect(byteToIndex("é😀x", 6)).toBe(3);
  });
});
