// Helpers used by the JavaScript emitted by quill/internal/emit. These are
// compiler conventions, not part of the runtime's semantic surface.

export { gen } from './effect.js';
import { Succeed, Fail } from './effect.js';

const option = {
  getOrElse: (opt, fallback) => opt._tag === "Some" ? opt.value : fallback,
  orFail: (opt, failure) => opt._tag === "Some" ? Succeed(opt.value) : Fail(failure),
  isSome: (opt) => opt._tag === "Some",
  isNone: (opt) => opt._tag === "None",
  map: (opt, f) => opt._tag === "Some" ? { _tag: "Some", value: f(opt.value) } : { _tag: "None" },
  andThen: (opt, f) => opt._tag === "Some" ? f(opt.value) : { _tag: "None" },
  // The D forms are what marked code calls in place of map and andThen
  // (design.md#stacksafe-calls); see the array namespace.
  mapD: (opt, f, $d) => {
    if ($d > LIMIT) return $d === S ? optionMapGen(opt, f) : deep(optionMapGen(opt, f));
    return opt._tag === "Some" ? { _tag: "Some", value: f(opt.value, $d + 1 | 0) } : { _tag: "None" };
  },
  andThenD: (opt, f, $d) => {
    if ($d > LIMIT) return $d === S ? optionAndThenGen(opt, f) : deep(optionAndThenGen(opt, f));
    return opt._tag === "Some" ? f(opt.value, $d + 1 | 0) : { _tag: "None" };
  },
};

// The array namespace. A Quill array is a plain JavaScript array that a program
// cannot change in place, so nothing here writes to the array it is given; map
// builds a new one and fold and get only read.
//
// fold uses a loop, so its stack use does not grow with the array. Length and get
// read one field, and get allocates the tagged Option value.
const array = {
  fold: (xs, init, f) => {
    let acc = init;
    for (let i = 0; i < xs.length; i++) acc = f(acc, xs[i]);
    return acc;
  },
  map: (xs, f) => {
    const out = [];
    for (let i = 0; i < xs.length; i++) out.push(f(xs[i]));
    return out;
  },
  // sort orders a copy by the comparator, whose sign says which argument comes
  // first. JavaScript's sort is stable (ES2019), so equal elements keep input order.
  sort: (xs, compare) => xs.slice().sort(compare),
  // zip pairs elements by position, up to the shorter length. A pair is a tuple,
  // which is a two-element JavaScript array.
  zip: (xs, ys) => {
    const n = Math.min(xs.length, ys.length);
    const out = new Array(n);
    for (let i = 0; i < n; i++) out[i] = [xs[i], ys[i]];
    return out;
  },
  flatMap: (xs, f) => {
    const out = [];
    for (let i = 0; i < xs.length; i++) {
      const items = f(xs[i], i);
      for (let j = 0; j < items.length; j++) out.push(items[j]);
    }
    return out;
  },
  // filter keeps the elements the predicate accepts; any and all stop at the first
  // element that decides, and find answers that element as an Option.
  filter: (xs, p) => {
    const out = [];
    for (let i = 0; i < xs.length; i++) if (p(xs[i])) out.push(xs[i]);
    return out;
  },
  find: (xs, p) => {
    for (let i = 0; i < xs.length; i++) if (p(xs[i])) return { _tag: "Some", value: xs[i] };
    return { _tag: "None" };
  },
  any: (xs, p) => {
    for (let i = 0; i < xs.length; i++) if (p(xs[i])) return true;
    return false;
  },
  all: (xs, p) => {
    for (let i = 0; i < xs.length; i++) if (!p(xs[i])) return false;
    return true;
  },
  // The D forms are what marked code calls in place of fold, map, flatMap, filter,
  // find, any and all
  // (design.md#stacksafe-calls). They run the same loops, hand each callback the
  // depth, and continue as a generator under the driver past the limit.
  foldD: (xs, init, f, $d) => {
    if ($d > LIMIT) return $d === S ? foldGen(xs, init, f) : deep(foldGen(xs, init, f));
    const next = $d + 1 | 0;
    let acc = init;
    for (let i = 0; i < xs.length; i++) acc = f(acc, xs[i], next);
    return acc;
  },
  mapD: (xs, f, $d) => {
    if ($d > LIMIT) return $d === S ? mapGen(xs, f) : deep(mapGen(xs, f));
    const next = $d + 1 | 0;
    const out = [];
    for (let i = 0; i < xs.length; i++) out.push(f(xs[i], next));
    return out;
  },
  flatMapD: (xs, f, $d) => {
    if ($d > LIMIT) return $d === S ? flatMapGen(xs, f) : deep(flatMapGen(xs, f));
    const next = $d + 1 | 0;
    const out = [];
    for (let i = 0; i < xs.length; i++) {
      const items = f(xs[i], i, next);
      for (let j = 0; j < items.length; j++) out.push(items[j]);
    }
    return out;
  },
  filterD: (xs, p, $d) => {
    if ($d > LIMIT) return $d === S ? filterGen(xs, p) : deep(filterGen(xs, p));
    const next = $d + 1 | 0;
    const out = [];
    for (let i = 0; i < xs.length; i++) if (p(xs[i], next)) out.push(xs[i]);
    return out;
  },
  findD: (xs, p, $d) => {
    if ($d > LIMIT) return $d === S ? findGen(xs, p) : deep(findGen(xs, p));
    const next = $d + 1 | 0;
    for (let i = 0; i < xs.length; i++) if (p(xs[i], next)) return { _tag: "Some", value: xs[i] };
    return { _tag: "None" };
  },
  anyD: (xs, p, $d) => {
    if ($d > LIMIT) return $d === S ? anyGen(xs, p) : deep(anyGen(xs, p));
    const next = $d + 1 | 0;
    for (let i = 0; i < xs.length; i++) if (p(xs[i], next)) return true;
    return false;
  },
  allD: (xs, p, $d) => {
    if ($d > LIMIT) return $d === S ? allGen(xs, p) : deep(allGen(xs, p));
    const next = $d + 1 | 0;
    for (let i = 0; i < xs.length; i++) if (!p(xs[i], next)) return false;
    return true;
  },
  length: (xs) => xs.length,
  get: (xs, i) => i < 0 || i >= xs.length
    ? { _tag: "None" }
    : { _tag: "Some", value: xs[i] },
  head: (xs) => xs.length === 0
    ? { _tag: "None" }
    : { _tag: "Some", value: xs[0] },
  // at is unchecked: the static precondition on its index is discharged at the
  // call site (design.md#preconditions), so an alias such as `get = Array.at`
  // references this function and reads xs[i] directly.
  at: (xs, i) => xs[i],
};

// fromNullable is the one conversion the boundary performs on a value: a
// declared Option<a> reads a host answer that may be null or undefined, and
// Quill's Option is a tagged node rather than a nullable value (design.md#nullable-option). Every
// other shape crosses unchanged (design.md#type-directed-emission), which is why there is one function and
// not a table of shapes.
function fromNullable(value) {
  return value === null || value === undefined ? { _tag: "None" } : { _tag: "Some", value };
}

export { option, array, fromNullable };

// The deep driver of `let stacksafe` (design.md#stacksafe-mechanism). A marked
// function past the depth limit continues as a generator copy, and each marked call
// in the copy yields the callee's generator. One driver runs the whole chain: the
// nesting lives in an array on the heap, so the host stack stays one frame deep
// however long the chain is.
//
// A generator is deep when its prototype chain holds DeepGenerator, which deepGen
// puts there for each copy. The driver treats any other yielded value as the
// callee's finished result and resumes the caller with it.
const DeepGenerator = Object.create(Object.getPrototypeOf(function* () {}).prototype);

const deepGen = (copy) => {
  Object.setPrototypeOf(copy.prototype, DeepGenerator);
  return copy;
};

const deep = (root) => {
  const stack = [];
  let top = root;
  let input;
  for (;;) {
    const step = top.next(input);
    if (step.done) {
      if (stack.length === 0) return step.value;
      top = stack.pop();
      input = step.value;
    } else if (DeepGenerator.isPrototypeOf(step.value)) {
      stack.push(top);
      top = step.value;
      input = undefined;
    } else {
      input = step.value;
    }
  }
};

export { deep, deepGen };

// LIMIT and S are the depth limit and the "return your generator" value the
// emitter writes (internal/emit/stacksafe.go: depthLimit, and `$S`).
const LIMIT = 1000;
const S = Infinity;

// The generator copies of the D forms in `array`. Each yields the callback's
// result: a deep callback returns its generator, which the driver runs, and any
// other callback returns its value, which the driver hands back.
const foldGen = deepGen(function* (xs, init, f) {
  let acc = init;
  for (let i = 0; i < xs.length; i++) acc = yield f(acc, xs[i], S);
  return acc;
});

const mapGen = deepGen(function* (xs, f) {
  const out = [];
  for (let i = 0; i < xs.length; i++) out.push(yield f(xs[i], S));
  return out;
});

const flatMapGen = deepGen(function* (xs, f) {
  const out = [];
  for (let i = 0; i < xs.length; i++) {
    const items = yield f(xs[i], i, S);
    for (let j = 0; j < items.length; j++) out.push(items[j]);
  }
  return out;
});

const filterGen = deepGen(function* (xs, p) {
  const out = [];
  for (let i = 0; i < xs.length; i++) if (yield p(xs[i], S)) out.push(xs[i]);
  return out;
});

const findGen = deepGen(function* (xs, p) {
  for (let i = 0; i < xs.length; i++) if (yield p(xs[i], S)) return { _tag: "Some", value: xs[i] };
  return { _tag: "None" };
});

const anyGen = deepGen(function* (xs, p) {
  for (let i = 0; i < xs.length; i++) if (yield p(xs[i], S)) return true;
  return false;
});

const allGen = deepGen(function* (xs, p) {
  for (let i = 0; i < xs.length; i++) if (!(yield p(xs[i], S))) return false;
  return true;
});

const optionMapGen = deepGen(function* (opt, f) {
  return opt._tag === "Some" ? { _tag: "Some", value: yield f(opt.value, S) } : { _tag: "None" };
});

const optionAndThenGen = deepGen(function* (opt, f) {
  return opt._tag === "Some" ? yield f(opt.value, S) : { _tag: "None" };
});

// deepWrap marks a generator for the driver without touching its prototype. A lambda
// made inside a marked function builds its generator copy on each call past the
// limit, and deepGen's setPrototypeOf on a fresh function is too costly to repeat
// per call (it exhausted the heap at depth 100000). The wrapper forwards every
// yield and every resumed value, so the driver sees the lambda's own yields.
const deepWrap = deepGen(function* (g) {
  return yield* g;
});

export { deepWrap };
