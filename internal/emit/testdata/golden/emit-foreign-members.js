import greet from "host-kit";
import { add, find, later, newCounter, read, trim as rename } from "host-kit";
import { fromNullable as $fromNullable, gen as $gen } from "../../../../runtime/js/emitter.js";
import { CatchTag as $CatchTag, ModuleStarted as $ModuleStarted, Perform as $Perform, Run as $Run, Succeed as $Succeed } from "../../../../runtime/js/index.js";

$ModuleStarted();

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

export const readable = (path) => $CatchTag($Perform(() => read(path), true), "JsError", ($err) => { const why = $err.message; return $Succeed(why); });

export const main = $gen(function* () {
  const contents = yield* readable("quill.txt");
  const answer = yield* later("quill.txt");
  return $Succeed(contents + ":" + answer);
});

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run(main, $services);
}
