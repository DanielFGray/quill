import { Effect, Layer, ManagedRuntime } from "effect";
import { createRoot, createSignal, flush } from "solid-js";
import { describe, expect, it } from "vitest";
import { ModuleHost, WorkerHost } from "../runner/client";
import { LoadFailed } from "../runner/protocol";
import { createRunner } from "./run";
import type { AppRuntime, Workspace } from "./workspace";

// A workspace holding one runnable binding, whose files and host the test can replace the
// way an edit or an example load replaces them. The runner under test only reads these.
function fakeWorkspace() {
  const [files] = createSignal([{ name: "main.quill", source: "main = ok(())" }]);
  const [host] = createSignal("");
  const [modules] = createSignal<ReadonlyArray<{ name: string; js: string }>>([]);
  const [draws] = createSignal(false);
  const [activeName] = createSignal("main.quill");
  const settled = () => ({
    input: files(),
    result: {
      files: [
        {
          name: "main.quill",
          module: "main.js",
          bindings: [
            { name: "main", type: "Effect<never, never, unit>", public: true, runnable: true },
          ],
          emitted: "export const main = null;",
        },
      ],
      diagnostics: [],
    },
  });
  const workspace = {
    files,
    host,
    modules,
    draws,
    activeName,
    settled,
    current: () => true,
  } as unknown as Workspace;
  return { workspace };
}

// A runtime whose module publishing waits for `gate`, then fails to load, so a run ends as
// NotRun without a Worker. Holding the gate holds the run in flight.
function fakeRuntime(gate: Promise<void>) {
  const layer = Layer.mergeAll(
    Layer.succeed(ModuleHost, {
      runtimeSpecifier: "runtime",
      runtimeUrl: "runtime",
      publish: () =>
        Effect.promise(() => gate).pipe(
          Effect.flatMap(() =>
            Effect.fail(new LoadFailed({ what: "module", message: "no modules in this test" })),
          ),
        ),
    }),
    Layer.succeed(WorkerHost, {
      start: () => {
        throw new Error("the Worker must not start when publishing fails");
      },
    }),
  );
  return ManagedRuntime.make(layer) as unknown as AppRuntime;
}

const settle = async () => {
  await new Promise((done) => setTimeout(done, 0));
  flush();
};

describe("createRunner report retirement", () => {
  it("clearing retires the previous report", async () => {
    await createRoot(async (dispose) => {
      const { workspace } = fakeWorkspace();
      const runner = createRunner(fakeRuntime(Promise.resolve()), workspace, {
        draws: () => false,
        mountId: "mount",
      });
      flush();
      await runner.start();
      await settle();
      expect(runner.state()._tag).toBe("NotRun");

      runner.clear();
      flush();
      expect(runner.state()).toEqual({ _tag: "Idle" });
      dispose();
    });
  });

  it("does not let a run that was in flight during an edit write its report", async () => {
    await createRoot(async (dispose) => {
      const { workspace } = fakeWorkspace();
      let release!: () => void;
      const gate = new Promise<void>((done) => {
        release = done;
      });
      const runner = createRunner(fakeRuntime(gate), workspace, {
        draws: () => false,
        mountId: "mount",
      });
      flush();
      await runner.start();
      flush();
      expect(runner.state()._tag).toBe("Running");

      runner.clear();
      flush();
      expect(runner.state()).toEqual({ _tag: "Idle" });

      release();
      await settle();
      expect(runner.state()).toEqual({ _tag: "Idle" });
      dispose();
    });
  });
});
