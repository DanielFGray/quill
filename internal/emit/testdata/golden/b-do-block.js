import { gen } from "../../../../runtime/js/emitter.js";
import { FlatMap, Service, Succeed } from "../../../../runtime/js/index.js";

export const title = gen(function* () {
  const name = yield* FlatMap(Service("io"), ($cap) => Succeed($cap.getName(null)));
  const n = yield* FlatMap(Service("count"), ($cap) => Succeed($cap.countChars(name)));
  return FlatMap(Service("render"), ($cap) => Succeed($cap.describe(name, n)));
});
