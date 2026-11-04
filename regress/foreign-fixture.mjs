// The JavaScript module the regress/foreign-*.quill programs import. It is the
// other side of the boundary these files exercise, so it is a real module rather
// than a mock: every member the regressions declare is implemented here in the
// shape the declaration promises, and the shape is the thing under test.
//
// Nothing here knows about Quill. A member whose declaration says the host may
// throw does throw, and one that says the answer arrives later returns a
// promise, because a boundary tested only against a host that always behaves is
// a boundary that has not been tested.

export class Bag {
  constructor(count) {
    this.count = count;
  }

  bump() {
    this.count = this.count + 1;
    return this.count;
  }

  get size() {
    return this.count;
  }
}

// add is a plain member: a value and a function of two arguments, called
// directly, with no boundary at all.
export function add(a, b) {
  return a + b;
}

// rename is the same function under the JavaScript name the declaration names
// with `as`, so the emitted import is an alias.
export function rename(text) {
  return text.trim();
}

// find may answer null or undefined, which is the one conversion a declared
// Option gets.
export function find(key) {
  const table = { alpha: "first", beta: undefined, gamma: "third" };
  return key in table ? table[key] : null;
}

export default function greet(name) {
  return "hello " + name;
}

export function newBag(count) {
  return new Bag(count);
}

// readText answers now and readLater answers on a later turn: the boundary tests
// each answer for a thenable, so both reach the program as a value.
export function readText(path) {
  if (path === "missing") {
    throw Object.assign(new Error("no such file: " + path), { name: "ENOENT" });
  }
  return "text:" + path;
}

export function readLater(path) {
  if (path === "missing") {
    return Promise.reject(Object.assign(new Error("no such file: " + path), { name: "ENOENT" }));
  }
  return Promise.resolve("text:" + path);
}

// maybeLater answers with an absent value, on a later turn, which is the shape a
// nullable promise has.
export function maybeLater(count) {
  return new Promise((resolve) => { setImmediate(() => resolve(count > 0 ? "here" : null)); });
}

// VERSION is a plain VALUE with no parameters, which is the case a nullary member
// declares: it is read, not called. `export const VERSION` is the shape a package
// most often has.
export const VERSION = "1.0";

// tick is a nullary PERFORMING member. It is still a function on the other side,
// and the call stays inside the thunk so the read happens when the Effect runs.
export function tick() {
  return 7;
}

// stale is the same shape failing, so the defect channel of a nullary performing
// member is observable.
export function stale() {
  throw Object.assign(new Error("no reading today"), { name: "RangeError" });
}

// record is where a callback's EFFECT lands. The callback Quill hands over runs its
// Effect through a runner, so a member called from inside that callback really runs.
export const ran = [];

export function record(tag) {
  ran.push(tag);
}

// park is a host operation nobody answers. The program holds it open at the end,
// which is what keeps the Scope a runner captured alive while the fibers it
// forked run: a Scope closes when the fiber that owns it finishes, and a callback
// the host fires at the very moment the passing fiber finishes would find it shut.
export function park() {
  return new Promise(() => {});
}

// tagged exists under a STRING name, which ES2022 allows and a bare identifier
// cannot spell. It is here so the emitted import of it is exercised rather than
// assumed.
export { tagged as "data-tag" };

export function tagged(value) {
  return "tagged:" + value;
}

// retry takes the callback and calls it LATER, so a program can hand it a partial
// application of a callback-taking member: the call happens when the partial
// application is saturated, which is inside this call.
export function retry(callback) {
  setImmediate(() => { callback("late"); });
  return 3;
}

// watch calls the callback it is given, which is the shape design.md#effect-callbacks is about: the
// host calls a function from outside the machine.
export function watch(callback) {
  callback("first");
  callback("second");
  return 2;
}

// Waiting for each callback keeps the host operation open until its work ends.
export async function watchAwait(callback) {
  await callback("first");
  await callback("second");
  return 2;
}

// watchEvery calls back from a later turn, so the callback runs while the run that
// made it is still parked on the host operation.
export function watchEvery(callback) {
  setImmediate(() => { callback("later"); });
  return 1;
}

// checked is the member whose declared E is never, so a host failure in it is a
// defect rather than something a handler could reach.
export function checked(count) {
  if (count < 0) {
    throw Object.assign(new Error("a negative count: " + count), { name: "RangeError" });
  }
  return count;
}

// The three members below differ only in what their DECLARATION says can go
// wrong, and all three fail here. `other` declares a row of some other error,
// `openE` leaves its row open, `closed` declares never. None names JsError, so all
// three are defects: a typed failure is one a program could handle, and a row that
// does not name JsError promises nothing a JsError could be caught by.
function refuse(name, path) {
  throw Object.assign(new Error("refused: " + path), { name });
}

export function other(path) {
  return refuse("Oops", path);
}

export function openE(path) {
  return refuse("OpenRow", path);
}

export function closed(path) {
  return refuse("Closed", path);
}

// lift is the `effect` member: a runtime Effect value passed in and used as one,
// with no boundary of its own.
export function lift(effect) {
  return effect;
}

// applyWith is an `effect` member that takes a Quill callback: it calls that
// callback with the value and returns the Effect the callback produced, so the
// runtime runs it. The host does not run the callback (unlike watch).
export function applyWith(value, callback) {
  return callback(value);
}

// collect calls the callback twice, as watch does, but waits for the promises it
// answers, so a program can hand it a callback that runs an Effect and read what the
// runs returned.
export function collect(callback) {
  return Promise.all([callback("first"), callback("second")]);
}

// roll answers 1, then 0, then 1 again: a host function whose answer changes between
// two calls with the same arguments. Its Quill declaration `roll : unit -> int` claims
// it is pure, which is false here, and the checker trusts the claim.
let rolls = 0;
export function roll() {
  rolls += 1;
  return rolls % 2;
}
