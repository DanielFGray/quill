import { refIdentity } from './ref.js';

// DataEqual compares immutable records structurally, retaining tagged constructor
// identity and reference leaves (Ref cells and opaque host objects). It never calls
// Tag or getters; Map keys and Cause deduplication share this equality.
function DataEqual(left, right) {
  const kind = typeof left;
  if (left === null || kind === 'boolean' || kind === 'number' || kind === 'string') {
    return left === right || (typeof left === 'number' && Number.isNaN(left) && Number.isNaN(right));
  }
  return equalTokens(dataTokens(left), dataTokens(right));
}

function dataTokens(value) {
  const tokens = [];
  const work = [{ value }];
  const active = new Set();
  while (work.length !== 0) {
    const item = work.pop();
    if (item.leave) { active.delete(item.leave); continue; }
    if (item.token) { tokens.push(item.token); continue; }
    const current = item.value;
    const token = scalarData(current);
    if (token !== null) tokens.push(token);
    else compositeData(current, { work, tokens, active });
  }
  return tokens;
}

const opaqueIDs = new WeakMap();
let nextOpaqueID = 0;
function opaqueIdentity(value) {
  if (!opaqueIDs.has(value)) opaqueIDs.set(value, ++nextOpaqueID);
  return opaqueIDs.get(value);
}

function taggedPrototype(value) {
  const prototype = Object.getPrototypeOf(value);
  if (prototype === null || prototype === Object.prototype) return null;
  for (let current = prototype; current !== null; current = Object.getPrototypeOf(current)) {
    const descriptor = Object.getOwnPropertyDescriptor(current, 'Tag');
    if (descriptor && typeof descriptor.value === 'function') return prototype;
  }
  return null;
}

function scalarData(value) {
  if (value === undefined || value === null) return ['u', null];
  const identity = refIdentity(value);
  if (identity !== undefined) return ['r', value, identity];
  switch (typeof value) {
    case 'boolean': return ['b', value];
    case 'string': return ['s', value];
    case 'number': return ['n', value === 0 ? 0 : value];
    case 'object': {
      const prototype = Object.getPrototypeOf(value);
      const sequence = Array.isArray(value) || (ArrayBuffer.isView(value) && value.BYTES_PER_ELEMENT === 1);
      if (!sequence && prototype !== null && prototype !== Object.prototype && taggedPrototype(value) === null) {
        return ['p', value, opaqueIdentity(value)];
      }
      return null;
    }
    default: return null;
  }
}

function compositeData(value, { work, tokens, active }) {
  const sequence = Array.isArray(value) || (ArrayBuffer.isView(value) && value.BYTES_PER_ELEMENT === 1);
  if (typeof value !== 'object') {
    throw new TypeError('map key must be data or a Ref');
  }
  if (active.has(value)) throw new TypeError('data cycle must pass through a Ref');
  active.add(value);
  work.push({ leave: value });
  if (sequence) {
    tokens.push(['a', value.length]);
    for (let i = value.length - 1; i >= 0; i--) work.push({ value: value[i] });
    return;
  }
  const prototype = taggedPrototype(value);
  if (prototype !== null) tokens.push(['t', prototype, opaqueIdentity(prototype)]);
  const descriptors = Object.getOwnPropertyDescriptors(value);
  const keys = Object.keys(descriptors).filter(key => dataField(key, descriptors[key])).sort();
  tokens.push(['o', keys.length]);
  for (let i = keys.length - 1; i >= 0; i--) {
    const key = keys[i];
    work.push({ value: descriptors[key].value }, { token: ['f', key] });
  }
}

function dataField(key, descriptor) {
  if (!descriptor.enumerable) return false;
  if (descriptor.get || descriptor.set) throw new TypeError('map key fields must be data properties');
  // Tag is the emitter's constructor method, not a data field.
  return !(key === 'Tag' && typeof descriptor.value === 'function');
}

function equalTokens(left, right) {
  if (left.length !== right.length) return false;
  for (let i = 0; i < left.length; i++) {
    if (left[i][0] !== right[i][0]) return false;
    const a = left[i][1], b = right[i][1];
    if (a !== b && !(typeof a === 'number' && Number.isNaN(a) && Number.isNaN(b))) return false;
  }
  return true;
}

function hashTokens(tokens) {
  let hash = 2166136261;
  for (const token of tokens) {
    const text = token[0] + ':' + (['r', 'p', 't'].includes(token[0]) ? token[2] : token[1]);
    for (let i = 0; i < text.length; i++) hash = Math.imul(hash ^ text.charCodeAt(i), 16777619);
  }
  return hash >>> 0;
}

export { DataEqual, dataTokens, equalTokens, hashTokens };
