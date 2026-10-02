export const median = (values) => [...values].sort((a, b) => a - b)[Math.floor(values.length / 2)];
export const range = (values) => `${Math.min(...values).toFixed(2)}–${Math.max(...values).toFixed(2)}`;
export const sampleRun = async (make, run, expected) => {
  const started = process.hrtime.bigint();
  const value = await run(make());
  if (!Object.is(value, expected)) throw new Error(`got ${String(value)}, expected ${expected}`);
  return Number(process.hrtime.bigint() - started) / 1e6;
};
