import { list as List } from "../../../../runtime/js/emitter.js";

export const xs = { _tag: "Cons", head: 1, tail: { _tag: "Cons", head: 2, tail: { _tag: "Nil" } } };

export const total = /* @__PURE__ */ List.fold((a, x) => a + x, 0, xs);
