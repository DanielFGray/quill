import { option as Option } from "../../../../runtime/js/emitter.js";

export const doubled = /* @__PURE__ */ Option.map((x) => x + x, { _tag: "Some", value: 3 });
