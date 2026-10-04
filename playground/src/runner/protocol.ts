// The data that crosses the Worker boundary and the errors a run can end in.
// Everything here is a Schema, because a message from a Worker is untrusted input
// to the main thread and is decoded once, where it arrives.
import { Schema } from "effect";

// A Quill value made safe to show: the Worker turns every value that leaves the
// program (call arguments, results, an Exit's payload) into one of these, so the UI
// renders a plain tree and never touches a runtime object.
export type Display =
  | { readonly _tag: "unit" }
  | { readonly _tag: "string"; readonly value: string }
  | { readonly _tag: "number"; readonly value: number }
  | { readonly _tag: "bool"; readonly value: boolean }
  | { readonly _tag: "bytes"; readonly value: ReadonlyArray<number> }
  | { readonly _tag: "tagged"; readonly tag: string; readonly fields: ReadonlyArray<DisplayField> }
  | { readonly _tag: "record"; readonly fields: ReadonlyArray<DisplayField> }
  | { readonly _tag: "list"; readonly items: ReadonlyArray<Display> }
  | { readonly _tag: "map"; readonly entries: ReadonlyArray<DisplayEntry> }
  | { readonly _tag: "ref"; readonly id: number; readonly value: Display }
  | { readonly _tag: "function"; readonly name: string }
  | { readonly _tag: "opaque"; readonly description: string };

export interface DisplayField {
  readonly name: string;
  readonly value: Display;
}

export interface DisplayEntry {
  readonly key: Display;
  readonly value: Display;
}

const display = Schema.suspend((): Schema.Codec<Display> => Display);

const DisplayField: Schema.Codec<DisplayField> = Schema.Struct({
  name: Schema.String,
  value: display,
});

const DisplayEntry: Schema.Codec<DisplayEntry> = Schema.Struct({
  key: display,
  value: display,
});

export const Display: Schema.Codec<Display> = Schema.Union([
  Schema.TaggedStruct("unit", {}),
  Schema.TaggedStruct("string", { value: Schema.String }),
  // A Quill number is a float64 and may be NaN or infinite, so this one is not Finite.
  // @effect-diagnostics-next-line schemaNumber:off
  Schema.TaggedStruct("number", { value: Schema.Number }),
  Schema.TaggedStruct("bool", { value: Schema.Boolean }),
  Schema.TaggedStruct("bytes", { value: Schema.Array(Schema.Finite) }),
  Schema.TaggedStruct("tagged", { tag: Schema.String, fields: Schema.Array(DisplayField) }),
  Schema.TaggedStruct("record", { fields: Schema.Array(DisplayField) }),
  Schema.TaggedStruct("list", { items: Schema.Array(display) }),
  Schema.TaggedStruct("map", { entries: Schema.Array(DisplayEntry) }),
  Schema.TaggedStruct("ref", { id: Schema.Finite, value: display }),
  Schema.TaggedStruct("function", { name: Schema.String }),
  Schema.TaggedStruct("opaque", { description: Schema.String }),
]);

// One call the program made across the host boundary. A call that threw carries the
// message instead of a result.
export const Call = Schema.Union([
  Schema.Struct({
    label: Schema.String,
    fn: Schema.String,
    args: Schema.Array(Display),
    result: Display,
  }),
  Schema.Struct({
    label: Schema.String,
    fn: Schema.String,
    args: Schema.Array(Display),
    thrown: Schema.String,
  }),
]);
export type Call = typeof Call.Type;

// How a run ended, which is the Exit of the program as data. The three failure
// channels stay apart, exactly as they are in the runtime's Cause.
export const RunExit = Schema.Union([
  Schema.Struct({ kind: Schema.Literal("success"), value: Display }),
  Schema.Struct({
    kind: Schema.Literal("failure"),
    channel: Schema.Literal("fail"),
    error: Display,
  }),
  Schema.Struct({
    kind: Schema.Literal("failure"),
    channel: Schema.Literal("die"),
    defect: Display,
  }),
  Schema.Struct({
    kind: Schema.Literal("failure"),
    channel: Schema.Literal("interrupt"),
    interruptedBy: Display,
  }),
]);
export type RunExit = typeof RunExit.Type;

// A host fault is the host stub's fault, not the program's. The runtime turns both into
// a defect in the Exit, which hides the cause, so the Worker also records them here.
export const HostFault = Schema.Union([
  /** The program asked for a capability, or a function of one, that the stub does not supply. */
  Schema.TaggedStruct("MissingCapability", {
    label: Schema.String,
    fn: Schema.optionalKey(Schema.String),
  }),
  /** A function of the stub threw. */
  Schema.TaggedStruct("HostThrew", {
    label: Schema.String,
    fn: Schema.String,
    message: Schema.String,
  }),
]);
export type HostFault = typeof HostFault.Type;

/** A stack frame in one of this run's published modules, using zero-based JS positions. */
export const Site = Schema.Struct({
  module: Schema.String,
  line: Schema.Finite,
  column: Schema.Finite,
});
export type Site = typeof Site.Type;

export const TraceEvent = Schema.Union([
  Schema.TaggedStruct("raised", {
    defect: Schema.Boolean,
    value: Display,
    site: Schema.optionalKey(Site),
  }),
  Schema.TaggedStruct("caught", { tag: Schema.String, site: Schema.optionalKey(Site) }),
  Schema.TaggedStruct("passed", {
    tag: Schema.String,
    handles: Schema.String,
    site: Schema.optionalKey(Site),
  }),
  Schema.TaggedStruct("lookup", { label: Schema.String, site: Schema.optionalKey(Site) }),
]);
export type TraceEvent = typeof TraceEvent.Type;

export const TimelineEvent = Schema.Union([
  Schema.TaggedStruct("Call", { call: Call }),
  Schema.TaggedStruct("Print", { text: Schema.String }),
  Schema.TaggedStruct("Fault", { fault: HostFault }),
  TraceEvent,
]);
export type TimelineEvent = typeof TimelineEvent.Type;

// How a run ended once the program had started: with the program's own Exit, or because
// the run was cut off. The ordered event stream is the sole record of work done so far.
export const Ending = Schema.Union([
  RunExit,
  Schema.Struct({ kind: Schema.Literal("interrupted") }),
  /** The run did not finish within its time limit; the Worker was terminated. */
  Schema.Struct({ kind: Schema.Literal("timeout"), ms: Schema.Finite }),
  /** The Worker died while the program ran. */
  Schema.Struct({ kind: Schema.Literal("crashed"), message: Schema.String }),
]);
export type Ending = typeof Ending.Type;

export class RunReport extends Schema.Class<RunReport>("quill/runner/RunReport")({
  ending: Ending,
  events: Schema.Array(TimelineEvent),
  durationMs: Schema.Finite,
}) {}

// The ways a run ends without a report: nothing ran.

/** A module of the program, the host stub, or the runtime did not load, or the binding cannot run. */
export class LoadFailed extends Schema.TaggedError<LoadFailed>()("LoadFailed", {
  what: Schema.Literals(["module", "host", "runtime"]),
  message: Schema.String,
}) {}

/** The Worker sent something the protocol does not allow. */
export class ProtocolError extends Schema.TaggedError<ProtocolError>()("ProtocolError", {
  message: Schema.String,
}) {}

export const RunnerError = Schema.Union([LoadFailed, ProtocolError]);
export type RunnerError = typeof RunnerError.Type;

// What a runner is asked to do. The modules are not in the request: the
// client publishes them first and the runner imports them by URL, so their
// relative imports resolve for real. `binding` names the Effect binding to
// run. The frame gets the same shape with synthetic URLs (see below); the
// schemas stay shared so both runners feed one recording path.
export const WorkerRequest = Schema.Struct({
  entryUrl: Schema.String,
  runtimeUrl: Schema.String,
  hostSource: Schema.String,
  binding: Schema.String,
});
export type WorkerRequest = typeof WorkerRequest.Type;

// What the parent posts to the frame for one run: the same WorkerRequest the
// Worker would get (its URLs are synthetic https://quill.invalid/ URLs the
// frame's import map holds), plus every module as text. The frame mints one
// blob: URL per file, rewrites each import specifier to its synthetic URL,
// and runs the same execute() behind postMessage. `kind` keeps the runtime's
// flat file names apart from the run's: an emitted index.js must not answer
// for the runtime's.
export const FrameFile = Schema.Struct({
  kind: Schema.Literals(["runtime", "run"]),
  name: Schema.String,
  js: Schema.String,
});
export type FrameFile = typeof FrameFile.Type;

export const FrameEnvelope = Schema.Struct({
  runId: Schema.String,
  request: WorkerRequest,
  files: Schema.Array(FrameFile),
});
export type FrameEnvelope = typeof FrameEnvelope.Type;

// The frame's readiness signal: its bundle loaded and its handler is armed.
// Not a WorkerEvent (the run has not started); the frame listener consumes
// it before the client decodes events.
export const FrameReady = Schema.Struct({ tag: Schema.Literal("frame-ready") });
export const FrameHeartbeat = Schema.Struct({ tag: Schema.Literal("frame-heartbeat") });

/** One running Worker or frame, reduced to what a run needs. */
export interface RunnerHandle {
  readonly post: (message: WorkerRequest | FrameEnvelope) => void;
  readonly onMessage: (listener: (data: unknown) => void) => void;
  readonly onError: (listener: (message: string) => void) => void;
  readonly onHeartbeat: (listener: () => void) => void;
  readonly onInterrupt: (listener: () => void) => void;
  readonly interrupt: () => void;
  readonly terminate: () => void;
}

// What the Worker sends back, one message per event, as it happens. A Worker that is
// terminated mid-run leaves every event it had already sent. A run is over at Done or
// NotLoaded.
export const WorkerEvent = Schema.Union([
  Schema.TaggedStruct("Call", { call: Call }),
  Schema.TaggedStruct("Print", { text: Schema.String }),
  Schema.TaggedStruct("Fault", { fault: HostFault }),
  Schema.TaggedStruct("Trace", { trace: TraceEvent }),
  Schema.TaggedStruct("Done", { exit: RunExit, durationMs: Schema.Finite }),
  Schema.TaggedStruct("NotLoaded", {
    what: Schema.Literals(["module", "host", "runtime"]),
    message: Schema.String,
  }),
]);
export type WorkerEvent = typeof WorkerEvent.Type;
