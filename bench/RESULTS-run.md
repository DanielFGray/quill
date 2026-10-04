# Runtime benchmark results

Generated 2026-10-04T20:30:44.156Z. Node v26.3.0; Effect 4.0.0; CPU Intel(R) Core(TM) i7-8665U CPU @ 1.90GHz; 8 logical CPUs. This full matrix predates the final node changes below. Run with node --expose-gc bench/run.mjs when the emitter compiles.

Each timed sample batches 4 full workloads and reports milliseconds per workload. The batch keeps timed intervals above 10 ms. It includes effect construction and execution; the concurrency case includes scheduler and fiber creation. 2 warmups, 9 samples, median and min–max in ms; forced GC between samples. Heap is heapUsed growth during each batch before collection, divided by 4; it can include garbage not reclaimed during the batch and is a noisy allocation proxy, not total allocated bytes.

Parameters: sequence/loop/services N=100,000; tagged failures N=10,000; unmatched-handler failures N=500 through K=256 handlers; brackets N=8,000; concurrency M=256 fibers × K=256 steps; resolved host promises N=10,000; realistic pipeline N=10,000.

| Program and shape | Parameters | Effect 4 ms (range) | Quill runtime ms (range) | Current emitter/runtime | HeapUsed growth bytes (Effect / Quill) |
|---|---:|---:|---:|---:|---:|
| sequencing-generator | 100000 | 14.01 (12.66–15.17) | 23.73 (20.36–25.50) | — | 374916 / 387370 |
| sequencing-flatmap | 100000 | 24.47 (23.28–28.86) | 25.14 (22.02–28.23) | 3308.21 (2950.54–3517.00) | 8304260 / 5157904 |
| recursive-effect-loop | 100000 | 24.86 (22.43–26.74) | 12.44 (10.70–14.60) | — | 2535116 / 3205844 |
| failure-catch-tag | 10000 | 18.17 (13.76–23.04) | 10.54 (8.78–14.45) | — | 2676798 / 2676294 |
| failure-through-handlers | N=500; K=256 | 147.37 (133.15–195.95) | 201.92 (154.36–341.03) | — | 32717252 / 43284858 |
| service-lookups | 100000 | 102.94 (75.60–117.97) | 51.02 (49.45–60.17) | — | 7606004 / 10267396 |
| acquire-release | 8000 | 19.58 (17.31–27.99) | 33.56 (32.28–50.42) | — | 3263928 / 6047798 |
| concurrency-fibers | 256 fibers x 256 steps | 29.75 (19.42–46.91) | 18.04 (13.48–19.35) | — | 2737612 / 7869068 |
| resolved-promises | 10000 | 16.77 (8.12–25.10) | 11.74 (5.81–28.35) | — | 2350134 / 2688978 |
| realistic-pipeline-shape | N=10,000 (service + tagged failure/catch + sequencing) | 26.54 (22.89–42.71) | 22.08 (15.53–23.84) | — | 6952200 / 1074242 |

## Minified bundle size

| Variant | Bytes | Gzip bytes |
|---|---:|---:|
| D40 flatMap | 10143 | 3700 |
| D40 generator | 10290 | 3751 |
| Effect 4 generator | 85143 | 30575 |
| current emitter | 375612 | 62682 |

## Final interleaved run

Generated 2026-10-04T20:38:55Z with Node v26.3.0 on the Intel Core i7-8665U at 1.90 GHz. The start load average was 6.26, 6.74, 6.66. The run used 9 samples per variant. It alternated variant order for every sample and checked each result against a literal expected value. Times include construction and execution.

Create the HEAD snapshot and run the interleaved benchmark with these commands:

```sh
mkdir -p /tmp/quill-flatmap-head
git archive HEAD runtime/js | tar -x -C /tmp/quill-flatmap-head
QUILL_HEAD_RUNTIME=/tmp/quill-flatmap-head node --expose-gc bench/interleaved-runtime.mjs
QUILL_HEAD_RUNTIME=/tmp/quill-flatmap-head node --expose-gc bench/profile-flatmap-memory.mjs
```

| Workload | Steps | HEAD median ms (range) | Quill median ms (range) | Effect 4 median ms (range) | Quill / Effect |
|---|---:|---:|---:|---:|---:|
| sequencing-flatmap | 100,000 | 31.17 (23.44–79.71) | 16.11 (14.36–25.99) | 36.76 (31.33–46.44) | 0.44× |
| service-lookups | 100,000 | 58.66 (50.03–86.27) | 41.70 (37.65–56.61) | 68.50 (55.19–95.47) | 0.61× |
| resolved-promises | 10,000 | 32.36 (27.88–45.88) | 10.73 (9.12–14.05) | 14.16 (11.81–19.09) | 0.76× |

The host-only controls measured 1.53 ms for 100,000 integer increments, 2.39 ms for 100,000 `Map` lookups, and 1.07 ms for 10,000 serial resolved Promises. The controls show the loop and host operation cost without a runtime.

V8 allocation sampling used a 256-byte interval for one 100,000-step FlatMap chain. HEAD sampled 382 bytes per step, Quill sampled 153, and Effect 4 sampled 170. Quill used 0.90× Effect's sampled bytes per step.

CPU profiles used `node --cpu-prof` with the same interleaved workload. In the service profile, Quill `Fiber.advance` received 102.0 ms of self samples, and the `Service` step received 22.4 ms. Effect `runLoop` received 130.0 ms, while `Context` evaluation and lookup received 4.9 ms and 3.9 ms. The 100,000-lookup host control took 2.26 ms. The current Quill service workload is faster than Effect in the interleaved run. The former service gap came from runtime work around each lookup, especially FlatMap construction and interpretation, rather than the host `Map` read.

In the resolved-Promise profile, Quill `Fiber.advance` received 31.0 ms of self samples and `Run` received 14.0 ms. Effect `runLoop` received 33.1 ms. The host-only Promise control took 1.42 ms. These samples include profile setup and garbage collection. They identify interpreter work, not wall-clock totals. Direct Promise adoption now uses one step and one park node, closes its host-operation count on completion or interruption, and resumes the parked fiber in the Promise callback. This removes the `Callback` to `Suspend` path and its extra scheduled drain.

The full-matrix command was retried at 2026-10-04 20:39 UTC after the final edits. The start load average was 5.30, 6.44, 6.57. It stopped before timing because `go run ./bench/cmd/emit` failed in the shared `internal/checker/checker.go` changes: `item.Binding` is `*syntax.Binding`, but `c.bindName` expects `string`. That file is outside this task's scope. No conformance expectation changed.
