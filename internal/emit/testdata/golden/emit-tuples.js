import { ModuleStarted as $ModuleStarted, Run as $Run, Succeed as $Succeed } from "../../../../runtime/js/index.js";

$ModuleStarted();

export const step = (cell, move) => {
  const $v0 = [cell, move];
  if ($v0[0] === "Empty" && $v0[1] === "Press") {
    return "Filled";
  } else if ($v0[0] === "Filled" && $v0[1] === "Release") {
    return "Empty";
  } else {
    const $cell2 = $v0[0];
    return $cell2;
  }
};

export const pair = [1, 2];

export const main = $Succeed({ cell: step("Empty", "Press"), pair: pair});

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run(main, $services);
}
