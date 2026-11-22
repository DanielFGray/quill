export const down = (n) => n === 0 ? 0 : 1 + up(n - 1);

export const up = (n) => n === 0 ? 0 : 2 + down(n - 1);

export function $entry() {}
