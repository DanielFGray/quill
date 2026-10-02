// Helpers used by the JavaScript emitted by quill/internal/emit. These are
// compiler conventions, not part of the runtime's semantic surface.
import {
  Run,
  Succeed,
  MapNew,
  MapHas,
  MapGet,
  MapSet,
} from "./index.js";

function force(eff) {
  const exit = Run(eff);
  const [value, ok] = exit.value();
  if (!ok) throw new Error("pure evaluation failed");
  return value;
}

function app(fn, arg) {
  const result = fn(arg);
  return result != null && typeof result === "object" && Object.prototype.hasOwnProperty.call(result, "program")
    ? result
    : Succeed(result);
}

const map = {
  new: (unit) => MapNew(unit),
  has: (mapValue) => (key) => MapHas(mapValue, key),
  get: (mapValue) => (key) => (fallback) => MapGet(mapValue, key, fallback),
  set: (mapValue) => (key) => (value) => MapSet(mapValue, key, value),
};

const list = {
  fold: (f) => (init) => (listValue) => {
    let acc = init;
    for (let cell = listValue; cell.tag === "Cons"; cell = cell.fields.tail) {
      acc = force(app(force(app(f, acc)), cell.fields.head));
    }
    return acc;
  },
};

function tagged(tag, fields = {}) {
  return { tag, fields, Tag() { return tag; } };
}

const option = {
  getOrElse: (opt) => (fallback) => opt.tag === "Some" ? opt.fields.value : fallback,
  map: (f) => (opt) => opt.tag === "Some" ? tagged("Some", { value: force(app(f, opt.fields.value)) }) : tagged("None"),
  andThen: (f) => (opt) => opt.tag === "Some" ? force(app(f, opt.fields.value)) : tagged("None"),
};

function adapt(arity, fn) {
  return (...args) => {
    let cur = fn;
    for (const arg of args) {
      cur = cur(arg);
      if (cur != null && typeof cur === "object" && Object.prototype.hasOwnProperty.call(cur, "program")) cur = force(cur);
    }
    return cur;
  };
}

export { force, app, map, list, option, tagged, adapt };
