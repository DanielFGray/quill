import { option as $Option } from "../../../../runtime/js/emitter.js";
import { ModuleStarted as $ModuleStarted } from "../../../../runtime/js/index.js";

$ModuleStarted();

export const doubled = /* @__PURE__ */ $Option.map({ _tag: "Some", value: 3 }, (x) => x + x);
