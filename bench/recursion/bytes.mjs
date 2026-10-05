// Emitted-style byte sizes: one recursive group written the way each
// candidate's emitter change would emit it, so the corpus delta is measured
// rather than guessed. Style follows internal/emit output: top-level
// `export const f = (args) => ...`, two-space indent, no comments.
//
// The group is two mutually recursive functions (the shape every candidate
// must handle); the six-function unifier cycle scales the per-function delta
// by three. Shared drivers/machines are counted once per module.
const samples = {
  // Status quo: plain recursion.
  baseline: `export const even = (n) => n === 0 ? true : odd(n - 1);
export const odd = (n) => n === 0 ? false : even(n - 1);
`,
  machineBaseline: `export const even = (n) => n === 0 ? true : odd(n - 1) && n >= 0;
export const odd = (n) => n === 0 ? false : even(n - 1) && n >= 0;
`,
  // Depth counter: one check per function plus one shared machine per SCC.
  // The machine below is the real consumer shape compressed to the sample.
  depth: `let $depth = 0;
export const even = (n) => {
  if (++$depth > 400) {
    $depth--;
    return evenSlow(n);
  }
  try {
    return n === 0 ? true : odd(n - 1);
  } finally {
    $depth--;
  }
};
export const odd = (n) => {
  if (++$depth > 400) {
    $depth--;
    return oddSlow(n);
  }
  try {
    return n === 0 ? false : even(n - 1);
  } finally {
    $depth--;
  }
};
const evenSlow = (n) => {
  while (n > 0) n--;
  return true;
};
const oddSlow = (n) => {
  while (n > 0) n--;
  return false;
};
`,
  // Trampoline: every call returns a bounce, one driver per module.
  trampoline: `const drive = (b) => {
  while (typeof b === "function") b = b();
  return b.value;
};
export const even = (n) => drive(() => evenInner(n, (v) => ({ done: true, value: v })));
const evenInner = (n, k) => n === 0 ? () => k(true) : () => oddInner(n - 1, k);
const oddInner = (n, k) => n === 0 ? () => k(false) : () => evenInner(n - 1, k);
`,
  // Defunctionalised: one explicit stack and driver per SCC.
  cps: `export const even = (n) => {
  const kont = [];
  let current = n;
  let isEven = true;
  for (;;) {
    if (current === 0) {
      let value = isEven;
      while (kont.length > 0) value = kont.pop()(value);
      return value;
    }
    kont.push((v) => v);
    isEven = !isEven;
    current--;
  }
};
`,
  // Mechanical driver form: separate even/odd states, a tagged continuation
  // for the non-tail result check, a value register, and switch dispatch.
  machine: `export const even = (n) => $drive(1, n);
export const odd = (n) => $drive(2, n);
const $drive = (pc, n) => {
  const $stack = [];
  let $value;
  for (;;) switch (pc) {
    case 1:
      if (n === 0) { $value = true; pc = 0; break; }
      $stack.push({ tag: 1, n });
      n--;
      pc = 2;
      break;
    case 2:
      if (n === 0) { $value = false; pc = 0; break; }
      $stack.push({ tag: 2, n });
      n--;
      pc = 1;
      break;
    case 0:
      if ($stack.length === 0) return $value;
      {
        const $frame = $stack.pop();
        switch ($frame.tag) {
          case 1: $value = $value && $frame.n >= 0; pc = 0; break;
          case 2: $value = $value && $frame.n >= 0; pc = 0; break;
        }
      }
      break;
  }
};
`,
  machineBuilder: `export const build = (n, leaf) => {
  const $stack = [];
  let $value;
  for (;;) {
    if (n === 0) {
      $value = leaf;
      while ($stack.length > 0) {
        const $frame = $stack.pop();
        switch ($frame.tag) {
          case 1: $value = { t: "F", d: BOOL, c: $value }; break;
        }
      }
      return $value;
    }
    $stack.push({ tag: 1 });
    n--;
  }
};
`,
  // TRMC builder: destination-passing loop for the construction half.
  trmcBuilder: `export const build = (depth, leaf) => {
  if (depth === 0) return leaf;
  const root = { t: "F", d: BOOL, c: null };
  let hole = root;
  for (let remaining = depth - 1; remaining > 0; remaining--) {
    const next = { t: "F", d: BOOL, c: null };
    hole.c = next;
    hole = next;
  }
  hole.c = leaf;
  return root;
};
`,
  // Retry on overflow: plain recursion per function, wrapped at the group
  // entry with a try/catch that re-runs the call on the shared machine.
  // Same family as js_of_ocaml's double translation; the machine replaces
  // the CPS choice at depth instead of always.
  retry: `const $isOverflow = (e) => e instanceof RangeError || (typeof InternalError !== "undefined" && e instanceof InternalError);
const $retry = (plain, machine) => { try { return plain(); } catch (e) { if ($isOverflow(e)) return machine(); throw e; } };
export const even = (n) => $retry(() => n === 0 ? true : odd(n - 1), () => $machine(n, true));
export const odd = (n) => $retry(() => n === 0 ? false : even(n - 1), () => $machine(n, false));
const $machine = (n, v) => { const k = []; let c = n; for (;;) { if (c === 0) { while (k.length > 0) v = k.pop()(v); return v; } k.push((x) => x); v = !v; c--; } };
`,
  trmcBuilderPlain: `export const build = (depth, leaf) => depth === 0 ? leaf : { t: "F", d: BOOL, c: build(depth - 1, leaf) };
`,
};

const sizes = Object.fromEntries(
  Object.entries(samples).map(([name, text]) => [name, text.length]),
);
const budget = Math.floor(sizes.machineBaseline * 1.465);
console.log(JSON.stringify({ sizes, machineBaselinePlusHalfBudget: budget, machineWithinPlusHalf: sizes.machine <= budget }, null, 2));
