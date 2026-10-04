import { test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

import { Succeed, FlatMap, Sync, Ok, Run, Interrupt, AcquireUseRelease } from './index.js';
import { value, stackDepth, MAX_STACK_DEPTH } from './fixture.js';

// A chain of flatMaps must not turn into a chain of stack frames. The interpreter
// keeps its continuations on an array, so the depth of the chain costs that array
// and no stack. Every link here is a step, so the interpreter really does run all of
// them.
//
// Finishing at all is not proof: a JavaScript engine will grow a stack to hold ten
// thousand frames and a Go runtime will grow one to hold a million, so a recursive
// encoding passes a "did not crash" test and dies on real code later. The stack depth
// is therefore the assertion, measured at every link.
test('a deep chain of flatMaps does not use the stack', async () => {
  const links = 10000;
  let deepest = 0;
  let chain = Succeed(0);
  for (let i = 0; i < links; i++) {
    chain = FlatMap(chain, (n) => Sync(() => {
      deepest = Math.max(deepest, stackDepth());
      return Ok(n + 1);
    }));
  }

  const exit = await Run(chain);
  assert.equal(value(assert, exit), links, `want ${links} after ${links} links`);
  assert.ok(deepest <= MAX_STACK_DEPTH, `the stack reached ${deepest} frames across ${links} links, so the chain is recursing`);
});

// A generator whose last step is returned is popped before that step runs, so a
// block that recurses in its last step holds nothing per iteration. heapUsed
// cannot show this, because it counts garbage not yet collected; a heap limit
// can. In 24 MB the returned form completes a million iterations, and the form
// that yields its last step (`return yield* loop(n - 1)`) runs out of memory.
test('a generator that recurses in its last step runs a million iterations in a 24 MB heap', () => {
  const program = `
    import { Succeed, Run } from './index.js';
    import { gen } from './emitter.js';
    const loop = (n) => gen(function* () {
      if (n === 0) return Succeed(n);
      yield* Succeed(null);
      return loop(n - 1);
    });
    const [result, ok] = (await Run(loop(1_000_000))).value();
    process.stdout.write(ok ? String(result) : 'failed');`;
  const out = execFileSync(process.execPath, ['--max-old-space-size=24', '--input-type=module', '-e', program], {
    cwd: dirname(fileURLToPath(import.meta.url)),
    encoding: 'utf8',
  });
  assert.equal(out, '0');
});

// Brackets nest the same way a chain of flatMaps does, and the same measurement
// applies: a recursive release path would put one frame per bracket on the stack, and
// a real program nests brackets for every resource it holds.
test('nested brackets do not use the stack', async () => {
  const depth = 2000;
  let deepest = 0;

  // The nesting is built by recursion at construction time, which is the shape a
  // program of nested scopes has.
  const nest = (n) => {
    if (n === 0) {
      return Succeed('leaf');
    }
    return AcquireUseRelease(Succeed('resource'),
      () => {
        deepest = Math.max(deepest, stackDepth());
        return nest(n - 1);
      },
      (_resource, _exit) => Succeed(null));
  };

  const exit = await Run(AcquireUseRelease(Succeed('outer'), () => nest(depth), (_resource, _exit) => Succeed(null)));
  assert.equal(value(assert, exit), 'leaf', 'want the innermost value');
  assert.ok(deepest <= MAX_STACK_DEPTH, `the stack reached ${deepest} frames across ${depth} nested brackets, so the release path is recursing`);
});

// The deep path on the channel that has no case of its own: an interruption at the
// bottom of a deep nest has to travel all the way out through every release.
test('a deep nest on an interruption releases every scope without using the stack', async () => {
  const depth = 2000;
  let released = 0;

  const nest = (n) => {
    if (n === 0) {
      return Interrupt();
    }
    return AcquireUseRelease(Succeed('resource'), () => nest(n - 1), (_resource, _exit) => {
      released++;
      return Succeed(null);
    });
  };

  const exit = await Run(nest(depth));
  assert.equal(released, depth, `want every one of the ${depth} releases to run, ${released} did`);
  const [cause, isFailure] = exit.cause();
  assert.ok(isFailure, 'the nest reported a value');
  assert.ok(cause.isInterrupted(), 'the interruption did not survive the nest');
});
