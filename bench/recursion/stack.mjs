// Host stack probes: how deep one JS frame reaches on this machine's hosts.
// Run three ways (see measure.mjs): default flags, --stack-size, and inside
// a worker thread. Browsers are covered by citation in the report (MDN, V8
// docs, Chromium issue); node main/worker numbers are measured here.
export function singleFrameDepth() {
  let depth = 0;
  function go() {
    depth++;
    return go();
  }
  try {
    go();
  } catch (e) {
    if (!(e instanceof RangeError)) throw e;
  }
  return depth;
}

// Six live frames per level, the unifier cycle's shape.
export function sixFrameDepth() {
  let levels = 0;
  function s1() {
    levels++;
    return s2();
  }
  function s2() {
    return s3();
  }
  function s3() {
    return s4();
  }
  function s4() {
    return s5();
  }
  function s5() {
    return s6();
  }
  function s6() {
    return s1();
  }
  try {
    s1();
  } catch (e) {
    if (!(e instanceof RangeError)) throw e;
  }
  return levels;
}
