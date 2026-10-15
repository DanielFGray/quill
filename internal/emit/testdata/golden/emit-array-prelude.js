import { array as $Array } from "../../../../runtime/js/emitter.js";
import { ModuleStarted as $ModuleStarted } from "../../../../runtime/js/index.js";

$ModuleStarted();

export const shape = (xs) => {
  if (xs.length === 0) {
    return "empty";
  } else if (xs.length === 1) {
    const x = xs[0];
    return "one";
  } else {
    const x = xs[0];
    return "many";
  }
};

export const total = /* @__PURE__ */ $Array.fold([1, 2, 3], 0, (a, x) => a + x);

export const size = /* @__PURE__ */ $Array.length([1, 2, 3]);

export const head = /* @__PURE__ */ $Array.get([1, 2, 3], 0);
