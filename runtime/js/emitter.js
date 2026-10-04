// Helpers used by the JavaScript emitted by quill/internal/emit. These are
// compiler conventions, not part of the runtime's semantic surface.

export { gen } from './effect.js';

// The arity helpers call a function value whose definition the emitter cannot
// see (a parameter, a record field, a call's result). Quill source is curried,
// so a value behind a type variable can carry any JS arity: `f : a -> b` applied
// to one argument may hold a two-arity definition, because b can be instantiated
// with a function type.
//
// Each helper takes its arguments directly, so the fast path allocates nothing
// and V8 can inline the call: `fn.length === n` calls directly, else the
// arguments are applied one group at a time, building a partial application when
// fn takes more than this call supplies. applyN is the fallback for an arity
// above the fixed set, and pays for one array. Prior art: OCaml's caml_call1 ..
// caml_callN (fixed arity, one per call) and js_of_ocaml's caml_call_gen
// (runtime/jslib.js), which tests `f.length === args.length`, applies
// `args.length < f.length` partially and `args.length > f.length` in groups.
function apply1(fn, a) {
  if (fn.length === 1) return fn(a);
  return applySlow(fn, [a]);
}

function apply2(fn, a, b) {
  if (fn.length === 2) return fn(a, b);
  return applySlow(fn, [a, b]);
}

function apply3(fn, a, b, c) {
  if (fn.length === 3) return fn(a, b, c);
  return applySlow(fn, [a, b, c]);
}

function apply4(fn, a, b, c, d) {
  if (fn.length === 4) return fn(a, b, c, d);
  return applySlow(fn, [a, b, c, d]);
}

// applyN is the general fallback, for an arity the fixed helpers do not cover.
function applyN(fn, args) {
  if (fn.length === args.length) return fn.apply(null, args);
  return applySlow(fn, args);
}

function applySlow(fn, args) {
  let cur = fn;
  let i = 0;
  while (i < args.length) {
    const arity = cur.length;
    const remaining = args.length - i;
    if (arity === remaining) return cur.apply(null, args.slice(i));
    if (arity > remaining) return applyPartial(cur, args.slice(i), arity - remaining);
    cur = cur.apply(null, args.slice(i, i + arity));
    i += arity;
  }
  return cur;
}

// applyPartial records the arity still awaited on the closure, so a later
// arity helper can keep grouping arguments instead of reading the rest closure's
// length, which would be zero.
function applyPartial(fn, args, awaiting) {
  const bound = (...rest) => applySlow(fn, args.concat(rest));
  Object.defineProperty(bound, "length", { value: awaiting });
  return bound;
}

const list = {
  fold: (f, init, listValue) => {
    let acc = init;
    for (let cell = listValue; cell._tag === "Cons"; cell = cell.tail) {
      acc = apply2(f, acc, cell.head);
    }
    return acc;
  },
};

const option = {
  getOrElse: (opt, fallback) => opt._tag === "Some" ? opt.value : fallback,
  map: (f, opt) => opt._tag === "Some" ? { _tag: "Some", value: apply1(f, opt.value) } : { _tag: "None" },
  andThen: (f, opt) => opt._tag === "Some" ? apply1(f, opt.value) : { _tag: "None" },
};

// The array namespace. A Quill array is a plain JavaScript array that a program
// cannot change in place, so nothing here writes to the array it is given; map
// builds a new one and fold and get only read.
//
// fold is a loop rather than a recursion for the reason list.fold is: its stack
// use must not grow with the length of the array. The other three are one read
// each, and get allocates the tagged Option the language's Option is.
const array = {
  fold: (f, init, xs) => {
    let acc = init;
    for (let i = 0; i < xs.length; i++) acc = apply2(f, acc, xs[i]);
    return acc;
  },
  map: (f, xs) => {
    const out = [];
    for (let i = 0; i < xs.length; i++) out.push(apply1(f, xs[i]));
    return out;
  },
  length: (xs) => xs.length,
  get: (xs, i) => i < 0 || i >= xs.length
    ? { _tag: "None" }
    : { _tag: "Some", value: xs[i] },
};

// fromNullable is the one conversion the boundary performs on a value: a
// declared Option<a> reads a host answer that may be null or undefined, and
// Quill's Option is a tagged node rather than a nullable value (D42.6). Every
// other shape crosses unchanged (D40), which is why there is one function and
// not a table of shapes.
function fromNullable(value) {
  return value === null || value === undefined ? { _tag: "None" } : { _tag: "Some", value };
}

export { apply1, apply2, apply3, apply4, applyN, list, option, array, fromNullable };
