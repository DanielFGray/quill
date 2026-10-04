export const combine = (a, b) => a + b;

export const partial = (b) => combine(10, b);

export const identity = (value) => value;

export const overSaturated = /* @__PURE__ */ identity(partial)(5);
