import { Run as $Run, Succeed as $Succeed } from "../../../../runtime/js/index.js";

export const product$float = (a, b) => a * b;

export const product$int = (a, b) => (a * b + 0);

export const main = $Succeed({ integer: product$int(2, 3), floating: product$float(1.5, 2.0) });

export function $entry($binding) {
  switch ($binding) {
    case "main": return main;
  }
}

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run($entry("main"), $services);
}
