// The compiler as an Effect service. The WASM module loads once, when the layer builds, and
// stays resident. `compile` runs on the calling thread: see the note on `layerFrom`.
import { Context, Effect, Layer, Schema } from "effect";
import { Response, type Input, type Result, type SourceFile } from "@quill/runner-core/contract";

export class CompilerError extends Schema.TaggedError<CompilerError>()("CompilerError", {
  stage: Schema.Literals(["load", "call", "decode"]),
  message: Schema.String,
}) {}

export class Compiler extends Context.Service<
  Compiler,
  { readonly compile: (files: ReadonlyArray<SourceFile>) => Effect.Effect<Result, CompilerError> }
>()("quill/compiler/Compiler") {}

/**
 * Builds the service. `runtimeSpecifier` is the ES import specifier the emitted modules use for
 * the runtime; the caller owns it, because only the host that runs the modules can resolve it.
 * `instantiate` loads quill.wasm against Go's import object: the browser and the tests differ
 * only in where the bytes come from.
 *
 * Main thread or Worker: the compile call is synchronous Go inside WASM, so it blocks its
 * thread for as long as one compile takes. The brief asks for that cost to be measured and
 * recorded; the measurement and the decision are in the prog report for this slice.
 */
export const layerFrom = (
  runtimeSpecifier: string,
  instantiate: (imports: WebAssembly.Imports) => Effect.Effect<WebAssembly.Instance, CompilerError>,
) =>
  Layer.effect(
    Compiler,
    Effect.gen(function* () {
      const go = new Go();
      const instance = yield* instantiate(go.importObject);
      // go.run resolves only when the Go program exits, and main blocks forever.
      void go.run(instance);
      // main registers quillCompile before it blocks, but only after the first scheduler turn.
      yield* Effect.sleep(0);
      const call = yield* Effect.fromNullishOr(globalThis.quillCompile).pipe(
        Effect.mapError(
          () => new CompilerError({ stage: "load", message: "quillCompile was not registered" }),
        ),
      );
      const decode = Schema.decodeUnknownEffect(Schema.fromJsonString(Response));

      const compile = Effect.fn("Compiler.compile")(function* (files: ReadonlyArray<SourceFile>) {
        const input: Input = {
          files,
          runtime: runtimeSpecifier,
          checkInt: true,
          entries: true,
          host: "browser",
        };
        const json = yield* Effect.try({
          try: () => call(JSON.stringify(input)),
          catch: (cause) => new CompilerError({ stage: "call", message: String(cause) }),
        });
        const response = yield* decode(json).pipe(
          Effect.mapError(
            (cause) => new CompilerError({ stage: "decode", message: cause.message }),
          ),
        );
        return "error" in response
          ? yield* new CompilerError({ stage: "call", message: response.error })
          : response;
      });
      return Compiler.of({ compile });
    }),
  );
