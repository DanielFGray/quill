// The browser Worker: one request in, a stream of events out. A run uses a fresh
// Worker, so this handles a single message.
import { Schema } from "effect";
import { execute } from "./execute";
import { WorkerRequest } from "./protocol";

const decodeRequest = Schema.decodeUnknownSync(WorkerRequest);

self.onmessage = (event: MessageEvent<unknown>) => {
  void execute(decodeRequest(event.data), (message) => self.postMessage(message));
};
