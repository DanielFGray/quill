import { gen as $gen } from "../../../../runtime/js/emitter.js";
import { CaptureSync as $CaptureSync, CatchTag as $CatchTag, DataEqual as $DataEqual, Fail as $Fail, MapGet as $MapGet, MapNew as $MapNew, MapSet as $MapSet, Run as $Run, Scoped as $Scoped, Succeed as $Succeed } from "../../../../runtime/js/index.js";

export const round = { _tag: "Round", tag: "Flat", fields: "Flat" };

export const twin = { _tag: "Round", tag: "Flat", fields: "Flat" };

export const flat = { _tag: "Flat", tag: "Flat", fields: "Flat" };

export const name = (shape) => {
  switch (shape._tag) {
    case "Flat": return "flat";
    case "Round": return "round";
  }
};

export const work = (n) => n === 0 ? $Fail({ _tag: "Clash", tag: "Other", fields: "Other" }) : n === 1 ? $Fail({ _tag: "Other", why: "other" }) : $Succeed("fine");

export const failed = work(0);

export const afterClash = $CatchTag(failed, ["Clash", "Other"], ($err) => { if ($err._tag === "Clash") { const t = $err.tag; return $Succeed(t); } { const w = $err.why; return $Succeed(w); } });

const $build = ($pick) => $gen(function* () {
const table = yield* $CaptureSync((_) => $MapNew(), false);
const stored = yield* $CaptureSync((_) => $MapSet(table, round, 5), false);
const main = $gen(function* () {
  const c = yield* afterClash;
  return $Succeed({ discriminated: name(round) + "," + name(flat), caught: c, same: $DataEqual(round, twin), different: !$DataEqual(round, flat), keyed: $MapGet(table, twin, (-1)) });
});
return [main, null][$pick];
});
export const main = $Scoped($build(0));

export function $entry($binding) {
  switch ($binding) {
    case "main": return main;
    case "failed": return failed;
    case "afterClash": return afterClash;
  }
}

export function $run($host = new Map()) {
  const $services = new Map($host);
  return $Run($entry("main"), $services);
}
