import { pathToFileURL } from "node:url";

const [modulePath, sizeText, mode] = process.argv.slice(2);
const size = Number(sizeText);
const module = await import(pathToFileURL(modulePath));
const input = Array.from({ length: size }, (_, index) => index);
const operation = {
  sum: () => module.sum(input, 0),
  map: () => module.mapValues((value) => value + 1, input),
  filter: () => module.selectValues((value) => value % 2 === 0, input),
  // The base case is the rest itself, so a worker that copies the rest per step
  // is quadratic here even though the result is one element shorter.
  removeMatching: () => module.removeMatching((value) => value === size - 1, input),
}[mode];
const iterations = size <= 1000 ? 100 : size <= 10000 ? 10 : 1;
// The observed value names what the source returns, so a wrong answer cannot be
// mistaken for a fast one.
const observedFor = (result, modeName) => {
  if (typeof result === "number") return String(result);
  if (modeName === "removeMatching") {
    // removeMatching substitutes the rest for the accumulated result, so the
    // answer is every element but the one the predicate matched.
    return `${result.length}:${result[0]}:${result.at(-1)}`;
  }
  return `${result.length}:${result.at(-1)}`;
};
try {
  let result;
  for (let index = 0; index < 2; index++) result = operation();
  const start = performance.now();
  for (let index = 0; index < iterations; index++) result = operation();
  const elapsed = (performance.now() - start) / iterations;
  process.stdout.write(`${elapsed.toFixed(3)}\t${observedFor(result, mode)}\n`);
} catch (error) {
  process.stdout.write(`FAIL\t${error.name}: ${error.message.split("\n")[0]}\n`);
}
