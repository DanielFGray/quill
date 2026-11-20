# Runtime benchmark results

## Catalog decoding

Command: `node bench/catalog.mjs`. Raw samples: [catalog-results.json](catalog-results.json).
Source: working tree based on `00af601`, including the catalog derived-decoder migration.
Machine: Intel Core i7-8665U, Linux 7.0.9-arch1-1, Node 26.3.0.

| Decoder | Valid median, µs | Invalid median, µs | Minified bytes | Gzip bytes |
| --- | ---: | ---: | ---: | ---: |
| Quill | 3.30 | 4.19 | 22,272 | 6,410 |
| Effect Schema 4.0.2 | 12.92 | 16.49 | 78,934 | 26,921 |

Quill was 3.9 times faster in both cases; its gzip bundle was 4.2 times smaller.
These are local results, not results from the upstream schema-benchmarks harness.

The real exported catalog product decoder was compiled and compared with
`catalog-schema.mjs`. Both validate the same field ranges, string lengths,
required nullable discount, `jpg`/`png` strings, string dates and HTTPS URLs.
They use the same date and URL predicates and collect all errors. Quill builds
its tagged discount value; Effect retains a nullable number.

The valid input is the first product of the catalog's good fixture. The invalid
input changes the title, price and nested image type. The loop uses 20,000 decodes
per sample, nine samples, alternating execution order, and three warm-up samples
per case. It consumes the result tag on every iteration. Network fetching, JSON
parsing and initialization are outside the measured loop. Bundle entries retain
only the exported product decoder and its dependencies.

Quill valid samples ranged from 3.04 to 5.06 µs; Effect valid samples ranged from
12.24 to 23.65 µs. The median reduces the effect of those variations. It does not
establish performance on another machine or another schema.

The migration removes handwritten field traversal. Derived integer checks also
reject finite IDs and image sizes outside Quill's safe integer range that the
old helpers admitted. This is not exact acceptance equivalence; date, URL,
nullable-key and field-range rules are retained.

The earlier targets were below 1 µs valid and about 2 kB gzip on the upstream
product schema. This local decoder does not reach those numbers, and its
string-date/HTTPS contract differs from that harness. Repeated generated checks
and error collection code need measurement before optimization.

## Builtin Array.fold versus generic Foldable.fold

Command: `node bench/fold.mjs` (the command builds all three Quill programs,
then alternates nine timed child processes per variant after two warmups). The
workload is a focused microbenchmark, not an end-to-end program: the host
creates a fresh array of 4,000 integers and fold sums them, checking the exact
sum `8,002,000` so no variant is dead code. The builtin is the baseline.
Whole-process wall time includes Node startup and module loading, which
dominates both variants; the min-max spread over the nine samples is reported
so the noise is visible rather than assumed.

Measured on Node v26.3.0, Intel Core i7-8665U CPU @ 1.90GHz. Recorded load
average was 1.20, 1.12, 1.23 (1, 5 and 15 minutes).

| Variant | Median wall time (min-max) | Emitted JavaScript | Gzipped JavaScript |
|---|---:|---:|---:|
| builtin `Array.fold` (baseline) | 29.87 ms (26.8-34.4) | 160 B | 145 B |
| generic dispatch; `Foldable<Array>` delegates to `Array.fold` | 31.59 ms (30.0-38.6) | 358 B | 257 B |
| generic fold, structural recursion | 88.04 ms (81.5-96.5) | 438 B | 275 B |

The honest generic implementation shows no stable dispatch cost on this
workload: compared medians were 0.97x, 1.06x and 1.11x the builtin across the
three runs, with the min-max ranges overlapping every time, so no difference
above the startup noise is shown. It does add emitted code: 2.24x larger, or
1.77x after gzip. For `ts-c061c7`, this means the standard library can be
written against the generic Foldable API at no measured runtime cost when the
`Array` instance delegates to the array loop; `Array.fold` stays the array
kernel because it is a loop, not because dispatch is expensive.

The structural implementation is 2.95x slower than the builtin on this run
(2.6x-2.7x on the earlier runs), 2.74x larger emitted, and 1.90x larger after
gzip. It copies array tails and, per the 10,000-element probe in the same
harness, overflows the host stack (the output records
`structural10k: "stack-overflow"`). This is recursion cost, not dictionary
dispatch.

Record update (Node v26.3.0; 3M iterations, median of 9): closed-row literal 37.01 ms, plain JS spread 66.20 ms (1.79×); [benchmark](./record-update.mjs).

## Generated measurements

The full timing and bundle size table in [RESULTS-run.md](./RESULTS-run.md) is a sequential run on commit 343452a, with the final runtime node changes. Against Effect 4 it loses on sequencing-generator (1.70×), acquire-release (1.53×) and failure-through-handlers (1.11×), and wins every other row. One sequential run on this laptop is not a verdict; the interleaved tables below are the comparison to trust.

## Generator do blocks, brackets and nested handlers

`bench/interleaved-runtime.mjs` now measures all six workloads: HEAD, working tree and Effect 4, variant order alternated per sample, median of 9, load average recorded, each sample checked against a literal result. Object counts come from `bench/profile-gaps.mjs`, V8 allocation sampling at a 256-byte interval over one full run per variant. CPU evidence is `node --cpu-prof` over repeated steady-state runs of each workload. Node v26.3.0 on the same Intel Core i7-8665U laptop; every run below stayed under a starting load of 8. Ranges overlap almost everywhere, so a median ratio near 1 is parity, not a verdict in either direction.

Before any runtime change (isolated runs, one workload each):

| Workload | Steps | HEAD median ms (range) | Effect 4 median ms (range) | Quill / Effect | Load at start |
|---|---:|---:|---:|---:|---:|
| sequencing-generator | 100,000 | 33.03 (22.94–46.88) | 23.20 (18.08–36.55) | 1.42× | 5.99, 3.34, 2.83 |
| acquire-release | 8,000 | 57.58 (43.67–73.43) | 28.77 (25.27–38.45) | 2.00× | 5.56, 3.37, 2.85 |
| failure-through-handlers | N=500; K=256 | 116.82 (79.54–254.92) | 197.42 (156.79–254.87) | 0.59× | 5.56, 3.37, 2.85 |
| acquire-release-scoped | 8,000 | 43.47 (37.75–61.55) | 68.86 (61.08–87.42) | 0.63× | 4.05, 4.65, 3.68 |

The nested-handlers row is not slower interleaved, so it closed with these numbers and its code did not change: the sequential 1.11× was noise. Effect's own median moved from 106.48 sequential to 197.42 interleaved to 192.51 in the full run below, while Quill stayed near 96–195 across the same runs.

After the two changes below (isolated runs, then one full six-workload run):

| Workload | Working-tree median ms (range) | Effect 4 median ms (range) | Quill / Effect | Load at start |
|---|---:|---:|---:|---:|
| sequencing-generator | 28.13 (24.97–42.96) | 29.17 (20.65–34.97) | 0.96× | 4.14, 3.58, 3.00 |
| sequencing-generator, repeat 1 | 26.48 (16.90–38.20) | 26.33 (19.47–40.27) | 1.01× | 4.50 after |
| sequencing-generator, repeat 2 | 27.04 (18.63–48.19) | 24.24 (19.16–33.56) | 1.12× | 4.50 after |
| sequencing-generator, in full run | 31.87 (22.72–39.90) | 23.71 (18.41–36.11) | 1.34× | 4.21, 3.62, 3.03 |
| acquire-release | 38.63 (32.24–61.02) | 35.92 (26.59–56.51) | 1.08× | 3.89, 3.54, 2.99 |
| acquire-release, in full run | 41.77 (35.24–98.54) | 34.49 (28.92–45.33) | 1.21× | 4.21, 3.62, 3.03 |
| failure-through-handlers, in full run | 194.76 (175.48–246.45) | 192.51 (171.96–267.23) | 1.01× | 4.21, 3.62, 3.03 |
| acquire-release-scoped | 45.25 (37.22–69.51), repeat 42.91 (36.29–79.06) | 68.86 (61.08–87.42), repeat 64.86 (59.34–94.16) | 0.66× both runs | 4.05, 4.65, 3.68 at start; repeat 4.05 after |

Generator cause. Every `yield* effect` built a native generator object through `*Symbol.iterator` on the shared Effect prototype, then drove it through native `next` machinery: about 8,100 of 20,700 allocation samples sat in `next :0` and the iterator itself. Effect 4 keeps `yield*` cheap with a hand-rolled single-yield iterator: `EffectProto[Symbol.iterator]` in `playground/node_modules/effect/dist/internal/core.js` returns a `SingleShotGen` from `Utils.js`, one small object and no generator machinery. Quill now has the same shape, a `SingleShot` class on its own Effect prototype, which cheapens the general `yield*` path for every effect rather than skipping the fiber loop for one program shape. After the change those two sample sites are gone and the profile matches Effect site for site (`SingleShot.next` 111 samples against `SingleShotGen.next` 116; iterator construction 91 against 98), at 113.4 sampled bytes per step against Effect's 115.5 (0.98×). The CPU profile puts Quill samples in `generatorNextProgram` and `Fiber.advance` and Effect samples in Success construction and `SingleShotGen.next`, at the same magnitude. The remaining structural difference is Effect's `fromIteratorUnsafe` Iterator driver, whose continuation loop resolves Success exits inline without re-entering the fiber run loop, while Quill interprets each yielded value through `advance`. Matching that would skip the fiber loop for value programs, which the slice rules forbid, so it stands as the measured residual: no gap outside run-to-run noise in three of four runs.

Bracket cause. Each `AcquireUseRelease` built a fresh `Scoped` scope (a `NewScope`, two service-row copies, an `onLeave` frame), looked up `ScopeKey`, registered through `scope.addProgram`, and closed through `closeProgram` and a `runFinalizers` bind chain: 1,749 sampled bytes per step, with the top sites in mask, `bind` and scope code. Effect 4 `acquireUseRelease` in `internal/effect.js` is `uninterruptibleMask` over `flatMap` over an `OnExit` primitive, with no scope at all (`acquireRelease`, the scope variant, is the separate combinator for registering into an existing scope). Quill's `AcquireUseRelease` is now the same shape: `UninterruptibleMask` over `FlatMap` over `OnExit`, still capturing the acquisition services for the release and still building the release lazily on the release path. This cheapens every bracket rather than special-casing one shape. After the change the mask/bind/scope sites collapse to 504 sampled bytes per step (0.31× Effect's 1,624), and the 2.00× timing gap with non-overlapping ranges becomes 1.08× and 1.21× with overlapping ranges. The CPU profile puts Quill samples in `advance`, `run` and scope cleanup and Effect samples in `runLoop`, `evaluate` and `getCont`, at the same magnitude.

Semantics did not change: `node --test runtime/js/*.test.js` passes 130 tests, and the Go conformance suite passes. Release-once on all four exit paths, nested inner-then-outer release, lazy release construction, and release after a parked-use interrupt are covered by the existing scope and provide tests, including the brackets forked directly on a `Scheduler` with no root scope, which the old scope-per-bracket code needed and the new code does not.

One behaviour did change, and it matches Effect 4: at HEAD the bracket use ran inside a private scope, so a fiber forked with `ForkScoped` inside the use died with the bracket; now it shares the enclosing scope, outlives the bracket, and dies with the outer scope. A new scope test pins this: the release observes the scoped child still parked, and the outer close interrupts it. (The same test against HEAD observes the child already finished at release time.)

The emitted shape is not the `AcquireUseRelease` row. The emitter compiles Quill's acquireRelease to `Scoped(FlatMap(AcquireRelease(...), use))`, so `acquire-release-scoped` in `bench/programs.mjs` and `bench/interleaved-runtime.mjs` measures N=8,000 sequential iterations of that shape against `Effect.scoped` over `Effect.acquireRelease` with the same use. It is not a loss interleaved — 0.66× Effect in two runs, 45.25/42.91 ms against 68.86/64.86 ms — so it closed with these numbers and no code or allocation profile was needed. The existing `acquire-release` row and its fix stand unchanged.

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

The laptop is noisy, so one run is not a verdict. Between two earlier sequential runs, the Quill sequencing-flatmap median moved from 28 ms to 69 ms, and service-lookups from 70 ms to 94 ms. Treat a sequential table as one observation under these conditions, and confirm a gap with an interleaved run.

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
not a general claim about the runtime: it prices the shape design.md#host-drives-scheduler changes, which is
one host wait per fiber step.

The benchmark no longer polls. `bench/programs.mjs` adopts each host promise with
`Adopt`, and `qRun` awaits `Run` for every workload.

For the run recorded in RESULTS-run.md, Effect's 100,000-step FlatMap chain measured 19.49 ms and Quill's 61.48 ms. For generator sequencing, Effect.gen measured 10.47 ms and the local Quill generator driver 178.71 ms. This pairs each runtime shape with its Effect counterpart and separates generator overhead from FlatMap-chain construction. For 10,000 resolved host promises, Quill measured 24.30 ms versus Effect 4 at 6.01 ms, including the runtime's explicit scheduler-wakeup harness. These microbenchmarks do not establish application performance parity; the realistic case is a service/failure/sequencing shape, not the playground runner itself. Given the run-to-run movement noted above, these numbers are signals for follow-up measurement rather than a runtime decision.

## Generator and sequencing profile

Command: `node --expose-gc bench/profile-generator.mjs`. It runs five warmups and 31 samples per runtime and workload, for 100,000 steps. It reports the median and range for generator sequencing, FlatMap sequencing, and the recursive Effect loop. This focused command avoids compiling the 20,000-step module used by `bench/run.mjs`.

The latest run measured generator sequencing at 13.26 ms for Effect.gen and 17.17 ms for Quill gen (1.29×). This is within the design.md#runtime-performance limit of 1.5×. FlatMap sequencing measured 20.12 ms for Effect 4 and 26.55 ms for Quill. The recursive Effect loop measured 27.11 ms for Effect 4 and 21.66 ms for Quill.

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

`node --expose-gc bench/concurrency.mjs` compares `ForEach(Bounded(16), ...)` with Effect 4 `Effect.forEach(..., { concurrency: 16 })`. Both process the same 10,000 integers and check the sum `50,005,000`. Two rows: sync `Succeed` / `Effect.succeed` (Effect's `succeed` is already an Exit, so this row never forks on either side after Quill's sync path), and parked `Adopt(Promise.resolve)` / `Effect.promise` (a real concurrency window). Node v24.5.0; Intel Core i7-8665U; five warmups and 15 alternating timed samples per runtime; each cell is the median and observed range of one run. Three consecutive runs on 2026-10-14 after the single-park parent:

| workload | Quill median ms (three runs) | Effect 4 median ms (three runs) | Quill / Effect (median of medians) |
|---|---:|---:|---:|
| sync Succeed, Bounded 16 | 3.57, 3.38, 3.22 | 2.31, 2.53, 2.29 | 1.41× |
| parked Promise, Bounded 16 | 22.76, 20.62, 24.46 | 24.68, 25.66, 25.32 | 0.90× |

`runParallel` matches Effect 4 `iterateConcurrent` in two layers. A value or failure program is recorded without a child fiber; a short child runs on this turn through `spawn` + `run`. failFast value collection writes the result array directly, as Effect writes `out[index]`. The parent then parks once: child observers call `pump` while the parent stays Suspended, and `resume` fires only with a final program. Interrupt cleanup reads the live active set when the parent is interrupted, instead of rebuilding `InterruptAll` on every wake. Before the sync path, the Succeed row was 16.44 ms against Effect's 1.52 ms (10.8×). After sync inline but before the single-park parent, the parked row was about 2× Effect (~46 ms vs ~23 ms). The Succeed row stays inside the design.md#runtime-performance 1.5× band; the parked row is at parity within run-to-run noise.

## Flat tagged data

`node --expose-gc bench/data.mjs` builds one million constructor values and matches each one, in the old emitted shape (`{ tag, fields, Tag() }`: an outer object, a nested `fields` object and a `Tag` closure per value) and in the flat shape (`{ _tag, ...fields }`; an all-nullary type is a string). Node v26.3.0; two warmups and nine timed samples; each cell is the median. Bytes per value are retained heap after a forced collection, divided by N, and include the 8-byte array slot.

| workload | build ms | match ms | bytes/value |
|---|---:|---:|---:|
| three constructors with fields, old shape | 164.8 | 159.8 | 186.7 |
| three constructors with fields, flat | 133.4 | 39.7 | 50.7 |
| all-nullary type, old shape | 124.6 | 141.3 | 208.0 |
| all-nullary type, string union | 12.9 | 28.0 | 8.0 |

Flat values retain 3.7× fewer bytes and match 4.0× faster. The string union allocates nothing per value. The match site over three field-carrying constructors sees three hidden classes, so it is polymorphic; the flat figure already includes that cost.

## Value union dispatch versus an equivalent ADT

`node --expose-gc bench/union.mjs` compiles the four programs in `bench/union/` with the checker and emitter, then builds one million values through the emitted `make` and matches each through the emitted `score`. A value union is the value itself and a match tests each case's kind (`typeof` for a string, number or boolean, `Array.isArray` for an array, `_tag` for a tagged object; design.md#value-unions). The ADT beside it has the same outcomes as tagged objects. Node v24.22.1; two warmups and nine timed samples; each cell is the median. The match timer starts after the forced collection that reads the heap, so it times only the scoring loop. Source bytes are the emitted text of `score` and of the module without its imports (the module figure includes the two identity functions `paint` and `lift` of the union programs, which the ADT programs lack). Bytes per value are retained heap after a forced collection, divided by N, and include the 8-byte array slot.

| workload | score source bytes | module source bytes | build ms | match ms | bytes/value |
|---|---:|---:|---:|---:|---:|
| `Red`, `Green` (strings) and tagged `A`: union | 214 | 610 | 34.5 | 8.2 | 21.3 |
| the same as an ADT (`Red`, `Green`, `Failed`) | 140 | 478 | 34.5 | 21.7 | 42.7 |
| `int` and `string`: union | 141 | 481 | 29.6 | 13.6 | 8.0 |
| the same as an ADT (`Num`, `Text`) | 116 | 413 | 37.0 | 24.8 | 48.0 |

The table is the third of five runs, on a shared machine (load average 6 to 9). Across the five runs the union matches 2.2 to 3.1 times faster in the first workload (union 7.4 to 8.4 ms, ADT 18.4 to 23.5 ms) and 1.5 to 1.8 times faster in the second (union 13.6 to 14.9 ms, ADT 20.7 to 24.8 ms). An earlier version of the driver started the match timer before the collection, so it counted garbage collection in the match; that bias fell on the ADT, which has more objects, and it inflated the second ratio to 3.4 to 3.6. Bytes per value do not vary between runs: the union retains 2.0 times fewer bytes in the first workload (the string cases allocate nothing) and 6.0 times fewer in the second (a number or a string is the value itself). The cost is source bytes in the match: `score` is 74 bytes (53%) longer in the first workload and 25 bytes (22%) longer in the second, because the kind test is an extra branch and the arms bind the typed value (`const n = v;`). Build time is within noise. The checksums of union and ADT agree.

## Linear array rest workers

The source is `regress/linear-array-workers.quill`. The compiler timing command
was `go test ./program/ -run 'Compiler|Types' -count=1`. Node v26.3.0 ran the
emitted array functions. Each cell below is the median of nine interleaved runs.
The runner makes two warm-up calls before it times each case.

### Compiler test time

Three alternating runs per tree, so neither tree owns a quiet period. The load
column lists the one, five, and fifteen minute averages from `uptime` before
each run. The raw per-run logs are `rest-compiler-measure.log.*`.

| Tree | Run 1 | Run 2 | Run 3 | Load averages by run |
| --- | ---: | ---: | ---: | --- |
| `af62bbd` | 15.9 s | 15.1 s | 18.5 s | 2.42, 2.52, 2.59; 3.51, 2.76, 2.66; 3.70, 2.86, 2.70 |
| Updated | 15.4 s | 16.9 s | 16.0 s | 2.56, 2.54, 2.59; 3.32, 2.75, 2.66; 4.21, 3.04, 2.76 |

Run 1 of the updated tree failed in `TestCompilerTypesRecursionMeasurements/descent`
with `boundary was not repeatable: pass at 8943=false; pass at 8944=false`. That
probe binary-searches the last depth a non-tail structural descent survives, then
re-measures both sides of the boundary, and a depth near the edge of the stack
passes or fails according to what else the process already holds. Run alone six
times in each tree, it passed at 8,943 and failed at 8,944 in five of six runs per
tree, and gave the same non-repeatable message once per tree. The boundary is
8,943 in both trees, so the rewrite does not move it. The other two updated runs
passed, and the later full Go gate passed.

### Emitted array programs

The runner checks the returned value for each case. A trial that produced no
number is counted as failed and never folded into a median. One-minute load
average ranged from 3.31 to 3.68 during these measurements.

| Elements | Operation | HEAD median | Updated median |
| ---: | --- | ---: | ---: |
| 1,000 | sum | 0.637 ms | 0.006 ms |
| 1,000 | map | 4.120 ms | 0.078 ms |
| 1,000 | filter | 1.451 ms | 0.067 ms |
| 1,000 | removeMatching | 3.806 ms | 0.068 ms |
| 10,000 | sum | 37.045 ms | 0.027 ms |
| 10,000 | map | stack overflow, 9/9 runs | 0.477 ms |
| 10,000 | filter | 331.298 ms | 0.631 ms |
| 10,000 | removeMatching | stack overflow, 9/9 runs | 0.471 ms |
| 100,000 | sum | 12,343.4 ms | 0.215 ms |
| 100,000 | map | heap limit, 9/9 runs | 3.332 ms |
| 100,000 | filter | heap limit, 9/9 runs | 3.051 ms |
| 100,000 | removeMatching | heap limit, 9/9 runs | 3.542 ms |

HEAD map and removeMatching at 10,000 elements overflowed the stack in all nine
runs, and every HEAD case at 100,000 aborted with a core dump, which is the
out-of-memory kill of the array copy, not a JavaScript exception.

`removeMatching` is `[h, ...rest] -> if drop(h) then rest else [h, ...go(rest)]`.
Its base case is the rest itself, so every step that keeps an element used to copy
the whole remaining tail: the result is one element shorter than the input, yet
HEAD overflows the heap on it at 100,000. The worker pushes the base case from its
offset and copies nothing. `bench/linear/check-remove-matching.mjs <module>` checks
that on an emitted module, by reading the worker's text and by running it at
100,000 against the source's result. Against the updated module it passes; against
the HEAD module it reports the slice, the dead rest binding, and the missing
offset push.

Compile the source with `bench/linear/emit.go` from each tree, then pass both
modules and `bench/linear/run.mjs` to `bench/linear/measure.sh` to repeat the
matrix and `bench/linear/summarize.sh` to reduce the log to the table.

### Emitted size

`TestEmitCorpusMetrics` reports 52,651 bytes for the existing corpus and 4,107
bytes for the new regression program, 56,758 bytes together. Both report 668
helper references and maximum nesting depth 19. The existing corpus grew by 626
bytes at `af62bbd`, and `program/compiler/types/types.quill` accounts for most of
it: nine of its functions now compile to module-level workers, and each worker's
wrapper is one line where the body used to be one function.

The emitted types.quill is 86,026 bytes at HEAD and 89,354 after the rewrite.

Dropping the eager rest binding left one `.slice(` in the emitted types.quill, in
`entriesMatch`, which is the one function the rewrite does not take: it reads its
scrutinee `a` at `arrayLen(a)`, so the worker would have no single array to walk.
`removeMatching` and `removeEntry` hold none.

### Unsupported array sites

`internal/emit/testdata/linear-optimization-sites.txt` pins the remaining
recursive rest sites in `program/compiler/types/types.quill` and
`program/geometry/*.quill`. One site remains, in `entriesMatch`: the reason is
that the scrutinee parameter is read outside the match scrutinee, at
`arrayLen(a)`, so the worker has no single array to walk. The geometry files have
checker diagnostics, so their functions are inventoried but not run; none of them
holds a site.

## Stack-safe recursion

[design.md#stack-safe-recursion](doc/design.md) (lines 830–861) chooses a stack-safety strategy for pure non-tail
recursion by measurement. Three candidates were measured in `bench/recursion/`: the
**state machine** (defunctionalised continuations, design.md#stack-safe-recursion's first candidate), **retry-on-overflow**
(plain recursion retried on the state machine, design.md#stack-safe-recursion's second candidate), and a **depth
counter** (counter + iterative slow path, the basic Stopify shape without heap frame capture).
A fourth candidate — Stopify capture (frames saved to the heap via exception unwind, Baxter et
al. PLDI 2018) — was not built: item 2 showed the retry's try/catch is reliable in all three
engines, so item 3's gate ("only add c-capture.mjs if item 2 shows catch unreliable") did
not fire.

### Candidates

| Candidate | Mechanism | Shallow cost | Overflow behaviour |
|---|---|---|---|
| Baseline (plain recursion) | six mutually recursive functions, one frame per level | 1× | overflows at the host limit |
| Mechanical machine | one switch driver and tagged continuation frames, directly translated from baseline | see correction run | never overflows |
| Hand-optimised machine (`c-cps.mjs`) | stages merged and builder rewritten as a bottom-up loop | upper bound only | never overflows |
| Retry-on-overflow | baseline wrapped in try/catch at entry; on overflow runs the hand-optimised machine | one extra entry frame | catches any overflow, re-runs on the machine |
| Depth counter | counter per function; past LIMIT runs an iterative slow path | increment + compare + try/finally per call | switches to slow path before overflow in measured engines |

The harness models the unifier's consumer (a six-stage descent with post-processing, 6 frames per
level) and builder (one frame per level, one allocation constructed on return). See
`bench/recursion/chain.mjs` for the shapes.

### Node timing

`bench/recursion/measure.mjs`. Node v26.3.0 on the same Intel Core i7-8665U laptop as the
runtime benchmarks above. Interleaved median of 9 rounds, 3 samples per round; load average at
start 0.71, 0.77, 1.47. Correctness gated before timing — every cell is checked against the
baseline's accumulator hash (`h`) and level count. At depths where the baseline overflows, the
cell is marked with an em-dash. The retry cell times the failed plain attempt plus the machine
rerun, because that is the call the entry makes.

The baseline overflows at 4,312 levels on the consumer (6 frames per level = 25,872 frames)
and 10,429 on the builder (1 frame per level).

#### consumerAgree (six-stage descent with post-processing)

| Depth | Baseline | Retry | State machine | Depth counter |
|---|---:|---:|---:|---:|
| 300 | 0.023 (0.022–0.037) | 0.026 (0.022–0.043) | 0.020 (0.019–0.033) | 0.025 (0.024–0.063) |
| 2,000 | 0.152 (0.149–0.322) | 0.163 (0.149–0.196) | 0.142 (0.133–0.175) | 0.130 (0.113–0.211) |
| 20,000 | — | 2.403 (2.326–2.757) | 1.543 (1.439–2.048) | 1.150 (1.092–1.670) |
| 200,000 | — | 19.169 (17.279–20.673) | 17.539 (16.857–20.288) | 12.401 (11.951–12.571) |

At shallow depths the state machine is already faster than baseline (0.87× at 300, 0.93× at
2,000). The depth counter overtakes it at overflow depths (0.75× at 20,000, 0.71× at 200,000)
by iterating only the levels past its LIMIT (400). The retry re-runs the failed attempt first:
1.56× the state machine at 20,000, narrowing to 1.09× at 200,000 as the machine run dominates.

#### consumerRefuse (six-stage descent with mismatched leaf)

| Depth | Baseline | Retry | State machine | Depth counter |
|---|---:|---:|---:|---:|
| 300 | 0.022 (0.022–0.029) | 0.026 (0.022–0.035) | 0.020 (0.019–0.028) | 0.027 (0.024–0.043) |
| 2,000 | 0.152 (0.147–0.218) | 0.163 (0.147–0.217) | 0.134 (0.128–0.155) | 0.115 (0.112–0.190) |
| 20,000 | — | 2.389 (2.305–2.628) | 1.522 (1.365–1.830) | 1.147 (1.103–1.311) |
| 200,000 | — | 17.201 (15.948–18.981) | 16.259 (15.213–17.730) | 11.879 (11.689–13.464) |

Same pattern as consumerAgree.

#### build (one frame per level, objects constructed on return)

| Depth | Baseline | Retry | State machine | Depth counter |
|---|---:|---:|---:|---:|
| 300 | 0.004 (0.003–0.004) | 0.003 (0.003–0.006) | 0.001 (0.001–0.001) | 0.004 (0.004–0.005) |
| 2,000 | 0.024 (0.023–0.056) | 0.029 (0.023–0.041) | 0.007 (0.006–0.008) | 0.027 (0.026–0.031) |
| 20,000 | — | 0.874 (0.807–1.063) | 0.073 (0.070–0.100) | 0.098 (0.095–0.189) |
| 200,000 | — | 1.744 (1.574–1.903) | 0.835 (0.774–0.924) | 0.850 (0.805–0.870) |

The state machine is 4× faster than baseline at depth 300 (0.001 ms vs. 0.004 ms, ratio 0.25×).
This is the same algorithm — both build a chain of N nested `{ t:'F', d:BOOL, c:... }` nodes over
INT, verified by `builderOk` — but the state machine uses a loop while baseline uses recursive
calls. The 4× gap is the cost of frame allocation and return-address management on every level:
at depth 300 the baseline performs 300 function calls; the state machine performs zero. The
baseline build is not quadratic copying or any other algorithm; no harness fix is needed.

At 20,000 the retry pays the full failed attempt (10,429 levels of recursion before the machine
restarts) for 11.97× the state machine. The depth counter switches at its LIMIT and stays within
1.34×, converging to 1.02× at 200,000.

#### Speed summary

At shallow depths (ratio vs. baseline, where baseline runs):

| Candidate | consumerAgree 300 | consumerAgree 2,000 | consumerRefuse 300 | consumerRefuse 2,000 | build 300 | build 2,000 |
|---|---|---|---|---|---|---|
| Retry | 1.13× | 1.07× | 1.18× | 1.07× | 0.75× | 1.21× |
| State machine | 0.87× | 0.93× | 0.91× | 0.88× | 0.25× | 0.29× |
| Depth counter | 1.09× | 0.86× | 1.23× | 0.76× | 1.00× | 1.13× |

At overflow depths (ratio vs. state machine, since baseline overflows):

| Candidate | consumerAgree 20,000 | consumerAgree 200,000 | consumerRefuse 20,000 | consumerRefuse 200,000 | build 20,000 | build 200,000 |
|---|---|---|---|---|---|---|
| Retry | 1.56× | 1.09× | 1.57× | 1.06× | 11.97× | 2.09× |
| Depth counter | 0.75× | 0.71× | 0.75× | 0.73× | 1.34× | 1.02× |

The hand-optimised CPS upper bound is faster than baseline at every shallow depth. The depth
counter is faster than that upper bound at overflow depths but slower at some shallow depths.
The retry is slower than baseline at shallow consumer depths and far slower at overflow depths
where the failed attempt dominates. These statements describe the earlier hand-optimised run;
the mechanical correction run follows below.

### CORRECTION ROUND 1: mechanical machine

`c-machine.mjs` translates the baseline call stages into switch states. Each non-tail call saves
its live values in a tagged frame; one value register carries returns. The builder also uses
tagged frames and constructs each node while unwinding. It does not merge stages or replace the
builder with a bottom-up loop. `c-cps.mjs` remains the hand-optimised upper bound. The earlier
measurements above stand for that upper bound. The correction run adds the mechanical candidate
beside baseline, retry, CPS and depth counter.

Node v26.3.0, Intel Core i7-8665U, interleaved median of 9 rounds and 3 samples per round.
Load average: 2.92/3.25/3.26 at start and 2.95/3.24/3.26 at end. Ratios are against the
contemporaneous baseline at shallow depths, and against the hand-optimised machine at overflow
depths. Values are milliseconds, with min–max in parentheses.

| Workload / depth | Baseline | Retry | Hand CPS | Mechanical machine | Depth counter |
|---|---:|---:|---:|---:|---:|
| consumerAgree 300 | 0.033 | 0.033 | 0.029 | 0.030 | 0.038 |
| consumerAgree 2,000 | 0.235 | 0.221 | 0.198 | 0.210 | 0.180 |
| consumerAgree 20,000 | overflow | 3.314 | 2.058 | 2.219 | 1.611 |
| consumerAgree 200,000 | overflow | 24.916 | 21.875 | 27.825 | 16.659 |
| consumerRefuse 300 | 0.032 | 0.033 | 0.028 | 0.032 | 0.036 |
| consumerRefuse 2,000 | 0.216 | 0.228 | 0.183 | 0.213 | 0.171 |
| consumerRefuse 20,000 | overflow | 3.161 | 1.900 | 2.323 | 1.574 |
| consumerRefuse 200,000 | overflow | 22.341 | 20.497 | 27.343 | 16.376 |
| build 300 | 0.005 | 0.005 | 0.001 | 0.004 | 0.006 |
| build 2,000 | 0.035 | 0.041 | 0.009 | 0.027 | 0.039 |
| build 20,000 | overflow | 1.201 | 0.097 | 0.288 | 0.134 |
| build 200,000 | overflow | 2.088 | 1.017 | 4.318 | 1.108 |

The mechanical machine is not slower than baseline at the measured shallow depths. Consumer
results are equal or modestly faster, while build is faster. At overflow depths it is slower
than the hand-optimised upper bound, especially for build. This makes the earlier hand-machine
recommendation invalid as an emitter choice; the correction data does not choose among the
mechanical machine, retry, or plain recursion with the `rec` marker and warning.

The correction run also gives the required shallow costs for the other options:

| Candidate / workload | 300 | 2,000 |
|---|---:|---:|
| Retry / consumerAgree | 1.00× baseline | 0.94× baseline |
| Retry / consumerRefuse | 1.03× baseline | 1.06× baseline |
| Retry / build | 1.00× baseline | 1.17× baseline |
| Depth counter / consumerAgree | 1.15× baseline | 0.77× baseline |
| Depth counter / consumerRefuse | 1.13× baseline | 0.79× baseline |
| Depth counter / build | 1.20× baseline | 1.11× baseline |
| Plain recursion with `rec` warning path | 1.00× baseline | 1.00× baseline |

### Browser reliability

`bench/recursion/reliability.mjs` via Playwright 1.63.0, headless Chromium (V8), Firefox
(SpiderMonkey), and WebKit (JavaScriptCore). The page script measures overflow depth, runs 1,000
caught-overflow repetitions, tests catch reliability inside deep callees and builtin callbacks,
checks post-overflow correctness, and verifies try/finally unwinding.

#### Overflow depth per engine

The harness has two frame shapes: the six-stage consumer (6 frames per level) and the builder
(1 frame per level).

| Engine | Consumer boundary | Builder boundary |
|---|---:|---:|
| V8 (Chromium) | 4,279 | 12,404 |
| SpiderMonkey (Firefox) | 13,008 | 23,417 |
| JavaScriptCore (WebKit) | 5,119 | 49,151 |

V8 has the smallest consumer stack; SpiderMonkey the largest. The depth counter's LIMIT (400
levels, 2,400 frames for the consumer) sits well below every boundary. Engine elapsed time:
V8 4.4 s; SpiderMonkey 33.9 s; JavaScriptCore 11.5 s. Load: V8 0.59/0.70/1.56; SpiderMonkey
1.25/0.87/1.58; JavaScriptCore 1.21/0.87/1.57.

#### Catch reliability — 1,000 repetitions

| Engine | Consumer caught | Consumer correct | Builder correct | Consumer test depth | Builder test depth |
|---|---|---|---|---|---|
| V8 | 1000/1000 | 1000/1000 | 1000/1000 | 12,837 | 37,212 |
| SpiderMonkey | 1000/1000 | 1000/1000 | 1000/1000 | 39,024 | 70,251 |
| JavaScriptCore | 1000/1000 | 1000/1000 | 1000/1000 | 15,357 | 147,453 |

Every engine caught the overflow on the first try, 1,000 out of 1,000, with zero errors. Test
depths are 3× the measured boundary (with doubling if needed) to confirm overflow after JIT
warmup. Load at start of run is in the table above.

#### Catch location reliability

| Scenario | V8 | SpiderMonkey | JavaScriptCore |
|---|---|---|---|
| Deep callee (recursive descent) | ✓ | ✓ | ✓ |
| Inside Array.prototype.map callback | ✓ | ✓ | ✓ |
| Inside Array.prototype.sort callback | ✓ | ✓ | ✓ |
| Inside a getter | ✓ | ✓ | ✓ |

All three engines catch the overflow in every callback context. The retry candidate inherits
this reliability: its try/catch wraps the entire group entry, so it fires whether the overflow
originates in the group's own recursion or in a callback the group invokes.

#### Post-overflow correctness

After a caught overflow, the engine runs normal code:

| Check | V8 | SpiderMonkey | JavaScriptCore |
|---|---|---|---|
| Integer arithmetic (1+2=3, 10×10=100, …) | ✓ | ✓ | ✓ |
| Shallow consume (depth 300) | ✓ | ✓ | ✓ |
| Shallow build (depth 200) | ✓ | ✓ | ✓ |
| Recursive Fibonacci(20) = 6765 | ✓ | ✓ | ✓ |

#### try/finally unwinding (2d)

| Engine | Overflow caught | State correct | Final state |
|---|---|---|---|
| V8 | ✓ | ✓ | 0 |
| SpiderMonkey | ✓ | ✗ | 1 |
| JavaScriptCore | ✓ | ✓ | 0 |

This test declares a local `state` at 0, defines `recWithFinally(n)` that increments `state` before
the try and decrements it in a `finally`, then calls it at depth 200,000 (far past every engine's
boundary). When the stack overflows, the engine unwinds the frames; each frame's finally should
decrement `state`, returning it to 0. V8 and JavaScriptCore run every finally block during the
unwind — `state` ends at 0. SpiderMonkey leaves `state` at 1, which implies one unmatched
increment. The test does not identify which frame's `finally` did not run; the cause is
unexplained.

**What this means for the retry candidate:** nothing. The retry candidate uses try/catch at the
group entry (the shallowest frame), not try/finally on every frame. When overflow happens deep in
the recursion, the engine unwinds back to the entry's try/catch, which catches the error and runs
the state machine. There are no finally blocks to skip. This is confirmed in the measurements:
the retry's `catch1000` test shows 1000/1000 caught and correct in SpiderMonkey, including in
Array.map and sort callbacks and getters. The try/finally issue is relevant only to the depth
counter candidate, which uses try/finally on every frame to maintain its depth counter. The
depth counter's LIMIT (400 levels) is below every measured boundary, so the slow path should
switch before overflow — but the finding shows the mechanism is unsound if overflow does occur,
and design.md#stack-safe-recursion requires no overflow on any host (including smaller-stack hosts like Safari that were
not measured here).

### Byte sizes

`bench/recursion/bytes.mjs` emits one recursive group (two mutually recursive functions) in each
candidate's style. Shared helpers in a real emitter are counted once per module; these are
per-group numbers that exclude that sharing.

| Candidate | Bytes per group | vs baseline |
|---|---:|---:|
| Baseline (plain recursion) | 113 | 1.0× |
| State machine (CPS) | 304 | 2.69× |
| Mechanical machine | 749 | 5.63× matching 133-byte non-tail baseline |
| Depth counter | 502 | 4.44× |
| Retry-on-overflow | 606 | 5.36× |
| Closure trampoline | 337 | 2.98× |
| TRMC builder | 322 | 2.85× |

The hand-optimised machine's per-group cost is 304 bytes, from `bytes.mjs`'s one-group sample.
Its corpus impact is unmeasured: the "+7% on the corpus, +31% on a recursion-heavy module" figures
that an earlier version of this file carried have no derivation in the repository or in prog, and
doc/design.md no longer carries them. The mechanical driver's consumer proxy is 749 bytes against a
matching non-tail baseline of 133 bytes. Its plus-half proxy budget is 194 bytes, so this sample
exceeds the budget. The machine builder proxy is 381 bytes against the 107-byte plain builder.

### Decision: bounded is opt-in, and the machine stays rejected

[doc/design.md#stack-safe-recursion](doc/design.md) makes the stack-safe fragment opt-in: `let bounded`
covers tail groups as one driver loop, and every other recursive call
uses the JavaScript stack, as in OCaml. Tail-modulo-constructor calls are refused, not driven:
the emitter has no machine for them. The mechanical machine stays rejected on size: at parity on
execution it doubles the compressed bundle (below). The mutual tail driver was measured at +5.9% gzip
on `types.quill` (13,666 to 14,469 bytes, `gzip -9 -n -c`), which is why the promise is opt-in rather
than the default.

| Candidate | Depth 300 cost vs baseline | Depth 2,000 cost vs baseline | Size evidence |
|---|---:|---:|---|
| Mechanical machine | 0.80–1.00× across workloads | 0.77–0.99× | 749 bytes vs 133-byte matched sample; above 194-byte proxy budget |
| Retry | 1.00–1.03× | 0.94–1.17× | 606 bytes in prior emitted-style proxy; above per-group budget |
| Plain code + `bounded` on a tail group | 1.00× | mutual driver +5.9% gzip on `types.quill`; opt-in | never overflows where the checker accepted |

The mechanical machine is equal to or faster than baseline at these shallow depths, but it is
well outside the byte proxy budget and slower than the hand-optimised upper bound at overflow
depths. Retry is reliable in all three browsers and is near baseline at shallow depths, but it
also exceeds the prior per-group proxy budget and pays for failed work at overflow. Plain code
outside `bounded` has no shallow overhead and no added size, and a deep call overflow is a
programmer bug, as it is in OCaml. The choice that settles the production default is
`bounded`, measured above.

### Mechanical machine on a real program

The real measurement is `program/compiler/types/types.quill`, the Quill port of the type
unifier, driven by `TestCompilerTypesUnifierOracle` over 34 unification cases. Node v26.3.0,
load 2.8.

- **Execution is at parity.** Two hundred rounds of the heaviest case (`sharedChain 500`), in
  one process: plain recursion 19.08 s (σ 1.00), the machine 18.60 s (σ 0.72). A CPU profile
  puts the hottest machine function at 1.4% of samples; 72% is the runtime's structural hashing
  in `data.js` (`compositeData` 49%, `hashTokens` 15%, `dataTokens` 7%).
- **Size, on the whole corpus.** 104 of 107 modules are byte-identical. Three change:
  `types.quill` 84,222 to 147,911 bytes (+76%), `regress/mutual-functions-accepted.quill` 642 to
  1,167, and `regress/effect-mutual-recursion.quill` 105 to 783. Compressed, `types.quill` is
  12,815 to 27,407 bytes at `gzip -9` and 10,736 to 19,015 at brotli quality 11.
- **Load.** A near-empty case loads its emitted module in 41.5 ms plain and 50.4 ms with the
  machine, and `node --check` shows the difference is not parsing. `types.quill` has 11 groups
  and 202 states.

Decision: the mechanical machine is rejected on size. Execution is at parity, so its only
effect is to double the compressed bundle, against `doc/design.md#speed-and-size-first`. See
`doc/design.md#stack-safe-recursion`.

### The emit corpus, measured in the emitted code

The design record's corpus number ("39 of 50 recursive groups emit with no self call",
`doc/design.md#stack-safe-recursion`) comes from `go run ./bench/cmd/recursion`.

The command asks two questions and keeps them apart. A group is **recursive** when one member calls
another (`checker.Program.RecursiveGroups`), which is a fact about the checked tree. Among those, a
group is **still on the stack** when its members still call each other in the emitted JavaScript,
which is a fact about the emitted text. Scoring every top-level group would count the program's
constants and plain functions as groups saved from the stack, so it is not done: the two flat
numbers would have read 518 groups and overstated coverage by an order of magnitude.

- 50 recursive groups; 39 emit with no self call; 11 still call themselves, 139 calls.
- Of the 11, 9 are in `program/compiler/types/types.quill`; the other two are the regress
  exercises `mutual-functions-accepted.quill` (f,g) and `effect-mutual-recursion.quill`
  (down,up).
- The 9 in the target program are: post-work groups that need a frame stack for full safety
  (`unify` 15 members / 41 calls, `print` 6 / 23, `entriesMatch` cycle 9 / 21, `resolve` 9 / 16,
  `adjust` 6 / 13, `freshRow` 2 / 2), a mirror-constructor builder (`instantiate` 3 / 8 →
  TMC), a register walk (`register` 5 / 10), and one string accumulator (`stones`).

### The mutual tail driver, measured on the program that uses it

`split` (3 members) and `constrain` (2) are the target program's mutual tail groups. Marking
all five declarations `let bounded` moves both off the stack: 11 recursive groups still
calling themselves (down from 13), 139 self calls (down from 147).

The reproducible measurement uses the portable runtime specifier, so the import
line is identical in both modules. The baseline source is the current
`program/compiler/types/types.quill` with only the five `let bounded` bindings
reread as `let rec` (verified by diff: five changed lines, no other difference):

```
sed 's/let bounded/let rec/g' program/compiler/types/types.quill > /tmp/types-unbounded.quill
go run ./bench/cmd/emit program/compiler/types/types.quill /tmp/types-bounded.mjs ./runtime.mjs
go run ./bench/cmd/emit /tmp/types-unbounded.quill /tmp/types-unbounded.mjs ./runtime.mjs
gzip -9 -n -c /tmp/types-bounded.mjs | wc -c     # 14469
gzip -9 -n -c /tmp/types-unbounded.mjs | wc -c   # 13666
```

| | raw | gzip -9 -n -c |
|---|---|---|
| before (`let rec`) | 88,346 | 13,666 |
| after (`let bounded`) | 93,257 | 14,469 |
| cost | +4,911 (+5.6%) | +803 (+5.9%) |

The cost is 803 bytes of gzip for two groups, about 402 bytes a group, and it is the whole
module's cost because the driver is written per group into one file. The keyword is opt-in for
this number: `design.md#speed-and-size-first` puts speed and size before the shape of the
emitted source, and a program that does not write `let bounded` pays none of it.

This supersedes three earlier figures, kept here as labeled history: +3.9%, which came
from the unwired prototype; +6.4% (+826 bytes), an earlier superseded measurement with
different recorded compression numbers; and +6.5% (+827 bytes on 84,153/89,000 raw,
12,774/13,601 gzip), the pre-protocol-correction figure. The one-byte delta from +826 to +827 had no
demonstrated cause — a current absolute-specifier remeasurement is also +6.5% — so no cause
is claimed for it. The current +803 remeasures both sides with the protocol-correction emitter; the measured
driver emits one function over the union of its parameters with a tag switch, a `continue` per
jump, and one wrapper per member:

```js
const $rec2 = ($tag1, $p0) => {
  for (;;) {
    switch ($tag1) {
      case 0: { if ($p0 === 0) { return 1; } else { $tag1 = 1; const $arg3 = $p0 - 1; $p0 = $arg3; continue; } }
      case 1: { if ($p0 === 0) { return 0; } else { $tag1 = 0; const $arg4 = $p0 - 1; $p0 = $arg4; continue; } }
    }
  }
};
export const isEven = (n) => $rec2(0, n);
export const isOdd = (n) => $rec2(1, n);
```


The sweep is a diagnostic command, not a test: it prints counts and compares nothing, so a
change in the numbers is a change to measure, not a failure. Run it with `-v` to list the groups
still on the stack, or pass a file to measure one source.

## Decider cost on the corpus

Command: `go run ./bench/cmd/decider`. It parses the 223-file regress corpus once,
then times `checker.CheckAll` over a warmup and nine samples and reports the median
milliseconds per full check. The decider is the only code the slice changes, so the
difference between a run before and after the change is the decider's added cost:
congruence closure plus the equality/difference-bound exchange.

Measured on a loaded shared machine (load average ~7 while other slices ran).

| Version | Median ms per full check (range over runs) |
|---|---:|
| before (syntax-only `Entails`, commit e06cedd) | 164 (148–187) |
| after (congruence closure and the bound exchange) | 137 (106–169) |

The runs did not resolve any added cost. The corpus rarely uses equality, so
this is not a measurement of equality-heavy programs (design.md#refinement-decider).

## FFI boundary: explicit entry forms against the marked call

This section measures the boundary that the foreign-import slices built. The baseline
is commit `0ce4f63`, the tree before the `effect` marker, Perform and the callback
dispatcher were removed. HEAD is `9ffa829`. The baseline is built from `git archive`
into a scratch folder; the shared checkout is never switched. Each timing script builds
both compilers, compiles the same program shape with each, and alternates the order of
the variants on every sample. All timings use 3 warm-up samples and 21 timed samples.
A median is the middle sample. Ranges are minimum–maximum.

Machine for every measurement below: Intel(R) Core(TM) i7-8665U CPU @ 1.90GHz,
Linux 7.0.9-arch1-1, Node v24.22.1 (`/usr/local/bin/node`; the older sections ran on
Node 26.3.0, so only compare numbers inside this section). Other agents ran on the
machine during the runs: load average at the start was 4.0 to 4.4 (1 minute). One run is
not a verdict; a gap smaller than the spread of its samples is not a result.

### 1. Source size of the webgl example

Command: `node bench/ffi-webgl-lines.mjs`

| File | Tree | Physical lines | Code lines | Bytes |
|---|---|---:|---:|---:|
| main.quill | 0ce4f63 | 188 | 172 | 7,161 |
| main.quill | HEAD | 188 | 172 | 7,608 |
| bindings.quill | 0ce4f63 | 64 | 61 | 3,501 |
| bindings.quill | HEAD | 64 | 61 | 3,035 |

Line counts do not change: the migration rewrites 63 lines in place (63 added, 63
deleted). A code line is a line with something other than whitespace and a `--` comment.
What each rewritten line is for:

| Rewritten line is | Lines |
|---|---:|
| `main.quill`: a host call wrapped in `sync(() -> ...)` | 36 |
| `main.quill`: the closing line of a wrapped multi-line call (`getContext`) | 1 |
| `main.quill`: `nextFrame` wrapped in `promise(() -> ...)` | 1 |
| `bindings.quill`: a signature that lost its `Effect<never, never, ...>` wrapper | 25 |

The example adds no runner: no line uses `makeRunner`, `runWith` or `forkWith`. It never
hands a callback to the host, because its frame loop waits on the `nextFrame` Promise.
Bytes: `main.quill` grows by 447 (every wrapped call gains `sync(() -> ` and `)`),
and `bindings.quill` shrinks by 466, so the pair is 19 bytes smaller.

### 2. Cost of one host call

Command: `node --expose-gc bench/ffi-host-call.mjs`

A Quill loop binds 10 host calls per iteration, 10,000 iterations (100,000 calls). The
host function returns `int`. At HEAD each call is `sync(() -> bump(i))`; at the baseline
it is the marked call `bump(i)` (Perform), the member typed
`int -> Effect<never, never, int>`. The control is the same loop with a pure Quill call,
`ok(id(i))`, in place of each host call. Each sample times call loop and control loop in
turn; the figure is the paired difference of the same sample. A difference is resolved
only when all 21 samples have the same sign.

| Tree | Form | Call loop, ms (range) | Control loop, ms (range) | Per call, ns: paired difference to the control |
|---|---|---:|---:|---|
| 0ce4f63 | marked call (Perform) | 58.98 (54.42–78.81) | 42.13 (35.69–57.38) | 174 (101–408; 21 of 21 above zero) |
| HEAD | `sync` | 46.55 (42.26–58.05) | 39.77 (32.44–50.12) | 80 (-58–256; 16 of 21 above zero), not resolved |

Perform minus `sync`, per call, paired by sample: 108 ns (-144–309; 19 of 21 above
zero), not resolved. **No difference resolved** between Perform and `sync`. Only one
cost is resolved: the marked call costs about 174 ns more than a pure Quill call, in all
21 samples. The cost of `sync` over a pure call is not resolved. An earlier run of a
cruder script (one call per iteration, 1.5 µs of loop per call) did not resolve either.

### 3. The cost of binding a Promise

Command: `node --expose-gc bench/ffi-promise.mjs`

10,000 serial resolved Promises. Each variant is timed beside a matched control: the same
program with the Promise step replaced by a value step (`ok(i)` in a compiled loop;
`Succeed` in the runtime chain; `Effect.succeed` in Effect 4). The figure is the paired
difference per Promise. The first two rows use `qAsync` and `eAsync` from
`bench/programs.mjs`, the workloads behind the 10.73 ms and 14.16 ms in
design.md#host-drives-scheduler. The compiled rows are Quill loops that add, decrement,
test and recurse around each step.

| Variant | Promise loop, ms (range) | Value-step control, ms (range) | Per Promise, µs: paired difference |
|---|---:|---:|---|
| Effect 4 (`Effect.promise`) | 14.73 (11.51–24.15) | 6.70 (2.81–12.60) | 0.958 (0.342–1.409; 21 of 21 above zero) |
| Quill runtime (`Adopt`) | 12.59 (9.86–21.94) | 6.22 (4.93–8.91) | 0.690 (0.289–1.302; 21 of 21 above zero) |
| HEAD `promise` | 32.50 (29.30–51.59) | 20.24 (18.84–33.63) | 1.150 (0.854–2.070; 21 of 21 above zero) |
| HEAD `tryPromise` | 34.68 (27.68–51.14) | 22.29 (19.00–39.27) | 1.240 (0.389–2.711; 21 of 21 above zero) |
| 0ce4f63 marked call | 33.98 (31.23–52.29) | 19.73 (17.39–34.60) | 1.443 (0.946–2.715; 21 of 21 above zero) |

Paired differences between rows, per Promise: Quill runtime minus Effect 4 -0.270 µs (6 of
21 above zero); HEAD `promise` minus the baseline marked call -0.203 µs (5 of 21);
HEAD `tryPromise` minus the baseline marked call -0.195 µs (6 of 21); HEAD `tryPromise`
minus HEAD `promise` -0.116 µs (9 of 21). **None of these resolved.** What the matched
controls show: binding a Promise costs about 0.7 to 1.4 µs more than a value step in every
variant, resolved in all 21 samples; the compiled loops differ from the runtime chain mostly
in the loop around the step (a control of 20 ms against 6 ms), not in the Promise step.
The earlier reading that a compiled loop is "2.4 times the runtime `Adopt` chain" compared
unlike workloads, and it is withdrawn.

### 4. forkWith against the dispatcher

Command: `node --expose-gc bench/ffi-fork.mjs`

The host is node with a fake `requestAnimationFrame` (a microtask), because node has no
rAF. It calls the registered callback once per frame, 10,000 frames in a row. Each call
runs a small Effect: one bound step and one host call. At HEAD the callback is
`t -> forkWith(runner, tick(t))`; at the baseline it is `tick` passed as an
Effect-returning callback, which the dispatcher runs. The host module is the same file
for both. Every sample checks that the host saw all 10,000 host calls.

| Variant | Median ms (range) | Per call, µs |
|---|---:|---:|
| 0ce4f63 dispatcher | 47.19 (40.98–61.05) | 4.72 |
| HEAD `forkWith` | 38.04 (32.72–45.35) | 3.80 |

Dispatcher minus `forkWith`, per call, paired by sample: 0.94 µs (-0.04–2.19; 20 of 21
above zero), **not resolved**: one sample favoured the dispatcher. The medians point to
`forkWith`, and two earlier runs of the unpaired script did too (4.64 against 3.65 µs, and
4.69 against 4.46 µs), but no run here shows it in every sample.

### 5. Bundle size

Command: `node bench/ffi-bundle.mjs`

Method as `bench/cmd/bundle`: esbuild, minified ES2022 module for node, gzip at the
default level. Each entry re-exports only `$run`. The small foreign program is a loop with
one host call per iteration, 1,000 iterations.

| Program | Tree | Minified bytes | Gzip bytes |
|---|---|---:|---:|
| webgl example | 0ce4f63 | 18,356 | 6,195 |
| webgl example | HEAD | 18,608 | 6,287 |
| small foreign program | 0ce4f63 | 12,903 | 4,581 |
| small foreign program | HEAD | 11,929 | 4,274 |

The small program is 974 bytes (7.5%) smaller minified and 307 bytes (6.7%) smaller in
gzip. The baseline bundle held the dispatcher and the member wrapper; I did not isolate
how much of the 974 bytes each accounts for. The webgl example is 252 bytes (1.4%) larger
minified and 92 bytes (1.5%) larger in gzip. A likely cause, from reading the emitted code,
is that each of its 37 `sync` and `promise` thunks emits a closure; this is not a measured
cause, and no experiment separated it from other differences between the two trees. If it
holds, it goes against the size-first rule (design.md#speed-and-size-first) for a program
with many unit-returning calls. A binding module that exports `sync`-wrapped functions
would put one closure per member in place of one per call site; that was not measured.

### 6. What F2 and F3 cover

Command: `node bench/ffi-f3-coverage.mjs`

Part 1. `quill check -json` over the 51 `.quill` files under `program/` and `examples/`
gives F1: 0, F2: 0 and F3: 0 diagnostics. The count is zero because the corpus was
migrated to the entry forms with the rules; it does not show that the rules fire (the
regress cases do). 21 of the 51 files carry a diagnostic of another kind: examples that
are rejected on purpose, and files written ahead of the language. The corpus has 37
entry-form call sites, all in the webgl example.

Part 2. The corpus declares 62 host members: 19 return `unit` (F3 applies), 1 returns a
Promise (F2 applies), 42 return something else, which neither rule checks. Reading the
bindings and their JavaScript, the 42 split into:

- 5 members have a side effect and a non-`unit` result. This is the trust hole of
  design.md#foreign-purity: `getContext`, `createShader`, `createProgram`,
  `createVertexArray` and `createBuffer`. The last four return a new host object on each
  call. `getContext` does not: when a canvas already has a context of that type, it returns
  that context. It stays in this list for its first call, which creates the context and so
  changes the canvas's state; a later call with the same type is repeatable.
- 5 members read host state that other code can change: `canvas`, `getParameter`,
  `getShaderParameter`, `getProgramParameter` and `getUniformLocation`.
- 32 are pure or constants.

The author wrapped all 6 call sites of the 5 side-effecting members in `sync`. The
checker enforced none of them. The 5 readers are called outside `sync`, as the design
allows. Services (`service out : { printLine: string -> unit }`) are outside F3 and
count in neither list.

## quill/stream against a hand-written recursive Effect loop

Command: `node bench/stream.mjs` (1,000,000 elements). Each variant sums 1 to n and
checks the answer. Each sample is a fresh node process that times only the run of the
Effect, so start-up and compilation are not counted; the variant order alternates on
every sample. 1 warm-up and 5 timed samples per variant. Ranges are minimum–maximum.

- `handLoop`: a `let rec` Effect loop that reads and advances a Ref counter once per
  step and adds the value, the work a one-element pull does.
- `streamPerElement`: `Stream.fold(Stream.fromPull(counter), 0, +)`, one element per pull, the
  stream's worst case.
- `streamChunked`: `Stream.fold(Stream.fromArray(range(n)), 0, +)`, every element in one chunk.

Machine: Intel(R) Core(TM) i7-8665U CPU @ 1.90GHz, Linux 7.0.9-arch1-1, Node v26.13.0.
Other agents ran on the machine: load average 23.2 at the start and 27.9 at the end
(1 minute).

| Variant | Median ms | Range ms |
|---|---:|---:|
| handLoop | 12,842 | 9,045–20,506 |
| streamPerElement | 13,365 | 10,747–16,395 |
| streamChunked | 20.6 | 18.5–22.5 |

The two per-element variants overlap, so this run does not resolve a cost of the
stream over the hand loop; one probe run before the harness existed, at load average
about 10, measured 6.3 s for the loop and 12.3 s for the stream, which suggests up to
two times. Both pay a generator per Effect step, and a one-element pull is two steps
(the pull and the consumer's loop). A chunk of 1,000,000 elements pays one step and
one `Array.fold`, about 600 times less than either.
