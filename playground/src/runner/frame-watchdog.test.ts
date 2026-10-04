import { Effect, Layer } from "effect";
import { describe, expect, it } from "vitest";
import { runFrame, type RunRequest } from "./client";
import { FrameHost } from "./frame-host";
import type { RunnerHandle } from "./protocol";

const request: RunRequest = {
  modules: [],
  entry: "main.js",
  hostSource: "",
  timeoutMs: 30,
};

const runWithFrame = (options: {
  readonly heartbeatAtMs?: number;
  readonly doneAtMs?: number;
  readonly interruptAtMs?: number;
}) => {
  let sendHeartbeat = () => {};
  let sendInterrupt = () => {};
  let sendMessage = (_message: unknown) => {};
  let removed = false;
  const handle: RunnerHandle = {
    post: () => {
      if (options.heartbeatAtMs !== undefined)
        setTimeout(() => sendHeartbeat(), options.heartbeatAtMs);
      if (options.doneAtMs !== undefined)
        setTimeout(
          () =>
            sendMessage({
              _tag: "Done",
              exit: { kind: "success", value: { _tag: "unit" } },
              durationMs: options.doneAtMs,
            }),
          options.doneAtMs,
        );
      if (options.interruptAtMs !== undefined)
        setTimeout(() => sendMessage({ _tag: "Print", text: "before stop" }), 2);
      if (options.interruptAtMs !== undefined)
        setTimeout(() => sendInterrupt(), options.interruptAtMs);
    },
    onMessage: (listener) => {
      sendMessage = listener;
    },
    onError: () => {},
    onHeartbeat: (listener) => {
      sendHeartbeat = listener;
    },
    onInterrupt: (listener) => {
      sendInterrupt = listener;
    },
    interrupt: () => sendInterrupt(),
    terminate: () => {
      removed = true;
    },
  };
  const host = Layer.succeed(FrameHost, { start: () => handle });
  return Effect.runPromise(runFrame(request, "mount", () => {}).pipe(Effect.provide(host))).then(
    (result) => ({ ...result, removed }),
  );
};

describe("frame watchdog", () => {
  it("removes a frame when no animation-frame heartbeat arrives", async () => {
    const result = await runWithFrame({});

    expect(result.report.ending).toEqual({ kind: "timeout", ms: 30 });
    expect(result.removed).toBe(true);
  });

  it("resets the timeout when a healthy frame delivers a heartbeat", async () => {
    const result = await runWithFrame({ heartbeatAtMs: 20, doneAtMs: 40 });

    expect(result.report.ending).toEqual({ kind: "success", value: { _tag: "unit" } });
    expect(result.removed).toBe(false);
  });

  it("keeps events recorded before Stop and removes the frame", async () => {
    const result = await runWithFrame({ interruptAtMs: 5 });

    expect(result.report.ending).toEqual({ kind: "interrupted" });
    expect(result.report.events).toEqual([{ _tag: "Print", text: "before stop" }]);
    expect(result.removed).toBe(true);
  });
});
