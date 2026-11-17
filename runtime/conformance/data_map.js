import * as rt from '../js/index.js';

function dataMapResult(operation, depth = 0) {
  const table = rt.MapNew();
  switch (operation) {
    case 'structural': {
      const key = { tag: 'Key', left: 1, right: 'x' };
      const equal = { right: 'x', left: 1, tag: 'Key' };
      const other = { tag: 'Key', left: 2, right: 'x' };
      const absent = !rt.MapHas(table, key) && rt.MapGet(table, key, -1) === -1;
      rt.MapSet(table, key, 7);
      const found = rt.MapHas(table, equal) && rt.MapGet(table, equal, -1) === 7;
      rt.MapSet(table, equal, 9);
      return absent && found && rt.MapGet(table, key, -1) === 9 && !rt.MapHas(table, other) && rt.DataEqual(key, equal) && !rt.DataEqual(key, other);
    }
    case 'ref-identity':
    case 'cyclic-ref': {
      const cell = rt.RefNew(1);
      const key = { cell };
      if (operation === 'cyclic-ref') rt.RefSet(cell, key);
      rt.MapSet(table, key, 7);
      rt.RefSet(cell, 2);
      const equal = { cell }, other = { cell: rt.RefNew(2) };
      return rt.DataEqual(key, equal) && !rt.DataEqual(key, other) && rt.MapGet(table, equal, -1) === 7 && !rt.MapHas(table, other);
    }
    case 'deep': {
      let left = 0, right = 0;
      for (let i = 0; i < depth; i++) { left = { next: left }; right = { next: right }; }
      rt.MapSet(table, left, 7);
      return rt.MapGet(table, right, -1) === 7 && !rt.MapHas(table, -1);
    }
    case 'zero-in-data': {
      // == on data is exact: -0 differs from 0, wherever it sits. A map key keeps them one.
      const negative = { tag: 'Key', x: -0, rest: [1, -0] }, positive = { tag: 'Key', x: 0, rest: [1, 0] };
      rt.MapSet(table, negative, 7);
      return !rt.DataEqual(negative, positive) && !rt.DataEqual({ x: -0 }, { x: 0 }) && !rt.DataEqual([-0], [0]) &&
        rt.DataEqual(negative, { tag: 'Key', x: -0, rest: [1, -0] }) && rt.DataEqual(positive, { tag: 'Key', x: 0, rest: [1, 0] }) &&
        rt.MapGet(table, positive, -1) === 7 && rt.MapHas(table, { tag: 'Key', x: 0, rest: [1, 0] }) && !rt.MapHas(table, { tag: 'Key', x: 1, rest: [1, 0] });
    }
    case 'nan-in-data': {
      const key = { tag: 'Key', x: NaN, rest: [NaN] };
      rt.MapSet(table, key, 7);
      return rt.DataEqual(key, { tag: 'Key', x: NaN, rest: [NaN] }) && !rt.DataEqual(key, { tag: 'Key', x: 0, rest: [NaN] }) &&
        rt.MapGet(table, { tag: 'Key', x: NaN, rest: [NaN] }, -1) === 7;
    }
    case 'remove': {
      const key = { tag: 'Key', left: 1, right: 'x' }, equal = { right: 'x', left: 1, tag: 'Key' }, other = { tag: 'Key', left: 2, right: 'x' };
      rt.MapSet(table, key, 7);
      rt.MapSet(table, other, 8);
      const missing = rt.MapRemove(table, { tag: 'Key', left: 3, right: 'x' });
      const removed = rt.MapRemove(table, equal);
      const again = rt.MapRemove(table, key);
      return !missing && removed && !again && !rt.MapHas(table, key) && rt.MapGet(table, other, -1) === 8 && rt.MapGet(table, key, -1) === -1;
    }
    case 'values': {
      // Values come back in the order their keys were first inserted: an overwrite keeps its place, a removed key leaves, a re-added key goes last.
      const keys = [0, 1, 2, 3].map((n) => ({ tag: 'Key', n }));
      keys.forEach((key, n) => rt.MapSet(table, key, n));
      rt.MapSet(table, keys[1], 10);
      rt.MapRemove(table, keys[2]);
      rt.MapSet(table, keys[2], 20);
      const values = rt.MapValues(table);
      return values.length === 4 && values.join() === '0,10,3,20' && rt.MapValues(rt.MapNew()).length === 0;
    }
    case 'keys-entries': {
      // The same order rule as values. The three lists are snapshots, so the set after them changes none.
      const keys = [0, 1, 2, 3].map((n) => ({ tag: 'Key', n }));
      keys.forEach((key, n) => rt.MapSet(table, key, n));
      rt.MapSet(table, keys[1], 10);
      rt.MapRemove(table, keys[2]);
      rt.MapSet(table, keys[2], 20);
      const listedKeys = rt.MapKeys(table), listedEntries = rt.MapEntries(table), listedValues = rt.MapValues(table);
      rt.MapSet(table, { tag: 'Key', n: 4 }, 30);
      return { keys: listedKeys, entries: listedEntries, values: listedValues, empty: [rt.MapKeys(rt.MapNew()), rt.MapEntries(rt.MapNew())] };
    }
    default: throw new Error(`unknown dataMap operation ${operation}`);
  }
}

export { dataMapResult };
