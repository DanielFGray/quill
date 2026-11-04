// The host package the regress programs import as "host-kit". TestCheckedRun installs
// it as node_modules/host-kit beside a checked build, so the programs run against a
// real module. Each member has the shape its declaration promises.

class Counter {
  #count = 0;

  bump() {
    this.#count += 1;
    return this.#count;
  }

  get size() {
    return this.#count;
  }
}

export default function greet(name) {
  return "hello, " + name;
}

export const add = (a, b) => a + b;
export const trim = (text) => text.trim();
export const newCounter = () => new Counter();
// find answers an absent value as undefined, the host's way of saying none.
export const find = (key) => (key === "" ? undefined : key);
export const read = (path) => {
  if (path === "") throw new Error("empty path");
  return "contents of " + path;
};
export const look = (path) => path.length;

export const makeArr = () => [(text) => text.length];
export const count = (functions) => functions.length;
export const makeParse = () => (text) => Number.parseInt(text, 10);
export const on = () => undefined;
