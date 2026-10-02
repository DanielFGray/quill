// The Worker's entry under node, for tests: the same `execute` the browser Worker
// runs, behind worker_threads instead of a web Worker's message events.
import { parentPort } from "node:worker_threads";
import { Schema } from "effect";
import { execute } from "../execute";
import { WorkerRequest } from "../protocol";

const decodeRequest = Schema.decodeUnknownSync(WorkerRequest);

parentPort?.on("message", (data: unknown) => {
  void execute(decodeRequest(data), (message) => parentPort?.postMessage(message));
});
