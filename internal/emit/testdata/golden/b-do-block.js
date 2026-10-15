import { gen as $gen } from "../../../../runtime/js/emitter.js";
import { FlatMap as $FlatMap, ModuleStarted as $ModuleStarted, Service as $Service, Succeed as $Succeed } from "../../../../runtime/js/index.js";

$ModuleStarted();

export const title = $gen(function* () {
  const name = yield* $FlatMap($Service("io"), ($cap) => $Succeed($cap.getName(null)));
  const n = yield* $FlatMap($Service("count"), ($cap) => $Succeed($cap.countChars(name)));
  return $FlatMap($Service("render"), ($cap) => $Succeed($cap.describe(name, n)));
});
