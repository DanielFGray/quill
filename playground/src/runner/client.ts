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
  type Call,
  type Ending,
  type PositionedFault,
  type WorkerRequest,
} from "./protocol";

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

/** One running Worker, reduced to what a run needs. */
export interface WorkerHandle {
  readonly post: (request: WorkerRequest) => void;
  readonly onMessage: (listener: (data: unknown) => void) => void;
  readonly onError: (listener: (message: string) => void) => void;
  readonly terminate: () => void;
}

/** Starts a fresh Worker. */
export class WorkerHost extends Context.Service<
  WorkerHost,
  { readonly start: () => WorkerHandle }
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
  const ending = yield* Effect.callback<Ending, LoadFailed | ProtocolError>((resume) => {
    worker.onMessage((data) => {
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
    worker.onError((message) => resume(Effect.succeed({ kind: "crashed", message })));
    worker.post({
      entryUrl: new URL(request.entry, base).href,
      runtimeUrl: modules.runtimeUrl,
      hostSource: request.hostSource,
      binding: request.binding ?? "main",
    });
  }).pipe(
    // Everything the Worker sent before it was terminated is already in the log.
    Effect.timeoutOrElse({
      duration: request.timeoutMs,
      orElse: () => Effect.succeed<Ending>({ kind: "timeout", ms: request.timeoutMs }),
    }),
  );

  const elapsed = (yield* Clock.currentTimeMillis) - started;
  return new RunReport({ ending, ...log.report(elapsed) });
}, Effect.scoped);

// The events of one run, folded as they arrive.
class RunLog {
  readonly calls: Array<Call> = [];
  readonly output: Array<string> = [];
  readonly faults: Array<PositionedFault> = [];
  durationMs: number | undefined = undefined;

  add(event: Exclude<WorkerEvent, { readonly _tag: "Done" | "NotLoaded" }>): void {
    if (event._tag === "Call") this.calls.push(event.call);
    else if (event._tag === "Print") this.output.push(event.text);
    else this.faults.push(event.fault);
  }

  /** The Worker's own duration when the program finished; otherwise the time the client waited. */
  report(elapsed: number) {
    return {
      calls: this.calls,
      output: this.output,
      faults: this.faults,
      durationMs: this.durationMs ?? elapsed,
    };
  }
}

const decodeEvent = Schema.decodeUnknownResult(WorkerEvent);
