// Compiles Quill sources to emitted JS through the WASM bridge, the same route the
// playground takes, so a runner test runs what the compiler makes now. The compiler
// is built from the Go source on first use.
import { readFileSync } from "node:fs";
import { runInThisContext } from "node:vm";
import { Schema } from "effect";
import { buildQuillWasm, repoRoot } from "../../compiler/build";

export interface QuillSource {
  readonly name: string;
  readonly source: string;
}

const Compiled = Schema.Struct({
  files: Schema.optionalKey(
    Schema.Array(
      Schema.Struct({ name: Schema.String, emitted: Schema.optionalKey(Schema.String) }),
    ),
  ),
  diagnostics: Schema.optionalKey(Schema.Array(Schema.Struct({ message: Schema.String }))),
  error: Schema.optionalKey(Schema.String),
});

let quillCompile: Promise<(input: string) => string> | undefined;

const load = async (): Promise<(input: string) => string> => {
  const { wasm, glue } = buildQuillWasm();
  runInThisContext(glue);
  const go = new Go();
  const instance = await WebAssembly.instantiate(
    await WebAssembly.compile(new Uint8Array(wasm)),
    go.importObject,
  );
  void go.run(instance);
  await new Promise((resolve) => setTimeout(resolve, 0));
  if (!globalThis.quillCompile) throw new Error("quillCompile was not registered");
  return globalThis.quillCompile;
};

/** The repository's example, read from examples/. */
export const example = (file: string): QuillSource => ({
  name: file,
  source: readFileSync(`${repoRoot}examples/${file}`, "utf8"),
});

/** Emitted modules for the sources, named by the file they are imported as (`lib.quill` is `lib.js`). */
export const emit = async (runtime: string, files: ReadonlyArray<QuillSource>) => {
  quillCompile ??= load();
  const compile = await quillCompile;
  const result = Schema.decodeUnknownSync(Compiled)(
    JSON.parse(compile(JSON.stringify({ runtime, files }))),
  );
  if (result.error !== undefined) throw new Error(result.error);
  const problems = result.diagnostics ?? [];
  if (problems.length > 0) throw new Error(problems.map((p) => p.message).join("\n"));
  return (result.files ?? []).map((file) => ({
    name: file.name.replace(/\.quill$/, ".js"),
    js: file.emitted ?? "",
  }));
};
