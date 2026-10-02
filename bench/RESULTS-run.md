# Runtime benchmark results

Generated 2026-10-02T23:53:14.069Z. Node v26.3.0; Effect 4.0.0; CPU Intel(R) Core(TM) i7-8665U CPU @ 1.90GHz; 8 logical CPUs. Run with node --expose-gc bench/run.mjs.

Each timed sample batches 4 full workloads and reports milliseconds per workload. The batch keeps timed intervals above 10 ms. It includes effect construction and execution; the concurrency case includes scheduler and fiber creation. 2 warmups, 9 samples, median and min–max in ms; forced GC between samples. Heap is heapUsed growth during each batch before collection, divided by 4; it can include garbage not reclaimed during the batch and is a noisy allocation proxy, not total allocated bytes.

Parameters: sequence/loop/services N=100,000; tagged failures N=10,000; unmatched-handler failures N=500 through K=256 handlers; brackets N=8,000; concurrency M=256 fibers × K=256 steps; resolved host promises N=10,000; realistic pipeline N=10,000.

| Program and shape | Parameters | Effect 4 ms (range) | Quill runtime ms (range) | Current emitter/runtime | HeapUsed growth bytes (Effect / Quill) |
|---|---:|---:|---:|---:|---:|
| sequencing-generator | 100000 | 10.47 (10.00–10.88) | 178.71 (172.81–202.58) | — | 353418 / 11641108 |
| sequencing-flatmap | 100000 | 19.49 (18.79–23.96) | 61.48 (56.17–65.97) | fails to load: RangeError (stack overflow) | 8304260 / 11441628 |
| recursive-effect-loop | 100000 | 19.99 (19.07–24.61) | 11.55 (11.00–12.90) | — | 2495984 / 4267236 |
| failure-catch-tag | 10000 | 13.23 (11.43–13.65) | 6.08 (3.96–8.46) | — | 2672902 / 4962592 |
| failure-through-handlers | N=500; K=256 | 111.55 (106.71–124.98) | 108.76 (102.02–109.68) | — | 11938200 / 28675860 |
| service-lookups | 100000 | 51.76 (49.74–57.50) | 85.49 (80.59–91.42) | — | 7606004 / 24895026 |
| acquire-release | 8000 | 15.01 (13.28–16.73) | 6.88 (6.05–7.82) | — | 3119504 / 8313180 |
| concurrency-fibers | 256 fibers x 256 steps | 17.10 (16.53–19.29) | 15.91 (15.71–16.61) | — | 2731642 / 9687590 |
| resolved-promises | 10000 | 6.01 (4.99–10.29) | 24.30 (22.88–27.22) | — | 2322266 / 3733118 |
| realistic-pipeline-shape | N=10,000 (service + tagged failure/catch + sequencing) | 17.70 (16.55–19.22) | 10.05 (8.81–11.22) | — | 6938374 / 6212828 |

## Minified bundle size

| Variant | Bytes | Gzip bytes |
|---|---:|---:|
| D40 flatMap | 3374 | 1305 |
| D40 generator | 3519 | 1368 |
| Effect 4 generator | 85143 | 30575 |
| current emitter | 621679 | 159322 |
