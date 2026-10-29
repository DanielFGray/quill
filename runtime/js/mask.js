import { fromProgram, stepProgram } from './effect.js';

// Effect 4.0.0 packages/effect/src/internal/effect.ts uninterruptibleMask restores the entry state.
class Restore {
  constructor(interruptible) { this.interruptible = interruptible; }
  // apply restores entry interruptibility for self, then restores the surrounding
  // mask; a nested mask cannot unmask its caller. Effect 4.0.0 packages/effect/src/internal/effect.ts uninterruptibleMask.
  apply(self) { return fromProgram(masked(self.program, this.interruptible)); }
}
// Uninterruptible defers requests until self leaves the mask, including parked
// cleanup; no request is lost. Effect 4.0.0 packages/effect/src/internal/effect.ts SetInterruptible.
function Uninterruptible(self) { return fromProgram(masked(self.program, false)); }
// Interruptible reopens interruption for self and restores its enclosing mask.
// Effect 4.0.0 packages/effect/src/internal/effect.ts interruptible and SetInterruptible.
function Interruptible(self) { return fromProgram(masked(self.program, true)); }
// UninterruptibleMask protects acquisition and registration while Restore allows
// use at entry interruptibility. Effect 4.0.0 packages/effect/src/internal/effect.ts uninterruptibleMask.
function UninterruptibleMask(body) {
  return fromProgram(stepProgram((fiber) => {
    const restore = new Restore(!fiber.masked);
    return masked(stepProgram(() => body(restore).program), false);
  }));
}
// Unmask runs self at the interruptibility its Restore recorded. A Quill program
// holds a Restore as an opaque value, so this function form is what its binding
// calls; a method on the class would return an Effect the boundary adopts as a value.
function Unmask(restore, self) { return restore.apply(self); }
function masked(body, interruptible) {
  return stepProgram((fiber) => {
    const previous = fiber.masked;
    if (previous === !interruptible) return body;
    fiber.masked = !interruptible;
    const restore = (outcome) => {
      fiber.masked = previous;
      return fiber.deliverInterrupt(outcome);
    };
    fiber.onLeave(restore);
    return fiber.deliverInterrupt(body);
  });
}
export { Restore, Unmask, Uninterruptible, Interruptible, UninterruptibleMask, masked };
