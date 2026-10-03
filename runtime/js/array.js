// Remove one registered object without changing the order of the remaining
// entries. Fibers and Deferreds deliver registrations in insertion order.
function removeReference(values, target) {
  const index = values.indexOf(target);
  if (index >= 0) values.splice(index, 1);
}

export { removeReference };
