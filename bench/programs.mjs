import * as E from "../playground/node_modules/effect/dist/index.js";
import * as Q from "../runtime/js/index.js";

const { Effect } = E;
const N = 100_000;
const K = 256;
const M = 256;
const tagged = { _tag: "BenchError", value: 1 };
const qError = { tag: "BenchError", fields: { value: 1 }, Tag() { return this.tag; } };

const qChain = (n) => {
  let effect = Q.Succeed(0);
  for (let i = 0; i < n; i++) effect = Q.FlatMap(effect, (x) => Q.Succeed(x + 1));
  return effect;
};
function qYield(effect) {
  return { *[Symbol.iterator]() { return yield effect; } };
}
const qGen = (n) => {
  const iterator = (function* () { let value = 0; for (let i = 0; i < n; i++) value = yield* qYield(Q.Succeed(value + 1)); return value; })();
  const drive = (input) => {
    const next = iterator.next(input);
    return next.done ? Q.Succeed(next.value) : Q.FlatMap(next.value, drive);
  };
  return drive(undefined);
};
const eGen = (n) => Effect.gen(function* () {
  let value = 0;
  for (let i = 0; i < n; i++) value = yield* Effect.succeed(value + 1);
  return value;
});
const eChain = (n) => {
  let effect = Effect.succeed(0);
  for (let i = 0; i < n; i++) effect = Effect.flatMap(effect, (x) => Effect.succeed(x + 1));
  return effect;
};
const qLoop = (n) => { const loop = (i) => i === 0 ? Q.Succeed(0) : Q.FlatMap(Q.Succeed(i), () => loop(i - 1)); return loop(n); };
const eLoop = (n) => { const loop = (i) => i === 0 ? Effect.succeed(0) : Effect.flatMap(Effect.succeed(i), () => loop(i - 1)); return Effect.suspend(() => loop(n)); };

const qFail = (n, misses = 0) => {
  let effect = Q.Succeed(0);
  for (let i = 0; i < n; i++) {
    let failed = Q.Fail(qError);
    for (let k = 0; k < misses; k++) failed = Q.CatchTag(failed, `Miss${k}`, () => Q.Succeed(0));
    effect = Q.FlatMap(effect, (count) => Q.CatchTag(failed, "BenchError", () => Q.Succeed(count + 1)));
  }
  return effect;
};
const eFail = (n, misses = 0) => {
  let effect = Effect.succeed(0);
  for (let i = 0; i < n; i++) {
    let failed = Effect.fail(tagged);
    for (let k = 0; k < misses; k++) failed = Effect.catchTag(failed, `Miss${k}`, () => Effect.succeed(0));
    effect = Effect.flatMap(effect, (count) => Effect.catchTag(failed, "BenchError", () => Effect.succeed(count + 1)));
  }
  return effect;
};
const qServices = (n) => {
  const row = new Map([["svc", { value: 7 }]]);
  let effect = Q.Succeed(0);
  for (let i = 0; i < n; i++) effect = Q.FlatMap(effect, () => Q.FlatMap(Q.Service("svc"), (s) => Q.Succeed(s.value)));
  return [effect, row];
};
const eService = E.Context.Service("BenchService");
const eServices = (n) => {
  let effect = Effect.succeed(0);
  for (let i = 0; i < n; i++) effect = Effect.flatMap(effect, () => Effect.flatMap(eService, (s) => Effect.succeed(s.value)));
  return Effect.provideService(effect, eService, { value: 7 });
};
const qBracket = (n) => {
  let effect = Q.Succeed(0);
  for (let i = 0; i < n; i++) effect = Q.FlatMap(effect, () => Q.AcquireUseRelease(Q.Succeed(i), (x) => Q.Succeed(x), (_resource, _exit) => Q.Succeed(null)));
  return effect;
};
const eBracket = (n) => {
  let effect = Effect.succeed(0);
  for (let i = 0; i < n; i++) effect = Effect.flatMap(effect, () => Effect.acquireUseRelease(Effect.succeed(i), (x) => Effect.succeed(x), () => Effect.succeed(undefined)));
  return effect;
};
const qConcurrent = () => {
  const scheduler = new Q.Scheduler();
  const fibers = Array.from({ length: M }, () => scheduler.Fork(qChain(K)));
  scheduler.Run();
  return fibers.reduce((sum, fiber) => sum + fiber.exit()[0].value()[0], 0);
};
const eConcurrent = () => Effect.runPromise(Effect.all(Array.from({ length: M }, () => eChain(K)), { concurrency: "unbounded" }).pipe(Effect.map((xs) => xs.reduce((a, b) => a + b, 0))));
const qAsync = (n) => {
  let effect = Q.Succeed(0);
  for (let i = 0; i < n; i++) effect = Q.FlatMap(effect, () => Q.Callback((resume) => Promise.resolve().then(() => resume(Q.Succeed(i + 1)))));
  return effect;
};
const eAsync = (n) => {
  let effect = Effect.succeed(0);
  for (let i = 0; i < n; i++) effect = Effect.flatMap(effect, () => Effect.promise(() => Promise.resolve(i + 1)));
  return effect;
};
const qRealistic = (n) => {
  let effect = Q.Succeed(0);
  for (let i = 0; i < n; i++) {
    effect = Q.FlatMap(effect, (total) => Q.FlatMap(Q.Service("svc"), (service) =>
      Q.FlatMap(Q.CatchTag(Q.Fail(qError), "BenchError", () => Q.Succeed(service.value)), (value) => Q.Succeed(total + value))));
  }
  return effect;
};
const eRealistic = (n) => {
  let effect = Effect.succeed(0);
  for (let i = 0; i < n; i++) {
    effect = Effect.flatMap(effect, (total) => Effect.flatMap(eService, (service) =>
      Effect.map(Effect.catchTag(Effect.fail(tagged), "BenchError", () => Effect.succeed(service.value)), (value) => total + value)));
  }
  return Effect.provideService(effect, eService, { value: 8 });
};

const qRun = (effect, host) => { const exit = Q.Run(effect, host); const [value, ok] = exit.value(); if (!ok) throw new Error("Quill failure"); return value; };
const qRunAsync = async (effect) => {
  const scheduler = new Q.Scheduler();
  const fiber = scheduler.Fork(effect);
  scheduler.Run();
  while (!fiber.exit()[1]) {
    await new Promise((resolve) => setImmediate(resolve));
    scheduler.Run();
  }
  const [value, ok] = fiber.exit()[0].value();
  if (!ok) throw new Error("Quill async failure");
  return value;
};
export const cases = [
  { name: "sequencing-generator", n: N, expected: N, effect: () => qGen(N), run: (x) => qRun(x), effectEffect: () => eGen(N), effectRun: Effect.runSync },
  { name: "sequencing-flatmap", n: N, expected: N, effect: () => qChain(N), run: (x) => qRun(x), effectEffect: () => eChain(N), effectRun: Effect.runSync },
  { name: "recursive-effect-loop", n: N, expected: 0, effect: () => qLoop(N), run: (x) => qRun(x), effectEffect: () => eLoop(N), effectRun: Effect.runSync },
  { name: "failure-catch-tag", n: 10_000, expected: 10_000, effect: () => qFail(10_000), run: (x) => qRun(x), effectEffect: () => eFail(10_000), effectRun: Effect.runSync },
  { name: "failure-through-handlers", n: `N=500; K=${K}`, expected: 500, effect: () => qFail(500, K), run: (x) => qRun(x), effectEffect: () => eFail(500, K), effectRun: Effect.runSync },
  { name: "service-lookups", n: N, expected: 7, effect: () => qServices(N)[0], run: (x) => qRun(x, new Map([["svc", { value: 7 }]])), effectEffect: () => eServices(N), effectRun: Effect.runSync },
  { name: "acquire-release", n: 8_000, expected: 7_999, effect: () => qBracket(8_000), run: (x) => qRun(x), effectEffect: () => Effect.scoped(eBracket(8_000)), effectRun: Effect.runSync },
  { name: "concurrency-fibers", n: `${M} fibers x ${K} steps`, expected: M * K, effect: () => qConcurrent(), run: (x) => x, effectEffect: () => eConcurrent(), effectRun: (x) => x },
  { name: "resolved-promises", n: 10_000, expected: 10_000, effect: () => qAsync(10_000), run: qRunAsync, effectEffect: () => eAsync(10_000), effectRun: Effect.runPromise },
  { name: "realistic-pipeline-shape", n: "N=10,000 (service + tagged failure/catch + sequencing)", expected: 80_000, effect: () => qRealistic(10_000), run: (x) => qRun(x, new Map([["svc", { value: 8 }]])), effectEffect: () => eRealistic(10_000), effectRun: Effect.runSync },
];
