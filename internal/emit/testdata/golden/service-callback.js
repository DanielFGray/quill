import { FlatMap as $FlatMap, ModuleStarted as $ModuleStarted, Run as $Run, Service as $Service, Succeed as $Succeed } from "../../../../runtime/js/index.js";

$ModuleStarted();

export const addIndex = (value, index) => value + index;

export const xs = [4, 6];

export const mapped = $FlatMap($Service("array"), ($cap) => $Succeed($cap.map(addIndex, xs)));

export const main = $FlatMap($Service("array"), ($cap) => $Succeed($cap.map(addIndex, xs)));

export function $run($host = new Map()) {
  const $services = new Map($host);
  const $missing = ["array"].filter(($label) => !$services.has($label));
  if ($missing.length > 0) throw new Error(`run: the host did not supply ${$missing.join(", ")}`);
  const $host0 = $services.get("array");
  $services.set("array", { "map": ($a0, $a1) => $host0["map"]($a0, $a1) });
  return $Run(main, $services);
}
