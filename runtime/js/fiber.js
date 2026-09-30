'use strict';

const { DieCause, InterruptCause, Succeeded, Failed } = require('./cause.js');
const { failureProgram } = require('./effect.js');

// The two defects the machine raises about itself. Only a step that returned
// nothing, or a function that returned a zero Effect, can produce the first, and
// only a computation nothing ever wakes can produce the second.
const NO_PROGRAM = 'a step returned no program to continue with';
const PARKED_FOREVER = 'the computation parked and nothing woke it';

// Run turns a description into a result. It runs self on a new scheduler with the
// host's row of primitives and returns the exit. Nothing in an Effect happens
// before this. A computation that parks and is never woken is a bug, and this
// runtime waits for nothing, so Run reports it as a defect instead of blocking
// forever on an operation that will not come.
function Run(self, host = new Map()) {
  const scheduler = new Scheduler(host);
  const fiber = scheduler.Fork(self);
  scheduler.Run();
  const [exit, finished] = fiber.exit();
  if (!finished) {
    return Failed(DieCause(PARKED_FOREVER));
  }
  return exit;
}

// Scheduler runs fibers. It is single-threaded and deterministic: a fiber runs
// until it parks or finishes, then the next one starts, in the order they were
// forked. A fiber parked on a host operation is not progress, so Run returns with
// it parked, and the resume that finishes the operation puts it back in the queue.
// There are no priorities, no time slicing, and no request batching: a fiber that
// is ready runs, and a fiber that is not, does not. Being single-threaded is also
// what lets a test assert the order of things without waiting for anything.
//
// The fields are ordinary members rather than private ones because this module's
// own step programs read the fiber, not the scheduler, and because a JavaScript
// class cannot keep one class's private field from another. The public surface is
// index.js, which exports the class and nothing else.
class Scheduler {
  constructor(host = new Map()) {
    this.host = host;
    this.queue = [];
    this.head = 0;
    this.nextID = 0;
  }

  // Fork starts a fiber for self. The fiber runs when the scheduler runs, not now,
  // and it is scheduled in the order it was forked.
  Fork(self) {
    this.nextID++;
    const fiber = new Fiber(this.nextID, self.program, this.host, this);
    this.enqueue(fiber);
    return fiber;
  }

  // Run runs fibers until none of them can make progress. It returns with parked
  // fibers parked and never blocks.
  Run() {
    while (this.head < this.queue.length) {
      const fiber = this.queue[this.head];
      this.queue[this.head] = null;
      this.head++;
      fiber.queued = false;
      fiber.run();
    }
    this.queue = [];
    this.head = 0;
  }

  // enqueue makes a fiber runnable. A fiber is in the queue once however many
  // times it is woken, so a wake that arrives while it is already queued does not
  // run it twice.
  enqueue(fiber) {
    if (fiber.queued) {
      return;
    }
    fiber.queued = true;
    this.queue.push(fiber);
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

  // Interrupt asks the fiber to stop. The fiber stops at its next step boundary: the
  // exit is an interruption cause naming the fiber, and every scope it holds
  // releases on the way out, because a release is on the failure path of what it
  // wraps and an interruption is a cause like any other. A parked fiber is woken so
  // the cancel is delivered even though the work it waits on has not finished, and
  // that work's own resume is dropped when it arrives: the operation is over, and
  // its result would undo a cancel already delivered.
  interrupt() {
    if (this.done) {
      return;
    }
    this.resume = null;
    this.current = failureProgram(InterruptCause(this.fiberID));
    this.scheduler.enqueue(this);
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
    this.scheduler.enqueue(this);
  }

  // run advances the fiber until it parks or finishes.
  run() {
    for (;;) {
      const next = this.advance();
      if (next === null) {
        return;
      }
      this.current = next;
    }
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
            this.finish(Succeeded(program.value));
            return null;
          }
          return this.pop().after(program.value);
        }
        case 'failure': {
          if (this.kont.length === 0) {
            this.finish(Failed(program.cause));
            return null;
          }
          const frame = this.pop();
          if (frame.onCause === null) {
            return failureProgram(program.cause);
          }
          return frame.onCause(program.cause);
        }
        case 'step':
          return program.run(this);
        case 'park':
          this.resume = program.resume;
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
    this.untypedExit = exit;
    this.done = true;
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

module.exports = { Run, Scheduler, Fiber };
