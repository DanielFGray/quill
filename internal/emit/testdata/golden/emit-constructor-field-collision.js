import { gen } from "../../../../runtime/js/emitter.js";
import {
  MapNew, MapSet, MapGet, DataEqual, Succeed, Fail, Catch,
} from "../../../../runtime/js/index.js";

export const round = { _tag: "Round", tag: "Flat", fields: "Flat" };
export const twin = { _tag: "Round", tag: "Flat", fields: "Flat" };
export const flat = { _tag: "Flat", tag: "Flat", fields: "Flat" };

export const name = (shape) => {
  switch (shape._tag) {
    case "Flat": return "flat";
    case "Round": return "round";
  }
};

export const table = /* @__PURE__ */ MapNew();
export const stored = /* @__PURE__ */ MapSet(table, round, 5);
export const reader = (key, fallback) => MapGet(table, key, fallback);

export const work = (n) => n === 0
  ? Fail({ _tag: "Clash", tag: "Other", fields: "Other" })
  : n === 1
    ? Fail({ _tag: "Other", why: "other" })
    : Succeed("fine");

export const failed = /* @__PURE__ */ work(0);
export const afterClash = /* @__PURE__ */ Catch(failed, (error) => {
  switch (error._tag) {
    case "Clash": return Succeed(error.tag);
    case "Other": return Succeed(error.why);
  }
});

export const main = /* @__PURE__ */ gen(function* () {
  const c = yield* afterClash;
  return {
    _tag: "Answers",
    discriminated: name(round) + "," + name(flat),
    caught: c,
    same: DataEqual(round, twin),
    different: !DataEqual(round, flat),
    keyed: reader(twin, -1),
  };
});
