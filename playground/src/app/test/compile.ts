// Compiles sources through the real WASM build, the route the page takes, so a test here works
// on what the compiler makes now and no result is written by hand.
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { runInThisContext } from "node:vm";
import { Effect } from "effect";
import { buildQuillWasm, repoRoot } from "../../compiler/build";
import { Compiler, CompilerError, layerFrom } from "../../compiler/compiler";
import type { SourceFile } from "@quill/runner-core/contract";

/** A repository source file, loaded for a compiler or runner test. */
export const repoSource = (dir: string, name: string): SourceFile => ({
  name,
  source: readFileSync(join(repoRoot, dir, name), "utf8"),
});

let layer: ReturnType<typeof makeLayer> | undefined;

const makeLayer = (runtimeSpecifier: string) => {
  const { wasm, glue } = buildQuillWasm();
  runInThisContext(glue);
  return layerFrom(runtimeSpecifier, (imports) =>
    Effect.tryPromise({
      try: async () => WebAssembly.instantiate(await WebAssembly.compile(wasm.slice()), imports),
      catch: (cause) => new CompilerError({ stage: "load", message: String(cause) }),
    }),
  );
};

/** The compile result of `files`. The compiler is built and loaded on first use, for one runtime specifier. */
export const compileFiles = (runtimeSpecifier: string, files: ReadonlyArray<SourceFile>) => {
  layer ??= makeLayer(runtimeSpecifier);
  return Effect.runPromise(
    Compiler.use((compiler) => compiler.compile(files)).pipe(Effect.provide(layer)),
  );
};
