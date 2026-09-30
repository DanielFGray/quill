'use strict';

const {
  FlatMap,
  fromProgram,
  valueProgram,
  failureProgram,
  pushService,
  popService,
  bind,
} = require('./effect.js');

// AcquireRelease is the bracket: acquire a resource, use it, and release it on
// every way out. Release runs on success, on a typed failure, on a defect, and on
// an interruption.
//
// The release sits on the failure path of the use, and is tied to no one kind of
// failure. A typed failure, a defect, and an interruption all arrive at the same
// place, because an interruption is a cause in the flow like the other two and
// needs no case of its own. There is therefore no way for a cancellation to fall
// through the release, and none to add later by accident. A resource leaked on the
// interruption path is a bug in every program that brackets, and this is the shape
// that does not have that bug.
function AcquireRelease(acquire, use, release) {
  return FlatMap(acquire, (a) => {
    // The use and the release are both called here, where the resource is in hand,
    // and both are called to build a description rather than to do anything: an
    // Effect does not run until a fiber reaches it. The release is called on the
    // release path alone, so a release that is never needed is never even built.
    return fromProgram(bracket(use(a).program, () => release(a).program));
  });
}

// Provide supplies value as the service of key for self. The value is visible to
// self and to everything self runs, and to nothing outside it: the row is a stack,
// and provide pushes and pops. It is a bracket over that stack, so a self that
// fails, dies, or is interrupted leaves the row as it found it. It lives beside
// AcquireRelease because that is the shape it is made of, which is also what keeps
// this runtime's requires a straight line instead of a cycle between two modules
// that both reach for each other.
function Provide(self, key, value) {
  return AcquireRelease(
    fromProgram(pushService(key, value)),
    () => self,
    () => fromProgram(popService()),
  );
}

// bracket runs body and then the release, whatever body does. The outcome of the
// use carries on once the release has run: its value stays a value, and its cause
// is raised again. The release is a thunk because calling it is building a
// description, and a description for a step that never runs is work nobody asked
// for.
function bracket(body, release) {
  return bind(
    body,
    (value) => releaseThen(release(), valueProgram(value)),
    (cause) => releaseThen(release(), failureProgram(cause)),
  );
}

// releaseThen runs the release and then carries on with the outcome the use had.
// The release has no failure path of its own, so a release that fails is the
// outcome instead: a failure in cleanup is not something to hide behind the outcome
// the cleanup was for. The frame for the use has already been popped by the time the
// release runs, so no second cause can reach it and the release cannot run twice.
function releaseThen(release, outcome) {
  return bind(
    release,
    () => outcome,
    null,
  );
}

module.exports = { AcquireRelease, Provide };
