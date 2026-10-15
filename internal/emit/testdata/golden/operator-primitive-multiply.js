import { ModuleStarted as $ModuleStarted, Run as $Run, Succeed as $Succeed } from "../../../../runtime/js/index.js";

$ModuleStarted();

export const product$float = (a, b) => a * b;

export const product$int = (a, b) => a * b;

export const main = $Succeed({ integer: product$int(2, 3), floating: product$float(1.5, 2.0) });

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run(main, $services);
}
