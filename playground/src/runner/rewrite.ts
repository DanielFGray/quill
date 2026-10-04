// Import specifiers rewritten for the frame. The frame mints one blob: URL per
// published file, but a rewritten module must name its siblings' final URLs
// before any blob exists, so specifiers are rewritten to synthetic absolute
// URLs under https://quill.invalid/ (never fetched: the frame's exact-match
// import map holds each one) instead of to blob: URLs. Emitted code only ever
// spells three shapes (internal/emit/emit.go jsModulePath, emitterModulePath):
// /quill-runtime/<file>, ./<file>, and foreign passthrough. Anything else is
// left as written, so it fails at import exactly as it does in the Worker:
// "../" already 404s against the service worker's flat directory, and a bare
// specifier has no import map in either runner.
import { parse } from "acorn";
import { Option, Predicate, Result, Schema } from "effect";

export class RewriteError extends Schema.TaggedError<RewriteError>()("RewriteError", {
  reason: Schema.Literals(["syntax"]),
  message: Schema.String,
}) {}

/** The synthetic URL of a runtime file, e.g. index.js. */
export const runtimeFile = (name: string): string => `https://quill.invalid/quill-runtime/${name}`;

/** The synthetic URL of an emitted module of one run, e.g. main.js. */
export const runFile = (runId: string, name: string): string =>
  `https://quill.invalid/quill-run/${runId}/${name}`;

/** The synthetic URL a specifier means, in the importing file's namespace.
 * Relative specifiers resolve inside the importing file's own files: the
 * runtime's `./ref.js` and a run's `./ref.js` are different modules, which
 * is why the parent posts each file's kind. Anything else is left as
 * written. */
export const resolveSpecifier = (
  runId: string,
  kind: "runtime" | "run",
  specifier: string,
): Option.Option<string> => {
  if (specifier.startsWith("/quill-runtime/")) {
    const name = specifier.slice("/quill-runtime/".length);
    return name === "" || name.includes("/") ? Option.none() : Option.some(runtimeFile(name));
  }
  if (specifier.startsWith("./")) {
    const name = specifier.slice("./".length);
    if (name === "" || name.includes("/")) return Option.none();
    return Option.some(kind === "runtime" ? runtimeFile(name) : runFile(runId, name));
  }
  return Option.none();
};

/**
 * Rewrites each static or dynamic import of `source` that names a published
 * file to its synthetic URL, leaving positions otherwise byte for byte: line
 * numbers survive, so stack frames still map through the emitted source maps.
 */
export const rewriteImports = (
  source: string,
  runId: string,
  kind: "runtime" | "run",
): Result.Result<string, RewriteError> =>
  Result.flatMap(
    Result.try({
      try: () => parse(source, { ecmaVersion: "latest", sourceType: "module" }),
      catch: (cause) =>
        new RewriteError({
          reason: "syntax",
          message: cause instanceof Error ? cause.message : String(cause),
        }),
    }),
    (program) => {
      const edits: Array<{ at: number; end: number; text: string }> = [];
      visit(program, edits, runId, kind);
      // Last position first, so an edit does not move the ones before it.
      return Result.succeed(
        edits
          .toSorted((a, b) => b.at - a.at)
          .reduce((out, edit) => out.slice(0, edit.at) + edit.text + out.slice(edit.end), source),
      );
    },
  );

// Every module source of the tree: the emitter only writes static imports,
// but a hand-written sibling module may hold a dynamic import of a literal,
// and leaving one unrewritten would fail it in the frame while the Worker
// loads it. Anything that is not an object, or not one of the four shapes,
// is walked through rather than judged.
const visit = (
  value: unknown,
  edits: Array<{ at: number; end: number; text: string }>,
  runId: string,
  kind: "runtime" | "run",
): void => {
  if (Array.isArray(value)) {
    for (const item of value) visit(item, edits, runId, kind);
    return;
  }
  if (!Predicate.isObject(value)) return;
  if (Predicate.hasProperty(value, "type") && Predicate.isString(value.type)) {
    if (
      value.type === "ImportDeclaration" ||
      value.type === "ExportAllDeclaration" ||
      value.type === "ImportExpression"
    ) {
      if (Predicate.hasProperty(value, "source")) literalOf(value.source, edits, runId, kind);
    } else if (value.type === "ExportNamedDeclaration") {
      if (
        Predicate.hasProperty(value, "source") &&
        value.source !== null &&
        value.source !== undefined
      ) {
        literalOf(value.source, edits, runId, kind);
      }
    }
  }
  for (const child of Object.values(value)) visit(child, edits, runId, kind);
};

// A module source the frame can import: a string literal naming a published
// file becomes its synthetic URL, anything else stays as written.
const literalOf = (
  source: unknown,
  edits: Array<{ at: number; end: number; text: string }>,
  runId: string,
  kind: "runtime" | "run",
): void => {
  if (!Predicate.isObject(source) || !Predicate.hasProperty(source, "type")) return;
  if (source.type !== "Literal") return;
  if (!Predicate.hasProperty(source, "value") || !Predicate.isString(source.value)) return;
  if (!Predicate.hasProperty(source, "start") || !Predicate.isNumber(source.start)) return;
  if (!Predicate.hasProperty(source, "end") || !Predicate.isNumber(source.end)) return;
  const resolved = resolveSpecifier(runId, kind, source.value);
  if (Option.isNone(resolved)) return;
  edits.push({ at: source.start, end: source.end, text: JSON.stringify(resolved.value) });
};
