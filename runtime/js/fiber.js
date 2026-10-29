import { DieCause, InterruptCause, CombineCause, Succeeded, Failed } from './cause.js';
import { failureProgram, valueProgram, stepProgram, fromProgram, bind, exitProgram, generatorNextProgram } from './effect.js';
import { masked } from './mask.js';
import { awaitFibers } from './fork.js';
import { NewScope, withScope } from './scope.js';
import { removeReference } from './array.js';

// The two defects the machine raises about itself. Only a step that returned
// nothing, or a function that returned a zero Effect, can produce the first, and
// only a computation nothing ever wakes can produce the second.
const NO_PROGRAM = 'a step returned no program to continue with';
const PARKED_FOREVER = 'the computation parked and nothing woke it';

// Run turns a description into a result. It runs self on a new scheduler with the
// host's row of primitives and hands back a promise for the exit. Nothing in an
// Effect happens before this. The host drives the scheduler: a wake from an
// asynchronous callback drains the fiber in that callback, so a computation
// parked on the host finishes through this promise and not through a poll.
//
// An idle machine is the only place a deadlock can be seen, so Run reads it after
// every drain. A run whose main fiber is finished reports main's exit; a run with
// a host operation outstanding waits, because the host may still wake it, which is
// what Effect.never does; a run with nothing runnable and nothing outstanding is
// PARKED_FOREVER, because nothing will ever change it. The run owns its root
// Scope: open before self, closed after, so default acquireRelease resources
// release after main's body.
function Run(self, host = new Map(), defaults = new Map()) {
  const scheduler = new Scheduler(host, defaults);
  const fiber = scheduler.ForkMain(self);
  return new Promise((resolve) => {
    scheduler.onIdle = () => {
      if (fiber.done) {
        scheduler.onIdle = null;
        resolve(fiber.untypedExit);
        return;
      }
      if (scheduler.hostOperations > 0) {
        return;
      }
      scheduler.onIdle = null;
      resolve(Failed(DieCause(PARKED_FOREVER)));
    };
    scheduler.Run();
  });
}

// Scheduler runs fibers. It is single-threaded and deterministic: a fiber runs
// until it parks or finishes, then the next one starts, in the order they were
// forked. A fiber parked on a host operation is not progress, so a drain leaves
// it parked, and the resume that finishes the operation puts it back in the queue
// and asks for the next drain. There are no priorities, no time slicing, and no
// request batching: a fiber that is ready runs, and a fiber that is not, does
// not. Being single-threaded is also what lets a test assert the order of things
// without waiting for anything.
//
// The fields are ordinary members rather than private ones because this module's
// own step programs read the fiber, not the scheduler, and because a JavaScript
// class cannot keep one class's private field from another. The public surface is
// index.js, which exports the class and nothing else.
class Scheduler {
  constructor(host = new Map(), defaults = new Map()) {
    this.host = host;
    this.defaults = defaults;
    this.memo = new Map();
    this.rootScope = NewScope();
    this.queue = [];
    this.head = 0;
    this.nextID = 0;
    this.running = false;
    this.scheduled = false;
    // hostOperations counts the Callback registrations that have parked a fiber
    // and have neither completed nor been cancelled. It is what tells an idle
    // machine that is deadlocked from one the host is still going to move.
    this.hostOperations = 0;
    // onIdle hears the machine come to rest with nothing queued. Run reads that
    // as main's exit or as a deadlock; nothing else has an opinion about it.
    this.onIdle = null;
    // settlers are the callers of Settle, waiting for a moment with nothing
    // runnable. Run wakes them one at a time, in the order they began waiting.
    this.settlers = [];
  }

  // spawn builds a fiber that has not been queued or run. Concurrent combinators
  // attach it to its parent, then run it on this turn (Effect 4 forkUnsafe).
  spawn(self) {
    this.nextID++;
    return new Fiber(this.nextID, self.program, this.host, this);
  }

  // Fork starts a fiber for self. The fiber runs when the scheduler runs, not now,
  // and it is scheduled in the order it was forked.
  Fork(self) {
    const fiber = this.spawn(self);
    this.enqueue(fiber);
    return fiber;
  }

  // ForkMain starts self as this run's main fiber. Its root Scope is installed
  // before the body and closed after the body exits.
  ForkMain(self) {
    return this.Fork(withScope(self, this.rootScope));
  }

  // Run runs fibers until none of them can make progress, and then says the
  // machine is idle. It never blocks: a fiber parked on a host operation stays
  // parked, and the drain that resumes it is the host's to ask for.
  Run() {
    if (this.running) return;
    this.running = true;
    try {
      do {
        while (this.head < this.queue.length) {
          const fiber = this.queue[this.head];
          this.queue[this.head] = null;
          this.head++;
          fiber.queued = false;
          fiber.run();
        }
        this.queue = [];
        this.head = 0;
        // The queue is empty, so nothing is runnable: this is the moment a settler
        // waits for. Waking one refills the queue and runs the loop again, and the
        // next settler waits for that fiber to settle too. This happens before
        // onIdle, or an idle machine holding a settler would read as a deadlock.
        this.settlers.shift()?.();
      } while (this.head < this.queue.length);
    } finally {
      this.running = false;
    }
    // The loop leaves the queue empty or throws out of a step, so the machine is
    // idle here and never between drains.
    this.onIdle?.();
  }

  // enqueue makes a fiber runnable. A fiber is in the queue once however many
  // times it is woken, so a wake that arrives while it is already queued does not
  // run it twice. A wake while the machine is draining is picked up by the running
  // loop. A wake while it is idle is the host driving the scheduler: an immediate
  // wake (a parked fiber resumed from a host callback) drains in that callback, as
  // Effect 4.0.0 packages/effect/src/internal/effect.ts callback resume does, and any other enqueue drains a microtask away.
  enqueue(fiber, immediate = false) {
    if (fiber.queued) {
      return;
    }
    fiber.queued = true;
    this.queue.push(fiber);
    if (!this.running) {
      if (immediate) this.Run();
      else this.scheduleDrain();
    }
  }

  scheduleDrain() {
    if (this.scheduled) return;
    this.scheduled = true;
    queueMicrotask(() => {
      this.scheduled = false;
      this.Run();
    });
  }

}

// Fiber is a computation running on a Scheduler. A fiber advances one step at a
// time and can be interrupted at any step boundary. It is a handle onto the machine
// the scheduler runs, and the Go package splits the handle from the machine because
// only the handle is exported. One class is the same split here: the fields are the
// machine, and the three methods the Go Fiber declares are the handle.
class Fiber {
  constructor(id, program, host, scheduler) {
    this.fiberID = id;
    this.current = program;
    this.kont = [];
    this.resume = null;
    this.untypedExit = null;
    this.done = false;
    this.queued = false;
    this.host = host;
    this.provided = [];
    this.scheduler = scheduler;
    this.masked = false;
    this.pending = null;
    this.running = false;
    this.waitID = 0;
    this.hostCancel = null;
    this.parent = null;
    this.scope = null;
    this.children = [];
    this.observers = [];
  }

  // id names the fiber.
  id() {
    return this.fiberID;
  }

  // exit reports the fiber's result, and false while the fiber is still runnable
  // or parked. A finished fiber has exactly one result, and this is where the
  // untyped channels the interpreter carried become the caller's exit.
  //
  // Go restores the error channel here with a type assertion, and a value that is
  // not the channel becomes a defect, because a cause that escaped its channel is
  // a bug. A JavaScript cause has no channel to be the wrong one, so there is
  // nothing to assert and the exit passes through as the machine recorded it. The
  // erasure the whole runtime is built on reaches this boundary, and here it has
  // nothing left to do.
  exit() {
    if (!this.done) {
      return [null, false];
    }
    return [this.untypedExit, true];
  }

  // Effect 4.0.0 packages/effect/src/internal/effect.ts fiberInterruptAs requests, then awaits disposal.
  // interrupt requests cancellation and waits for the target's exit, including
  // finalizers; acknowledgement means cleanup finished. Effect 4.0.0 packages/effect/src/internal/effect.ts fiberInterruptAs.
  interrupt() {
    return fromProgram(stepProgram((parent) => {
      this.requestInterrupt(parent.fiberID);
      return bind(this.awaitProgram(), () => valueProgram(null), null);
    }));
  }
  // interruptUnsafe requests without waiting, delivering at a step boundary or
  // on leaving a mask. Interruptible parked fibers wake; suspension generations
  // invalidate late responses so they cannot undo cancellation or rerun cleanup.
  // Effect 4.0.0 packages/effect/src/internal/effect.ts FiberImpl.interruptUnsafe.
  interruptUnsafe() { this.requestInterrupt(this.fiberID); }
  requestInterrupt(by) {
    if (this.done) return;
    const cause = InterruptCause(by);
    this.pending = this.pending === null ? cause : CombineCause(this.pending, cause);
    if (!this.masked && !this.running) {
      // The fiber stops waiting here. The waitID bump drops a late answer, and
      // hostCancel closes an outstanding Promise wait before the run goes idle.
      this.hostCancel?.();
      this.resume = null;
      this.waitID++;
      this.current = this.deliverInterrupt(this.current);
      this.scheduler.enqueue(this);
    }
  }
  deliverInterrupt(next) {
    if (this.masked || this.pending === null) return next;
    const cause = this.pending;
    this.pending = null;
    return failureProgram(next?.tag === 'failure' ? CombineCause(next.cause, cause) : cause);
  }
  // await observes an Exit without raising it; an interrupted observer leaves
  // the target alive. Effect 4.0.0 packages/effect/src/internal/effect.ts fiberAwait.
  await() { return fromProgram(this.awaitProgram()); }
  // join raises the target's full Cause so no additional failure channel is
  // discarded. Effect 4.0.0 packages/effect/src/internal/effect.ts fiberJoin.
  join() { return fromProgram(bind(this.awaitProgram(), (exit) => exitProgram(exit), null)); }
  // Restore dynamic state on success and failure before continuing the outcome.
  onLeave(restore) {
    this.kont.push({
      after: (value) => restore(valueProgram(value)),
      onCause: (cause) => restore(failureProgram(cause)),
    });
  }
  addObserver(observer) {
    if (this.done) {
      observer(this.untypedExit);
      return observer;
    }
    this.observers.push(observer);
    return observer;
  }
  removeObserver(observer) {
    removeReference(this.observers, observer);
  }
  awaitProgram() {
    return stepProgram((waiter) => {
      if (this.done) return valueProgram(this.untypedExit);
      const observer = this.addObserver((exit) => waiter.wake(valueProgram(exit)));
      waiter.onLeave((outcome) => {
        this.removeObserver(observer);
        return outcome;
      });
      return { tag: 'park', resume: (next) => waiter.wake(next) };
    });
  }
  removeChild(child) {
    removeReference(this.children, child);
  }
  terminate(exit) {
    if (this.children.length > 0) {
      const children = this.children;
      this.children = [];
      for (const child of children) { child.parent = null; child.requestInterrupt(this.fiberID); }
      return masked(bind(awaitFibers(children, null), () => exitProgram(exit), null), false);
    }
    this.finish(exit);
    return null;
  }

  // wake hands a parked fiber the program to continue with. A resume that arrives
  // after the fiber has moved on is dropped, which is what makes the cancel of a
  // parked fiber final.
  //
  // Go keeps this on the unexported fiber and only the package calls it. A
  // JavaScript step program lives in another module, so this one method is public
  // where the Go method is not, and it is the whole of the difference.
  wake(next) {
    if (this.resume === null) {
      return;
    }
    this.resume = null;
    this.current = next;
    this.scheduler.enqueue(this, true);
  }

  // run advances the fiber until it parks or finishes.
  run() {
    this.running = true;
    try {
      for (;;) {
        this.current = this.deliverInterrupt(this.current);
        const next = this.advance();
        if (next === null) return;
        this.current = next;
      }
    } finally { this.running = false; }
  }

  // advance performs one step of the fiber and returns the program to continue
  // with, or null when the fiber has finished or parked. Every case is a jump and
  // not a call: a continuation is a frame on the fiber's stack, and the program to
  // continue with is run by the next turn of the loop. A long chain of flatMaps is
  // therefore an array of frames and no stack, which is what the deep chain test in
  // this package exists to keep true.
  //
  // A throw in a step, or in a continuation it delivers to, is a bug in the
  // program. A bug is a defect, and a defect must not skip the release of an open
  // scope, so the throw becomes a cause and goes down the failure path like any
  // other failure.
  advance() {
    try {
      const program = this.current;
      // A description with no program in it is the zero Effect of the Go
      // constructor that returned one, and Go's type switch reads a nil interface
      // as no case at all. Reading a tag off null throws in JavaScript, so the
      // test is written out and the fallthrough below is the same answer.
      switch (program === null || program === undefined ? null : program.tag) {
        case 'value': {
          if (this.kont.length === 0) {
            return this.terminate(Succeeded(program.value));
          }
          const frame = this.kont[this.kont.length - 1];
          if (frame.generator !== undefined) return generatorNextProgram(this, frame.generator, program.value);
          this.pop();
          if (frame.tag === 'flatMap') return frame.f(program.value).program;
          return frame.after(program.value);
        }
        case 'failure': {
          if (this.kont.length === 0) {
            return this.terminate(Failed(program.cause));
          }
          const frame = this.pop();
          if (frame.tag === 'flatMap') return failureProgram(program.cause);
          if (frame.onCause === null) {
            return failureProgram(program.cause);
          }
          return frame.onCause(program.cause);
        }
        case 'step':
          return program.run(this);
        case 'flatMap':
          this.kont.push(program);
          return program.self;
        case 'park':
          this.resume = program.resume;
          return null;
        // A yield leaves the fiber runnable, behind every fiber already queued.
        case 'yield':
          this.current = valueProgram(null);
          this.scheduler.enqueue(this);
          return null;
      }
      // A program that is none of the four is a bug: a step that returned nothing,
      // or a function that returned a zero Effect.
      return failureProgram(DieCause(NO_PROGRAM));
    } catch (thrown) {
      return failureProgram(DieCause(`panic in a step: ${messageOf(thrown)}`));
    }
  }

  // pop takes the top pending continuation off the stack. The frame is gone before
  // its continuation runs, so a continuation that fails cannot be asked to run
  // twice, and a release cannot run twice.
  pop() {
    return this.kont.pop();
  }

  // finish records the fiber's result. A fiber ends with a value or with a cause,
  // and this is the only place either is stored.
  finish(exit) {
    this.hostCancel?.();
    this.untypedExit = exit;
    this.done = true;
    this.current = null;
    this.kont = [];
    this.resume = null;
    this.provided = [];
    this.host = null;
    this.pending = null;
    if (this.parent !== null) { this.parent.removeChild(this); this.parent = null; }
    if (this.scope !== null) { this.scope.remove(this); this.scope = null; }
    const observers = this.observers;
    this.observers = [];
    for (const observer of observers) observer(exit);
  }
}

// A thrown value is a program's bug, and a defect carries any value at all. Go
// recovers whatever was panicked with and prints it with %v, which calls the
// Error method of an error value. An Error is JavaScript's error value and its
// message is the part that answers, so that is what is read, and anything else is
// printed as it stands.
function messageOf(thrown) {
  if (
    thrown !== null
    && typeof thrown === 'object'
    && typeof thrown.message === 'string'
  ) {
    return thrown.message;
  }
  return String(thrown);
}

export { Run, Scheduler, Fiber };
