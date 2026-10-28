import { gen as $gen } from "../../../../runtime/js/emitter.js";
import { Catch as $Catch, Fail as $Fail, FlatMap as $FlatMap, Run as $Run, Service as $Service, Succeed as $Succeed } from "../../../../runtime/js/index.js";

export const work = $gen(function* () {
  yield* $FlatMap($Service("out"), ($cap) => $Succeed($cap.printLine("before")));
  yield* $Fail({ _tag: "Stop", message: "middle step" });
  return $FlatMap($Service("out"), ($cap) => $Succeed($cap.printLine("after")));
});

export const main = $Catch(work, ($err) => { if ($err._tag === "Stop") { const m = $err.message; return $FlatMap($Service("out"), ($cap) => $Succeed($cap.printLine("stopped: " + m))); } return $Fail($err); });

export function $run($host = new Map()) {
  const $services = new Map($host);
  const $missing = ["out"].filter(($label) => !$services.has($label));
  if ($missing.length > 0) throw new Error(`run: the host did not supply ${$missing.join(", ")}`);
  const $host0 = $services.get("out");
  $services.set("out", { "printLine": ($a0) => $host0["printLine"]($a0) });
  return $Run(main, $services);
}
