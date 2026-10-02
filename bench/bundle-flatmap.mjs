import { FlatMap, Run, Succeed } from "../runtime/js/index.js";
export const program = (n) => {
  let effect = Succeed(0);
  for (let i = 0; i < n; i++) effect = FlatMap(effect, (value) => Succeed(value + 1));
  return effect;
};
export const run = (n) => Run(program(n));
