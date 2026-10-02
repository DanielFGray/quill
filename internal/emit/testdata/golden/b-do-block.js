import { gen } from "../../../../runtime/js/emitter.js";
import { FlatMap, Service, Sync, Ok } from "../../../../runtime/js/index.js";

export const getName = (unit) => FlatMap(Service("io"), ($cap) => Sync(() => Ok($cap.getName(unit))));
export const countChars = (name) => FlatMap(Service("count"), ($cap) => Sync(() => Ok($cap.countChars(name))));
export const describe = (name, count) => FlatMap(Service("render"), ($cap) => Sync(() => Ok($cap.describe(name, count))));

export const title = /* @__PURE__ */ gen(function* () {
  const name = yield* getName(null);
  const n = yield* countChars(name);
  return yield* describe(name, n);
});
