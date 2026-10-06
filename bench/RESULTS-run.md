# Runtime benchmark results

Generated 2026-10-04T23:19:35.233Z. Node v26.3.0; Effect 4.0.0; CPU Intel(R) Core(TM) i7-8665U CPU @ 1.90GHz; 8 logical CPUs. Run with node --expose-gc bench/run.mjs.

Each timed sample batches 4 full workloads and reports milliseconds per workload. The batch keeps timed intervals above 10 ms. It includes effect construction and execution; the concurrency case includes scheduler and fiber creation. 2 warmups, 9 samples, median and min–max in ms; forced GC between samples. Heap is heapUsed growth during each batch before collection, divided by 4; it can include garbage not reclaimed during the batch and is a noisy allocation proxy, not total allocated bytes.

Parameters: sequence/loop/services N=100,000; tagged failures N=10,000; unmatched-handler failures N=500 through K=256 handlers; brackets N=8,000; concurrency M=256 fibers × K=256 steps; resolved host promises N=10,000; realistic pipeline N=10,000.

| Program and shape | Parameters | Effect 4 ms (range) | Quill runtime ms (range) | Current emitter/runtime | HeapUsed growth bytes (Effect / Quill) |
|---|---:|---:|---:|---:|---:|
| sequencing-generator | 100000 | 11.50 (10.39–16.19) | 19.59 (17.03–23.69) | — | 384318 / 57360 |
| sequencing-flatmap | 100000 | 19.91 (19.45–24.18) | 11.91 (10.68–13.97) | 2321.37 (2272.24–2398.81) | 8304260 / 7828166 |
| recursive-effect-loop | 100000 | 19.03 (17.60–23.00) | 9.31 (8.07–11.86) | — | 2541674 / 85398 |
| failure-catch-tag | 10000 | 12.14 (9.95–16.77) | 8.55 (7.97–9.12) | — | 2675040 / 2591274 |
| failure-through-handlers | N=500; K=256 | 106.48 (99.58–123.22) | 118.54 (114.74–130.97) | — | 32739958 / 43169646 |
| service-lookups | 100000 | 56.18 (54.43–66.18) | 41.97 (38.42–56.20) | — | 7603580 / 6864612 |
| acquire-release | 8000 | 16.77 (13.75–18.42) | 25.61 (21.67–35.29) | — | 3266788 / 4775120 |
| concurrency-fibers | 256 fibers x 256 steps | 18.32 (17.27–21.41) | 9.82 (8.40–14.88) | — | 2730146 / 2627976 |
| resolved-promises | 10000 | 5.89 (4.80–9.12) | 5.40 (3.23–8.37) | — | 2322266 / 2521692 |
| realistic-pipeline-shape | N=10,000 (service + tagged failure/catch + sequencing) | 18.22 (17.38–18.85) | 11.52 (8.54–13.41) | — | 6930794 / 7086718 |

## Minified bundle size

| Variant | Bytes | Gzip bytes |
|---|---:|---:|
| design.md#type-directed-emission flatMap | 10262 | 3737 |
| design.md#type-directed-emission generator | 10409 | 3787 |
| Effect 4 generator | 85143 | 30575 |
| current emitter | 375733 | 62749 |
