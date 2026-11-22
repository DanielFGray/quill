import { gen as $gen } from "../../../../runtime/js/emitter.js";
import { Run as $Run, Succeed as $Succeed } from "../../../../runtime/js/index.js";

let $acc0 = 0;
for (let $i1 = 0; $i1 < 5; $i1++) { $acc0 = ((acc, i) => acc + i)($acc0, $i1); }
export const sum = /* @__PURE__ */ $acc0;

export const main = $gen(function* () {
  return $Succeed(sum);
});

export function $entry($binding) {
  switch ($binding) {
    case "main": return main;
  }
}

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run($entry("main"), $services);
}
