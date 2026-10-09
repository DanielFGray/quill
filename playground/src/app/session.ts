// A session is every file, the active tab, and the host source that supplies the program's
// capabilities. It lives in the URL hash, so a link reproduces it: JSON, deflated with the
// platform's CompressionStream, then base64url. No dependency.
import { Effect, Schema } from "effect";
import { SourceFile } from "@quill/runner-core/contract";

export const Session = Schema.Struct({
  files: Schema.NonEmptyArray(SourceFile),
  active: Schema.String,
  /** The text of host.js. Empty until the user generates or writes it. */
  host: Schema.String,
  // Deployed URL hashes predate the modules field.
  modules: Schema.Array(Schema.Struct({ name: Schema.String, js: Schema.String })).pipe(
    Schema.withDecodingDefaultKey(Effect.succeed([])),
  ),
  // Hashes from before drawing runs predate this too: a plain program.
  draws: Schema.Boolean.pipe(Schema.withDecodingDefaultKey(Effect.succeed(false))),
});
export type Session = typeof Session.Type;

export class SessionError extends Schema.TaggedError<SessionError>()("SessionError", {
  message: Schema.String,
}) {}

const json = Schema.fromJsonString(Session);
const base64Url = Schema.Uint8ArrayFromBase64Url;

export const encodeSession = Effect.fn("encodeSession")(function* (session: Session) {
  const text = yield* Schema.encodeEffect(json)(session).pipe(Effect.mapError(failure));
  const bytes = yield* pipe(new TextEncoder().encode(text), "deflate-raw", CompressionStream);
  return yield* Schema.encodeEffect(base64Url)(bytes).pipe(Effect.mapError(failure));
});

/** `hash` is `location.hash`, with or without its leading `#`. */
export const decodeSession = Effect.fn("decodeSession")(function* (hash: string) {
  const bytes = yield* Schema.decodeEffect(base64Url)(hash.replace(/^#/, "")).pipe(
    Effect.mapError(failure),
  );
  const text = yield* pipe(bytes, "deflate-raw", DecompressionStream);
  return yield* Schema.decodeEffect(json)(new TextDecoder().decode(text)).pipe(
    Effect.mapError(failure),
  );
});

const failure = (cause: { readonly message: string }) =>
  new SessionError({ message: cause.message });

const pipe = (
  bytes: Uint8Array,
  format: CompressionFormat,
  Stream: typeof CompressionStream | typeof DecompressionStream,
) =>
  Effect.tryPromise({
    try: async () =>
      new Uint8Array(
        await new Response(
          new Blob([bytes.slice()]).stream().pipeThrough(new Stream(format)),
        ).arrayBuffer(),
      ),
    catch: (cause) => new SessionError({ message: String(cause) }),
  });
