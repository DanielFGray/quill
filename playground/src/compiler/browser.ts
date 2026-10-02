import { Effect } from "effect";
import wasmUrl from "virtual:quill-wasm";
import { CompilerError, layerFrom } from "./compiler";

/** The compiler in a page: quill.wasm streamed from the URL the Vite plugin provides. */
export const browserCompiler = (runtimeSpecifier: string) =>
  layerFrom(runtimeSpecifier, (imports) =>
    Effect.tryPromise({
      try: async () => (await WebAssembly.instantiateStreaming(fetch(wasmUrl), imports)).instance,
      catch: (cause) => new CompilerError({ stage: "load", message: String(cause) }),
    }),
  );
