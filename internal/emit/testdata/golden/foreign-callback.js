import { FlatMap, Service, Sync, Ok } from "../../../../runtime/js/index.js";

export const map = (callback, values) => FlatMap(Service("array"), ($cap) =>
  Sync(() => Ok($cap.map(callback, values))));

export const addIndex = (value, index) => value + index;
export const xs = { _tag: "Cons", head: 4, tail: { _tag: "Cons", head: 6, tail: { _tag: "Nil" } } };
export const mapped = /* @__PURE__ */ map(addIndex, xs);
