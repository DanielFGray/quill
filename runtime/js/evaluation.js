// Evaluation start is how a host tells a load failure from a program defect. Every
// emitted module calls ModuleStarted as the first statement of its body, after its
// imports have been evaluated. An error with no call before it was raised while the
// program was still being fetched, parsed or linked; an error after the first call
// is the program's own.
//
// The record is module-level, like the observer in observe.js, so it belongs to one
// run per module instance. A host that runs several programs in one instance calls
// WatchEvaluation at each run's start, and the playground's fresh Worker per run
// gives every run its own instance.

let started = false;

function ModuleStarted() {
  started = true;
}

// WatchEvaluation clears the record and returns the question "has a module body
// started since this call?".
function WatchEvaluation() {
  started = false;
  return () => started;
}

export { ModuleStarted, WatchEvaluation };
