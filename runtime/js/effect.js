import { OnExit, readDefault } from './scope.js';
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

// Succeed is a computation that has already succeeded. It has nothing to do, so
// nothing runs.
function Succeed(value) {
  return fromProgram(valueProgram(value));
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
  return fromProgram(
    bind(
      self.program,
      (value) => f(value).program,
      null,
    ),
  );
}

// Catch handles a typed failure and leaves the other two channels alone. The
// handler may change the error channel: the error type of a computation is the
// type of the errors that can still reach its caller, and catching one only ever
// removes errors. A defect is a bug and an interruption is a cancellation, and
// neither belongs to the program to handle.
function Catch(self, handle) {
  return fromProgram(
    bind(
      self.program,
      (value) => valueProgram(value),
      (cause) => {
        const [error, isFailure] = cause.typed();
        return isFailure ? handle(error).program : failureProgram(cause);
      },
    ),
  );
}

// CatchTag handles one tag of a multi-tag error union and leaves the other tags
// alone. The tag names the case and the handler takes the error of that case,
// which is how the compiler narrows the union at the call site. A failure whose
// error carries no tag, or a different tag, is raised again untouched, so a
// catchTag never loses a failure the program has not handled.
function CatchTag(self, tag, handle) {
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
        // A value that carries no Tag method is not a tagged error, and Go reads
        // that as a failed type assertion. Nothing in JavaScript fails: reading a
        // method off null throws, so the same test is written out.
        const hasTag = error !== null && error !== undefined && typeof error.Tag === 'function';
        if (!hasTag || error.Tag() !== tag) {
          if (watch !== null) {
            emit(watch, { kind: 'passed', tag: hasTag ? error.Tag() : '', handles: tag });
          }
          return failureProgram(cause);
        }
        if (watch !== null) {
          emit(watch, { kind: 'caught', tag, handles: tag });
        }
        // Go then asserts the value is the case the tag names, and a value that
        // disagrees becomes a defect, because the compiler knows the tag and the
        // type cannot part ways. A tag is a string a value reports about itself
        // here, so nothing ties it to a shape: a value that lies about its tag
        // reaches the handler. Forcing agreement would need a table of tags to
        // classes that the Go spec gets from its type system, and that table would
        // be a second way of knowing a type, so the difference is left standing.
        return handle(error).program;
      },
    ),
  );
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

// Callback parks on a host operation. Resume receives an Effect; registration
// may return cleanup that runs masked if the parked fiber is interrupted. Effect
// 4.0.0 internal/effect.ts callback and callbackOptions.
function Callback(operation) {
  return fromProgram(
    stepProgram((fiber) => {
      // Inline completion continues directly. The generation rejects callbacks
      // left over from a wait that has already been interrupted.
      let doneNow = null;
      const waitID = ++fiber.waitID;
      let completed = false;
      const cleanup = operation((effect) => {
        if (completed || fiber.waitID !== waitID || fiber.done) return;
        completed = true;
        if (fiber.resume === null) {
          doneNow = effect.program;
          return;
        }
        fiber.wake(effect.program);
      });
      if (doneNow !== null) {
        return doneNow;
      }
      const parked = fromProgram(parkProgram((next) => {
        fiber.wake(next);
      }));
      if (!cleanup?.program) return parked.program;
      return OnInterrupt(parked, () => cleanup).program;
    }),
  );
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
// not hide each other. Effect 4 internal/effect.ts OnExitImpl/combineFinalizerCause.
function OnInterrupt(self, finalizer) {
  return OnExit(self, (exit) => {
    const [cause, failed] = exit.cause();
    return failed && cause.isInterrupted() ? finalizer() : Succeed(null);
  });
}

// Service reads one entry from the row. A provided value wins, then the host,
// then a default from the run's table. Effect 4.0.0 Context.ts get falls back to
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
          return valueProgram(entry.value);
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
  return { program };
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
  Succeed,
  Fail,
  Die,
  Map,
  FlatMap,
  Catch,
  CatchTag,
  Sync,
  Callback,
  Interrupt,
  OnInterrupt,
  Service,
  fromProgram,
  stepProgram,
  valueProgram,
  failureProgram,
  exitProgram,
  pushService,
  popService,
  bind,
};
