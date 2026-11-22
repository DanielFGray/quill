import { Run as $Run, Succeed as $Succeed } from "../../../../runtime/js/index.js";

export const step = (cell, move) => {
  const $v0 = [cell, move];
  switch ($v0[0]) {
    case "Empty": {
      switch ($v0[1]) {
        case "Press": return "Filled";
        default: {
          const $cell4 = $v0[0];
          return $cell4;
        }
      }
      break;
    }
    case "Filled": {
      switch ($v0[1]) {
        case "Release": return "Empty";
        default: {
          const $cell5 = $v0[0];
          return $cell5;
        }
      }
      break;
    }
    default: {
      const $cell6 = $v0[0];
      return $cell6;
    }
  }
};

export const pair = [1, 2];

export const main = $Succeed({ cell: step("Empty", "Press"), pair: pair});

export function $entry($binding) {
  switch ($binding) {
    case "main": return main;
  }
}

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run($entry("main"), $services);
}
