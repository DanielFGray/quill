import { gen } from "../../../../runtime/js/emitter.js";
import { CatchTag, Fail, FlatMap, Run, Service, Succeed } from "../../../../runtime/js/index.js";

export const work = gen(function* () {
  yield* FlatMap(Service("out"), ($cap) => Succeed($cap.printLine("before")));
  yield* Fail({ _tag: "Stop", message: "middle step" });
  return FlatMap(Service("out"), ($cap) => Succeed($cap.printLine("after")));
});

export const main = CatchTag(work, "Stop", ($err) => { const m = $err.message; return FlatMap(Service("out"), ($cap) => Succeed($cap.printLine("stopped: " + m))); });

export function run($host = new Map()) {
  const $services = new Map($host);
  const $host0 = $services.get("out");
  if ($host0 !== undefined) $services.set("out", { "printLine": ($a0) => $host0["printLine"]($a0) });
  return Run(main, $services);
}
