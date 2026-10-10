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
    default: throw new Error(`unknown dataMap operation ${operation}`);
  }
}

export { dataMapResult };
