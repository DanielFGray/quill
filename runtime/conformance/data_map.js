'use strict';

const rt = require('../js/index.js');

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
    default: throw new Error(`unknown dataMap operation ${operation}`);
  }
}

module.exports = { dataMapResult };
