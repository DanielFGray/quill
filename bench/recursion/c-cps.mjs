// Candidate D: defunctionalised continuations. The continuation is data,
// not closures: one explicit frame stack drained by one driver loop. No
// allocation per step beyond the frame objects themselves (which the slow
// path needs anyway), and no closures at all.
//
// The six stages collapse in line: stages 2-4 are straight-line tag checks
// on the same pair, stage 5 is the domain check, stage 6 is the descent,
// and stage 1's post-work becomes one frame per level. The ACC visit
// sequence matches the baseline (stages 1..6 per level). A real emitter
// defunctionalises per SCC; the prototype shows the resulting shape.
import { BOOL, INT, mix } from './chain.mjs';

function memo(l, r) {
  return { l, r };
}

let ACC = 0;

function unwindFalse(kont, seen) {
  kont.length = 0;
  return { ok: false, levels: seen.length, h: ACC };
}

export function consumeAgree(l, r) {
  ACC = 0;
  const seen = [];
  // One frame per level for stage 1's post-work (re-check l.t === 'F').
  const kont = [];
  let cl = l;
  let cr = r;
  for (;;) {
    // Stage 1 enter: leaves finish the descent with no visit, as in s1.
    if (cl.t !== 'F' || cr.t !== 'F') {
      if (cl !== cr) return unwindFalse(kont, seen);
      // Unwind: apply every pending post-work frame.
      for (let i = kont.length - 1; i >= 0; i--) {
        if (kont[i].l.t !== 'F') return unwindFalse(kont, seen);
      }
      kont.length = 0;
      return { ok: true, levels: seen.length, h: ACC };
    }
    // Stages 1-5 visits, in baseline order; the domain check sits where
    // stage 5 sits, exactly as in slowConsume.
    for (let s = 1; s <= 5; s++) ACC = mix(ACC, s, cl);
    seen.push(memo(cl, cr));
    if (cl.d !== cr.d) return unwindFalse(kont, seen);
    ACC = mix(ACC, 6, cl);
    kont.push({ l: cl });
    cl = cl.c;
    cr = cr.c;
  }
}

export function consumeRefuse(l, r) {
  return consumeAgree(l, r);
}

// Builder: bottom-up loop. The same nested shape as the recursive form,
// verified by builderOk in measure.mjs.
export function build(depth, leafNode = INT) {
  let ty = leafNode;
  for (let i = 0; i < depth; i++) ty = { t: 'F', d: BOOL, c: ty };
  return ty;
}
