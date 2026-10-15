import { gen as $gen } from "../../../../runtime/js/emitter.js";
import { ModuleStarted as $ModuleStarted, Run as $Run, Succeed as $Succeed } from "../../../../runtime/js/index.js";

$ModuleStarted();

let $acc0 = 0;
for (let $i1 = 0; $i1 < 5; $i1++) { $acc0 = ((acc, i) => acc + i)($acc0, $i1); }
export const sum = /* @__PURE__ */ $acc0;

export const main = $gen(function* () {
  return $Succeed(sum);
});

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run(main, $services);
}
