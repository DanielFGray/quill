import { ModuleStarted as $ModuleStarted } from "../../../../runtime/js/index.js";

$ModuleStarted();

export const down = (n) => n === 0 ? 0 : up(n - 1);

export const up = (n) => n === 0 ? 1 : down(n - 1);
