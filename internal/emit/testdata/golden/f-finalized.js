import { gen as $gen } from "../../../../runtime/js/emitter.js";
import { CatchTag as $CatchTag, Fail as $Fail, FlatMap as $FlatMap, Run as $Run, Service as $Service, Succeed as $Succeed } from "../../../../runtime/js/index.js";

export const parse = (text) => text === "" ? $Fail({ _tag: "ParseError", message: "empty input", line: 1 }) : text === "missing" ? $Fail({ _tag: "NoSuchFile", path: "in.txt" }) : $Succeed({ number: 1, text: text });

export const main = $gen(function* () {
  const raw = yield* $FlatMap($Service("file"), ($cap) => $Succeed($cap.readFile("in.txt")));
  const line = yield* $CatchTag(parse(raw), ["ParseError", "NoSuchFile"], ($err) => { if ($err._tag === "ParseError") { const m = $err.message; return $Succeed({ number: 0, text: m }); } { const p = $err.path; return $Succeed({ number: 0, text: p }); } });
  return $FlatMap($Service("out"), ($cap) => $Succeed($cap.printLine(line.text)));
});

export function $entry($binding) {
  switch ($binding) {
    case "main": return main;
  }
}

export function $run($host = new Map()) {
  const $services = new Map($host);
  const $missing = ["file", "out"].filter(($label) => !$services.has($label));
  if ($missing.length > 0) throw new Error(`run: the host did not supply ${$missing.join(", ")}`);
  const $host0 = $services.get("file");
  $services.set("file", { "readFile": ($a0) => $host0["readFile"]($a0) });
  const $host1 = $services.get("out");
  $services.set("out", { "printLine": ($a0) => $host1["printLine"]($a0) });
  return $Run($entry("main"), $services);
}
