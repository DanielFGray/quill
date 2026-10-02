import { gen } from "../../../../runtime/js/emitter.js";
import { FlatMap, Service, Sync, Ok, Fail, CatchTag } from "../../../../runtime/js/index.js";

export const printLine = (text) => FlatMap(Service("out"), ($cap) => Sync(() => Ok($cap.printLine(text))));

export const work = /* @__PURE__ */ gen(function* () {
  yield* printLine("before");
  yield* Fail({ _tag: "Stop", message: "middle step" });
  yield* printLine("after");
});

export const main = /* @__PURE__ */ CatchTag(work, "Stop", ({ message }) => printLine("stopped: " + message));
