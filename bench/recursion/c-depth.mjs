// Candidate B: depth counter. Every function of the recursive group counts
// entries on the fast path; past a threshold the detecting call runs a
// shared iterative machine for the remainder and returns normally, so the
// pending post-processing above it runs unchanged. Plain JS stays the fast
// path: the counter is one increment, one compare, one decrement per call,
// emitted inline (no helper, no closure, no allocation).
//
// LIMIT sits below the measured boundary (543 levels at six frames each,
// 3258 live frames) with margin: at most 2400 counted entries plus the five
// unchecked frames of the current cycle are live when the switch fires, so
// the switch always fires before the stack runs out.
import { BOOL, INT, mix } from './chain.mjs';

export const LIMIT_LEVELS = 400;
export const LIMIT = 6 * LIMIT_LEVELS;

let depth = 0;
let ACC = 0;

export function resetDepth() {
  depth = 0;
}

function memo(l, r) {
  return { l, r };
}

// slowConsume is the shared iterative machine for the remainder of a
// descent: the same checks and the same ACC visit sequence (stages
// fromStage..6 for the current level, 1..6 after) as the fast path, one
// heap frame per level instead of six JS frames. It returns a plain boolean
// and records the levels it covers in seen, exactly as the fast path would
// have, so callers need no slow-path branch. Differential-tested against
// the recursive form in measure.mjs (same ok, same levels, same ACC, below
// and above LIMIT).
export function slowConsume(l, r, seen, fromStage) {
  let start = fromStage;
  for (;;) {
    if (l.t !== 'F' || r.t !== 'F') return l === r;
    for (let s = start; s <= 5; s++) ACC = mix(ACC, s, l);
    start = 1;
    if (l.d !== r.d) return false;
    ACC = mix(ACC, 6, l);
    l = l.c;
    r = r.c;
    if (l.t === 'F' && r.t === 'F') seen.push(memo(l, r));
  }
}

export function s1(l, r, seen) {
  if (l.t !== 'F' || r.t !== 'F') return l === r;
  seen.push(memo(l, r));
  if (++depth > LIMIT) {
    depth--;
    return slowConsume(l, r, seen, 1);
  }
  try {
    ACC = mix(ACC, 1, l);
    const v = s2(l, r, seen);
    return v && l.t === 'F';
  } finally {
    depth--;
  }
}

export function s2(l, r, seen) {
  if (++depth > LIMIT) {
    depth--;
    return slowConsume(l, r, seen, 2);
  }
  try {
    if (l.t !== r.t) return false;
    ACC = mix(ACC, 2, l);
    return s3(l, r, seen);
  } finally {
    depth--;
  }
}

export function s3(l, r, seen) {
  if (++depth > LIMIT) {
    depth--;
    return slowConsume(l, r, seen, 3);
  }
  try {
    if (l.t === 'B') return l === r;
    if (l.t !== 'F') return l === r;
    ACC = mix(ACC, 3, l);
    return s4(l, r, seen);
  } finally {
    depth--;
  }
}

export function s4(l, r, seen) {
  if (++depth > LIMIT) {
    depth--;
    return slowConsume(l, r, seen, 4);
  }
  try {
    seen.push(memo(l.d, r.d));
    seen.pop();
    ACC = mix(ACC, 4, l);
    return s5(l, r, seen);
  } finally {
    depth--;
  }
}

export function s5(l, r, seen) {
  if (++depth > LIMIT) {
    depth--;
    return slowConsume(l, r, seen, 5);
  }
  try {
    if (l.d !== r.d) return false;
    ACC = mix(ACC, 5, l);
    return s6(l, r, seen);
  } finally {
    depth--;
  }
}

export function s6(l, r, seen) {
  if (++depth > LIMIT) {
    depth--;
    return slowConsume(l, r, seen, 6);
  }
  try {
    ACC = mix(ACC, 6, l);
    return s1(l.c, r.c, seen);
  } finally {
    depth--;
  }
}

// Fast and slow paths both return booleans and record levels in seen, so
// the roots just read both out. A real emitter threads one result type;
// the prototype keeps the baseline's shape instead of reshaping it.
export function consumeAgree(l, r) {
  resetDepth();
  ACC = 0;
  const seen = [];
  return { ok: s1(l, r, seen), levels: seen.length, h: ACC };
}

export function consumeRefuse(l, r) {
  return consumeAgree(l, r);
}

// slowBuild builds the remainder bottom-up: the same nested shape as the
// recursive form (verified by builderOk in measure.mjs).
export function slowBuild(depth, leafNode) {
  let ty = leafNode;
  for (let i = 0; i < depth; i++) ty = { t: 'F', d: BOOL, c: ty };
  return ty;
}

export function build(depth, leafNode = INT) {
  resetDepth();
  return buildInner(depth, leafNode);
}

function buildInner(remaining, leafNode) {
  if (++depth > LIMIT) {
    depth--;
    return slowBuild(remaining, leafNode);
  }
  try {
    if (remaining === 0) return leafNode;
    return { t: 'F', d: BOOL, c: buildInner(remaining - 1, leafNode) };
  } finally {
    depth--;
  }
}
