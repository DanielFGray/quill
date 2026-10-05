// Mechanical defunctionalisation of c-baseline.mjs. Each baseline call
// becomes a driver-state transition. The non-tail s1 -> s2 call stores the
// live `l` value needed by s1's work after the call. Tail calls need no frame.
// The builder's recursive result is the only value used after its call, so
// its continuation frame needs only a tag. No stages are merged and the
// builder keeps its recursive construction order.
import { BOOL, INT, mix } from './chain.mjs';

function memo(l, r) {
  return { l, r };
}

let ACC = 0;

export function consumeAgree(l, r) {
  ACC = 0;
  const seen = [];
  const frames = [];
  let cl = l;
  let cr = r;
  let pc = 1;
  let value;

  for (;;) {
    switch (pc) {
      case 1:
        if (cl.t !== 'F' || cr.t !== 'F') {
          value = cl === cr;
          pc = 0;
          break;
        }
        seen.push(memo(cl, cr));
        ACC = mix(ACC, 1, cl);
        frames.push({ tag: 1, l: cl });
        pc = 2;
        break;
      case 2:
        if (cl.t !== cr.t) {
          value = false;
          pc = 0;
          break;
        }
        ACC = mix(ACC, 2, cl);
        pc = 3;
        break;
      case 3:
        if (cl.t === 'B' || cl.t !== 'F') {
          value = cl === cr;
          pc = 0;
          break;
        }
        ACC = mix(ACC, 3, cl);
        pc = 4;
        break;
      case 4:
        seen.push(memo(cl.d, cr.d));
        seen.pop();
        ACC = mix(ACC, 4, cl);
        pc = 5;
        break;
      case 5:
        if (cl.d !== cr.d) {
          value = false;
          pc = 0;
          break;
        }
        ACC = mix(ACC, 5, cl);
        pc = 6;
        break;
      case 6:
        ACC = mix(ACC, 6, cl);
        cl = cl.c;
        cr = cr.c;
        pc = 1;
        break;
      case 0:
        if (frames.length === 0) {
          return { ok: value, levels: seen.length, h: ACC };
        }
        {
          const frame = frames.pop();
          switch (frame.tag) {
            case 1:
              value = value && frame.l.t === 'F';
              pc = 0;
              break;
            default:
              throw new Error(`unknown consumer frame ${frame.tag}`);
          }
        }
        break;
      default:
        throw new Error(`unknown consumer state ${pc}`);
    }
  }
}

export function consumeRefuse(l, r) {
  return consumeAgree(l, r);
}

export function build(depth, leafNode = INT) {
  const frames = [];
  let remaining = depth;
  let value;
  for (;;) {
    if (remaining === 0) {
      value = leafNode;
      while (frames.length > 0) {
        const frame = frames.pop();
        switch (frame.tag) {
          case 1:
            value = { t: 'F', d: BOOL, c: value };
            break;
          default:
            throw new Error(`unknown builder frame ${frame.tag}`);
        }
      }
      return value;
    }
    frames.push({ tag: 1 });
    remaining--;
  }
}
