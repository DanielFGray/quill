// Host contract: sum takes 1 dictionary argument before its parameters: Add<a, b, c>. Each dictionary is a record of the protocol's methods.
export const sum = ($dictarg1, a, b) => $dictarg1.add(a, b);

export const sum$float = (a, b) => a + b;

export const sum$int = (a, b) => a + b;

export const atInt = /* @__PURE__ */ sum$int(2, 3);

export const atFloat = /* @__PURE__ */ sum$float(1.5, 2.5);

const $dict0 = { add: (a, b) => ({ x: a.x + b.x, y: a.y + b.y }), };
export { $dict0 as __quill_dictionary_2e2e2f2e2e2f726567726573732f6f70657261746f722d7370656369616c6973652d73756d2e7175696c6c00223c636f72653e223a22416464222f222e2e2f2e2e2f726567726573732f6f70657261746f722d7370656369616c6973652d73756d2e7175696c6c223a225665633222 };

export const atVec2 = /* @__PURE__ */ sum($dict0, { x: 2, y: 3 }, { x: 5, y: 7 });

export function $entry() {}
