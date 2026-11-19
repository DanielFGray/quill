# A native server runtime: routes, prior art and measurements

Research date: 2026-11-19. Task ts-46a0a1. No compiler or runtime code changed.

Terms used below:

- **Native backend.** A second compiler backend whose output runs as a machine-code
  executable, with no node, bun or `node_modules`. JavaScript stays the backend for
  the browser, the playground and npm interop.
- **Direct style.** Effectful Quill code compiled to ordinary host functions that run
  on a real stack, so `x <- a, b(x)` becomes two calls in sequence. Its opposite is
  the **interpretive encoding** that `runtime/js` uses: an Effect is a data node, and
  a loop in the fiber walks the nodes and keeps continuations in an array
  ([effect.js](../../runtime/js/effect.js), top comment).
- **Uniform representation.** Every value is stored the same way (in Go, as `any`),
  so polymorphic code needs one compiled copy. Its opposite is **specialised
  representation**: an `int` is a machine word, a record is a struct.
- **Spike.** A throwaway prototype under `spike/` that answers one question and does
  not ship. The repository already keeps several (`spike/typelevel`).
- **Measured** means that I ran the command in the [appendix](#appendix-how-to-reproduce)
  on this machine. **Cited** means that a linked source states it.

## Summary

- **Recommendation.** Route (a): emit Go source and use Go's runtime. Fibers are
  goroutines and effects compile in direct style. Do not port the interpretive
  runtime to Go, and do not use a uniform representation for hot data: on these
  workloads, a uniform Go fold used 5 times node's instructions, and the untuned
  interpretive Go runtime this project deleted ran 2.6 to 5.4 times slower than the
  JS runtime on node.
- **What the route gives, measured.** A static hello binary of 1.3 MB starts in a
  median of 5.1 ms and peaks at 3.4 MiB RSS (resident set size). Node running the
  emitted hello takes 72.2 ms and 54.2 MiB. A direct-style effect step costs about
  10 ns, against about 200 ns for the JS runtime on node.
- **What the route costs.** A second emitter (the JS emitter is 11,169 lines and
  writes text from the checked tree, with no intermediate representation). A Go
  runtime kept in agreement with `runtime/js`. The Go toolchain at build time (a cold
  `go build` of hello took a median of 11.2 s). And three decisions, the largest of
  which is goal 2: a multi-core scheduler contradicts
  [design.md#fibers](../design.md#fibers) ("There is one thread, with deterministic
  scheduling"), and the standard library's coordination types assume it.
- **Order of work.** A spike first, then the investment. The spike compiles
  `program/file_fanout` and `bench/fold-generic.quill` to static binaries and checks
  the [kill criteria](#the-first-slice-and-its-kill-criteria). Only if it passes does
  the emitter get a shared intermediate representation and a real Go backend.

## What a native backend must keep

The runtime contract is `runtime/conformance/cases.json` (175 cases) and the kernel
that [design.md#runtime-kernel](../design.md#runtime-kernel) lists. A native backend
implements each member, or the language changes:

| Kernel member | `runtime/js` today | Direct style on goroutines (route a) |
|---|---|---|
| `callback` with cleanup | Parks a fiber and hands out resume; the registration's cleanup Effect runs on interruption ([#runtime-kernel](../design.md#runtime-kernel)) | The goroutine blocks in a `select` on the resume channel and the fiber's interrupt channel; the interrupt branch runs the cleanup |
| Interruption | A fiber "can be interrupted at any step boundary" ([fiber.js](../../runtime/js/fiber.js)) | Checked at each effect call, an atomic load (measured below). A pure loop with no effect step is not interruptible, the same as in JS. Go's asynchronous preemption is for scheduling and the collector, not for cancellation ([Go 1.14](https://go.dev/doc/go1.14)) |
| Masks | `Uninterruptible` "defers requests until self leaves the mask" ([mask.js](../../runtime/js/mask.js)) | The same field on the Go fiber struct |
| `fork` and its variants | A new fiber attached to a scope ([#fibers](../design.md#fibers)) | `go` plus registration in the parent scope; join waits on a done channel |
| Scope and finalizers | A Scope is a value with finalizers ([#runtime-kernel](../design.md#runtime-kernel)) | The same list; Go's `defer` cannot hold it, because a scope outlives one Go frame |
| Deferred | Native, one-shot ([deferred.js](../../runtime/js/deferred.js)) | A struct with a value and a closed channel |
| Ref | `RefGet` returns `ref.value`, `RefSet` assigns it, with no synchronisation ([ref.js](../../runtime/js/ref.js)) | Safe only if one fiber runs at a time. Parallel fibers need more than atomics (decision 1) |
| `Now`, `Sleep` | `Sleep` sets a timer and clears it in its cleanup ([#clock-capability](../design.md#clock-capability)) | `time.Now`, and a `time.Timer` stopped in the interrupt branch |
| `YieldNow` | Re-queues the fiber behind the queued ones ([#clock-capability](../design.md#clock-capability), item 3) | `runtime.Gosched` "yields the processor, allowing other goroutines to run" (`runtime/proc.go`) and states no order, so keeping the order needs Quill's own queue |
| `Settle` | Wakes when the scheduler's queue is empty ([#clock-capability](../design.md#clock-capability), item 3) | Needs a count of runnable Quill fibers. Go's `testing/synctest` has the same idea, "durably blocked" goroutines in a bubble (`src/testing/synctest/synctest.go`), but only inside Go tests |
| `Captured` | Copies a fiber's services | Copies the service map on the Go fiber |
| Stack safety | Flat chains by construction; `let stacksafe` for deep pure recursion ([#stacksafe](../design.md#stacksafe)) | Goroutine stacks grow to 1 GB ([`debug.SetMaxStack`](https://pkg.go.dev/runtime/debug#SetMaxStack)), so deep pure recursion fits. Unbounded effect recursion still needs loop lowering (measured below) |

These language facts are defined by JavaScript today. A native backend copies each,
or the contract changes:

- `int` is "a finite JavaScript number whose integer value is within ±(2^53 - 1)"
  ([#numbers-and-conditions](../design.md#numbers-and-conditions)). An `int64` holds
  that range.
- String order is "by UTF-16 code unit" ([#ord](../design.md#ord)). Go strings are
  UTF-8 bytes (decision 5).
- Types erase ([#types-erase](../design.md#types-erase)), and a field read generalises
  to an open record, `getId : { id: t | r } -> t` (design.md, "Record types are either
  distinct or aliases"). Go has no structural records, so an open-record read needs an
  interface with a getter method, a dictionary of accessors, or a copy per type.
- Protocols take higher-kinded parameters ([design.md](../design.md), "Protocols take
  higher-kinded parameters"), as `Foldable<f>` in `bench/fold-generic.quill`. Go
  generics cannot express them: "There is no way to use a generic type other than to
  instantiate it" ([type parameters proposal, Omissions](https://go.googlesource.com/proposal/+/refs/heads/master/design/43651-type-parameters.md)).
- The host boundary is JavaScript's. A foreign import names `js`, "the only host, and
  a second host is not planned" ([#foreign-names-its-host](../design.md#foreign-names-its-host)).
  The four entry forms are `sync`, `trySync`, `promise` and `tryPromise`, with
  `JsError` and the opaque `Promise<a>` ([#effect-members](../design.md#effect-members));
  host callbacks reach Quill through `makeRunner`, `runWith` and `forkWith`
  ([#effect-callbacks](../design.md#effect-callbacks)); the host drives the scheduler
  from its callbacks ([#host-drives-scheduler](../design.md#host-drives-scheduler));
  data is flat JavaScript objects with `_tag` ([#flat-data](../design.md#flat-data));
  `Decode` reads `Unknown`, "any JavaScript value" ([#derived-decoders](../design.md#derived-decoders)).
  One entry already points at a second host: a service's record surface "is almost
  exactly a WIT interface", so "one representation could serve a JavaScript binding
  and a WIT binding" ([#target-neutral-host](../design.md#target-neutral-host)).

## Measurements

Machine: Intel Core i7-8665U, 8 hardware threads, Linux 7.0.9, Go 1.27.3, node
26.13.0, bun 1.4.4. Other agents shared the machine: the load average was 20 to 29
during the runs. Wall times move between runs (Go hello: a 5.1 ms median in one run,
12.7 ms in the next). I report median and minimum wall time, and also instructions
retired and peak RSS, which load moves little. A wall-time ratio under 2x is
unresolved. Every number in this section is measured with the commands in the
[appendix](#appendix-how-to-reproduce).

### Startup and footprint

`hello` is a Quill program, `main = sync(() -> log("hello"))`, built with
`quill build` and run by a 2-line host module. The Go program writes the same line.

| Program | Wall median (min) | Instructions | Peak RSS | Executable size |
|---|---|---|---|---|
| node, emitted hello | 72.2 ms (46.3) | 132.1 M | 54.2 MiB | node is 150,319,296 bytes, plus the emitted files |
| bun, emitted hello | 45.9 ms (26.9) | 23.3 M | 23.3 MiB | bun is 107,308,936 bytes |
| Go, static (`CGO_ENABLED=0`, `-ldflags='-s -w'`) | 5.1 ms (2.3) | 0.44 M | 3.4 MiB | 1,310,880 bytes, one file |
| `bun build --compile` of the same hello, separate run | 43.6 ms (18.8) | 13 M | 18.1 MiB | 109,144,240 bytes, one file |
| Go, static, in that separate run | 12.7 ms (4.4) | | 3.5 MiB | |

Go starts with 300 times fewer instructions and 16 times less memory than node. `file`
reports the Go binary as "statically linked". A `bun --compile` binary meets goal 1
(one file, no `node_modules`) at 83 times the size of the Go binary.

### Pure code: a fold over 10,000,000 ints

`Array.fold(range(n), 0, (acc, i) -> acc + (i * i) % 7)`, the range built by a plain
loop in each language. The emitted JavaScript is one `$Array.fold` call over an arrow
function.

| Program | Wall median (min) | Instructions | Peak RSS |
|---|---|---|---|
| node, emitted | 447.1 ms (326.0) | 961 M | 133.9 MiB |
| bun, emitted | 238.2 ms (218.5) | 388 M | 106.6 MiB |
| Go, `[]int` (specialised) | 78.2 ms (62.4) | 232 M | 78.5 MiB |
| Go, `[]any` and `func(any, any) any` (uniform), separate run | 1351.9 ms (1141.5) | 4,818 M | 314.9 MiB |
| node and Go `[]int` in that separate run | 562.3 ms and 166.4 ms | 1,002 M and 232 M | 135.6 and 78.4 MiB |

A specialised Go fold takes 4.1 times fewer instructions than node. A uniform one
takes 4.8 times more instructions than node and 2.3 times the memory. The cause is
that storing an int in an `any` heap-allocates it unless it is below 256 (`convT64`
and `staticuint64s [256]uint64` in Go's
[`runtime/iface.go`](https://github.com/golang/go/blob/master/src/runtime/iface.go)).
So a Go backend with a uniform representation is slower than the JavaScript backend
on pure code.

### The effect runtime: two encodings in Go against the JS runtime

Two workloads from `bench/programs.mjs`: `qChain(100000)`, a chain of 100,000
`FlatMap` steps, and `qConcurrent`, 256 fibers of 256 steps on one scheduler.

The Go runtime that commit 2be66c1 deleted (`internal/runtime`, the interpretive
encoding, written as a specification) still builds with Go 1.27. I extracted it with
`git show` and ran both workloads on it. It is an untuned specification, and the JS
runtime has had performance commits since (for example ada866c). Read its rows as
"this encoding in Go costs 4 allocations a step", not as a contest between Go and V8.

| Encoding | chain of 100,000 | 256 fibers x 256 steps | Allocations |
|---|---|---|---|
| JS runtime on node (interpretive) | 19.3 and 20.9 ms, medians of 15 in two runs | 8.2 and 9.7 ms | not measured |
| JS runtime on bun | 77.8 ms median | 32.0 ms | not measured |
| Deleted Go runtime, 8 threads (interpretive) | 54 to 104 ms/op | 36 to 89 ms/op | 399,800 allocations and 18.5 MB per chain: 4 allocations and 185 bytes a step |
| Deleted Go runtime, 1 thread | 112 to 127 ms/op | 68 to 97 ms/op | same |
| Deleted Go runtime, 1 thread, `GOGC=off` | 34 to 47 ms/op | not run | same |
| Direct style in Go | 1.02 to 1.09 ms/op | 1.35 to 1.55 ms/op (8 threads), 0.65 to 0.91 ms/op (1 thread) | 1 per chain; 514 per 256-fiber run |

The JS and interpretive Go rows include building the 100,000 nodes, which that
encoding cannot avoid. The direct-style row is a hand-written Go loop that calls a
step function through a function value and checks an atomic interrupt flag at each
step. It is the shape an emitter would write for a `do` block, not a compiled Quill
program.

The CPU profile of the interpretive Go chain puts 54% of samples under
`(*fiber).run`, and 12 of the 15 hottest functions are allocator, collector or
write-barrier code (`mallocgc*`, `scanObjectSmall`, `tryDeferToSpanScan`,
`bulkBarrierPreWriteSrcOnly`). Go's collector is concurrent and non-moving ([GC
guide](https://go.dev/doc/gc-guide)). V8 collects its young generation with a copying
scavenger ([v8.dev](https://v8.dev/blog/orinoco-parallel-scavenger)). Go 1.26 made
the Green Tea collector the default, for "a 10–40% reduction in garbage collection
overhead" ([Go 1.26 notes](https://go.dev/doc/go1.26)); these runs already use it.

### Deep effect recursion in direct style

`loop = n -> if n == 0 then ok(0) else do { x <- step(n), loop(n - 1) }` written as
Go that recurses on the stack:

| Iterations | Wall mean | Peak RSS |
|---|---|---|
| 1,000,000 | 236.5 ms | 64.8 MiB |
| 10,000,000 | 3.143 s | 821.1 MiB |
| 30,000,000 | `fatal error: stack overflow` at the 1,000,000,000-byte limit | |

A server's main loop has this shape. The JS runtime runs it in constant memory: its
test "a generator that recurses in its last step runs a million iterations in a 24 MB
heap" ([depth.test.js](../../runtime/js/depth.test.js)). So the Go emitter must turn
a self tail call in a `do` block into a loop, as the JS emitter does for pure self
tail calls ([#stack-safe-recursion](../design.md#stack-safe-recursion)), and a
recursion through a combinator (`forever`, `retry`) must be a loop inside the runtime.

### Fibers and goroutines

| Measure | Result |
|---|---|
| 100,000 fibers by `forEach(..., { concurrency: Unbounded })`, whole program, node | 193.3 ms median (141.0 min), 63.2 MiB |
| the same, bun | 153.8 ms (88.0), 41.6 MiB |
| 100,000 goroutines, Go, 8 threads | 149.1 ms (75.1), 17.5 MiB |
| the same, Go, 1 thread | 146.0 ms (132.7), 63.9 MiB |
| Heap per fiber parked on a Deferred, JS runtime on node (growth of `heapUsed`) | 1,498 bytes |
| Memory per parked goroutine (growth of `StackInuse + HeapInuse`) | 4,216 to 4,220 bytes |
| One switch between two goroutines handing a baton, 8 threads | 902 to 1,325 ns |
| the same, 1 thread | 638 to 1,106 ns |

The 100,000-fiber wall times are unresolved. A parked goroutine holds 2.8 times the
memory of a parked JS fiber. The baton switch is the cost of keeping "one fiber runs
at a time" on top of goroutines; at about 1 µs it is about 100 direct-style effect
steps.

### Build latency

| Command | Time |
|---|---|
| `go build` of hello, empty `GOCACHE` | median 11.2 s, min 9.2 s, 270 MiB, 29 MB of cache written |
| `go build` of hello, warm cache, after `touch` of the unchanged source | median 196 ms, min 103 ms |
| `quill build` of hello, compiled `quill` binary | mean 78.6 ms, min 59.2 ms |

A changed source file also pays the compile of its package; I did not measure that.

## Appendix: how to reproduce

The appendix sits here so that the study ends with its recommendation. All work ran
in a scratch directory, `$S` below, deleted afterwards. `$Q` is this checkout.

### Quill programs and their hosts

`$S/q/hello.quill`:

```quill
import "quill/prelude"
import foreign js global { log : string -> unit as "console.log" }

main = sync(() -> log("hello"))
```

`$S/q/fibers.quill`:

```quill
import "quill/prelude"
import "quill/concurrency" { forEach, Unbounded }
import foreign js global {
  log : string -> unit as "console.log",
  range : int -> Array<int> as "globalThis.qrange"
}

work : int -> Effect<{}, never, unit>
work = n -> do {
  xs <- forEach(range(n), (i) -> ok(i * 2), { concurrency: Unbounded }),
  sync(() -> log(Int.toString(Array.fold(xs, 0, (a, b) -> a + b))))
}

main = work(100000)
```

`$S/q/fold.quill`:

```quill
import "quill/prelude"
import foreign js global {
  log : string -> unit as "console.log",
  range : int -> Array<int> as "globalThis.qrange"
}

sumSquares : int -> int
sumSquares = n -> Array.fold(range(n), 0, (acc, i) -> acc + (i * i) % 7)

main = sync(() -> log(Int.toString(sumSquares(10000000))))
```

Built from `$Q` with `go run ./cmd/quill build -runtime $Q/runtime/js/index.js -o $S/q/out $S/q/<name>.quill`.
`run-hello.mjs` is `import { $run } from './out/hello.js'; await $run();`.
`run-fibers.mjs` first sets
`globalThis.qrange = n => Array.from({length: n}, (_, i) => i);`. `run-fold.mjs` is:

```js
globalThis.qrange = n => { const xs = new Array(n); for (let i = 0; i < n; i++) xs[i] = i; return xs; };
import { $run } from './out/fold.js';
await $run();
```

### Go programs

`$S/g/go.mod` is `module nr` and `go 1.27`. Each was built from `$S/g` with
`CGO_ENABLED=0 go build -buildvcs=false -ldflags='-s -w' -o <name>-bin ./<name>`.

`hello/main.go`: `func main() { os.Stdout.WriteString("hello\n") }`.

`fibers/main.go`:

```go
func main() {
	n := 100000
	xs := make([]int, n)
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func(i int) { xs[i] = i * 2; wg.Done() }(i)
	}
	wg.Wait()
	sum := 0
	for _, x := range xs {
		sum += x
	}
	os.Stdout.WriteString(strconv.Itoa(sum) + "\n")
}
```

`fold/main.go` fills `xs := make([]int, n)` with `xs[i] = i` and folds
`acc = acc + (i*i)%7`. `foldany/main.go`:

```go
func fold(xs []any, init any, f func(any, any) any) any {
	acc := init
	for _, x := range xs {
		acc = f(acc, x)
	}
	return acc
}

func main() {
	n := 10000000
	xs := make([]any, n)
	for i := range xs {
		xs[i] = i
	}
	r := fold(xs, 0, func(acc, i any) any { return acc.(int) + (i.(int)*i.(int))%7 })
	os.Stdout.WriteString(strconv.Itoa(r.(int)) + "\n")
}
```

`deep/main.go` uses the `Fiber`, `errInterrupted` and `step` of `direct_test.go`
below, with `step` returning `x` unchanged, and:

```go
func loop(f *Fiber, n int) (int, error) {
	if n == 0 {
		return 0, nil
	}
	if _, err := step(f, n); err != nil {
		return 0, err
	}
	return loop(f, n-1)
}

func main() {
	n, _ := strconv.Atoi(os.Args[1])
	v, _ := loop(&Fiber{}, n)
	os.Stdout.WriteString(strconv.Itoa(v) + "\n")
}
```

`direct/direct_test.go`, verbatim:

```go
package direct

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
)

// Fiber is the state a direct-style emitted function threads through: an
// interruption flag it checks at every effect step, as Effect checks at each
// operation boundary.
type Fiber struct{ interrupted atomic.Bool }

var errInterrupted = errors.New("interrupted")

// step is what `x <- ok(x + 1)` would emit: a call that checks the flag. The
// function value stops the compiler folding the loop away.
var step = func(f *Fiber, x int) (int, error) {
	if f.interrupted.Load() {
		return 0, errInterrupted
	}
	return x + 1, nil
}

func chain(f *Fiber, n int) (int, error) {
	x := 0
	for i := 0; i < n; i++ {
		var err error
		if x, err = step(f, x); err != nil {
			return 0, err
		}
	}
	return x, nil
}

func BenchmarkDirectChain100k(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if v, _ := chain(&Fiber{}, 100000); v != 100000 {
			b.Fatal(v)
		}
	}
}

// 256 goroutines of 256 steps, joined: the qConcurrent shape on Go's scheduler.
func BenchmarkDirectFibers256x256(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		var wg sync.WaitGroup
		out := make([]int, 256)
		for j := range out {
			wg.Add(1)
			go func() { defer wg.Done(); out[j], _ = chain(&Fiber{}, 256) }()
		}
		wg.Wait()
		sum := 0
		for _, v := range out {
			sum += v
		}
		if sum != 65536 {
			b.Fatal(sum)
		}
	}
}

// One switch between two goroutines that hand a baton back and forth, so only
// one runs at a time: the cost of keeping a deterministic, one-at-a-time
// schedule on top of goroutines.
func BenchmarkBatonSwitch(b *testing.B) {
	ping, pong := make(chan struct{}), make(chan struct{})
	go func() {
		for range ping {
			pong <- struct{}{}
		}
	}()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ping <- struct{}{}
		<-pong
	}
	b.StopTimer()
	close(ping)
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(2*b.N), "ns/switch")
}

// The memory one parked goroutine holds: start n that block, read the heap
// and stack in use.
func BenchmarkParkedGoroutineBytes(b *testing.B) {
	const n = 100000
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	block := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(n)
	for i := 0; i < n; i++ {
		go func() { wg.Done(); <-block }()
	}
	wg.Wait()
	runtime.ReadMemStats(&after)
	close(block)
	used := (after.StackInuse + after.HeapInuse) - (before.StackInuse + before.HeapInuse)
	b.ReportMetric(float64(used)/n, "bytes/goroutine")
}
```

### The deleted Go runtime

From `$Q`:

```bash
mkdir -p $S/gr/runtime
for f in $(git ls-tree --name-only 2be66c1^ internal/runtime/ | rg -v '_test.go$'); do
  git show 2be66c1^:$f > $S/gr/runtime/$(basename $f)
done
git show 2be66c1^:internal/runtime/observe_bench_test.go > $S/gr/runtime/observe_bench_test.go
git show 2be66c1^:internal/runtime/fixture_test.go > $S/gr/runtime/fixture_test.go
printf 'module gr\n\ngo 1.27\n' > $S/gr/go.mod
```

`$S/gr/runtime/native_bench_test.go`, verbatim:

```go
package runtime

import "testing"

// The two shapes of bench/programs.mjs: qChain(100000), and qConcurrent (256
// fibers of 256 steps each on one scheduler).
func chain(n int) Effect[int, testErr] {
	e := pure(0)
	for i := 0; i < n; i++ {
		e = FlatMap(e, func(v int) Effect[int, testErr] { return pure(v + 1) })
	}
	return e
}

func BenchmarkChain100k(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		exit := Run(chain(100000), nil, NewDefaults())
		if v, ok := exit.Value(); !ok || v != 100000 {
			b.Fatal("wrong", v)
		}
	}
}

func BenchmarkFibers256x256(b *testing.B) {
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		s := NewScheduler(nil, NewDefaults())
		fs := make([]*Fiber[int, testErr], 256)
		for j := range fs {
			fs[j] = s.Fork(chain(256))
		}
		s.Run()
		sum := 0
		for _, f := range fs {
			exit, _ := f.Exit()
			v, _ := exit.Value()
			sum += v
		}
		if sum != 65536 {
			b.Fatal("wrong", sum)
		}
	}
}
```

### JS runtime benchmarks

`$S/js-bench.mjs` imports `$Q/runtime/js/index.js` as `Q`, defines `qChain` and
`qConcurrent` exactly as `bench/programs.mjs` does, and times
`(await Q.Run(qChain(100000))).value()[0]` and `qConcurrent()`: 3 warm-ups, 15
samples, median, minimum and maximum printed. `$S/js-parked.mjs`:

```js
import * as Q from '$Q/runtime/js/index.js';
const n = 100000;
globalThis.gc(); const before = process.memoryUsage().heapUsed;
const d = Q.NewDeferred();
const s = new Q.Scheduler();
const fs = Array.from({ length: n }, () => s.Fork(Q.DeferredAwait(d)));
s.Run();
globalThis.gc(); const after = process.memoryUsage().heapUsed;
console.log(`${((after - before) / n).toFixed(0)} bytes/fiber, ${fs.length} fibers`);
```

### Commands, as run

From `$S`:

```bash
hyperfine -N -w 5 -r 30 --export-json hello.json 'node q/run-hello.mjs' 'bun q/run-hello.mjs' 'g/hello-bin'
hyperfine -N -w 3 -r 20 --export-json fibers.json 'node q/run-fibers.mjs' 'bun q/run-fibers.mjs' 'g/fibers-bin'
GOMAXPROCS=1 hyperfine -N -w 3 -r 20 --export-json fibers1.json 'g/fibers-bin'
hyperfine -N -w 2 -r 15 --export-json fold.json 'node q/run-fold.mjs' 'bun q/run-fold.mjs' 'g/fold-bin'
hyperfine -N -w 2 -r 15 --export-json foldany.json 'g/fold-bin' 'g/foldany-bin' 'node q/run-fold.mjs'
(cd q && bun build --compile run-hello.mjs --outfile hello-bun)
hyperfine -N -w 5 -r 30 --export-json hello-bun.json 'q/hello-bun' 'g/hello-bin'
for n in 1000000 10000000; do hyperfine -N -r 3 "g/deep-bin $n"; done
g/deep-bin 30000000
node js-bench.mjs; node js-bench.mjs; bun js-bench.mjs
node --expose-gc js-parked.mjs
(cd g && go test -run XXX -bench . -benchtime 1s -count 3 ./direct)
(cd g && go test -run XXX -bench 'Baton|DirectFibers' -benchtime 1s -count 3 -cpu 1 ./direct)
(cd gr && go test -run XXX -bench 'Chain100k|Fibers256' -benchtime 2s -count 5 ./runtime)
(cd gr && go test -run XXX -bench 'Chain100k|Fibers256' -benchtime 1s -count 5 -cpu 1 ./runtime)
(cd gr && GOGC=off go test -run XXX -bench 'Chain100k' -benchtime 20x -count 3 -cpu 1 ./runtime)
(cd gr && go test -run XXX -bench 'Chain100k' -benchtime 20x -count 1 -cpu 1 -cpuprofile cpu.out ./runtime)
(cd gr && go tool pprof -top -nodecount 15 runtime.test cpu.out)
```

From `$S/g`, with `CGO_ENABLED=0`:

```bash
hyperfine -N -r 5 --prepare "rm -rf $S/gocache" --export-json gobuild-cold.json \
  "env GOCACHE=$S/gocache go build -buildvcs=false -o hello-cold ./hello"
hyperfine -N -w 1 -r 10 --prepare "touch hello/main.go" --export-json gobuild-warm.json \
  "env GOCACHE=$S/gocache go build -buildvcs=false -o hello-warm ./hello"
```

From `$Q`:

```bash
go build -o $S/quill-bin ./cmd/quill
hyperfine -N -w 2 -r 10 "$S/quill-bin build -runtime $Q/runtime/js/index.js -o $S/q/out $S/q/hello.quill"
```

Medians, minimums, instructions and peak RSS come from the hyperfine JSON
(`.results[].summary.time_wall_clock`, `.instructions`, `.memory_peak_resident`).
The WebAssembly support table is
[features.json](https://github.com/WebAssembly/website/blob/main/features.json), read
with `jq '.browsers.Wasmtime.features'` and the same for each runtime.

## The routes

Each route is judged against the three goals the user ranked: one static binary, a
Quill-owned scheduler (fibers, structured concurrency, interruption, preemption,
multi-core), and speed and memory.

### (a) Emit Go source, run on Go's runtime

- **Goal 1.** Met, measured: a 1.3 MB static binary. `CGO_ENABLED=0` turns cgo off
  ([cmd/cgo](https://pkg.go.dev/cmd/cgo): "set it to 1 to enable the use of cgo, and
  to 0 to disable it").
- **Goal 2.** Go's scheduler distributes "ready-to-run goroutines over worker
  threads" (`runtime/proc.go`, header comment), and goroutines are preempted
  asynchronously ([Go 1.14](https://go.dev/doc/go1.14)). Preemption and multi-core
  come with the runtime. Structured concurrency, interruption and masks are Quill's
  code on top (the kernel table). The cost is determinism, which
  [decision 1](#open-decisions) settles.
- **Goal 3.** Met only with direct style and specialised representation. Go generics
  compile once per "GC shape" with a dictionary
  ([design doc](https://github.com/golang/proposal/blob/master/design/generics-implementation-gcshape.md)),
  so Quill polymorphism emitted as Go generics would give `int` code its own copy.
  This is **unvalidated**: higher-kinded protocols cannot be Go generics, so those
  call sites need static resolution or a uniform fallback, and the spike measures it
  on `bench/fold-generic.quill`.
- **Cost.** A second emitter. The JS emitter (`internal/emit`, 11,169 non-test lines)
  writes JavaScript text straight from the checked tree; its only target-neutral part
  is the match compiler's decision tree (`match_compile.go`). Once an intermediate
  representation exists, match compilation, the `bounded` driver, derives and loop
  lowering are shared. A Go runtime about the size of `runtime/js` (2,299 lines in its
  nine core files) must be kept in agreement with it, which is the cost commit 2be66c1
  named when it deleted the last one: "every runtime change was made twice". The Go
  toolchain becomes a build dependency.
- **Semantics.** Deep pure recursion fits in 1 GB goroutine stacks, so `let
  stacksafe` costs nothing on this backend. Effect recursion needs loop lowering.

### (b) An interpreter or bytecode VM written in Go

- **Goal 1.** Met: the VM is a Go binary and the program is data inside it.
- **Goal 2.** Same as (a) if VM fibers are goroutines.
- **Goal 3.** Not met for pure code. A VM keeps values in a uniform representation
  and adds dispatch per operation. The uniform Go fold, which has no dispatch at all,
  already took 4.8 times node's instructions (measured). The deleted Go runtime was
  this route's effect half, and it measured 2.6 to 5.4 times slower than the JS
  runtime.
- **Cost.** The lowest of the native routes: one Go program, and no Go toolchain at
  the user's build time. That fits a sandbox that runs snippets (evalbot), and does
  not fit goal 3.

### (c) WebAssembly with WasmGC and stack switching, run by an embedded host

- **Status, cited.** GC and tail calls are standardised (phase 5); stack switching is
  in phase 3; shared-everything threads, which would let GC objects cross threads, is
  in phase 1 ([WebAssembly/proposals](https://github.com/WebAssembly/proposals)).
  Wasmtime supports GC at tier 1, and stack switching at tier 3, "only for x86_64
  Linux" ([Wasmtime stability](https://docs.wasmtime.dev/stability-wasm-proposals.html)).
  wazero, the pure-Go engine, supports core 1.0 and 2.0
  ([README](https://github.com/tetratelabs/wazero)), and the feature table lists GC
  and stack switching as unsupported in it
  ([features.json](https://github.com/WebAssembly/website/blob/main/features.json)).
  Browsers ship GC (Chrome 119, Firefox 120, Safari 18.2) and not stack switching
  (same table).
- **Goal 1.** Met by embedding Wasmtime (Rust or C API) with the module in one file.
  The size of such a binary is not measured here.
- **Goal 2.** Not met. Without stack switching, effects stay interpretive or CPS, as
  in JS; with it, only on x86_64 Linux at tier 3. No multi-core with GC objects until
  shared-everything threads lands.
- **Goal 3.** Unmeasured. WasmGC structs are typed, so a specialised representation
  is possible.
- **Cost.** A wasm code generator, a runtime written for wasm, and an embedder. One
  artifact could also run in the browser, where
  [design.md#wasm-where-measured](../design.md#wasm-where-measured) already keeps
  WebAssembly open.

### (d) Native code through C or LLVM, with an own GC and scheduler

- **Prior art.** Koka compiles to C with Perceus reference counting, "without needing
  a garbage collector or runtime system" ([Koka](https://github.com/koka-lang/koka);
  [Perceus, PLDI 2021](https://www.microsoft.com/en-us/research/publication/perceus-garbage-free-reference-counting-with-reuse/)).
  MoonBit has C and LLVM backends that use Perceus and reference counting ([MoonBit
  blog](https://www.moonbitlang.com/blog/llvm-backend)). OCaml 5 runs effect handlers
  on "runtime-managed, dynamically growing segments of stack called fibers" ([OCaml
  manual](https://ocaml.org/manual/5.3/effects.html)).
- **Goals 1 and 3.** The highest ceiling: reference counting has no collector pauses,
  values need no boxing, and binaries are small.
- **Goal 2.** Everything is Quill's to build: a multi-core scheduler, growable or
  segmented stacks, timers, and non-blocking I/O for each OS.
- **Cost.** The largest. Go's scheduler and collector are maintained by the Go team;
  here they would be this project's. No measurement in this study supports paying it
  before route (a) has been tried.

### (e) Embed a JS engine (QuickJS) or package node or bun

This route is not native. It is the cheapest way to meet goal 1 alone.

- QuickJS is "just a few C files", "367 KiB of x86 code for a simple hello world
  program", and "The complete life cycle of a runtime instance completes in less than
  300 microseconds" ([bellard.org/quickjs](https://bellard.org/quickjs/)). Its page
  compares its speed with its own previous release, not with V8; its throughput on
  Quill code is not measured here.
- `bun build --compile` produced a 109 MB single file that starts in a 43.6 ms median
  (measured). Node's single executable applications are "Stability: 1.1 - Active
  development", and their `import()` "can load built-ins only"
  ([Node SEA](https://nodejs.org/api/single-executable-applications.html)).
- **Goal 2.** Not met: one JS thread per runtime, and the scheduler stays
  `runtime/js`.
- **Cost.** Near zero for the compiler: `runtime/js` and the emitter run unchanged.

## Prior art

| Project | What it does | Lesson for Quill |
|---|---|---|
| Gleam | One source, Erlang and JavaScript targets. A function may stack `@external(erlang, ...)` and `@external(javascript, ...)`; using a function that has only the other target's external "will result in a compile error" ([externals](https://gleam.run/documentation/externals/)) | This is the per-member, per-target host that `import foreign` would grow. Gleam's concurrency library is per target: `gleam_otp` is "the BEAM actor framework" ([gleam_otp](https://github.com/gleam-lang/otp)). Quill's concurrency is in its Effect kernel, so it can be the same on both targets |
| OCaml and js_of_ocaml | Native OCaml 5 has effect handlers on runtime-managed fibers ([manual](https://ocaml.org/manual/5.3/effects.html)). js_of_ocaml supports them with `--effects=cps` or `--effects=double-translation`, and CPS is not the default "because the generated code can be slower, larger, and less readable" ([js_of_ocaml effects](https://ocaml.org/p/js_of_ocaml/6.4.1/doc/effects.html)) | The same split as route (a): direct style where the host has real stacks, an encoding where it does not. Quill would add direct style to a language that has the encoding already |
| Roc platforms | "Every Roc application is built on exactly one platform, and that platform (not Roc's standard library) provides all of the application's I/O primitives"; a platform is a Roc API over "a lower-level implementation (written in a different language)" ([Roc platforms](https://www.roc-lang.org/platforms)) | Quill's capability services with a host default ([#clock-capability](../design.md#clock-capability)) are this design. The native host layer is a Go implementation of the same service records |
| Koka | C backend with Perceus ([Koka](https://github.com/koka-lang/koka)) | Route (d)'s best case |
| Go's scheduler | Distributes goroutines over worker threads (`runtime/proc.go`; [go11sched](https://go.dev/s/go11sched)), asynchronous preemption since 1.14 | Route (a) gets it as is. `Gosched` states no order, so `YieldNow` and `Settle` need Quill's own bookkeeping |
| Effect's fiber runtime | `FiberImpl.runLoop` in `packages/effect/src/internal/effect.ts` (effect 4.0.2, read from `playground/node_modules`) counts operations and yields when `scheduler.shouldYield` says so | The JS runtime's interpretive encoding comes from here, a design for a host without threads |
| ZIO on Scala Native | "Support for Scala Native is currently experimental"; on Scala.js "blocking operations are not supported" ([ZIO platforms](https://zio.dev/overview/platforms)) | An effect runtime ported per platform stays behind its main platform. A Quill native backend must pass the same conformance programs as JS, or it will drift the same way |
| Grain and MoonBit | Grain "compiles to WebAssembly via Binaryen" ([Grain](https://github.com/grain-lang/grain)). MoonBit has WebAssembly, JavaScript, C and LLVM backends ([MoonBit](https://www.moonbitlang.com/blog/llvm-backend)) | MoonBit added C and LLVM backends beside its WebAssembly and JavaScript ones |

## Design entries this changes

A native backend contradicts these texts. Each needs a rewrite in the change that
adopts the backend:

1. [#emit-js-text](../design.md#emit-js-text) and
   [#wasm-where-measured](../design.md#wasm-where-measured): JavaScript is the only
   target. The brief names these two.
2. [#own-runtime](../design.md#own-runtime): "runtime/js is the only one", and
   "`runtime/js` is both the specification and the shipped code."
3. [#fibers](../design.md#fibers): "There is one thread, with deterministic
   scheduling. Workers are out of scope." Goal 2 contradicts it. The test clock's
   `Settle` ([#clock-capability](../design.md#clock-capability), items 3 and 4),
   [#durable-workflows](../design.md#durable-workflows) item 5, and the Ref
   read-then-write steps in `stdlib/semaphore.quill` and `stdlib/test_clock.quill`
   depend on it.
4. [#foreign-names-its-host](../design.md#foreign-names-its-host): "`js` is the only
   host, and a second host is not planned."
5. [#effect-members](../design.md#effect-members),
   [#effect-callbacks](../design.md#effect-callbacks) and
   [#host-drives-scheduler](../design.md#host-drives-scheduler): the entry forms,
   `JsError`, `Promise<a>` and the runner are written for a JavaScript host.
6. [#flat-data](../design.md#flat-data) and
   [#derived-decoders](../design.md#derived-decoders): data is JavaScript objects,
   and `Unknown` is "any JavaScript value".
7. [#numbers-and-conditions](../design.md#numbers-and-conditions) and
   [#ord](../design.md#ord): `int` and string order are defined as JavaScript's.
8. `AGENTS.md`, "The runtime and its contract": "`runtime/js/` is the runtime: both
   the specification and the shipped code."
9. Commit 2be66c1, which deleted the Go runtime because "Nothing ran compiled Quill
   in Go" and "every runtime change was made twice". A native backend answers the
   first reason; the second stays a cost.

## Recommendation

Take route (a), with three conditions that the measurements set:

1. **Direct style on goroutines.** One Quill fiber is one goroutine. An effect call is
   a Go call that returns `(value, error)` and checks the fiber's interrupt flag.
   Measured: about 10 ns a step, against about 200 ns in the JS runtime on node and
   4 allocations a step in the interpretive Go encoding.
2. **Specialised representation.** Quill `int` is `int64`, records are structs,
   first-order polymorphism is Go generics, and open-record reads go through
   generated getter interfaces. Measured: a uniform representation used 4.8 times
   node's instructions. Unvalidated: whether higher-kinded protocol calls can be
   resolved statically often enough; the spike measures it.
3. **One lowered intermediate representation for both emitters, after the spike.**
   The JS emitter moves onto it first with byte-identical output; the Go emitter then
   reads the same representation. This keeps match compilation, the `bounded` driver,
   derives and loop lowering in one place.

Route (e) stays available as packaging for the JS backend (`bun build --compile`) if
a single file is wanted before route (a) lands. It is not the native backend.

## The first slice and its kill criteria

The first slice is a spike, `spike/native-go`, that reads the checked tree and emits
Go for exactly what two programs use. It does not ship, and it comes before the
intermediate-representation refactor, so the route can be killed before that
investment.

**`program/file_fanout`.** It has no `import foreign js`, takes three host services
(`args`, `fs`, `out`), and uses `forEach` with `Bounded`, `all` with `Unbounded`,
`race`, `scoped` and `acquireRelease`. `program/file_fanout_test.go` asserts the
summary, that every descriptor closes, the `ReadFailed` path, that bounded
concurrency reaches its limit of 2 and never exceeds it, that `race` cancels the
loser, and that a failure releases started work and opens only 2 source handles.
The concurrency assertions depend on `driver.mjs` (326 lines), which gates file
completion so that "Filesystem completion order is not predictable" does not matter;
the spike ports that driver to Go. Two facts limit what this program proves:

- Its `Fs` members return `Effect<{}, (JsError), _>` and it matches on
  `JsError { name, message }`, so the spike must give `JsError` a meaning on a Go
  host before "the same source" can hold (decision 6).
- It calls no `String` function; its byte counts come from the host. It does not
  test the UTF-16 question (decision 5).

**`bench/fold-generic.quill`.** It folds through `Foldable<Array>`, a higher-kinded
protocol, so it tests condition 2 where Go generics cannot reach.

Route (a) stays if all of these hold, measured on an idle machine against the node
build of the same program:

| Criterion | Keep the route if |
|---|---|
| Binary | `file_fanout` is static, one file, at most 5 MB stripped |
| Startup and footprint | `file_fanout` median wall time at most 1/5 of node's, peak RSS at most 1/5 of node's |
| Effect step | `qChain(100000)` written in Quill and compiled: at most 1/4 of the JS runtime's time on node |
| Deep effect loop | a 10,000,000-iteration self-recursive `do` loop finishes with peak RSS under 50 MiB |
| Higher-kinded protocol | `fold-generic` at n = 10,000,000: at most 1/2 of node's instructions |
| Agreement | every assertion of `file_fanout_test.go` passes against the binary through the Go driver, with no assertion changed |

The route is killed if the effect step, the deep loop or the higher-kinded fold fails
once loop lowering and static protocol resolution are in, because those are where
direct style and specialised representation must pay for themselves.

## Open decisions

Each has a recommended answer. They are the user's to make; the recommendations are
mine.

1. **Goal 2 against deterministic scheduling.** Options:
   - (A) Native fibers run in parallel. Fiber order becomes unspecified in the
     language. `Settle` becomes "every fiber of this run is parked", counted by the
     runtime. `Ref` gains an atomic read-modify-write, and the library code that reads
     a Ref and writes it in a later step (`stdlib/semaphore.quill` lines 32 to 38,
     `stdlib/test_clock.quill` lines 58 to 61 and others) is rewritten to use it,
     because atomic get and set alone still lose updates between the two steps.
     Durable workflows, when a program needs them, run on a one-thread scheduler.
   - (B) Keep one fiber running at a time on goroutines, at about 1 µs a switch
     (measured), and give up multi-core.
   - (C) Run the interpretive scheduler on one goroutine, which measured 4
     allocations a step and slower than the JS runtime on node as an untuned
     specification.

   **Recommended: A.** It is the only option that meets goal 2. It rewrites
   design.md#fibers and the coordination library, so it is the first decision.
2. **Shared intermediate representation.** **Recommended: yes, after the spike
   passes.** A second emitter that reads the checked tree repeats for the emitter the
   "made twice" cost that 2be66c1 recorded for the runtime.
3. **Conformance.** Options: a Go runner over `cases.json`, which needs a Go runtime
   with the same combinator API; or the corpus moved to Quill programs that both
   backends compile. **Recommended: Quill programs,** case by case, starting with the
   cases `file_fanout` touches. They test compiled code and need no second runner.
4. **Toolchain for evalbot.** Route (a) needs the Go toolchain to build; a cold build
   took 9.2 to 11.2 s. **Recommended: evalbot runs snippets on the JS backend;** the
   native backend is for deployed servers.
5. **String semantics.** **Recommended: keep UTF-16 code units** as the language's
   `String.length` and order, implemented in the Go runtime, and measure the cost on
   the first program that uses strings heavily. Changing the contract would change the
   JS backend too.
6. **Host errors and host entry forms.** `JsError`, `Promise<a>`, `promise` and
   `tryPromise` name JavaScript. **Recommended: before the spike, rename `JsError` to
   a host-neutral error type with the same `name` and `message` fields, used by both
   hosts,** with the old name deleted rather than aliased (AGENTS.md, "Delete first,
   then build the replacement"). `sync` and `trySync` need no change. `promise` and
   `tryPromise` stay JavaScript-only, and the checker refuses them in a native build,
   as Gleam refuses a function with no external for the target.
7. **Foreign code for the native host.** **Recommended: `import foreign go "pkg"` only
   in compiler-owned standard-library modules at first,** as `import runtime` is
   limited today ([#runtime-block](../design.md#runtime-block)); user programs reach
   the host through capability services. A member with one implementation per host,
   as in Gleam, waits until a user program needs it.
