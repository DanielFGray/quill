import { FlatMap, Run, Succeed } from "../runtime/js/index.js";
const yielded = (effect) => ({ *[Symbol.iterator]() { return yield effect; } });
export const program = (n) => {
  const iterator = (function* () { let value = 0; for (let i = 0; i < n; i++) value = yield* yielded(Succeed(value + 1)); return value; })();
  const drive = (input) => { const next = iterator.next(input); return next.done ? Succeed(next.value) : FlatMap(next.value, drive); };
  return drive(undefined);
};
export const run = (n) => Run(program(n));
