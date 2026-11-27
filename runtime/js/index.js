// The public surface of the JavaScript runtime, a port of the Go package at
// internal/runtime. The Go names of exported functions are kept unchanged, so the
// two can be read side by side and a change to one is a change to the other: the
// Go package hides a name by making it lowercase and this one hides it by leaving
// it out of this file.
//
// Two things a caller will notice, both forced by the language and neither of them
// a change of behaviour:
//
//   Service is keyed by a name where the Go runtime finds a service by its Go
//   type, because a name is all JavaScript has to key by. The conformance corpus
//   carries both halves of that, the type and the key, on every case that touches
//   a service.
//
//   CatchTag hands the handler any value whose string `_tag` property is a listed tag, where
//   Go also asserts that the value is the case the tag names and makes a value
//   that disagrees a defect. A tag in JavaScript is a string a value reports about
//   itself, so nothing ties it to a shape.
//
// A program is never handed one of the machine classes: a Fiber comes back from
// Fork, and the programs a program builds go through the constructors below.

// Cause holds failure, defect and interruption reasons; Exit holds a value or a
// Cause. Constructors keep each reason's payload on its own channel, so a typed
// error cannot become a bug or cancellation. Effect 4.0.0 packages/effect/src/Cause.ts reasons.
export {
  Cause,
  Exit,
  FailCause,
  DieCause,
  DefectText,
  InterruptCause,
  CombineCause,
  Succeeded,
  Failed,
  ExitHasInterrupts,
  Ok,
  Err,
} from './cause.js';

// The effect constructors. An Effect is an object whose prototype chain holds
// the shared Effect prototype, and its program is read through that prototype.
// Its value and error types are erased at runtime.
export {
  IsEffect,
  Succeed,
  Fail,
  Die,
  Map,
  FlatMap,
  Catch,
  CatchTag,
  Sync,
  Suspend,
  Callback,
  JsError,
  CaptureSync,
  Adopt,
  Perform,
  Interrupt,
  OnInterrupt,
  Service,
} from './effect.js';

// The observer a host installs, before the program is built, to hear raised,
// caught, passed and lookup events. See observe.js.
export { Observe } from './observe.js';

export { Now, Sleep, YieldNow, Settle } from './clock.js';
export { ZoneKnown, ZoneOffset, LocalZone } from './zone.js';
export { Utf8Decoder, Utf8Decode, Utf8Encode } from './text.js';
export { AbortNew, AbortSignalOf, AbortRun } from './abort.js';

export { RefNew, RefGet, RefSet, RefEq } from './ref.js';
export { DataEqual, Unreachable } from './data.js';
export { MapNew, MapHas, MapGet, MapSet, MapRemove, MapValues, MapKeys, MapEntries } from './value_map.js';

// The bracket and the row it holds.
export { AcquireUseRelease, AcquireRelease, AddFinalizer, Scoped, Provide, OnExit, Scope, NewScope, ScopeKey, MakeScope, ScopeAddFinalizer, ScopeClose, CurrentScope, InScope, Captured, WithCaptured, Lazy } from './scope.js';
// How a provide builds its layers: once per layer value, fresh, or cached by hand.
export { LayerMemo, Built, Fresh, LayerOf, MapLayer } from './layer.js';
export { Cached } from './cached.js';
export { Restore, Unmask, Uninterruptible, Interruptible, UninterruptibleMask } from './mask.js';
export { ForkChild, ForkIn, ForkScoped, ForkDetach, InterruptAll, InterruptFibers, MakeRunner, RunWith, RunExitWith, ForkWith, RunnerClosed, RunFailure } from './fork.js';
export { Deferred, NewDeferred, MakeDeferred, DeferredAwait, DeferredSucceed, DeferredDone } from './deferred.js';
export {
  Sequential,
  Bounded,
  Unbounded,
  Inherit,
  WithConcurrency,
  ForEach,
  ForEachResults,
  All,
  AllResults,
  ZipWith,
  Race,
  RaceAll,
  RaceFirst,
  OrDie,
} from './concurrency.js';

// The machine.
export { Run, Scheduler, Fiber } from './fiber.js';
