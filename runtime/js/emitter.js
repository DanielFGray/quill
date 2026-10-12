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
  length: (xs) => xs.length,
  get: (xs, i) => i < 0 || i >= xs.length
    ? { _tag: "None" }
    : { _tag: "Some", value: xs[i] },
  // at is unchecked: the static precondition on its index is discharged at the
  // call site (design.md#preconditions), so an alias such as `get = Array.at`
  // references this function and reads xs[i] directly.
  at: (xs, i) => xs[i],
};

// The int namespace, for Int.div and Int.rem used as values. A call emits the
// same expression inline. The added 0 turns a negative zero into 0, so no int
// observes a zero's sign (design.md#int-division).
const int = {
  div: (a, b) => Math.trunc(a / b) + 0,
  rem: (a, b) => (a % b) + 0,
};

// fromNullable is the one conversion the boundary performs on a value: a
// declared Option<a> reads a host answer that may be null or undefined, and
// Quill's Option is a tagged node rather than a nullable value (design.md#nullable-option). Every
// other shape crosses unchanged (design.md#type-directed-emission), which is why there is one function and
// not a table of shapes.
function fromNullable(value) {
  return value === null || value === undefined ? { _tag: "None" } : { _tag: "Some", value };
}

export { option, array, int, fromNullable };
