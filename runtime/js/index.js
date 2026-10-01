'use strict';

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
//   CatchTag hands the handler any value whose Tag() method names the tag, where
//   Go also asserts that the value is the case the tag names and makes a value
//   that disagrees a defect. A tag in JavaScript is a string a value reports about
//   itself, so nothing ties it to a shape.
//
// A program is never handed one of the machine classes: a Fiber comes back from
// Fork, and the programs a program builds go through the constructors below.
const cause = require('./cause.js');
const effect = require('./effect.js');
const scope = require('./scope.js');
const fiber = require('./fiber.js');
const ref = require('./ref.js');
const data = require('./data.js');
const valueMap = require('./value_map.js');

module.exports = {
  // Cause and Exit are the two results a computation ends in, and the constructors
  // are the only way to build either, so a cause carries a value for its own
  // channel and nothing for the other two.
  Cause: cause.Cause,
  Exit: cause.Exit,
  FailCause: cause.FailCause,
  DieCause: cause.DieCause,
  InterruptCause: cause.InterruptCause,
  Succeeded: cause.Succeeded,
  Failed: cause.Failed,
  Ok: cause.Ok,
  Err: cause.Err,

  // The effect constructors. An Effect is a plain object carrying a program, with
  // its value and error types erased, exactly as the Go interpreter erases them.
  Succeed: effect.Succeed,
  Fail: effect.Fail,
  Die: effect.Die,
  Map: effect.Map,
  FlatMap: effect.FlatMap,
  Catch: effect.Catch,
  CatchTag: effect.CatchTag,
  Sync: effect.Sync,
  Suspend: effect.Suspend,
  Interrupt: effect.Interrupt,
  OnInterrupt: effect.OnInterrupt,
  Service: effect.Service,

  RefNew: ref.RefNew,
  RefGet: ref.RefGet,
  RefSet: ref.RefSet,
  RefEq: ref.RefEq,
  DataEqual: data.DataEqual,
  MapNew: valueMap.MapNew,
  MapHas: valueMap.MapHas,
  MapGet: valueMap.MapGet,
  MapSet: valueMap.MapSet,

  // The bracket and the row it holds.
  AcquireRelease: scope.AcquireRelease,
  Provide: scope.Provide,

  // The machine.
  Run: fiber.Run,
  Scheduler: fiber.Scheduler,
  Fiber: fiber.Fiber,
};
