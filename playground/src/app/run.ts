// Running a program from the page: which bindings can run, the request a run sends, and the
// state of the latest run. The runner (src/runner) does the work; this is the page's side.
import { Array as EffectArray, Effect, Option } from "effect";
import { createMemo, createSignal } from "solid-js";
import type { Binding, FileResult, Result } from "@quill/runner-core/contract";
import { run, runFrame, type RunRequest } from "../runner/client";
import type { RunReport, RunnerError, RunnerHandle } from "../runner/protocol";
import type { AppRuntime, Workspace } from "./workspace";

/** A run that reaches the Worker is cut off after this long, and its report says so. */
export const timeoutMs = 5000;

/**
 * The bindings of a module that can be run, as the compiler marks them (design.md#run-entry).
 * `main` comes first, because it is the program; the rest keep source order.
 */
export const runnables = (file: FileResult): ReadonlyArray<Binding> =>
  file.bindings
    .filter((b) => b.runnable === true)
    .toSorted((a, b) => Number(b.name === "main") - Number(a.name === "main"));

/**
 * The request for running `binding` of `entry`, or why there is none. A run never starts from a
 * result that has diagnostics, and only a module that compiled has JavaScript to send.
 */
export const runRequest = (
  result: Result,
  entry: string,
  binding: string,
  hostSource: string,
  modules: ReadonlyArray<{ readonly name: string; readonly js: string }>,
): Option.Option<RunRequest> =>
  result.diagnostics.length > 0
    ? Option.none()
    : EffectArray.findFirst(result.files, (file) => file.name === entry).pipe(
        Option.map((entryFile) => ({
          modules: [
            ...result.files.flatMap((f) =>
              f.emitted === undefined ? [] : [{ name: f.module, js: f.emitted }],
            ),
            ...modules,
          ],
          entry: entryFile.module,
          binding,
          hostSource,
          timeoutMs,
        })),
      );

export type RunState =
  | { readonly _tag: "Idle" }
  | { readonly _tag: "Running"; readonly binding: string }
  | { readonly _tag: "Finished"; readonly binding: string; readonly report: RunReport }
  | { readonly _tag: "NotRun"; readonly binding: string; readonly error: RunnerError };

/**
 * What the Run control offers and the latest run. Starting a run replaces the previous report.
 * It reads the workspace's settled result, so it never waits on the compiler. A workspace
 * whose program draws runs in the sandboxed frame mounted at `frame.mountId`; any other
 * program keeps the Worker.
 */
export function createRunner(
  runtime: AppRuntime,
  workspace: Workspace,
  frame: { readonly draws: () => boolean; readonly mountId: string },
) {
  const [state, setState] = createSignal<RunState>({ _tag: "Idle" });
  const [chosen, choose] = createSignal<string | undefined>(undefined);
  // The standing frame, if the last frame run left its canvas up. The next
  // run removes it first, whichever runner runs next.
  let standing: RunnerHandle | undefined;
  let active: RunnerHandle | undefined;
  let inFlight: Promise<RunState> | undefined;
  // A report describes the exact program that ran. Clearing bumps the generation, so a run
  // still in flight when its program is replaced cannot write its report over the new one.
  // A drawing program has no end of its own, so clearing also interrupts it: Stop goes with
  // the Running state, and nothing else on the page could end the canvas.
  let generation = 0;
  const clear = () => {
    generation++;
    active?.interrupt();
    standing?.terminate();
    standing = undefined;
    if (state()._tag !== "Idle") setState({ _tag: "Idle" });
  };

  const options = createMemo(() => {
    const file = workspace.settled()?.result.files.find((f) => f.name === workspace.activeName());
    return file === undefined ? [] : runnables(file);
  });
  /** The binding a run would start: the chosen one if it still exists, else the first. */
  const target = () => options().find((b) => b.name === chosen()) ?? options()[0];

  /** Why a run cannot start now, if it cannot. */
  const blocked = (): string | undefined => {
    const settled = workspace.settled();
    if (settled === undefined) return "The compiler is still loading.";
    if (!workspace.current()) return "Compiling the latest edit.";
    if (settled.result.diagnostics.length > 0) return "Fix the diagnostics first.";
    if (target() === undefined) return "This file has no Effect that takes no arguments.";
    if (state()._tag === "Running" && !frame.draws()) return "A run is in progress.";
    if (frame.draws() && document.getElementById(frame.mountId) === null) {
      return "The drawing frame has not rendered.";
    }
    return undefined;
  };

  const start = async () => {
    if (frame.draws() && active !== undefined) await stop();
    const settled = workspace.settled();
    const binding = target()?.name;
    if (blocked() !== undefined || settled === undefined || binding === undefined) return;
    const request = runRequest(
      settled.result,
      workspace.activeName(),
      binding,
      workspace.host(),
      workspace.modules(),
    );
    if (Option.isNone(request)) return;
    const runGeneration = ++generation;
    const current = () => runGeneration === generation;
    setState({ _tag: "Running", binding });
    standing?.terminate();
    active = undefined;
    standing = undefined;
    if (frame.draws()) {
      inFlight = runtime.runPromise(
        runFrame(request.value, frame.mountId, (handle) => {
          active = handle;
          // The program was replaced before its frame opened.
          if (!current()) handle.interrupt();
        }).pipe(
          Effect.map(({ report, handle }): RunState => {
            // A frame left standing belongs to the program on screen; a retired run's
            // canvas comes down instead of standing over its replacement.
            if (current()) standing = handle;
            else handle?.terminate();
            return { _tag: "Finished", binding, report };
          }),
          Effect.catch((error) => Effect.succeed<RunState>({ _tag: "NotRun", binding, error })),
          Effect.tap((next) =>
            Effect.sync(() => {
              if (!current()) return;
              active = undefined;
              setState(next);
            }),
          ),
        ),
      );
      return;
    }
    void runtime.runPromise(
      run(request.value).pipe(
        Effect.map((report): RunState => ({ _tag: "Finished", binding, report })),
        Effect.catch((error) => Effect.succeed<RunState>({ _tag: "NotRun", binding, error })),
        Effect.tap((next) =>
          Effect.sync(() => {
            if (current()) setState(next);
          }),
        ),
      ),
    );
  };

  const stop = async () => {
    if (frame.draws() && active !== undefined) {
      active.interrupt();
      await inFlight;
      return;
    }
    standing?.terminate();
    standing = undefined;
  };

  return {
    state,
    options,
    target,
    choose,
    blocked,
    start,
    stop,
    clear,
    stoppable: () => frame.draws() && state()._tag === "Running",
  };
}

export type Runner = ReturnType<typeof createRunner>;
