import { Effect } from "../playground/node_modules/effect/dist/index.js";
export const program = (n) => Effect.gen(function* () {
  let value = 0;
  for (let i = 0; i < n; i++) value = yield* Effect.succeed(value + 1);
  return value;
});
export const run = (n) => Effect.runSync(program(n));
