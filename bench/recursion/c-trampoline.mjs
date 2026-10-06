// Candidate C: SCC trampoline with closure continuations. Every recursive
// call returns a bounce (a zero-arg closure: one allocation per step, no
// args array, no spread) and one driver loop runs them, so the JS stack
// never grows. Post-processing lives in continuation closures, which is what
// a non-tail SCC costs under a trampoline: a closure per step.
//
// Bounces are functions; the finished value is { done, value }. Stages
// never return done themselves: only the outermost continuation does. The
// ACC visit sequence matches the baseline (stages 1..6 per level).
import { BOOL, INT, mix } from './chain.mjs';

function memo(l, r) {
  return { l, r };
}

let ACC = 0;

function drive(start) {
  let b = start();
  while (typeof b === 'function') b = b();
  return b.value;
}

function done(value) {
  return { done: true, value };
}

export function s1(l, r, seen, k) {
  if (l.t !== 'F' || r.t !== 'F') return () => k(l === r);
  seen.push(memo(l, r));
  ACC = mix(ACC, 1, l);
  return () => s2(l, r, seen, v => () => k(v && l.t === 'F'));
}

export function s2(l, r, seen, k) {
  if (l.t !== r.t) return () => k(false);
  ACC = mix(ACC, 2, l);
  return () => s3(l, r, seen, k);
}

export function s3(l, r, seen, k) {
  if (l.t === 'B') return () => k(l === r);
  if (l.t !== 'F') return () => k(l === r);
  ACC = mix(ACC, 3, l);
  return () => s4(l, r, seen, k);
}

export function s4(l, r, seen, k) {
  seen.push(memo(l.d, r.d));
  seen.pop();
  ACC = mix(ACC, 4, l);
  return () => s5(l, r, seen, k);
}

export function s5(l, r, seen, k) {
  if (l.d !== r.d) return () => k(false);
  ACC = mix(ACC, 5, l);
  return () => s6(l, r, seen, k);
}

export function s6(l, r, seen, k) {
  ACC = mix(ACC, 6, l);
  return () => s1(l.c, r.c, seen, k);
}

export function consumeAgree(l, r) {
  ACC = 0;
  const seen = [];
  const ok = drive(() => s1(l, r, seen, v => done(v)));
  return { ok, levels: seen.length, h: ACC };
}

export function consumeRefuse(l, r) {
  return consumeAgree(l, r);
}

// Builder: each level is a call bounce plus a continuation closure, the
// allocation on the way back now threaded through k instead of the stack.
export function build(depth, leafNode = INT) {
  return drive(() => buildInner(depth, leafNode, v => done(v)));
}

function buildInner(remaining, leafNode, k) {
  if (remaining === 0) return () => k(leafNode);
  return () => buildInner(remaining - 1, leafNode, v => () => k({ t: 'F', d: BOOL, c: v }));
}
