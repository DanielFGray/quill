// The browser Worker: one request in, a stream of events out. A run uses a fresh
// Worker, so this handles a single message.
import { Schema } from "effect";
import { execute } from "@quill/runner-core/execute";
import { WorkerRequest, workerEvent } from "./protocol";

const decodeRequest = Schema.decodeUnknownSync(WorkerRequest);

self.onmessage = (event: MessageEvent<unknown>) => {
  void execute(decodeRequest(event.data), (message) => self.postMessage(workerEvent(message))).then(
    (result) => {
      if (result.kind === "loadFailed")
        self.postMessage({ _tag: "NotLoaded", what: result.what, message: result.message });
      else self.postMessage({ _tag: "Done", exit: result.exit, durationMs: result.durationMs });
    },
  );
};
