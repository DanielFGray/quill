'use strict';

const identities = new WeakMap();
let nextIdentity = 0;

function RefNew(value) {
  const ref = { value };
  identities.set(ref, ++nextIdentity);
  return ref;
}

function refIdentity(ref) { return identities.get(ref); }

function RefGet(ref) {
  return ref.value;
}

function RefSet(ref, value) {
  ref.value = value;
  return null;
}

function RefEq(left, right) {
  return left === right;
}

module.exports = { RefNew, RefGet, RefSet, RefEq, refIdentity };
