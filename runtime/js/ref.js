'use strict';

function RefNew(value) {
  return { value };
}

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

module.exports = { RefNew, RefGet, RefSet, RefEq };
