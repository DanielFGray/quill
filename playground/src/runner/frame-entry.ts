// The frame's program: one run per message. The parent posts a FrameEnvelope
// (the request plus every module as text); the frame mints one blob: URL per
// file, rewrites each import specifier to its synthetic URL, writes one
// exact-match import map, and runs the same execute() as the Worker, sending
// its events to the parent window. Each file's blob carries a sourceURL of
// its synthetic URL, so stacks name published modules and execute's site
// mapping works unchanged.
import { Result, Schema } from "effect";
import { execute } from "@quill/runner-core/execute";
import { FrameEnvelope, workerEvent } from "./protocol";
import { rewriteImports, runFile, runtimeFile } from "@quill/runner-core/rewrite";

const decodeEnvelope = Schema.decodeUnknownSync(FrameEnvelope);

const toParent = (message: unknown): void => {
  window.parent.postMessage(message, "*");
};

window.onmessage = (event: MessageEvent<unknown>) => {
  const envelope = decodeEnvelope(event.data);
  void runEnvelope(envelope).catch((thrown: unknown) => {
    toParent({
      _tag: "NotLoaded",
      what: "module",
      message: thrown instanceof Error ? `${thrown.name}: ${thrown.message}` : String(thrown),
    });
  });
};

const runEnvelope = async (envelope: FrameEnvelope): Promise<void> => {
  const heartbeat = window.setInterval(
    () => window.parent.postMessage({ tag: "frame-heartbeat" }, "*"),
    1000,
  );
  try {
    await loadAndExecute(envelope);
  } finally {
    window.clearInterval(heartbeat);
  }
};

const loadAndExecute = async (envelope: FrameEnvelope): Promise<void> => {
  const imports: Record<string, string> = {};
  for (const file of envelope.files) {
    const rewritten = rewriteImports(file.js, envelope.runId, file.kind, file.name);
    if (Result.isFailure(rewritten)) {
      toParent({ _tag: "NotLoaded", what: "module", message: rewritten.failure.message });
      return;
    }
    const virtual =
      file.kind === "runtime" ? runtimeFile(file.name) : runFile(envelope.runId, file.name);
    imports[virtual] = URL.createObjectURL(
      new Blob([`${rewritten.success}\n//# sourceURL=${virtual}`], { type: "text/javascript" }),
    );
  }
  const map = document.createElement("script");
  map.type = "importmap";
  map.textContent = JSON.stringify({ imports });
  document.head.appendChild(map);
  const result = await execute(envelope.request, (message) => toParent(workerEvent(message)));
  if (result.kind === "loadFailed") toParent({ _tag: "NotLoaded", ...result });
  else toParent({ _tag: "Done", exit: result.exit, durationMs: result.durationMs });
};

window.parent.postMessage({ tag: "frame-ready" }, "*");
