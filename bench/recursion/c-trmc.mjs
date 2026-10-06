// Candidate E: tail recursion modulo cons for the builder, depth-counter
// switch for the consumer. TRMC rewrites `arrow(tyBool)(build(d-1))` into a
// destination-passing loop: allocate the parent first, patch its hole as the
// loop descends. The emitted code stays a plain loop over plain objects;
// the gain over candidate B's bottom-up slowBuild is not speed (same shape,
// same count) but that the transform is mechanical: the emitter applies it
// to any constructor context, while bottom-up rebuilding must be
// hand-justified per function.
//
// The consumer half is the open question for TRMC (modulo-context, Leijen):
// the prototype reuses candidate B's counter switch there, so E measures
// TRMC-builder + counter-consumer as one deployable hybrid.
import { BOOL, INT } from './chain.mjs';
import { consumeAgree, consumeRefuse } from './c-depth.mjs';

export { consumeAgree, consumeRefuse };

// TRMC builder: destination-passing loop with hole patching. Root allocated
// up front, each iteration allocates the next node into the previous hole,
// the leaf fills the last hole. No stack, no second pass.
export function build(depth, leafNode = INT) {
  if (depth === 0) return leafNode;
  const root = { t: 'F', d: BOOL, c: null };
  let hole = root;
  for (let remaining = depth - 1; remaining > 0; remaining--) {
    const next = { t: 'F', d: BOOL, c: null };
    hole.c = next;
    hole = next;
  }
  hole.c = leafNode;
  return root;
}
