import { ModuleStarted as $ModuleStarted } from "../../../../runtime/js/index.js";

$ModuleStarted();

export const combine = (a, b) => a + b;

export const identity = (value) => value;

export const sum = /* @__PURE__ */ combine(10, 5);

export const spaced = /* @__PURE__ */ identity(combine(1, 2));

export const nested = /* @__PURE__ */ identity(identity(7));
