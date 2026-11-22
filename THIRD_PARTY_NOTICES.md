# Third-Party Notices

This file lists projects whose code was copied or translated into Quill, with the Quill files that hold their code and each project's full license text.

---

## Effect 4 (effect@4.0.0)

**Source:** https://github.com/Effect-TS/effect (packages/effect)
**Runtime code version:** 4.0.0
**Borrowed test source:** Effect 4.0.2, revision `f9f7a5a16e1f7685b6653a71cd0265ad027c69df`,
[`packages/effect/test/Layer.test.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/test/Layer.test.ts)
and [`packages/effect/test/Effect.test.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/test/Effect.test.ts).
Each translated case names its original test through the corpus's source metadata.
**Borrowed library source:** Effect 4.0.2, revision `f9f7a5a16e1f7685b6653a71cd0265ad027c69df`:
[`packages/effect/src/Semaphore.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Semaphore.ts),
[`packages/effect/src/testing/TestClock.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/testing/TestClock.ts)
and
[`packages/effect/src/internal/effect.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/internal/effect.ts)
(`cached` and `makeCachedUnsafe`).
**License:** MIT
**Copyright:** Copyright (c) 2023 Effectful Technologies Inc

**Quill files that reference or adapt Effect 4 code:**
- runtime/js/cause.js
- runtime/js/cached.js, translated from internal/effect.ts `cached` and `makeCachedUnsafe` (one run shared by every caller, its exit kept unless it was interrupted)
- runtime/js/concurrency.js
- runtime/js/deferred.js
- runtime/js/effect.js
- runtime/js/fiber.js
- runtime/js/fork.js
- runtime/js/index.js
- runtime/js/layer.js, after Layer.ts `MemoMap` and `fresh` (a build keyed by the layer value)
- runtime/js/mask.js
- runtime/js/scope.js
- runtime/js/scope.test.js
- stdlib/semaphore.quill, adapted from Semaphore.ts (waiter queue, hand-off of a permit, release on exit)
- stdlib/test_clock.quill, adapted from TestClock.ts (wake order of sleepers, a yield after each wake)
- runtime/conformance/cases.json, translated Layer and Effect test scenarios

**License text:**
```
MIT License

Copyright (c) 2023 Effectful Technologies Inc

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
```

---

*No other projects have code directly copied or translated into Quill. Other influences are documented as prior art in doc/design.md section 11.*