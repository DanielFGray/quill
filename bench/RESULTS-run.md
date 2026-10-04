# Runtime benchmark results

Generated 2026-10-04T14:06:58.389Z. Node v26.3.0; Effect 4.0.0; CPU Intel(R) Core(TM) i7-8665U CPU @ 1.90GHz; 8 logical CPUs. Run with node --expose-gc bench/run.mjs.

Each timed sample batches 4 full workloads and reports milliseconds per workload. The batch keeps timed intervals above 10 ms. It includes effect construction and execution; the concurrency case includes scheduler and fiber creation. 2 warmups, 9 samples, median and min–max in ms; forced GC between samples. Heap is heapUsed growth during each batch before collection, divided by 4; it can include garbage not reclaimed during the batch and is a noisy allocation proxy, not total allocated bytes.

Parameters: sequence/loop/services N=100,000; tagged failures N=10,000; unmatched-handler failures N=500 through K=256 handlers; brackets N=8,000; concurrency M=256 fibers × K=256 steps; resolved host promises N=10,000; realistic pipeline N=10,000.

| Program and shape | Parameters | Effect 4 ms (range) | Quill runtime ms (range) | Current emitter/runtime | HeapUsed growth bytes (Effect / Quill) |
|---|---:|---:|---:|---:|---:|
| sequencing-generator | 100000 | 12.54 (11.87–13.73) | 21.54 (19.85–27.51) | — | 74372 / 115208 |
| sequencing-flatmap | 100000 | 23.07 (19.80–28.82) | 29.51 (27.98–37.07) | 2452.82 (2270.43–2571.29) | 8304260 / 10786448 |
| recursive-effect-loop | 100000 | 20.49 (18.75–22.15) | 19.13 (17.07–23.57) | — | 2573420 / 48766202 |
| failure-catch-tag | 10000 | 14.49 (10.27–16.94) | 12.80 (9.49–17.09) | — | 2672902 / 14656662 |
| failure-through-handlers | N=500; K=256 | 139.95 (108.21–163.21) | 47.22 (42.46–49.12) | — | 32739446 / 66711182 |
| service-lookups | 100000 | 52.02 (51.38–59.78) | 37.13 (33.96–39.70) | — | 7606004 / 84175862 |
| acquire-release | 8000 | 15.05 (14.24–17.33) | 30.89 (29.90–33.93) | — | 3044908 / 47632344 |
| concurrency-fibers | 256 fibers x 256 steps | 16.41 (15.19–19.87) | 11.31 (10.84–11.72) | — | 2731642 / 26314368 |
| resolved-promises | 10000 | 7.98 (4.52–10.28) | 19.22 (14.78–20.77) | — | 2355506 / 31581798 |
| realistic-pipeline-shape | N=10,000 (service + tagged failure/catch + sequencing) | 19.05 (17.41–21.07) | 14.25 (11.94–16.37) | — | 6918964 / 24311480 |

## Minified bundle size

| Variant | Bytes | Gzip bytes |
|---|---:|---:|
| D40 flatMap | 9724 | 3546 |
| D40 generator | 9871 | 3600 |
| Effect 4 generator | 85143 | 30575 |
| current emitter | 375178 | 62607 |
