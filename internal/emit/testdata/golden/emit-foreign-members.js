import greet from "host-kit";
import { add, find, look, newCounter, read, trim as rename } from "host-kit";
import { fromNullable as $fromNullable, gen as $gen } from "../../../../runtime/js/emitter.js";
import { CaptureSync as $CaptureSync, Catch as $Catch, Fail as $Fail, Run as $Run, Succeed as $Succeed } from "../../../../runtime/js/index.js";

export const sum = /* @__PURE__ */ add(2, 3);

export const padded = /* @__PURE__ */ rename("  wide  ");

export const greeting = /* @__PURE__ */ greet("quill");

export const counter = /* @__PURE__ */ newCounter(null);

export const once = /* @__PURE__ */ counter.bump();

export const twice = /* @__PURE__ */ counter.bump();

export const counted = /* @__PURE__ */ counter.size;

export const bound = /* @__PURE__ */ globalThis.Math.max(1.0, 9.0);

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

export const readable = (path) => $Catch($CaptureSync((_) => read(path), true), ($err) => { if ($err._tag === "JsError") { const why = $err.message; return $Succeed(why); } return $Fail($err); });

export const main = $gen(function* () {
  const contents = yield* readable("quill.txt");
  const answer = yield* $CaptureSync((_) => look("quill.txt"), false);
  return $Succeed(contents);
});

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run(main, $services);
}
