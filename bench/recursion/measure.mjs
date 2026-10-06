// Interleaved median-of-9 runner for the design.md#stack-safe-recursion stack-safety candidates:
// baseline (plain recursion), retry (plain, overflow retried on the hand-
// optimised state machine), cps (hand-optimised upper bound), machine
// (mechanical switch-driven defunctionalisation), and depthCounter.
//
// Workloads are the harness's three — consumerAgree, consumerRefuse,
// build — at depths 300, 2000, 20000 and 200000. A cell whose candidate
// overflows is marked, not timed. A retry cell at an overflowing depth
// times the failed plain attempt plus the machine rerun, because that is
// the call the entry makes.
//
// Warmup runs first: interpreted frames are larger than optimized ones, so
// a cold call overflows shallower than a warm one (baseline at depth 2000
// overflowed cold and passed warm in the same run). Every cell runs three
// times, overflow tolerated, before any boundary probe, preflight mark or
// timed round, so every mark and every boundary reflects warm code.
//
// Rotation: each round runs every passing cell once, starting one cell
// later than the last round, so warmup and load spikes cannot land on the
// same candidate. Each cell runs three times per round and the round keeps
// the minimum: a major GC pause lands on one sample, not on the cell, and
// the reported median is over the nine round minima. Correctness gates run
// before the timed rounds and exit non-zero on any mismatch: below the
// baseline boundary every candidate must match the baseline exactly (ok,
// levels, accumulator); past it every candidate must pass the independent
// validators and agree with each other.
import { execSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { STR, makeChain, agreeOk, refuseOk, builderOk } from './chain.mjs';
import * as baseline from './c-baseline.mjs';
import * as retry from './c-retry.mjs';
import * as cps from './c-cps.mjs';
import * as machine from './c-machine.mjs';
import * as depthCounter from './c-depth.mjs';

const ROUNDS = 9;
const SAMPLES_PER_ROUND = 3;
const DEPTHS = [300, 2000, 20000, 200000];
const WORKLOADS = ['consumerAgree', 'consumerRefuse', 'build'];
const CANDIDATES = { baseline, retry, cps, machine, depthCounter };

function uptime() {
  try {
    return execSync('uptime', { encoding: 'utf8' }).trim();
  } catch {
    try {
      return `load average: ${readFileSync('/proc/loadavg', 'utf8').trim().split(' ').slice(0, 3).join('/')}`;
    } catch {
      return 'load unavailable';
    }
  }
}

function ms(fn) {
  const start = process.hrtime.bigint();
  const value = fn();
  const end = process.hrtime.bigint();
  if (value === undefined) throw new Error('workload returned undefined');
  return Number(end - start) / 1e6;
}

function median(xs) {
  const s = [...xs].sort((a, b) => a - b);
  return s[Math.floor(s.length / 2)];
}

function stats(xs) {
  return {
    n: xs.length,
    median: +median(xs).toFixed(3),
    min: +Math.min(...xs).toFixed(3),
    max: +Math.max(...xs).toFixed(3),
  };
}

// --- boundaries: where plain recursion overflows in-model ------------------
function probe(fn, d) {
  try {
    fn(d);
    return true;
  } catch (e) {
    if (e instanceof RangeError) return false;
    throw e;
  }
}

function boundary(fn, cap = 10_000_000) {
  let low = 0;
  let high = 1;
  while (probe(fn, high) && high < cap) high *= 2;
  if (high >= cap) return { lastPass: `>=${cap}`, firstFail: null };
  while (high - low > 1) {
    const mid = (low + high) >> 1;
    if (probe(fn, mid)) low = mid;
    else high = mid;
  }
  return { lastPass: low, firstFail: high };
}

// --- correctness ------------------------------------------------------------
const failures = [];
function check(name, cond) {
  if (!cond) failures.push(name);
}

function agreeRefuse(name, c, d) {
  const wantA = baseline.consumeAgree(makeChain(d), makeChain(d));
  const wantR = baseline.consumeRefuse(makeChain(d), makeChain(d, STR));
  const gotA = c.consumeAgree(makeChain(d), makeChain(d));
  const gotR = c.consumeRefuse(makeChain(d), makeChain(d, STR));
  check(`${name}-agree-${d}`, gotA.ok === wantA.ok && gotA.levels === wantA.levels && gotA.h === wantA.h);
  check(`${name}-refuse-${d}`, gotR.ok === wantR.ok && gotR.levels === wantR.levels && gotR.h === wantR.h);
}

function correctness(baseConsumerLastPass, baseBuilderLastPass) {
  // Below the baseline boundary: exact match against the baseline,
  // accumulator included (same visit order, same values).
  const shallow = [0, 1, 10, 100, 300, 2000, 399]
    .filter((d, i, xs) => xs.indexOf(d) === i && d <= baseConsumerLastPass);
  for (const d of shallow) {
    check(`baseline-agree-${d}`, agreeOk(baseline.consumeAgree(makeChain(d), makeChain(d)), d));
    check(`baseline-refuse-${d}`, refuseOk(baseline.consumeRefuse(makeChain(d), makeChain(d, STR)), d));
    for (const [name, c] of Object.entries(CANDIDATES)) {
      if (name === 'baseline') continue;
      agreeRefuse(name, c, d);
      check(`${name}-build-${d}`, builderOk(c.build(d), d));
    }
  }
  // At and past the depths where the baseline no longer runs: independent
  // validators plus cross-candidate agreement, accumulator included.
  for (const d of [500, 20000, 200000]) {
    let refA = null;
    let refR = null;
    for (const [name, c] of Object.entries(CANDIDATES)) {
      if (name === 'baseline') continue;
      const a = c.consumeAgree(makeChain(d), makeChain(d));
      const r = c.consumeRefuse(makeChain(d), makeChain(d, STR));
      check(`${name}-agree-${d}`, agreeOk(a, d));
      check(`${name}-refuse-${d}`, refuseOk(r, d));
      if (refA === null) {
        refA = a.h;
        refR = r.h;
      }
      check(`${name}-acc-agree-${d}`, a.h === refA);
      check(`${name}-acc-refuse-${d}`, r.h === refR);
    }
  }
  for (const d of DEPTHS) {
    for (const [name, c] of Object.entries(CANDIDATES)) {
      if (name === 'baseline' && d > baseBuilderLastPass) continue;
      check(`${name}-build-${d}`, builderOk(c.build(d), d));
    }
  }
  // The retry must reproduce the machine's result exactly at every depth:
  // below the baseline boundary it equals the baseline, above it the machine.
  for (const d of DEPTHS.concat([500])) {
    const ra = retry.consumeAgree(makeChain(d), makeChain(d));
    const ma = cps.consumeAgree(makeChain(d), makeChain(d));
    check(`retry-equals-machine-agree-${d}`, ra.ok === ma.ok && ra.levels === ma.levels && ra.h === ma.h);
    check(`retry-equals-machine-build-${d}`, builderOk(retry.build(d), d) && builderOk(cps.build(d), d));
  }
}

// --- the timed grid -----------------------------------------------------------
const chains = new Map();
for (const d of DEPTHS) {
  chains.set(d, {
    a: makeChain(d),
    b: makeChain(d),
    c: makeChain(d),
    s: makeChain(d, STR),
  });
}

function run(c, workload, d) {
  const ch = chains.get(d);
  if (workload === 'consumerAgree') return c.consumeAgree(ch.a, ch.b);
  if (workload === 'consumerRefuse') return c.consumeRefuse(ch.c, ch.s);
  return c.build(d);
}

function warmup() {
  for (const name of Object.keys(CANDIDATES)) {
    for (const workload of WORKLOADS) {
      for (const d of DEPTHS) {
        for (let i = 0; i < 3; i++) {
          try {
            run(CANDIDATES[name], workload, d);
          } catch (e) {
            if (!(e instanceof RangeError)) throw e;
          }
        }
      }
    }
  }
}

warmup();

const preflight = {};
for (const name of Object.keys(CANDIDATES)) {
  for (const workload of WORKLOADS) {
    for (const d of DEPTHS) {
      const key = `${name}/${workload}/${d}`;
      try {
        run(CANDIDATES[name], workload, d);
        preflight[key] = 'pass';
      } catch (e) {
        preflight[key] =
          e instanceof RangeError
            ? 'overflows (see boundaries)'
            : `${e.constructor.name}: ${String(e.message).slice(0, 80)}`;
      }
    }
  }
}

const cells = [];
for (const key of Object.keys(preflight)) {
  if (preflight[key] === 'pass') cells.push(key);
}

function timed() {
  const times = new Map(cells.map((k) => [k, []]));
  const dropped = new Map();
  console.log(`rounds=${ROUNDS} samplesPerRound=${SAMPLES_PER_ROUND} cells=${cells.length} node=${process.version}`);
  console.log(`start: ${uptime()}`);
  for (let round = 1; round <= ROUNDS; round++) {
    for (let i = 0; i < cells.length; i++) {
      const key = cells[(i + round - 1) % cells.length];
      if (dropped.has(key)) continue;
      const [name, workload, d] = key.split('/');
      let best = Infinity;
      for (let s = 0; s < SAMPLES_PER_ROUND; s++) {
        try {
          const t = ms(() => run(CANDIDATES[name], workload, +d));
          if (t < best) best = t;
        } catch (e) {
          if (e instanceof RangeError) {
            dropped.set(key, `overflow at round ${round}; earlier samples kept, n<9`);
            best = Infinity;
            break;
          }
          throw e;
        }
      }
      if (best !== Infinity) times.get(key).push(best);
    }
    if (round === 1 || round === Math.ceil(ROUNDS / 2) || round === ROUNDS) {
      console.log(`round ${round}: ${uptime()}`);
    }
  }
  console.log(`end: ${uptime()}`);
  const table = {};
  for (const key of cells) {
    table[key] = stats(times.get(key));
    if (dropped.has(key)) table[key].note = dropped.get(key);
  }
  // Ratios against the baseline where it runs, against the machine past it.
  const ratios = {};
  for (const workload of WORKLOADS) {
    for (const d of DEPTHS) {
      const ref = preflight[`baseline/${workload}/${d}`] === 'pass' ? 'baseline' : 'cps';
      const refKey = `${ref}/${workload}/${d}`;
      if (preflight[refKey] !== 'pass') continue;
      const refMedian = table[refKey].median;
      for (const name of ['retry', 'cps', 'machine', 'depthCounter']) {
        if (name === ref) continue;
        const key = `${name}/${workload}/${d}`;
        if (preflight[key] !== 'pass') continue;
        ratios[`${key} vs ${ref}`] = +(table[key].median / refMedian).toFixed(2);
      }
    }
  }
  return { preflight, table, ratios };
}

const baseConsumer = boundary((d) => baseline.consumeAgree(makeChain(d), makeChain(d)));
const baseBuilder = boundary((d) => baseline.build(d));

const lastPass = (b) => (typeof b.lastPass === 'number' ? b.lastPass : 400);
correctness(lastPass(baseConsumer), lastPass(baseBuilder));
if (failures.length > 0) {
  console.log(JSON.stringify({ correctness: 'FAIL', failures }, null, 2));
  process.exit(1);
}

console.log(JSON.stringify({ correctness: 'pass', node: process.version }, null, 2));
console.log(JSON.stringify({ boundaries: { baselineConsumer: baseConsumer, baselineBuilder: baseBuilder } }, null, 2));
console.log(JSON.stringify({ ...timed(), depths: DEPTHS, rounds: ROUNDS }, null, 2));
