// Shared workload shapes for the recursion prototypes.
//
// A chain is nested { t:'F', d, c } nodes over a leaf, the same shape as
// plainChain/deepType in program/compiler_types_test.go: one level per
// node, an allocation on the way back for the builder, a lockstep descent
// for the consumer.
export const BOOL = { t: 'B' };
export const INT = { t: 'I' };
export const STR = { t: 'S' };

export function makeChain(depth, leaf = INT) {
  let ty = leaf;
  for (let i = 0; i < depth; i++) ty = { t: 'F', d: BOOL, c: ty };
  return ty;
}

// checkConsumerResult validates an agree/refuse outcome: agree descends the
// whole pair and reports depth, refuse reports where the leaves differed.
export function agreeOk(result, depth) {
  return result.ok === true && result.levels === depth;
}

export function refuseOk(result, depth) {
  return result.ok === false && result.levels === depth;
}

// mix threads one live accumulator through every stage visit: it keeps
// values alive across calls (so frames stay representative of the real
// unifier's live state) and its final value must agree across candidates
// (an independent equivalence check on top of ok/levels).
export function mix(h, stage, node) {
  const code = node.t === 'F' ? 1 : node.t === 'B' ? 2 : node.t === 'I' ? 3 : node.t === 'S' ? 4 : 0;
  return (((h * 31 + stage) * 31 + code) | 0) ^ (node.c === undefined ? 0 : 7);
}

// checkBuilderResult validates a built chain: depth Func nodes over INT.
export function builderOk(ty, depth) {
  let levels = 0;
  while (ty.t === 'F') {
    if (ty.d !== BOOL) return false;
    levels++;
    ty = ty.c;
  }
  return levels === depth && ty === INT;
}
