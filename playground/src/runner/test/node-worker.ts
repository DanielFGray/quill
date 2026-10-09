// The Worker's entry under node, for tests: the same `execute` the browser Worker
// runs, behind worker_threads instead of a web Worker's message events.
import { parentPort } from "node:worker_threads";
import { Schema } from "effect";
import { execute } from "@quill/runner-core/execute";
import { WorkerRequest, workerEvent } from "../protocol";

const decodeRequest = Schema.decodeUnknownSync(WorkerRequest);

parentPort?.on("message", (data: unknown) => {
  void execute(decodeRequest(data), (message) =>
    parentPort?.postMessage(workerEvent(message)),
  ).then((result) => {
    if (result.kind === "loadFailed")
      parentPort?.postMessage({ _tag: "NotLoaded", what: result.what, message: result.message });
    else
      parentPort?.postMessage({ _tag: "Done", exit: result.exit, durationMs: result.durationMs });
  });
});
