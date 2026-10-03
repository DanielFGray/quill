# Runtime benchmark results

Record update (Node v26.3.0; 3M iterations, median of 9): closed-row literal 37.01 ms, plain JS spread 66.20 ms (1.79×); [benchmark](./record-update.mjs).

## Generated measurements

The timing and bundle size tables in [RESULTS-run.md](./RESULTS-run.md) came from the run dated **2026-10-02 23:53:14 UTC**. Re-run with `node --expose-gc bench/run.mjs`; the runner writes its generated measurements and run metadata to `RESULTS-run.md` and stdout. This file keeps the interpretation and profile analysis.

The laptop is noisy, so one run is not a verdict. Between run 1 and run 2, the Quill sequencing-flatmap median moved from 28 ms to 69 ms, and service-lookups moved from 70 ms to 94 ms. This run measured 61 ms and 85 ms respectively, showing the same variability. Treat the table as one observation under these conditions, not a stable performance conclusion.

## Conditions and limitations

Every timed A and B variant is checked against the same literal expected value. For C, the runner generates a Quill do block with 20,000 succeed steps and compiles it with the current compiler. The emitted module is too deeply nested for Node to load at this size and raises a RangeError (stack overflow); the target A/B workload is N=100,000, so no matched C timing or result is available. The emitter source compiled successfully; this is a runtime module-load failure. C is only exercised for sequencing because no current-emitter fixtures cover the other workloads.

The runtime is single-threaded FIFO and does not time-slice; Effect uses its operation budget and runtime services. Concurrency timings compare 256 logical fibers with Effect's unbounded fiber concurrency, not parallel CPU execution. The runtime API has no join Effect, so the harness runs the scheduler until completion and collects each Fiber exit. Runtime D40 generator driver is local benchmark code because the runtime helper is not implemented yet. Both recursive effect-loop variants completed 100,000 iterations without overflowing. Async runtime timings include a setImmediate-based harness that wakes and re-runs its scheduler; Effect.runPromise owns its event loop.

## Reading the numbers

For the run recorded in RESULTS-run.md, Effect's 100,000-step FlatMap chain measured 19.49 ms and Quill's 61.48 ms. For generator sequencing, Effect.gen measured 10.47 ms and the local Quill generator driver 178.71 ms. This pairs each runtime shape with its Effect counterpart and separates generator overhead from FlatMap-chain construction. For 10,000 resolved host promises, Quill measured 24.30 ms versus Effect 4 at 6.01 ms, including the runtime's explicit scheduler-wakeup harness. These microbenchmarks do not establish application performance parity; the realistic case is a service/failure/sequencing shape, not the playground runner itself. Given the run-to-run movement noted above, these numbers are signals for follow-up measurement rather than a runtime decision.

## Generator profile and steady median

Rechecked the sequencing generator with `node --expose-gc --cpu-prof --cpu-prof-dir=/tmp/quill-ts-f44477-cpu --cpu-prof-name=generator-final.cpuprofile bench/profile-generator.mjs`: five warmups and 31 timed samples per variant. Effect.gen median was 10.08 ms (8.34–10.96; IQR 8.95–10.32). The Quill generator driver median was 138.43 ms (132.12–154.94; IQR 137.09–141.93). This isolated run does not reproduce the earlier 320.90 ms median; the earlier 188–751 ms range was unstable and should be discarded.

The CPU profile's largest runtime sample sites were the qGen generator body at `programs.mjs:20` (1,420 samples), `qYield` at line 16 (1,143), the yielded iterator method at line 17 (1,105), and garbage collection (1,093). `drive` had 106 samples; runtime `FlatMap` had 16. The cost is concentrated in the per-step yielded wrapper/generator protocol and its allocation/collection, not in FlatMap. Effect's 31-sample median is about 9.8 ms; this confirms generators can be fast and isolates the driver shape as the difference.

## Allocation profile for sequencing and realistic pipeline

`node --expose-gc bench/profile-memory.mjs` used V8's allocation sampling (256-byte sampling interval) for one full run of each case. These are sampled allocation estimates, distinct from the noisy retained `heapUsed` deltas in the generated table.

| Program | Effect sampled bytes / step | Quill sampled bytes / step | Quill / Effect | Main allocation sites |
|---|---:|---:|---:|---|
| FlatMap chain, N=100,000 | 170.21 | 357.60 | 2.10× | Quill qChain 241.0 bytes/step; runtime fiber run 104.8 bytes/step; bind 3.57 bytes/step |
| Realistic pipeline, N=10,000 | 2,204.93 | 2,240.96 | 1.02× | Quill user continuation 557.7 bytes/step, FlatMap 402.8, bind 378.8, qRealistic 217.5, Service 177.6, fiber run 142.9, FailCause 53.1, CatchTag 9.0 |

Source-level count for the sequencing chain: each runtime link constructs a FlatMap step record, its runner closure, an Effect wrapper, and the qChain continuation closure (4 objects); when executed, bind pushes one continuation frame and the continuation constructs a Succeed value program and wrapper (3 more). That is 7 objects per step, plus the initial Succeed's 2 objects, before interpreter bookkeeping. Effect's eChain constructs a FlatMap node, continuation, and Succeed node per link (3 per step), with evaluator frames and result objects reflected in its allocation profile.

For the realistic shape, each iteration accounts for about 34 direct runtime objects: 4 outer-chain description objects; 20 objects constructed as the iteration continuation creates Service, FlatMap, Fail, CatchTag, and the nested FlatMap descriptions/closures; then 4 interpreter continuation frames, one service value program, one typed-cause tuple, and two Succeed program/wrapper pairs. This source count includes closures and frames; the sampled profile attributes the resulting bytes primarily to the user continuation and the runtime constructors/interpreter shown above. It is a source accounting, while the byte figures are V8 sampled estimates and vary with V8 object layout.

The runner writes compiler output and the current-emitter bundle entry under a fresh `/tmp/quill-ts-f44477-*` directory and removes that directory on process exit; `bench/generated` is not used or left behind.
