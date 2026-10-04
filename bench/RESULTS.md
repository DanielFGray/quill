# Runtime benchmark results

Record update (Node v26.3.0; 3M iterations, median of 9): closed-row literal 37.01 ms, plain JS spread 66.20 ms (1.79×); [benchmark](./record-update.mjs).

## Generated measurements

The full timing and bundle size table in [RESULTS-run.md](./RESULTS-run.md) came from 2026-10-04 20:30 UTC, before the final runtime node changes. The final interleaved measurements are in the same file. A later full-matrix run stopped before timing because an in-progress checker change prevents `go run ./bench/cmd/emit` from compiling. Re-run `node --expose-gc bench/run.mjs` after that change is complete.

## FlatMap nodes and host work

Here, a node is one object that describes an Effect step. An interleaved run alternates the runtime order for each sample.

The final comparison ran on 2026-10-04 with Node v26.3.0 on an Intel Core i7-8665U at 1.90 GHz. Load average at the start was 6.26, 6.74, 6.66. Each variant ran 9 samples. The runner alternated variant order for each sample and checked a literal result each time.

| Workload | Steps | HEAD median ms (range) | Quill median ms (range) | Effect 4 median ms (range) | Quill / Effect |
|---|---:|---:|---:|---:|---:|
| FlatMap chain | 100,000 | 31.17 (23.44–79.71) | 16.11 (14.36–25.99) | 36.76 (31.33–46.44) | 0.44× |
| Service lookups | 100,000 | 58.66 (50.03–86.27) | 41.70 (37.65–56.61) | 68.50 (55.19–95.47) | 0.61× |
| Resolved Promises | 10,000 | 32.36 (27.88–45.88) | 10.73 (9.12–14.05) | 14.16 (11.81–19.09) | 0.76× |

V8 allocation sampling estimates allocated bytes from heap samples at a 256-byte interval. It measured 382 bytes per step at HEAD, 153 in Quill, and 170 in Effect. Quill sampled 0.90× Effect's bytes per step. The separate host controls measured 1.53 ms for 100,000 integer increments, 2.39 ms for 100,000 `Map` lookups, and 1.07 ms for 10,000 serial resolved Promises.

Before this change, `FlatMap` called `bind`, which created a `step` program and runner closure. `fromProgram` added an Effect wrapper. The fiber then allocated a continuation frame. Each chain link also created its user continuation, a success program, and its wrapper. This was 7 objects per step. Quill now creates one FlatMap node, one user continuation, and one success node per step. The fiber stores the FlatMap node itself on `fiber.kont`, so it allocates no continuation frame. This is 3 objects per step, the same count as Effect's FlatMap primitive, user continuation, and success primitive.

Effect 4.0.0 uses `ContImpl` in `playground/node_modules/effect/dist/internal/effect.js`. Its prototype carries the `OnSuccess` op code. `flatMap` builds one `ContImpl` with the source Effect and continuation. `evaluateCont` pushes that primitive onto `fiber._stack`. `runLoop` interprets the next primitive, and `getCont` pops the continuation stack. Quill's `FlatMapNode` follows that shape. Its node has the source and continuation, and the fiber loop interprets the node directly.

The CPU profile records samples of functions that ran. The service profile placed samples in Quill `Fiber.advance` and its `Service` step. The host-only `Map` lookup took 2.26 ms in the profiled run. Effect's profile placed samples in `runLoop`; `Context` evaluation and lookup took 4.9 ms and 3.9 ms. The interleaved workload shows no service lookup gap at current HEAD. The FlatMap node change cuts the total Quill service workload from 58.66 ms to 41.70 ms.

The resolved-Promise CPU profile placed samples in Quill `Fiber.advance` and `Run`. Effect samples landed in `runLoop`. The host-only Promise control took 1.42 ms in the profiled run. Before the fix, `Adopt` went through `Callback`, `Suspend`, and an extra scheduled drain. `Adopt` now registers the Promise in one step and parks once. A settled Promise closes its host-operation count and wakes the fiber in the Promise callback. An interrupted wait closes the same count and ignores a late answer. The Quill median fell from 32.36 ms at HEAD to 10.73 ms.

The final full-matrix run could not compile the current emitter because another in-progress change in `internal/checker/checker.go` passes `*syntax.Binding` where `bindName` expects `string`. The full table above predates the last FlatMap and Succeed node edits. The targeted interleaved table and allocation profile use the final runtime code.

The laptop is noisy, so one run is not a verdict. Between run 1 and run 2, the Quill sequencing-flatmap median moved from 28 ms to 69 ms, and service-lookups moved from 70 ms to 94 ms. This run measured 61 ms and 85 ms respectively, showing the same variability. Treat the table as one observation under these conditions, not a stable performance conclusion.

## Conditions and limitations

Every timed A and B variant is checked against the same literal expected value. For C, the runner generates a Quill do block with 20,000 succeed steps and compiles it with the current compiler. The emitted module is too deeply nested for Node to load at this size and raises a RangeError (stack overflow); the target A/B workload is N=100,000, so no matched C timing or result is available. The emitter source compiled successfully; this is a runtime module-load failure. C is only exercised for sequencing because no current-emitter fixtures cover the other workloads.

The runtime is single-threaded FIFO and does not time-slice; Effect uses its operation budget and runtime services. Concurrency timings compare 256 logical fibers with Effect's unbounded fiber concurrency, not parallel CPU execution. The runtime now exposes join and await Effects. The existing fiber workload still runs the scheduler until completion and collects each Fiber exit, to preserve its baseline. Both recursive effect-loop variants completed 100,000 iterations without overflowing. The 2026-10-02 table above measured the async runtime through a `setImmediate` harness that woke and re-ran its scheduler, because `Run` could not wait on the host; `Run` is host-driven now and the async workload adopts its promises. Effect.runPromise owns its event loop either way, so that row's comparison is against a harness that no longer exists and should be read as historical.

## Reading the numbers

### Host-driven scheduling of resolved promises

Removing the `setImmediate` poll is the change this slice makes to the benchmark,
so it is measured on both sides in one session with one method: `node --expose-gc`
on Node v26.3.0, 10,000 adopted promises, four workloads per sample, two warmups,
nine samples, median and min–max in ms. The before side is the runtime at `HEAD`
driven by the poll the old harness used; the after side is the same workload
through `Run`. Both check the literal expected value 10,000 in every sample.

| Side | Median ms (min–max) |
|---|---:|
| Before: `HEAD` runtime, `setImmediate` poll | 25.21 (22.50–30.14) |
| Before, second and third rounds | 26.90 (24.72–33.12), 27.39 (24.31–32.03) |
| After: host-driven `Run` | 21.55 (15.28–28.18) |
| After, second and third rounds | 19.38 (13.90–23.47), 18.10 (14.34–20.05) |

The poll cost the run one `setImmediate` turn per resumed fiber, so a workload of
10,000 sequential host waits paid 10,000 event-loop round trips the host-driven run
does not need: the wake schedules a microtask, which is inside the turn the promise
already occupies. The after median is about 30% below the before median across
three rounds each, and the ranges do not overlap. This is a poll-elimination figure,
not a general claim about the runtime: it prices the shape D64.3 changes, which is
one host wait per fiber step.

The benchmark no longer polls. `bench/programs.mjs` adopts each host promise with
`Adopt`, and `qRun` awaits `Run` for every workload.

For the run recorded in RESULTS-run.md, Effect's 100,000-step FlatMap chain measured 19.49 ms and Quill's 61.48 ms. For generator sequencing, Effect.gen measured 10.47 ms and the local Quill generator driver 178.71 ms. This pairs each runtime shape with its Effect counterpart and separates generator overhead from FlatMap-chain construction. For 10,000 resolved host promises, Quill measured 24.30 ms versus Effect 4 at 6.01 ms, including the runtime's explicit scheduler-wakeup harness. These microbenchmarks do not establish application performance parity; the realistic case is a service/failure/sequencing shape, not the playground runner itself. Given the run-to-run movement noted above, these numbers are signals for follow-up measurement rather than a runtime decision.

## Generator and sequencing profile

Command: `node --expose-gc bench/profile-generator.mjs`. It runs five warmups and 31 samples per runtime and workload, for 100,000 steps. It reports the median and range for generator sequencing, FlatMap sequencing, and the recursive Effect loop. This focused command avoids compiling the 20,000-step module used by `bench/run.mjs`.

The latest run measured generator sequencing at 13.26 ms for Effect.gen and 17.17 ms for Quill gen (1.29×). This is within the D50.1 limit of 1.5×. FlatMap sequencing measured 20.12 ms for Effect 4 and 26.55 ms for Quill. The recursive Effect loop measured 27.11 ms for Effect 4 and 21.66 ms for Quill.

At HEAD before this change, `RESULTS.md` recorded Effect.gen at 10.08 ms and the old Quill generator driver at 138.43 ms. `RESULTS-run.md` recorded the old FlatMap row at 19.49 ms for Effect and 61.48 ms for Quill, and the recursive Effect loop at 19.99 ms and 11.55 ms. The current `node --expose-gc bench/profile-generator.mjs` run measured:

| Workload | Before, Effect 4 ms | Before, Quill ms | After, Effect 4 ms | After, Quill ms |
|---|---:|---:|---:|---:|
| Generator sequencing | 10.08 | 138.43 | 13.26 | 17.17 |
| FlatMap sequencing | 19.49 | 61.48 | 20.12 | 26.55 |
| Recursive Effect loop | 19.99 | 11.55 | 27.11 | 21.66 |

The before rows came from the HEAD versions of the two result files and used different sampling methods. Use them as regression signals, not as a controlled cross-run comparison. Both current rows complete. Timing ranges are wide on this laptop.

## Allocation profile for sequencing and realistic pipeline

`node --expose-gc bench/profile-memory.mjs` used V8's allocation sampling (256-byte sampling interval) for one full run of each case. These are sampled allocation estimates, distinct from the noisy retained `heapUsed` deltas in the generated table.

| Program | Effect sampled bytes / step | Quill sampled bytes / step | Quill / Effect | Main allocation sites |
|---|---:|---:|---:|---|
| FlatMap chain, N=100,000 | 170.21 | 357.60 | 2.10× | Quill qChain 241.0 bytes/step; runtime fiber run 104.8 bytes/step; bind 3.57 bytes/step |
| Realistic pipeline, N=10,000 | 2,204.93 | 2,240.96 | 1.02× | Quill user continuation 557.7 bytes/step, FlatMap 402.8, bind 378.8, qRealistic 217.5, Service 177.6, fiber run 142.9, FailCause 53.1, CatchTag 9.0 |

Source-level count for the sequencing chain: each runtime link constructs a FlatMap step record, its runner closure, an Effect wrapper, and the qChain continuation closure (4 objects); when executed, bind pushes one continuation frame and the continuation constructs a Succeed value program and wrapper (3 more). That is 7 objects per step, plus the initial Succeed's 2 objects, before interpreter bookkeeping. Effect's eChain constructs a FlatMap node, continuation, and Succeed node per link (3 per step), with evaluator frames and result objects reflected in its allocation profile.

For the realistic shape, each iteration accounts for about 34 direct runtime objects: 4 outer-chain description objects; 20 objects constructed as the iteration continuation creates Service, FlatMap, Fail, CatchTag, and the nested FlatMap descriptions/closures; then 4 interpreter continuation frames, one service value program, one typed-cause tuple, and two Succeed program/wrapper pairs. This source count includes closures and frames; the sampled profile attributes the resulting bytes primarily to the user continuation and the runtime constructors/interpreter shown above. It is a source accounting, while the byte figures are V8 sampled estimates and vary with V8 object layout.

The runner writes compiler output and the current-emitter bundle entry under a fresh `/tmp/quill-ts-f44477-*` directory and removes that directory on process exit; `bench/generated` is not used or left behind.

## Fiber supervision and scope recheck

The isolated fiber runner is `node --expose-gc bench/fibers.mjs`. It uses the existing 256 fibers × 256 steps workload, checks the literal sum 65,536, and keeps the original two warmups, nine timed samples and four workloads per sample. Node v26.3.0; timing includes construction and execution.

| concurrency-fibers | Quill median ms | Effect median ms |
|---|---:|---:|
| Previously published RESULTS-run.md row | 15.91 | 17.10 |
| Fresh baseline before concurrency changes | 10.49 (8.43–12.54) | 11.19 (9.15–14.69) |
| Isolated run after concurrency and Scope changes | 8.45 (8.13–9.01) | 12.17 (11.55–13.52) |

This run shows no fiber-row regression. The fresh Quill median fell 19.4%; the movement in Effect's unchanged workload also shows timing noise. This workload measures independent scheduler fibers, so it does not price attached supervision, masks or resource finalizers.

`node bench/fiber-lifecycle.mjs` exercises a request's shared pool and 64 scoped child leases. Each child parks on host work, cancellation closes children in reverse registration order, each release parks before finishing, and delayed responses to cancelled jobs are ignored. All 64 leases dispose before the pool closes once. Scope close is sequential, as in Effect 4's `scopeCloseFinalizers`; use `InterruptAll` when every target must receive a cancellation request before awaiting any one target.

Effect 4 release performance fixes: `internal/effect.ts`'s evaluator avoids intermediate success Exits (#8437); Quill already builds a success Exit only at fiber completion or an explicit exit-observing boundary such as OnExit. Completed fibers now clear their program, continuation stack, host/services, observers, pending interruption and parent/scope links (#8443). Scope membership is removed directly when a forked fiber completes; no second finalizer is registered just to remove it from its owner (#8457).

## List concurrency

`node --expose-gc bench/concurrency.mjs` compares `ForEach(Bounded(16), ...)` with Effect 4 `Effect.forEach(..., { concurrency: 16 })`. Both process the same 10,000 integers, build one successful effect per item, and check the sum `50,005,000`. Node v26.3.0; five warmups and 15 alternating timed samples per runtime; each row is the median and observed range.

| workload | Quill median ms | Effect 4 median ms |
|---|---:|---:|
| forEach, 10,000 effects, Bounded 16 | 16.44 (11.55–20.89) | 1.52 (0.86–2.54) |

This synthetic workload measures the cost of the new list combinator, not application latency. Quill is about 10.8× slower at the medians, and both ranges are wide. The required benchmark validates the path and exposes a substantial runtime gap; it does not establish performance parity.

## Flat tagged data (D40.3, D45.1)

`node --expose-gc bench/data.mjs` builds one million constructor values and matches each one, in the old emitted shape (`{ tag, fields, Tag() }`: an outer object, a nested `fields` object and a `Tag` closure per value) and in the flat shape (`{ _tag, ...fields }`; an all-nullary type is a string). Node v26.3.0; two warmups and nine timed samples; each cell is the median. Bytes per value are retained heap after a forced collection, divided by N, and include the 8-byte array slot.

| workload | build ms | match ms | bytes/value |
|---|---:|---:|---:|
| three constructors with fields, old shape | 164.8 | 159.8 | 186.7 |
| three constructors with fields, flat | 133.4 | 39.7 | 50.7 |
| all-nullary type, old shape | 124.6 | 141.3 | 208.0 |
| all-nullary type, string union | 12.9 | 28.0 | 8.0 |

Flat values retain 3.7× fewer bytes and match 4.0× faster. The string union allocates nothing per value. The match site over three field-carrying constructors sees three hidden classes, so it is polymorphic; the flat figure already includes that cost.
