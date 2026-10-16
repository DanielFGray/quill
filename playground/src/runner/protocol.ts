// Worker and frame messages. Timeline values are defined in runner-core so the same
// execution model can run in a browser worker or directly under Bun.
import { Schema } from "effect";
import {
  Call as CallSchema,
  HostFault as HostFaultSchema,
  RunExit as RunExitSchema,
  Site as SiteSchema,
  TimelineEvent as TimelineEventSchema,
  TraceEvent as TraceEventSchema,
} from "@quill/runner-core/protocol";

export const Ending = Schema.Union([
  RunExitSchema,
  Schema.Struct({ kind: Schema.Literal("interrupted") }),
  Schema.Struct({ kind: Schema.Literal("timeout"), ms: Schema.Finite }),
  Schema.Struct({ kind: Schema.Literal("crashed"), message: Schema.String }),
]);
export type Ending = typeof Ending.Type;

export class RunReport extends Schema.Class<RunReport>("quill/runner/RunReport")({
  ending: Ending,
  events: Schema.Array(TimelineEventSchema),
  durationMs: Schema.Finite,
}) {}

export class LoadFailed extends Schema.TaggedError<LoadFailed>()("LoadFailed", {
  what: Schema.Literals(["module", "host", "runtime"]),
  message: Schema.String,
  site: Schema.optionalKey(SiteSchema),
}) {}

export class ProtocolError extends Schema.TaggedError<ProtocolError>()("ProtocolError", {
  message: Schema.String,
}) {}

export const RunnerError = Schema.Union([LoadFailed, ProtocolError]);
export type RunnerError = typeof RunnerError.Type;

export const WorkerRequest = Schema.Struct({
  entryUrl: Schema.String,
  runtimeUrl: Schema.String,
  hostSource: Schema.String,
  binding: Schema.String,
});
export type WorkerRequest = typeof WorkerRequest.Type;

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

export const FrameReady = Schema.Struct({ tag: Schema.Literal("frame-ready") });
export const FrameHeartbeat = Schema.Struct({ tag: Schema.Literal("frame-heartbeat") });

export interface RunnerHandle {
  readonly post: (message: WorkerRequest | FrameEnvelope) => void;
  readonly onMessage: (listener: (data: unknown) => void) => void;
  readonly onError: (listener: (message: string) => void) => void;
  readonly onHeartbeat: (listener: () => void) => void;
  readonly onInterrupt: (listener: () => void) => void;
  readonly interrupt: () => void;
  readonly terminate: () => void;
}

export const WorkerEvent = Schema.Union([
  Schema.TaggedStruct("Call", { call: CallSchema }),
  Schema.TaggedStruct("Print", { text: Schema.String }),
  Schema.TaggedStruct("Fault", { fault: HostFaultSchema }),
  Schema.TaggedStruct("Trace", { trace: TraceEventSchema }),
  Schema.TaggedStruct("Done", { exit: RunExitSchema, durationMs: Schema.Finite }),
  Schema.TaggedStruct("NotLoaded", {
    what: Schema.Literals(["module", "host", "runtime"]),
    message: Schema.String,
    site: Schema.optionalKey(SiteSchema),
  }),
]);
export type WorkerEvent = typeof WorkerEvent.Type;

export const workerEvent = (event: TimelineEventSchema): typeof WorkerEvent.Encoded => {
  switch (event._tag) {
    case "Call":
    case "Print":
    case "Fault":
      return event;
    case "raised":
    case "caught":
    case "passed":
    case "lookup":
      return { _tag: "Trace", trace: event };
    default: {
      const exhaustive: never = event;
      return exhaustive;
    }
  }
};
