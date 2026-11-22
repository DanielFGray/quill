import { Unreachable as unreachable } from "../../../../runtime/js/index.js";

export const clamp = (n) => n > 0 ? n : n <= 0 ? 0 : unreachable("dead");

export function $entry() {}
