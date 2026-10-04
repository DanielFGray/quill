import { FlatMap, Run, Service, Succeed } from "../../../../runtime/js/index.js";

export const addIndex = (value, index) => value + index;

export const xs = { _tag: "Cons", head: 4, tail: { _tag: "Cons", head: 6, tail: { _tag: "Nil" } } };

export const mapped = FlatMap(Service("array"), ($cap) => Succeed($cap.map(addIndex, xs)));

export const main = FlatMap(Service("array"), ($cap) => Succeed($cap.map(addIndex, xs)));

export function run($host = new Map()) {
  const $services = new Map($host);
  const $host0 = $services.get("array");
  if ($host0 !== undefined) $services.set("array", { "map": ($a0, $a1) => $host0["map"]($a0, $a1) });
  return Run(main, $services);
}
