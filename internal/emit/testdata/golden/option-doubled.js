import { option as $Option } from "../../../../runtime/js/emitter.js";

export const doubled = /* @__PURE__ */ $Option.map({ _tag: "Some", value: 3 }, (x) => x + x);

export function $entry() {}
