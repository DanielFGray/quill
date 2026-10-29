// Helpers used by the JavaScript emitted by quill/internal/emit. These are
// compiler conventions, not part of the runtime's semantic surface.

export { gen } from './effect.js';

const option = {
  getOrElse: (opt, fallback) => opt._tag === "Some" ? opt.value : fallback,
  map: (opt, f) => opt._tag === "Some" ? { _tag: "Some", value: f(opt.value) } : { _tag: "None" },
  andThen: (opt, f) => opt._tag === "Some" ? f(opt.value) : { _tag: "None" },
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
  flatMap: (xs, f) => {
    const out = [];
    for (let i = 0; i < xs.length; i++) {
      const items = f(xs[i], i);
      for (let j = 0; j < items.length; j++) out.push(items[j]);
    }
    return out;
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
