// Candidate: plain code, retried on overflow (design.md#stack-safe-recursion's second candidate).
//
// Fast path: the baseline's plain recursion, unchanged — the group is
// emitted exactly as today, and a call that fits the stack pays only one
// extra entry frame. On overflow: the group's entry catches the engine's
// stack overflow and re-runs the same call on the state machine from
// c-cps.mjs. Correct because a pure group has no side effect to repeat:
// the machine restarts the whole call from its own entry, so no state
// from the failed attempt survives (the accumulator is reset inside the
// machine's entry, `seen` is local to each attempt).
//
// Same family as js_of_ocaml's double translation (a direct and a CPS
// version of each function, chosen at run time); the retry takes the
// place of the CPS choice, at depth instead of always.
//
// The overflow error class differs by engine: RangeError in V8 and
// JavaScriptCore, InternalError ("too much recursion") in SpiderMonkey.
// isOverflow accepts both classes; a genuine RangeError from inside the
// group is misread as an overflow and re-run on the machine, which
// throws the same error again, so the retry never hides a real failure.
import { INT } from './chain.mjs';
import * as plain from './c-baseline.mjs';
import * as machine from './c-cps.mjs';

// Counted per caught overflow (never on the fast path) so the reliability
// battery can prove the catch fired on every repetition.
export let overflowRetries = 0;

export function isOverflow(e) {
  return (
    e instanceof RangeError ||
    (typeof InternalError !== 'undefined' && e instanceof InternalError)
  );
}

function retryOnOverflow(plainCall, machineCall) {
  try {
    return plainCall();
  } catch (e) {
    if (!isOverflow(e)) throw e;
    overflowRetries++;
    return machineCall();
  }
}

export function consumeAgree(l, r) {
  return retryOnOverflow(
    () => plain.consumeAgree(l, r),
    () => machine.consumeAgree(l, r),
  );
}

export function consumeRefuse(l, r) {
  return consumeAgree(l, r);
}

export function build(depth, leafNode = INT) {
  return retryOnOverflow(
    () => plain.build(depth, leafNode),
    () => machine.build(depth, leafNode),
  );
}
