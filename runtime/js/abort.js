import { Sync } from './effect.js';
import { Ok } from './cause.js';

// A host call that waits on the network is cancelled through an AbortController,
// a class the FFI cannot construct (design.md#http-client). The runtime makes one,
// hands out its signal for the host call to carry, and aborts it when the program
// says so. Aborting is idempotent, and a host call that has already answered is
// not affected by it.

// AbortNew makes a controller that has not aborted.
function AbortNew() {
  return Sync(() => Ok(new AbortController()));
}

// AbortSignalOf is the controller's signal, the value a host call takes to be
// cancellable. The signal of one controller is the same object at every call.
function AbortSignalOf(controller) {
  return controller.signal;
}

// AbortRun aborts the controller: a host call that carries its signal and is still
// waiting rejects, and the host stops the work behind it.
function AbortRun(controller) {
  return Sync(() => {
    controller.abort();
    return Ok(null);
  });
}

export { AbortNew, AbortSignalOf, AbortRun };
