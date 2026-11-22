import { OnExit, LazyCell, readDefault } from './scope.js';
import { FailCause, DieCause, InterruptCause } from './cause.js';
import { watching, emit } from './observe.js';

// Effect is a description of a computation, not a running one. Nothing in an
// Effect happens until Run or a scheduler runs it, so an Effect is a value: it
// can be built, held, and passed around without doing anything.
//
// The description is a program, and a program is one of four things: a value, a
// cause, a step of work, or a wait for a host operation. Binding an effect does
// not wrap it in a call. It puts a continuation on the fiber's stack and carries
// on, so a program stays flat and a long chain of flatMaps is a slice of frames
// rather than a stack frame per link.
//
// A and E are erased, exactly as the Go interpreter erases them. The spec asserts
// a value back to the type it was built with in three places, asValue, typedValue
// and typedCause, and that is the whole of its type restoration. Here there is no
// type to assert: a value leaves a program as it went in, and the only boundary
// left that inspects anything is Cause.typed, which tests the channel and not the
// type. A program that violates its error channel therefore cannot be caught here
// the way Go catches it at the exit, and the conformance report says so.

// The four programs below are shared with fiber.js, which builds one of its own
// when a fiber is cancelled. They are not part of the public surface, which is
// index.js.

// Effect values are iterable so emitted generator code can use `yield* effect`.
// The iterator yields the effect once and completes with the value sent back,
// so one `yield*` costs one small object and no generator machinery. Effect 4.0.0 packages/effect/src/Utils.ts SingleShotGen keeps `yield*` cheap the same way.
class SingleShot {
  constructor(self) {
    this.value = self;
    this.done = false;
  }
  next(sent) {
    if (this.done) {
      this.value = sent;
      return this;
    }
    this.done = true;
    return { value: this.value, done: false };
  }
}
const EffectPrototype = {
  [Symbol.iterator]() {
    return new SingleShot(this);
  },
};
const DirectEffectPrototype = {
  __proto__: EffectPrototype,
  get program() {
    return this;
  },
};
const FlatMapPrototype = { __proto__: DirectEffectPrototype, tag: 'flatMap' };
const SucceedPrototype = { __proto__: DirectEffectPrototype, tag: 'value' };

function valueProgram(value) {
  return { tag: 'value', value };
}

function failureProgram(cause) {
  return { tag: 'failure', cause };
}

function stepProgram(run) {
  return { tag: 'step', run };
}

function parkProgram(resume) {
  return { tag: 'park', resume };
}

function effect(program) {
  const value = Object.create(EffectPrototype);
  value.program = program;
  return value;
}

function IsEffect(value) {
  return Object.prototype.isPrototypeOf.call(EffectPrototype, value);
}

const FlatMapNode = function (self, f) {
  this.self = self;
  this.f = f;
};
FlatMapNode.prototype = FlatMapPrototype;

const SucceedNode = function (value) {
  this.value = value;
};
SucceedNode.prototype = SucceedPrototype;

// Succeed is a computation that has already succeeded. It has nothing to do, so
// nothing runs.
function Succeed(value) {
  return new SucceedNode(value);
}

// Fail is a computation that has already failed with a typed error. The error
// lands in the typed channel of a cause, which is the channel a handler looks for
// and the only one it can find.
function Fail(error) {
  return fromProgram(raising(FailCause(error)));
}

// Die is a computation that has already failed with a defect: a bug, carrying any
// value at all. A defect is not a typed failure, so no catch and no catchTag can
// see it. It is how a program says that something is wrong with the program
// rather than with its input.
function Die(defect) {
  return fromProgram(raising(DieCause(defect)));
}

// raising is the program a Fail or Die builds. Observed, it is a step that reports
// the raise and then continues with the failure, so the failure travels exactly as
// it would have.
function raising(cause) {
  const watch = watching();
  if (watch === null) {
    return failureProgram(cause);
  }
  return stepProgram(() => {
    const [error, isFailure] = cause.typed();
    emit(watch, isFailure
      ? { kind: 'raised', value: error }
      : { kind: 'raised', value: cause.defect()[0], defect: true });
    return failureProgram(cause);
  });
}

// Map transforms the value of a successful computation and leaves every kind of
// failure alone. The transformation runs inside the interpreter, so a throw in it
// is a defect of the program rather than a crash of the program.
function Map(self, f) {
  return fromProgram(
    bind(
      self.program,
      (value) => valueProgram(f(value)),
      null,
    ),
  );
}

// FlatMap sequences two computations: the second runs on the value of the first,
// and does not run at all if the first failed. A typed failure, a defect, and an
// interruption all stop it, and each keeps the channel it arrived on.
function FlatMap(self, f) {
  return new FlatMapNode(self.program, f);
}

// Catch handles a typed failure and leaves the other two channels alone. The
// handler may change the error channel: the error type of a computation is the
// type of the errors that can still reach its caller, and catching one only ever
// removes errors. A defect is a bug and an interruption is a cancellation, and
// neither belongs to the program to handle. Every typed failure is the handler's,
// so an observer hears each one caught, under the failure's own tag.
function Catch(self, handle) {
  const watch = watching();
  return fromProgram(
    bind(
      self.program,
      (value) => valueProgram(value),
      (cause) => {
        const [error, isFailure] = cause.typed();
        if (!isFailure) {
          return failureProgram(cause);
        }
        if (watch !== null) {
          emit(watch, { kind: 'caught', tag: tagOf(error) ?? '' });
        }
        return handle(error).program;
      },
    ),
  );
}

// CatchTag handles the tags of a multi-tag error union that tags lists, and leaves
// the other tags alone. The handler takes the error of any listed case and tells
// them apart by tag, which is how the compiler lowers a whole match to one handler.
// A failure whose error carries no tag, or a tag not listed, is raised again
// untouched, cause and all, so a catchTag never loses a failure the program has not
// handled and an observer hears it raised once.
function CatchTag(self, tags, handle) {
  const watch = watching();
  return fromProgram(
    bind(
      self.program,
      (value) => valueProgram(value),
      (cause) => {
        const [error, isFailure] = cause.typed();
        if (!isFailure) {
          return failureProgram(cause);
        }
        const tag = tagOf(error);
        if (tag === null || !tags.includes(tag)) {
          if (watch !== null) {
            emit(watch, { kind: 'passed', tag: tag ?? '', handles: tags });
          }
          return failureProgram(cause);
        }
        if (watch !== null) {
          emit(watch, { kind: 'caught', tag });
        }
        // A tag is a string a value reports about itself, so nothing ties it to a
        // shape: a value that lies about its tag reaches the handler. Forcing
        // agreement would need a table of tags to classes, a second way of knowing
        // a type, so the handler trusts the tag as the compiler does.
        return handle(error).program;
      },
    ),
  );
}

// tagOf is an error's string _tag, or null for a value that carries none. Reading
// a property off null throws, so the test is written out.
function tagOf(error) {
  return error !== null && error !== undefined && typeof error._tag === 'string' ? error._tag : null;
}

// Sync lifts a plain function into an Effect. The function runs when a fiber
// reaches this step, not when Sync is called, because an Effect is a description.
// Its outcome is a Result, so a function that can fail reports a typed failure and
// a function that cannot is a single Ok.
function Sync(thunk) {
  return fromProgram(
    stepProgram(() => {
      return resultProgram(thunk());
    }),
  );
}

// Suspend parks the fiber until something in the machine resumes it. The
// registration is handed the resume that ends the wait, and may return a cleanup
// Effect that runs masked if the fiber is interrupted first, and nothing when
// there is nothing to release. An answer from a wait that has already been
// interrupted is dropped, by the generation the wait carries.
//
// A suspend is not a host operation: it waits on a Deferred, a fiber or a join,
// all of which the machine itself resolves. Counting one would make a run with a
// deadlocked Deferred look alive forever, which is the deadlock this runtime has
// to report. Callback is the same wait with the host on the other end, and only
// that one is outstanding. Effect 4.0.0 packages/effect/src/internal/effect.ts callback and
// callbackOptions.
function Suspend(register, parked = null) {
  return fromProgram(
    stepProgram((fiber) => {
      const waitID = ++fiber.waitID;
      let doneNow = null;
      const resume = (effect) => {
        if (fiber.waitID !== waitID || fiber.done) return;
        if (fiber.resume === null) {
          doneNow = effect.program;
          return;
        }
        fiber.wake(effect.program);
      };
      const cleanup = register(resume);
      if (doneNow !== null) return doneNow;
      // parked is told that the fiber is now waiting on this, which is not the same
      // moment the registration was made: a registration that answered while it was
      // registering never parked at all.
      if (parked !== null) parked();
      const waiting = fromProgram(parkProgram((program) => fiber.wake(program)));
      if (cleanup === null || cleanup === undefined) return waiting.program;
      return OnInterrupt(waiting, () => cleanup).program;
    }),
  );
}

// Callback parks on a host operation: outside the machine, which may be many turns
// away. While one is outstanding the run is not deadlocked, because the host may
// still wake it, so an outstanding operation is what separates a live run from a
// deadlock. It falls on exactly one of its three ends, and whichever that is, the
// count falls once: on completion, on interruption, or on cleanup.
function Callback(operation) {
  return fromProgram(
    stepProgram((fiber) => {
      // One operation, and one call that ends it. The count opens before the
      // registration so an answer arriving mid-registration can close it, and it
      // closes on exactly one of its three ends: the host's answer, an
      // interruption, or the cleanup.
      const pending = { open: false };
      const endOperation = () => {
        if (!pending.open) return;
        pending.open = false;
        fiber.scheduler.hostOperations--;
      };
      // The end, as an Effect, because a cleanup is described and runs later. It is
      // the whole of what an operation with nothing to release returns.
      const ended = fromProgram(stepProgram(() => {
        endOperation();
        return valueProgram(null);
      }));
      return Suspend((resume) => {
        const cleanup = operation((effect) => {
          endOperation();
          resume(effect);
        });
        if (cleanup === null || cleanup === undefined) return ended;
        // A cleanup of its own still ends the operation, whether it returns or
        // fails: the wait is over either way, so nothing is outstanding after it.
        return fromProgram(bind(cleanup.program,
          () => ended.program,
          (cause) => bind(ended.program, () => failureProgram(cause), null)));
      }, () => {
        // The fiber parked, so the host owes the run an answer and the run waits.
        pending.open = true;
        fiber.scheduler.hostOperations++;
      }).program;
    }),
  );
}

// JsError is the prelude error a host throw or rejection becomes, carrying the
// name, the message and the stack the host gave it beside the value itself. design.md#flat-data
// gives every constructed value a _tag, and design.md#js-error names this one.
function JsError(thrown) {
  const error = thrown !== null && (typeof thrown === 'object' || typeof thrown === 'function') ? thrown : null;
  return {
    _tag: 'JsError',
    name: typeof error?.name === 'string' ? error.name : 'Error',
    message: typeof error?.message === 'string' ? error.message : String(thrown),
    stack: typeof error?.stack === 'string' ? error.stack : '',
    original: thrown,
  };
}

// CaptureSync calls a host member and turns a throw into a JsError. Which channel
// it lands on is the caller's to say, because only the declared error type knows:
// a declared E holding JsError makes it a typed failure a program can handle, and
// E of never makes it a defect. design.md#js-error.
function CaptureSync(thunk, typed = true) {
  return fromProgram(stepProgram(() => {
    try { return valueProgram(thunk()); }
    catch (thrown) { return failureProgram(typed ? FailCause(JsError(thrown)) : DieCause(JsError(thrown))); }
  }));
}

// isThenable is the test the boundary makes once per call, as await makes it: an
// Effect type says nothing about whether a host call answered now or later.
function isThenable(value) {
  return value !== null
    && (typeof value === 'object' || typeof value === 'function')
    && typeof value.then === 'function';
}

// Adopt waits for a host answer: a runtime Effect is the answer to run, because a
// service implemented in Quill answers with one; a value that is already in hand is a success and
// costs nothing, and a thenable is a Callback. It registers no cleanup, because a
// promise cannot be cancelled and there is nothing to release; an interruption
// ends the wait and the generation in Callback drops the late answer. design.md#sync-or-async.
function Adopt(value, typed = true) {
  if (IsEffect(value)) return value;
  if (!isThenable(value)) {
    return Succeed(value);
  }
  return fromProgram(stepProgram((fiber) => {
    let open = true;
    const end = () => {
      if (!open) return;
      open = false;
      fiber.hostCancel = null;
      fiber.scheduler.hostOperations--;
    };
    fiber.hostCancel = end;
    fiber.scheduler.hostOperations++;
    Promise.resolve(value).then(
      (settled) => {
        if (!open) return;
        end();
        fiber.wake(valueProgram(settled));
      },
      (thrown) => {
        if (!open) return;
        end();
        fiber.wake(typed ? Fail(JsError(thrown)).program : Die(JsError(thrown)).program);
      },
    );
    return parkProgram((next) => fiber.wake(next));
  }));
}

// Perform is one host call at the boundary: capture what the call throws, then
// wait for what it answers. CaptureSync and Adopt are the two halves, and
// Perform is the pair a call site always wants, so it is one operation here
// rather than a composition every emitted call would have to write.
//
// The typed flag chooses the channel for BOTH halves, because the two halves
// report one failure: a throw and a rejection are the same host failure seen
// from two sides, and design.md#js-error says the member's declared E decides where it
// lands. A thunk that returns a value already in hand costs one step and no
// wait, which is what makes a synchronous call no more than a plain one.
function Perform(thunk, typed = true) {
  return FlatMap(CaptureSync(thunk, typed), (answer) => Adopt(answer, typed));
}

// gen starts a generator in the fiber loop. Its one continuation frame stays
// active across yields and is removed before the returned Effect runs.
function gen(factory) {
  return fromProgram(generatorProgram(factory));
}

function generatorProgram(factory) {
  return stepProgram((fiber) => {
    const iterator = factory();
    fiber.kont.push({ generator: iterator, after: null, onCause: null });
    return generatorNextProgram(fiber, iterator, undefined);
  });
}

function generatorNextProgram(fiber, iterator, value) {
  const next = iterator.next(value);
  if (next.value === undefined || next.value === null || next.value.program === undefined) {
    const action = next.done ? 'returned' : 'yielded';
    throw new TypeError(`generator ${action} ${next.value === null ? 'null' : typeof next.value} instead of an Effect`);
  }
  if (next.done) {
    fiber.kont.pop();
  }
  return next.value.program;
}

// Interrupt ends the current fiber with an interruption cause naming the fiber
// itself. It is how a program cancels itself. It is cancellation and not failure:
// the exit is an interruption, and a scope the program holds still releases,
// because an interruption travels down the same path a failure does.
function Interrupt() {
  return fromProgram(
    stepProgram((fiber) => {
      return failureProgram(InterruptCause(fiber.fiberID));
    }),
  );
}

// OnInterrupt runs a finalizer when the fiber is interrupted, and does nothing
// when it is not. It is the cleanup for a cancellation that will not run the rest
// of the program. The finalizer is a thunk for the reason a bracket's release is:
// calling it builds a description, and the description of a step that never runs is
// work nobody asked for.
//
// The finalizer runs masked before the interruption becomes the exit. A cleanup
// failure joins the interruption's reasons: cancellation and a cleanup bug must
// not hide each other. Effect 4.0.0 packages/effect/src/internal/effect.ts OnExitImpl/combineFinalizerCause.
function OnInterrupt(self, finalizer) {
  return OnExit(self, (exit) => {
    const [cause, failed] = exit.cause();
    return failed && cause.isInterrupted() ? finalizer() : Succeed(null);
  });
}

// Service reads one entry from the row. A provided value wins, and a lazy one is
// built at this read (scope.js Lazy); then the host, then a default from the run's
// table. Effect 4.0.0 packages/effect/src/Context.ts get falls back to
// a Reference's default; Layer.ts MemoMap builds that default once. A row with
// no entry and no default is a bug in the host rather than a failure a program
// should handle, so the read dies.
//
// The Go runtime finds the entry by its Go type: it asserts every value on the row
// against the type the program asked for, and the type parameter is the only thing
// that connects a read to a supply. JavaScript has no types, so the read is keyed
// by a name the program supplies and the host keys its row by the same name. This
// is the one difference the two runtimes share no mechanism for, so the conformance
// corpus carries both halves of it on every case that touches a service: the Go
// type and the key.
function Service(key) {
  const watch = watching();
  return fromProgram(
    stepProgram((fiber) => {
      if (watch !== null) {
        emit(watch, { kind: 'lookup', label: key });
      }
      for (let i = fiber.provided.length - 1; i >= 0; i--) {
        const entry = fiber.provided[i];
        if (entry.key === key) {
          return entry.value instanceof LazyCell ? entry.value.read() : valueProgram(entry.value);
        }
      }
      if (fiber.host.has(key)) {
        return valueProgram(fiber.host.get(key));
      }
      const fallback = readDefault(fiber, key);
      if (fallback !== null) {
        return fallback;
      }
      return failureProgram(DieCause(`the row has no service named ${key}`));
    }),
  );
}

// Provide is a bracket over the service stack, so it lives in scope.js with the
// bracket it is built from. Keeping it there is what leaves the imports in this
// runtime a straight line, which a cycle between two modules that both reach for
// each other would not.

// pushService and popService move one entry of the row, and are the two steps a
// provide is made of. They take the key because that is how a JavaScript row is
// read; see Service.
function pushService(key, value) {
  return stepProgram((fiber) => {
    fiber.provided.push({ key, value });
    return valueProgram(value);
  });
}

function popService() {
  return stepProgram((fiber) => {
    // The row is a stack and every push is bracketed, so the value on top is the
    // one the bracket around this release pushed.
    fiber.provided.pop();
    return valueProgram(null);
  });
}

// bind returns a program that runs self and hands what comes out to onValue, or
// what went wrong to onCause. The continuations go on the fiber's stack instead of
// into a nested call, so a chain of flatMaps is a chain of frames on an array and
// costs no stack at all. A null onCause raises the cause again, which is what every
// continuation but a scope's wants.
function bind(self, onValue, onCause) {
  return stepProgram((fiber) => {
    fiber.kont.push({ after: onValue, onCause });
    return self;
  });
}

// fromProgram gives a program its Effect. Every constructor ends here: the typed
// API is a shell over a program, and the interpreter only ever sees programs.
function fromProgram(program) {
  return effect(program);
}

// resultProgram turns an outcome into the program the interpreter continues with.
// A typed failure becomes a failure program, so it keeps the channel it was given,
// and a defect stays a defect on the way out. Go hands each case of the result to
// its own function; a tag check is the same dispatch without the callbacks.
function resultProgram(result) {
  return result.tag === 'ok'
    ? valueProgram(result.value)
    : failureProgram(FailCause(result.error));
}

// exitProgram restores an Exit to the program the interpreter runs. Fiber join
// and Deferred done share this conversion so a failure cause keeps every reason.
function exitProgram(exit) {
  const [cause, failed] = exit.cause();
  return failed ? failureProgram(cause) : valueProgram(exit.value()[0]);
}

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
  fromProgram,
  gen,
  generatorNextProgram,
  stepProgram,
  valueProgram,
  failureProgram,
  exitProgram,
  pushService,
  popService,
  bind,
};
