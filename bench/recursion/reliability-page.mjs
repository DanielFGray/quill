// Browser-side reliability tests for design.md#stack-safe-recursion stack-safety candidates.
// This file is loaded as a classic script via Playwright addScriptTag.
// It defines functions in the global scope and stores results in window.__reliabilityResults.

// === Chain helpers (from chain.mjs, plain JS for browser) ===
const BOOL = { t: 'B' };
const INT = { t: 'I' };
const STR = { t: 'S' };

function makeChain(depth, leaf = INT) {
  let ty = leaf;
  for (let i = 0; i < depth; i++) ty = { t: 'F', d: BOOL, c: ty };
  return ty;
}

function mix(h, stage, node) {
  const code = node.t === 'F' ? 1 : node.t === 'B' ? 2 : node.t === 'I' ? 3 : node.t === 'S' ? 4 : 0;
  return (((h * 31 + stage) * 31 + code) | 0) ^ (node.c === undefined ? 0 : 7);
}

function agreeOk(result, depth) {
  return result.ok === true && result.levels === depth;
}

function builderOk(ty, depth) {
  let levels = 0;
  while (ty.t === 'F') {
    if (ty.d !== BOOL) return false;
    levels++;
    ty = ty.c;
  }
  return levels === depth && ty === INT;
}

// === Overflow detection ===
function isOverflow(e) {
  if (e instanceof RangeError) return true;
  if (typeof InternalError !== 'undefined' && e instanceof InternalError) return true;
  return false;
}

// === Baseline: 6-stage consumer + builder (plain recursion) ===
let baselineAcc = 0;

function bS1(l, r, seen) {
  if (l.t !== 'F' || r.t !== 'F') return l === r;
  seen.push({ l: l, r: r });
  baselineAcc = mix(baselineAcc, 1, l);
  const v = bS2(l, r, seen);
  return v && l.t === 'F';
}

function bS2(l, r, seen) {
  if (l.t !== r.t) return false;
  baselineAcc = mix(baselineAcc, 2, l);
  return bS3(l, r, seen);
}

function bS3(l, r, seen) {
  if (l.t === 'B') return l === r;
  if (l.t !== 'F') return l === r;
  baselineAcc = mix(baselineAcc, 3, l);
  return bS4(l, r, seen);
}

function bS4(l, r, seen) {
  seen.push({ l: l.d, r: r.d });
  seen.pop();
  baselineAcc = mix(baselineAcc, 4, l);
  return bS5(l, r, seen);
}

function bS5(l, r, seen) {
  if (l.d !== r.d) return false;
  baselineAcc = mix(baselineAcc, 5, l);
  return bS6(l, r, seen);
}

function bS6(l, r, seen) {
  baselineAcc = mix(baselineAcc, 6, l);
  return bS1(l.c, r.c, seen);
}

function baselineBuild(depth, leaf) {
  if (depth === 0) return leaf;
  return { t: 'F', d: BOOL, c: baselineBuild(depth - 1, leaf) };
}

// === CPS state machine (from c-cps.mjs, plain JS for browser) ===
let cpsAcc = 0;

function cpsConsumeAgree(l, r) {
  cpsAcc = 0;
  const seen = [];
  const kont = [];
  let cl = l;
  let cr = r;
  for (;;) {
    if (cl.t !== 'F' || cr.t !== 'F') {
      if (cl !== cr) return { ok: false, levels: seen.length, h: cpsAcc };
      for (let i = kont.length - 1; i >= 0; i--) {
        if (kont[i].l.t !== 'F') return { ok: false, levels: seen.length, h: cpsAcc };
      }
      kont.length = 0;
      return { ok: true, levels: seen.length, h: cpsAcc };
    }
    for (let s = 1; s <= 5; s++) cpsAcc = mix(cpsAcc, s, cl);
    seen.push({ l: cl, r: cr });
    if (cl.d !== cr.d) return { ok: false, levels: seen.length, h: cpsAcc };
    cpsAcc = mix(cpsAcc, 6, cl);
    kont.push({ l: cl });
    cl = cl.c;
    cr = cr.c;
  }
}

function cpsBuild(depth, leaf) {
  let ty = leaf;
  for (let i = 0; i < depth; i++) ty = { t: 'F', d: BOOL, c: ty };
  return ty;
}

// === Retry wrapper (from c-retry.mjs, plain JS for browser) ===
let overflowCount = 0;

function retryOnOverflow(plain, machine) {
  try {
    return plain();
  } catch (e) {
    if (!isOverflow(e)) throw e;
    overflowCount++;
    return machine();
  }
}

function retryConsumeAgree(l, r) {
  const before = overflowCount;
  const result = retryOnOverflow(
    () => { baselineAcc = 0; const seen = []; return { ok: bS1(l, r, seen), levels: seen.length, h: baselineAcc }; },
    () => cpsConsumeAgree(l, r)
  );
  result.caught = overflowCount - before;
  return result;
}

function retryConsumeRefuse(l, r) {
  return retryConsumeAgree(l, r);
}

function retryBuild(depth, leaf) {
  const leafNode = leaf === undefined ? INT : leaf;
  return retryOnOverflow(
    () => baselineBuild(depth, leafNode),
    () => cpsBuild(depth, leafNode)
  );
}

// === Simple recursive function for raw overflow tests ===
// 1 frame per level (same as builder frame shape).
function simpleRec(n) {
  if (n <= 0) return 0;
  return 1 + simpleRec(n - 1);
}

// === Overflow depth measurement ===
function findOverflowDepth(fn, cap) {
  let low = 0;
  let high = 1;
  while (high < cap) {
    try { fn(high); low = high; } catch (e) {
      if (!isOverflow(e)) throw e;
      break;
    }
    high *= 2;
  }
  if (high >= cap) return { lastPass: '>=' + cap, firstFail: null };
  while (high - low > 1) {
    const mid = (low + high) >> 1;
    try { fn(mid); low = mid; } catch (e) {
      if (!isOverflow(e)) throw e;
      high = mid;
    }
  }
  return { lastPass: low, firstFail: high };
}

// Measure where the engine overflows for the harness's two frame shapes.
// Consumer: 6 frames per level (s1-s6 cycle).
// Builder: 1 frame per level.
const overflowDepth = {
  consumer: findOverflowDepth(
    (d) => { baselineAcc = 0; bS1(makeChain(d), makeChain(d), []); },
    100000
  ),
  builder: findOverflowDepth(
    (d) => baselineBuild(d, INT),
    200000
  ),
};

// Find a test depth that still overflows after JIT warmup.
// V8 (Chromium) can inline the 6-frame consumer cycle, raising the
// boundary ~2x, so we confirm overflow at depth 3x the measured boundary
// (with doubling if needed).
function findSafeDepth(testFn, baseDepth) {
  let depth = Math.max(5000, Math.ceil(baseDepth * 3));
  for (let attempt = 0; attempt < 8; attempt++) {
    let overflowed = false;
    try { testFn(depth); } catch (e) { if (isOverflow(e)) overflowed = true; }
    if (overflowed) return depth;
    depth *= 2;
  }
  return depth;
}
const consumerTestDepth = findSafeDepth(
  (d) => { baselineAcc = 0; bS1(makeChain(d), makeChain(d), []); },
  typeof overflowDepth.consumer.lastPass === 'number' ? overflowDepth.consumer.lastPass : 5000
);
const builderTestDepth = findSafeDepth(
  (d) => baselineBuild(d, INT),
  typeof overflowDepth.builder.lastPass === 'number' ? overflowDepth.builder.lastPass : 10000
);

// === Test 2a: overflow caught at entry, 1000 repetitions ===
function testCatch1000() {
  const cDepth = consumerTestDepth;
  const bDepth = builderTestDepth;
  const chainA = makeChain(cDepth);
  const chainB = makeChain(cDepth);
  let consumeCaught = 0;
  let consumeMissed = 0;
  let consumeCorrect = 0;
  let consumeErrors = [];
  for (let i = 0; i < 1000; i++) {
    try {
      const r = retryConsumeAgree(chainA, chainB);
      if (r.caught >= 1) consumeCaught++;
      else consumeMissed++;
      if (r.ok === true && r.levels === cDepth) consumeCorrect++;
      else consumeErrors.push('consume iter ' + i + ': ok=' + r.ok + ' levels=' + r.levels + ' caught=' + r.caught);
    } catch (e) {
      consumeErrors.push('consume iter ' + i + ': ' + e.constructor.name + ': ' + e.message);
    }
  }
  let buildCorrect = 0;
  let buildErrors = [];
  for (let i = 0; i < 1000; i++) {
    try {
      const r = retryBuild(bDepth, INT);
      if (builderOk(r, bDepth)) buildCorrect++;
      else buildErrors.push('build iter ' + i + ': builderOk failed');
    } catch (e) {
      buildErrors.push('build iter ' + i + ': ' + e.constructor.name + ': ' + e.message);
    }
  }
  return {
    consumer: {
      caught: consumeCaught,
      missedOverflow: consumeMissed,
      correct: consumeCorrect,
      total: 1000,
      errors: consumeErrors.slice(0, 5)
    },
    builder: {
      correct: buildCorrect,
      total: 1000,
      errors: buildErrors.slice(0, 5)
    },
    testDepths: { consumer: cDepth, builder: bDepth }
  };
}

// === Test 2b: catch works in various overflow locations ===
function testReliability() {
  const highDepth = 200000;

  // --- Raw engine try/catch reliability ---
  let rawDeepCallee = false;
  try { simpleRec(highDepth); } catch (e) { rawDeepCallee = isOverflow(e); }

  let rawMap = false;
  try {
    [0].map(() => { simpleRec(highDepth); return 0; });
  } catch (e) { rawMap = isOverflow(e); }

  let rawSort = false;
  try {
    const arr = [0, 1, 2, 3, 4];
    arr.sort(() => { simpleRec(highDepth); return 0; });
  } catch (e) { rawSort = isOverflow(e); }

  let rawGetter = false;
  try {
    const obj = {};
    Object.defineProperty(obj, 'deep', {
      get() { return simpleRec(highDepth); }
    });
    obj.deep;
  } catch (e) { rawGetter = isOverflow(e); }

  // --- Retry candidate reliability in same scenarios ---
  const chainA = makeChain(consumerTestDepth);
  const chainB = makeChain(consumerTestDepth);

  // (a) Deep callees: retry catches overflow inside s1-s6 cycle.
  let retryDeepCallee = false;
  try {
    const r = retryConsumeAgree(chainA, chainB);
    retryDeepCallee = r.caught >= 1 && r.ok === true && r.levels === consumerTestDepth;
  } catch (e) {
    retryDeepCallee = false;
  }

  // (b1) Inside Array.prototype.map callback.
  let retryMap = false;
  try {
    const results = [0].map(() => retryConsumeAgree(chainA, chainB));
    retryMap = results[0].caught >= 1 && results[0].ok === true && results[0].levels === consumerTestDepth;
  } catch (e) {
    retryMap = false;
  }

  // (b2) Inside Array.prototype.sort callback.
  let retrySort = false;
  try {
    const arr = [0, 1, 2, 3, 4];
    let lastResult = null;
    arr.sort((a, b) => {
      lastResult = retryConsumeAgree(chainA, chainB);
      return lastResult.ok ? -1 : 1;
    });
    retrySort = lastResult !== null && lastResult.caught >= 1 && lastResult.ok === true && lastResult.levels === consumerTestDepth;
  } catch (e) {
    retrySort = false;
  }

  // (b3) Inside a getter.
  let retryGetter = false;
  try {
    const obj = {};
    Object.defineProperty(obj, 'deep', {
      get() { return retryConsumeAgree(chainA, chainB); }
    });
    const r = obj.deep;
    retryGetter = r.caught >= 1 && r.ok === true && r.levels === consumerTestDepth;
  } catch (e) {
    retryGetter = false;
  }

  return {
    rawEngine: {
      deepCallee: rawDeepCallee,
      arrayMap: rawMap,
      arraySort: rawSort,
      getter: rawGetter
    },
    retryCandidate: {
      deepCallee: retryDeepCallee,
      arrayMap: retryMap,
      arraySort: retrySort,
      getter: retryGetter
    },
    testDepths: { consumer: consumerTestDepth, rawHighDepth: highDepth }
  };
}

// === Test 2c: after caught overflow, engine runs normal code correctly ===
function testPostOverflow() {
  const chain = makeChain(consumerTestDepth);
  // Trigger an overflow that gets caught
  retryConsumeAgree(chain, chain);
  // Now verify normal code works
  const arithmetic = (1 + 2 === 3) && (10 * 10 === 100) && (7 - 3 === 4) && (20 / 4 === 5);
  const shallowChain = makeChain(300);
  const shallowResult = retryConsumeAgree(shallowChain, shallowChain);
  const shallowOk = shallowResult.ok === true && shallowResult.levels === 300;
  const shallowBuild = retryBuild(200, INT);
  const buildOk = builderOk(shallowBuild, 200);
  const simpleFib = (function fib(n) { return n <= 1 ? n : fib(n - 1) + fib(n - 2); })(20) === 6765;
  return {
    arithmetic: arithmetic,
    shallowConsume: shallowOk,
    shallowBuild: buildOk,
    shallowFib: simpleFib
  };
}

// === Test 2d: overflow inside try/finally does not leave wrong state ===
function testTryFinally() {
  let state = 0;
  function recWithFinally(n) {
    state++;
    try {
      if (n <= 0) return 0;
      return recWithFinally(n - 1) + 1;
    } finally {
      state--;
    }
  }
  let overflowCaught = false;
  try {
    recWithFinally(200000);
  } catch (e) {
    overflowCaught = isOverflow(e);
  }
  // After the overflow unwinds through all finally blocks,
  // state must be back to 0 (every increment matched by a decrement).
  return {
    overflowCaught: overflowCaught,
    stateCorrect: state === 0,
    state: state
  };
}

// === Run all tests and store results ===
window.__reliabilityResults = {
  overflowDepth: overflowDepth,
  catch1000: testCatch1000(),
  reliability: testReliability(),
  postOverflow: testPostOverflow(),
  tryFinally: testTryFinally()
};
