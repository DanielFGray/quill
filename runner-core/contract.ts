// The TypeScript form of the contract in internal/inspect (Go is the source of truth: change
// it there first). Every Go `omitempty` field is an optional key, because Go omits the key
// rather than sending null.
import { Schema } from "effect";

export const Position = Schema.Struct({
  line: Schema.Finite,
  col: Schema.Finite,
  /** Byte offset into the UTF-8 source, not a UTF-16 index. See `byteToIndex`. */
  offset: Schema.Finite,
});
export type Position = typeof Position.Type;

export const Span = Schema.Struct({ start: Position, end: Position });
export type Span = typeof Span.Type;

export const ErrorRow = Schema.Struct({
  tags: Schema.Array(Schema.String),
  tail: Schema.optionalKey(Schema.String),
});
export type ErrorRow = typeof ErrorRow.Type;

// `type` is the whole printed type. `params` are the printed argument types in order and `result`
// is what follows the last argument; a field that is not a function has no params.
export const Field = Schema.Struct({
  name: Schema.String,
  type: Schema.String,
  params: Schema.Array(Schema.String),
  result: Schema.String,
});
export type Field = typeof Field.Type;

export const Capability = Schema.Struct({
  label: Schema.String,
  type: Schema.String,
  fields: Schema.Array(Field),
});
export type Capability = typeof Capability.Type;

export const CapabilityRow = Schema.Struct({
  capabilities: Schema.Array(Capability),
  tail: Schema.optionalKey(Schema.String),
});
export type CapabilityRow = typeof CapabilityRow.Type;

export const Effect = Schema.Struct({
  arity: Schema.Finite,
  a: Schema.String,
  e: ErrorRow,
  r: CapabilityRow,
});
export type Effect = typeof Effect.Type;

export interface Node {
  readonly kind: string;
  readonly role?: string;
  readonly span: Span;
  readonly text?: string;
  readonly type?: string;
  /** Present on a checked node whose type is an Effect: that type split into A, E and R. */
  readonly effect?: Effect;
  readonly public?: boolean;
  readonly children?: ReadonlyArray<Node>;
}

export const Node: Schema.Codec<Node> = Schema.Struct({
  kind: Schema.String,
  role: Schema.optionalKey(Schema.String),
  span: Span,
  text: Schema.optionalKey(Schema.String),
  type: Schema.optionalKey(Schema.String),
  effect: Schema.optionalKey(Effect),
  public: Schema.optionalKey(Schema.Boolean),
  children: Schema.optionalKey(Schema.Array(Schema.suspend((): Schema.Codec<Node> => Node))),
});

export const Diagnostic = Schema.Struct({
  phase: Schema.Literals(["parse", "check", "internal"]),
  file: Schema.String,
  span: Span,
  message: Schema.String,
  text: Schema.String,
  left: Schema.optionalKey(Schema.String),
  right: Schema.optionalKey(Schema.String),
});
export type Diagnostic = typeof Diagnostic.Type;

export const Binding = Schema.Struct({
  name: Schema.String,
  type: Schema.String,
  public: Schema.Boolean,
  imported: Schema.optionalKey(Schema.Boolean),
  // The whole declaration, equal to the span of its node in the checked tree. Absent for an
  // imported binding, which the file does not declare.
  span: Schema.optionalKey(Span),
  effect: Schema.optionalKey(Effect),
  // The runner can run the binding by name: the module's $entry gives it.
  runnable: Schema.optionalKey(Schema.Boolean),
});
export type Binding = typeof Binding.Type;

export const FileResult = Schema.Struct({
  name: Schema.String,
  // The emitted JavaScript module name, relative to the build's output root.
  module: Schema.String,
  parse: Schema.optionalKey(Node),
  checked: Schema.optionalKey(Node),
  bindings: Schema.Array(Binding),
  publicRow: Schema.optionalKey(CapabilityRow),
  requirements: Schema.optionalKey(CapabilityRow),
  emitted: Schema.optionalKey(Schema.String),
  // The JSON text of an ECMA-426 (version 3) source map from `emitted` to the Quill file. Present
  // exactly when `emitted` is. Unlike a Span, its lines and columns are 0-based UTF-16 code units.
  sourceMap: Schema.optionalKey(Schema.String),
});
export type FileResult = typeof FileResult.Type;

export const Result = Schema.Struct({
  files: Schema.Array(FileResult),
  diagnostics: Schema.Array(Diagnostic),
});
export type Result = typeof Result.Type;

export const SourceFile = Schema.Struct({ name: Schema.String, source: Schema.String });
export type SourceFile = typeof SourceFile.Type;

export const Input = Schema.Struct({
  files: Schema.Array(SourceFile),
  runtime: Schema.String,
  checkInt: Schema.optionalKey(Schema.Boolean),
  // Each emitted module also exports $entry, through which the runner runs a binding.
  entries: Schema.optionalKey(Schema.Boolean),
  host: Schema.optionalKey(Schema.Literals(["browser"])),
});
export type Input = typeof Input.Type;

/** cmd/quill-wasm answers a malformed call with this object instead of a Result. */
export const Failure = Schema.Struct({ error: Schema.String });

export const Response = Schema.Union([Result, Failure]);
