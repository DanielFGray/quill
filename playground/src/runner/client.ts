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
} from "./protocol";
import type { TimelineEvent } from "@quill/runner-core/protocol";
import { runFile, runtimeFile } from "@quill/runner-core/rewrite";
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
  const ending = yield* track(worker, request.timeoutMs, totalDeadline, log, () =>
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
  onStart: (handle: RunnerHandle) => void,
) {
  const frames = yield* FrameHost;
  const runId = yield* Effect.sync(() => crypto.randomUUID());
  const frame = frames.start(mountId);
  onStart(frame);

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
  const ending = yield* track(frame, request.timeoutMs, heartbeatDeadline, log, () =>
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
  if (ending.kind === "timeout" || ending.kind === "interrupted") {
    yield* Effect.sync(() => frame.terminate());
    return { report, handle: undefined };
  }
  return { report, handle: frame };
});

// One run's event fold, shared by both runners: arm the listeners, send the
// request, and end with a report once the program started or an error when
// nothing ran. The deadline policy decides whether time is total or idle time.
interface DeadlineTimer {
  readonly beat: () => void;
  readonly cancel: () => void;
}

type DeadlinePolicy = (timeoutMs: number, expire: () => void) => DeadlineTimer;

const totalDeadline: DeadlinePolicy = (timeoutMs, expire) => {
  const timer = setTimeout(expire, timeoutMs);
  return { beat: () => {}, cancel: () => clearTimeout(timer) };
};

const heartbeatDeadline: DeadlinePolicy = (timeoutMs, expire) => {
  let timer: ReturnType<typeof setTimeout> | undefined;
  const reset = () => {
    if (timer !== undefined) clearTimeout(timer);
    timer = setTimeout(expire, timeoutMs);
  };
  reset();
  return {
    beat: reset,
    cancel: () => {
      if (timer !== undefined) clearTimeout(timer);
    },
  };
};

const track = (
  handle: RunnerHandle,
  timeoutMs: number,
  deadlinePolicy: DeadlinePolicy,
  log: RunLog,
  post: () => void,
): Effect.Effect<Ending, LoadFailed | ProtocolError> =>
  Effect.callback<Ending, LoadFailed | ProtocolError>((resume) => {
    let active = true;
    let cancelDeadline = () => {};
    const finish = (result: Effect.Effect<Ending, LoadFailed | ProtocolError>): void => {
      if (!active) return;
      active = false;
      cancelDeadline();
      resume(result);
    };
    const deadline = deadlinePolicy(timeoutMs, () =>
      finish(Effect.succeed({ kind: "timeout", ms: timeoutMs })),
    );
    cancelDeadline = deadline.cancel;
    handle.onHeartbeat(() => {
      if (active) deadline.beat();
    });
    handle.onInterrupt(() => finish(Effect.succeed({ kind: "interrupted" })));
    handle.onMessage((data) => {
      if (!active) return;
      const decoded = decodeEvent(data);
      if (Result.isFailure(decoded)) {
        finish(Effect.fail(new ProtocolError({ message: decoded.failure.message })));
        return;
      }
      const event = decoded.success;
      if (event._tag === "Done") {
        log.durationMs = event.durationMs;
        finish(Effect.succeed(event.exit));
      } else if (event._tag === "NotLoaded") {
        finish(
          Effect.fail(
            new LoadFailed({
              what: event.what,
              message: event.message,
              ...(event.site === undefined ? {} : { site: event.site }),
            }),
          ),
        );
      } else {
        log.add(event);
      }
    });
    handle.onError((message) => finish(Effect.succeed({ kind: "crashed", message })));
    if (active) post();
    return Effect.sync(() => {
      active = false;
      cancelDeadline();
    });
  });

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
