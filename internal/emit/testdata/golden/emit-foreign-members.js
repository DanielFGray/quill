import greet from "host-kit";
import { add, find, look, newCounter, read, trim as rename } from "host-kit";
import { fromNullable as $fromNullable, gen as $gen } from "../../../../runtime/js/emitter.js";
import { CaptureSync as $CaptureSync, CatchTag as $CatchTag, Run as $Run, Scoped as $Scoped, Succeed as $Succeed } from "../../../../runtime/js/index.js";

export const present = (key) => {
  const $v0 = $fromNullable(find(key));
  switch ($v0._tag) {
    case "None": return 0;
    case "Some": {
      const found = $v0.value;
      return 1;
    }
  }
};

export const readable = (path) => $CatchTag($CaptureSync((_) => read(path), true), ["JsError"], ($err) => { { const why = $err.message; return $Succeed(why); } });

const $build = ($pick) => $gen(function* () {
const sum = yield* $CaptureSync((_) => add(2, 3), false);
const padded = yield* $CaptureSync((_) => rename("  wide  "), false);
const greeting = yield* $CaptureSync((_) => greet("quill"), false);
const counter = yield* $CaptureSync((_) => newCounter(null), false);
const once = yield* $CaptureSync((_) => counter.bump(), false);
const twice = yield* $CaptureSync((_) => counter.bump(), false);
const counted = yield* $CaptureSync((_) => counter.size, false);
const bound = yield* $CaptureSync((_) => globalThis.Math.max(1.0, 9.0), false);
const main = $gen(function* () {
  const contents = yield* readable("quill.txt");
  const answer = yield* $CaptureSync((_) => look("quill.txt"), false);
  return $Succeed(contents);
});
return [main, null][$pick];
});
export const main = $Scoped($build(0));

export function $entry($binding) {
  switch ($binding) {
    case "main": return main;
  }
}

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run($entry("main"), $services);
}
