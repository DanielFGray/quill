// The main-thread side of a run. `run` publishes the emitted modules, starts a fresh
// Worker, folds the events it sends, and ends the run with a RunReport once the program
// started (even if it was cut off) or a RunnerError when nothing ran.
//
// Where modules are published and how a Worker starts are two services, because they
// are the two things that differ between a browser page (a service worker serves the
// modules, a web Worker runs them) and a test under node (a temp directory, a thread).
import { Clock, Context, Effect, Result, Schema, type Scope } from "effect";
import {
  LoadFailed,
  ProtocolError,
  RunReport,
  WorkerEvent,
  type Ending,
  type FrameFile,
  type RunnerHandle,
  type TimelineEvent,
} from "./protocol";
import { runFile, runtimeFile } from "./rewrite";
import { runtimeModules } from "./runtime-text";
import { FrameHost } from "./frame-host";

export interface ModuleSource {
  /** The published file name, such as `main.js`; other modules import it as `./main.js`. */
  readonly name: string;
  readonly js: string;
}

export interface RunRequest {
  readonly modules: ReadonlyArray<ModuleSource>;
  /** The `name` of the module that holds the binding. */
  readonly entry: string;
  /** The Effect binding to run; `main` when omitted. Only an Effect can be run. */
  readonly binding?: string;
  /** JS text whose default export is `(io) => ({ <label>: { <fn>(...args) {} } })`. */
  readonly hostSource: string;
  readonly timeoutMs: number;
}

/** Where emitted modules are served so that their relative imports resolve for real. */
export class ModuleHost extends Context.Service<
  ModuleHost,
  {
    /** The specifier the compiler is told to import the runtime from. */
    readonly runtimeSpecifier: string;
    /** The absolute URL of that same runtime entry, for the Worker. */
    readonly runtimeUrl: string;
    /** Publishes the modules for the life of the scope and returns their directory URL. */
    readonly publish: (
      runId: string,
      modules: ReadonlyArray<ModuleSource>,
    ) => Effect.Effect<string, LoadFailed, Scope.Scope>;
  }
>()("quill/runner/ModuleHost") {}

/** Starts a fresh Worker. */
export class WorkerHost extends Context.Service<
  WorkerHost,
  { readonly start: () => RunnerHandle }
>()("quill/runner/WorkerHost") {}

export const run = Effect.fn("runner.run")(function* (request: RunRequest) {
  const modules = yield* ModuleHost;
  const workers = yield* WorkerHost;
  const runId = yield* Effect.sync(() => crypto.randomUUID());

  const base = yield* modules.publish(runId, request.modules);
  const worker = yield* Effect.acquireRelease(
    Effect.sync(() => workers.start()),
    (handle) => Effect.sync(() => handle.terminate()),
  );

  const log = new RunLog();
  const started = yield* Clock.currentTimeMillis;
  const ending = yield* track(worker, request.timeoutMs, log, () =>
    worker.post({
      entryUrl: new URL(request.entry, base).href,
      runtimeUrl: modules.runtimeUrl,
      hostSource: request.hostSource,
      binding: request.binding ?? "main",
    }),
  );

  const elapsed = (yield* Clock.currentTimeMillis) - started;
  return new RunReport({ ending, ...log.report(elapsed) });
}, Effect.scoped);

/**
 * A run in the sandboxed frame: the runtime and the emitted modules travel as
 * text, the frame mints their blobs, and the request names the synthetic URLs
 * the frame's import map holds (see rewrite.ts). The recording path past the
 * post is the Worker's: same events, same report, same timeout.
 *
 * The frame outlives the run: its canvas is the program's visible output, and
 * the probes screenshot it after. Only a timeout removes it, to stop a
 * runaway loop; every other ending leaves the canvas standing until the next
 * run replaces it. The caller owns the returned handle from there.
 */
export const runFrame = Effect.fn("runner.runFrame")(function* (
  request: RunRequest,
  mountId: string,
) {
  const frames = yield* FrameHost;
  const runId = yield* Effect.sync(() => crypto.randomUUID());
  const frame = frames.start(mountId);

  const files: ReadonlyArray<FrameFile> = [
    ...runtimeModules().map(
      (module) => ({ kind: "runtime", name: module.name, js: module.js }) as const,
    ),
    ...request.modules.map(
      (module) => ({ kind: "run", name: module.name, js: module.js }) as const,
    ),
  ];
  const log = new RunLog();
  const begun = yield* Clock.currentTimeMillis;
  const ending = yield* track(frame, request.timeoutMs, log, () =>
    frame.post({
      runId,
      request: {
        entryUrl: runFile(runId, request.entry),
        runtimeUrl: runtimeFile("index.js"),
        hostSource: request.hostSource,
        binding: request.binding ?? "main",
      },
      files,
    }),
  );

  const elapsed = (yield* Clock.currentTimeMillis) - begun;
  const report = new RunReport({ ending, ...log.report(elapsed) });
  if (ending.kind === "timeout") {
    yield* Effect.sync(() => frame.terminate());
    return { report, handle: undefined };
  }
  return { report, handle: frame };
});

// One run's event fold, shared by both runners: arm the listeners, send the
// request, and end with a RunReport once the program started (even if it was
// cut off) or a RunnerError when nothing ran. Everything sent before the
// runner was terminated is already in the log.
const track = (
  handle: RunnerHandle,
  timeoutMs: number,
  log: RunLog,
  post: () => void,
): Effect.Effect<Ending, LoadFailed | ProtocolError> =>
  Effect.callback<Ending, LoadFailed | ProtocolError>((resume) => {
    handle.onMessage((data) => {
      const decoded = decodeEvent(data);
      if (Result.isFailure(decoded)) {
        resume(Effect.fail(new ProtocolError({ message: decoded.failure.message })));
        return;
      }
      const event = decoded.success;
      if (event._tag === "Done") {
        log.durationMs = event.durationMs;
        resume(Effect.succeed(event.exit));
      } else if (event._tag === "NotLoaded") {
        resume(Effect.fail(new LoadFailed({ what: event.what, message: event.message })));
      } else {
        log.add(event);
      }
    });
    handle.onError((message) => resume(Effect.succeed({ kind: "crashed", message })));
    post();
  }).pipe(
    Effect.timeoutOrElse({
      duration: timeoutMs,
      orElse: () => Effect.succeed<Ending>({ kind: "timeout", ms: timeoutMs }),
    }),
  );

// The events of one run, folded as they arrive.
class RunLog {
  readonly events: Array<TimelineEvent> = [];
  durationMs: number | undefined = undefined;

  add(event: Exclude<WorkerEvent, { readonly _tag: "Done" | "NotLoaded" }>): void {
    this.events.push(event._tag === "Trace" ? event.trace : event);
  }

  /** The Worker's own duration when the program finished; otherwise the time the client waited. */
  report(elapsed: number) {
    return {
      events: this.events,
      durationMs: this.durationMs ?? elapsed,
    };
  }
}

const decodeEvent = Schema.decodeUnknownResult(WorkerEvent);
