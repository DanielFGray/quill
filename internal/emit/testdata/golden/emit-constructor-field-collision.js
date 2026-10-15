import { gen as $gen } from "../../../../runtime/js/emitter.js";
import { CatchTag as $CatchTag, DataEqual as $DataEqual, Fail as $Fail, MapGet as $MapGet, MapNew as $MapNew, MapSet as $MapSet, ModuleStarted as $ModuleStarted, Run as $Run, Succeed as $Succeed } from "../../../../runtime/js/index.js";

$ModuleStarted();

export const round = { _tag: "Round", tag: "Flat", fields: "Flat" };

export const twin = { _tag: "Round", tag: "Flat", fields: "Flat" };

export const flat = { _tag: "Flat", tag: "Flat", fields: "Flat" };

export const name = (shape) => {
  switch (shape._tag) {
    case "Flat": return "flat";
    case "Round": return "round";
  }
};

export const table = /* @__PURE__ */ $MapNew();

export const stored = /* @__PURE__ */ $MapSet(table, round, 5);

export const work = (n) => (n === 0) ? (($Fail({ _tag: "Clash", tag: "Other", fields: "Other" }))) : (((n === 1) ? (($Fail({ _tag: "Other", why: "other" }))) : (($Succeed("fine")))));

export const failed = work(0);

export const afterClash = $CatchTag($CatchTag(failed, "Other", ($err) => { const w = $err.why; return $Succeed(w); }), "Clash", ($err) => { const t = $err.tag; return $Succeed(t); });

export const main = $gen(function* () {
  const c = yield* afterClash;
  return $Succeed({ discriminated: name(round) + "," + name(flat), caught: c, same: $DataEqual(round, twin), different: !$DataEqual(round, flat), keyed: $MapGet(table, twin, (-1)) });
});

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run(main, $services);
}
