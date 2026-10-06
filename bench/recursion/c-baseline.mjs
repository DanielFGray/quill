// Candidate A: baseline. Plain JS recursion, exactly what design.md#stack-safe-recursion emits
// today: six mutually recursive functions holding one frame each per level,
// with post-processing on the way back (non-tail overall).
import { BOOL, INT, mix } from './chain.mjs';

// One memo entry per level, mimicking the unifier's seen-pair/memo write:
// the same allocation count in every candidate, so it cannot skew a ratio.
function memo(l, r) {
  return { l, r };
}

// ACC threads one live accumulator through every stage visit: it keeps a
// value alive across each call (so frames hold live state the way the real
// unifier's frames do) and must agree across candidates (an equivalence
// check independent of ok/levels). Reset at each root.
let ACC = 0;

export function s1(l, r, seen) {
  if (l.t !== 'F' || r.t !== 'F') return l === r;
  seen.push(memo(l, r));
  ACC = mix(ACC, 1, l);
  // Non-tail: the cycle result is inspected before returning, standing in
  // for the TyFunc case threading Ok/Mismatch back up.
  const v = s2(l, r, seen);
  return v && l.t === 'F';
}

// Stages 2-6 forward the pair down the cycle, each inspecting tags, so V8
// holds six frames per level: the same count stack_boundary_test.go measures
// on the real unifier (six functions, 1768 bytes per level at 984 KB).
export function s2(l, r, seen) {
  if (l.t !== r.t) return false;
  ACC = mix(ACC, 2, l);
  return s3(l, r, seen);
}

export function s3(l, r, seen) {
  if (l.t === 'B') return l === r;
  if (l.t !== 'F') return l === r;
  ACC = mix(ACC, 3, l);
  return s4(l, r, seen);
}

export function s4(l, r, seen) {
  seen.push(memo(l.d, r.d));
  seen.pop();
  ACC = mix(ACC, 4, l);
  return s5(l, r, seen);
}

export function s5(l, r, seen) {
  if (l.d !== r.d) return false;
  ACC = mix(ACC, 5, l);
  return s6(l, r, seen);
}

export function s6(l, r, seen) {
  ACC = mix(ACC, 6, l);
  return s1(l.c, r.c, seen);
}

// agree descends a matched pair to the leaves; refuse meets a different
// leaf at the bottom. Both traverse the full depth.
export function consumeAgree(l, r) {
  ACC = 0;
  const seen = [];
  const ok = s1(l, r, seen);
  return { ok, levels: seen.length, h: ACC };
}

export function consumeRefuse(l, r) {
  return consumeAgree(l, r);
}

// Builder: arrow(tyBool)(build(d - 1)). One frame per level, one allocation
// on the way back.
export function build(depth, leafNode = INT) {
  if (depth === 0) return leafNode;
  return { t: 'F', d: BOOL, c: build(depth - 1, leafNode) };
}
