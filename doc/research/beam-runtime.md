# A BEAM target, and whether the compiler moves off Go

Two separate decisions, each judged on its own. Measured on 2026-12-08 on one Linux
x86-64 machine (OTP 29, erts 17.1, 8 schedulers; node v26.13.1; Go 1.27.3; hyperfine
2.0.0). Every number below comes from one run of `spike/beam-runtime/run.sh` under
`heavy`, at a load average of about 2.5, unless it says "cited". Wall times moved by up
to 30% between this run and earlier trial runs; instruction counts moved by less than
0.1%. A claim with no measurement says **unmeasured**.

## Summary

**Decision 1: a BEAM target. Not now.** The spike runs the fiber kernel on the BEAM
and passes every conformance case it ports (106 of 106, with the literal expected
results). The order held in 106,000 runs with 1 scheduler and 106,000 runs with 8. Two
of the spike's three fail conditions fired:

1. **An expected result must change.** A BEAM float cannot be NaN, so `nan-in-data`
   cannot hold. NaN and the infinities are a language change on this target.
2. **CPU throughput misses the criterion.** `fold-generic` at n = 10,000,000 takes
   7.0 times node's instructions; the criterion is at most 0.5 times.

The third condition did not fire. Deterministic scheduling holds, but only because Quill
owns the run queue. The BEAM's own order differed from the expected order in 172 of
10,000 runs with 8 schedulers.

Boot time, memory and binary size fail the CLI kill criteria of
[native-runtime.md](native-runtime.md#the-first-slice-and-its-kill-criteria). Those
criteria come from a short-lived CLI, and the target program for a BEAM back end is a
long-running server. So they are measured facts here, not reasons. The server
criteria are not derived yet, and none is measured ([below](#server-criteria-to-derive-unmeasured)).

The deciding question is not on the BEAM at all. Can Quill's capability row and checker
reject bugs that a rival rejects only by convention? A rival here is Gleam with an
opaque `Scope`, or Saga or hirð with effect rows. The council's three members agreed on
this point. The cheapest test needs no BEAM back end, and it has been run
([visibility-rules.md](visibility-rules.md)): Gleam with an opaque `Scope` refuses the
same recorded bugs as Quill but one, at about the same cost. The one is a handler's
call to a shared store, which Quill refuses where the handler states a closed row.

**Decision 2: the compiler stays on Go.** Both of the user's claims hold:

- (a) "BEAM is good for a proof checker" mixes compile time with run time. **Confirmed.**
- (b) "No Go in a BEAM SDK" is answered by Gleam's Rust binary. **Confirmed.**

Neither claim gives a reason to move. The playground runs the Go compiler as
WebAssembly, and a move would rewrite about 63,700 lines of non-test Go
([below](#decision-2-the-compiler-language)).

## Terms

- **BEAM**: the Erlang virtual machine. **OTP**: Erlang's standard libraries and
  design patterns (supervisors, `gen_server`).
- **Process**: a BEAM process. It has its own heap, and it talks to other processes
  only by messages.
- **Fiber**: a Quill fiber, as in [design.md#fibers](../design.md#fibers).
- **Kernel**: the runtime members of [design.md#runtime-kernel](../design.md#runtime-kernel):
  callback with cleanup, interruption, masks, fork, Scope, Deferred, Ref, Now/Sleep,
  YieldNow, Settle, Captured.
- **Baton**: the spike's scheduling scheme. One scheduler process holds a token and
  gives it to one fiber process at a time, from a Quill-owned first-in-first-out
  queue. Exactly one fiber runs at a time.
- **Free mode**: fibers as plain processes with no baton, ordered by the BEAM.
- **Direct style**: an effect step compiled to a plain function call, with no effect
  value built at run time.
- **Ported case**: a case of `runtime/conformance/cases.json` that the spike's harness
  builds and runs.

## The two claims

**(a) "BEAM is good for a proof checker" mixes compile time with run time. Confirmed.**
Quill's proofs run in the compiler. The decider (`internal/decider/`) is a Go package
that the checker calls. The emitted program carries only the run-time checks a build
asks for, such as `-check-int` and the checked run
([design.md#numbers-and-conditions](../design.md#numbers-and-conditions)). What the BEAM
gives is all run time: preemption, per-process heaps, links and supervision. None of it
reaches the compiler. A proof checker can be hosted on the BEAM. Cure's compiler is
written in Elixir and checks proofs with a kernel
([cure-lang](https://github.com/cure-lang/cure-lang)). That shows the BEAM can host a
checker, not that it serves one better.

**(b) "No Go in a BEAM SDK" is answered by Gleam's Rust binary. Confirmed.**
Gleam's compiler is Rust
([gleam-lang/gleam](https://github.com/gleam-lang/gleam)). The Gleam FAQ says the
compiler moved from Erlang to Rust because "the lack of static types was making
refactoring a slow and error prone process"
([FAQ source](https://github.com/gleam-lang/website/blob/main/pages/frequently-asked-questions.djot)).
Gleam ships precompiled binaries. Its install page installs `gleam` beside `erlang` and
`rebar3`, for example `sudo pacman -S gleam erlang rebar3`
([install.gleam](https://github.com/gleam-lang/website/blob/main/src/website/install.gleam)).
hirð and Saga also ship Rust compilers that emit code for the BEAM
([hird](https://github.com/no-materials/hird), [saga](https://github.com/dylantf/saga)).
A BEAM SDK with a compiler written in another language is normal practice.

## Decision 1: a BEAM target

### What the spike is

`spike/beam-runtime/` is a throwaway: hand-written Erlang in the form an emitter would
produce. It is not a code generator.

- `src/qrt.erl` is the runtime. Each fiber is one process. A scheduler process
  holds the baton. An effect is a value `{done, Exit}` or a function of no arguments.
  A failure is thrown as `{'$q', Cause}`. Cause is a flat list of `{fail, E}`,
  `{die, D}` and `{interrupt, By}`, as in `runtime/js/cause.js`. The spike uses no
  exit signal for interruption.
- `src/qcase.erl` reads `cases.json`, builds each case it can port, runs it, and
  compares the report with the case's literal expected report, as `runner.js` does.
- `src/qfree.erl` runs four scheduling shapes in free mode.
- `src/qbench.erl` and `src/qarr_*.erl` hold the measurements and three Array
  representations.
- `src/qfanout.erl` is `program/file_fanout/fanout.quill` written over `qrt`, with
  real file I/O.
- `run.sh` builds everything and runs every measurement in this document.

The spike measures one architecture: one baton for the whole program. A server would
more likely want one scheduler per group, or direct-style code on plain OTP processes
([alternatives](#the-council-on-the-counter-argument)). Those are **unmeasured**.

### Kernel map

The form follows the Go table in
[native-runtime.md](native-runtime.md#what-a-native-backend-must-keep). "Spike" means
the encoding the spike uses. A cost marked "cited" comes from that study.

| Kernel member | `runtime/js` today | BEAM encoding (spike) | Cost | Where the fit breaks |
|---|---|---|---|---|
| `callback` with cleanup | Parks a fiber and hands out a resumer ([#runtime-kernel](../design.md#runtime-kernel)) | The fiber sends `park` to the scheduler and waits in `receive`. The resumer is `{Pid, Token}`, and the host answers with a `wake` message | One baton hand-off, 1.3 to 1.4 µs | A host answer sent from a third process can reach the scheduler before the fiber's own `park`. The BEAM orders signals only per sender ([Processes, "Delivery of Signals"](https://www.erlang.org/doc/system/ref_man_processes.html)). The scheduler must hold early wakes, and the spike keeps one map entry for each stale wake. The registration's cleanup Effect is not built (no ported case needs it) |
| Interruption | "can be interrupted at any step boundary" ([fiber.js](../../runtime/js/fiber.js)) | The scheduler sends a pending Cause with the next `go`. The fiber keeps it in its process dictionary and checks it at each `flatMap` and `map` boundary | Direct loop of 100,000 steps: 1.5 to 2.3 ms with the dictionary check, 3.6 to 4.0 ms with an `atomics` check | Only Quill's own protocol is covered. An exit signal from outside (a supervisor's `shutdown`, an explicit `kill`) bypasses it, and `qrt` has no monitor. Measured (`qbench killed`): a fiber killed while it holds the baton leaves the scheduler with no answer (none after 2 s), and a child killed while parked leaves its parent's join waiting: the scheduler answers `{running, 0}`, main still running with no host work outstanding, where a defect was due. A real kernel needs a monitor that turns `DOWN` into a defect Cause |
| Masks | `Uninterruptible` "defers requests until self leaves the mask" ([mask.js](../../runtime/js/mask.js)) | A flag in the process dictionary. `restore` puts back the state the mask entered with, and leaving a mask delivers a pending interrupt | No measured cost beyond the check | Masks hold only against Quill's protocol. The BEAM has no mask for exit signals: "There is nothing a process must do to handle the reception of signals, or can do to prevent it" ([Processes, "Receiving Signals"](https://www.erlang.org/doc/system/ref_man_processes.html)). An explicit `kill` "cannot be trapped" (same page, "Unexpected Behaviours of Exit Signals"). To hold a mask against `shutdown`, every fiber must trap exits |
| `fork` and variants | A new fiber in a scope ([#fibers](../design.md#fibers)) | `spawn`, then the scheduler records the fiber's id. `startChildNow` passes the baton to the child at once and takes it back | 1.1 to 2.1 µs a spawn; a fork that captures a 1,000,000-element tuple: 2.0 to 2.5 ms | "All data in messages sent between Erlang processes is copied, except for refc binaries and literals" ([Efficiency Guide, "Sending Messages"](https://www.erlang.org/doc/system/eff_guide_processes.html)). A closure given to `spawn` is copied the same way, so each fork copies what it captures. JS shares it |
| Scope and finalizers | A Scope is a value with finalizers ([#runtime-kernel](../design.md#runtime-kernel)) | A stack of finalizer lists in the fiber's process dictionary, run in reverse order | Not measured apart | A Scope shared between fibers (`forkIn`, `forkScoped`) needs the scope held by the scheduler or by a process of its own. 3 cases are not ported for this reason |
| Deferred | Native, one shot ([deferred.js](../../runtime/js/deferred.js)) | State and a first-in-first-out list of waiters in the scheduler | Not measured apart | No break found |
| Ref | `RefGet` reads `ref.value` with no synchronisation ([ref.js](../../runtime/js/ref.js)) | A row in an ETS table, keyed by `make_ref()` | Not measured apart | A read copies the value out of ETS. Identity and `Ref.eq` hold, because the key is the identity. Atomic modify for parallel fibers (decision 1 = A of the Go study) is **unmeasured** |
| `Now`, `Sleep` | A timer cleared in its cleanup ([#clock-capability](../design.md#clock-capability)) | `erlang:send_after` to the scheduler, which arrives as a wake | Not measured apart | No break found |
| `YieldNow` | Requeues the fiber behind the queued ones | Requeues it at the tail of the baton queue | 1.3 to 1.4 µs a yield; node 118 ns. Cited: Go baton between goroutines 0.64 to 1.3 µs | The BEAM's own yield gives no order: "There is no guarantee that any other process runs between the invocation and return of `erlang:yield/0`" ([erlang:yield/0](https://www.erlang.org/doc/apps/erts/erlang.html#yield/0)). So the order exists only in the baton queue ([scheduling](#scheduling-guaranteed-and-observed)) |
| `Settle` | Wakes when the queue is empty | The scheduler wakes one settler when its queue is empty | Not measured apart | Needs a count of runnable Quill fibers, which exists only in a Quill-owned queue. A BEAM process cannot see whether others are runnable |
| `Captured`, services | Copies a fiber's services | Not built | — | 53 cases are not ported for this. No BEAM obstacle is known. **Unmeasured** |
| Stack safety | Flat chains by construction ([#stacksafe](../design.md#stacksafe)) | BEAM stacks grow, and a tail call runs in constant space ([List Handling](https://www.erlang.org/doc/system/listHandling.html)) | A 10,000,000-step effect loop: 756 ms and 35.9 MiB with tuned flags, against 32.6 MiB for 1,000 steps. Cited: Go direct style, 3.1 s and 821 MiB | A strength. No break |
| Data equality and data maps | `DataEqual`; SameValueZero map keys kept in insertion order | `=:=` is structural, and `-0.0 =:= 0.0` is false, which `DataEqual` wants. `qdata.erl` normalises `-0.0` in keys and keeps an insertion number for each entry | Per insert, a walk of the key. **Unmeasured** | A map lookup of `0.0` misses a key stored as `-0.0`, so a library must normalise keys. NaN cannot exist (next row) |
| Floats | binary64, NaN and infinities included ([#numbers-and-conditions](../design.md#numbers-and-conditions)) | Erlang floats | — | **Language change.** `X / 0.0` raises `badarith`, a NaN bit pattern does not match as a float, and `binary_to_term` of a NaN gives `badarg` (measured) |
| `int` | A safe integer within ±(2^53 − 1) ([#numbers-and-conditions](../design.md#numbers-and-conditions)) | A small integer, immediate up to 60 bits ([Memory](https://www.erlang.org/doc/system/memory.html)) | Not measured apart | The contract fits. A contract break gives an exact bignum where JS rounds. `-check-int` catches both |
| Strings | UTF-16 code units (decision 5 of the Go study) | Not built | — | Same open question as for Go: UTF-8 binaries need a different string length and index |
| Host error (`JsError`, Promise) | Host failures become `JsError` | `qfanout` maps a host error to a record with `name` and `message` | — | Same as decision 6 of the Go study: the error needs a host-neutral name. 17 cases are not ported for this |

### Conformance

Of the 191 cases, 106 are ported. **All 106 pass with the literal expected report.**
Then `qcase repeat` ran each of them 1,000 times. With 8 schedulers, 106,000 runs gave
0 mismatches; with `+S 1`, 106,000 runs gave 0 mismatches.

The ported cases include every case the spike was chosen to break, except NaN and
service identity (below): all the
mask and `restore` cases, 8512, 8585 and 8607, a cancel while parked with a late wake,
both `YieldNow` cases, all four `Settle` cases, Ref identity, Ref keys in a cycle, `-0.0`
in data-map keys, data-map insertion order, `Ref.eq`, and `PARKED_FOREVER`.

| Not ported | Cases | Can the BEAM hold it? |
|---|---|---|
| Services, layers, defaults, named effects shared by layers, `cached` | 53 | Yes, as far as known. Not built. **Unmeasured** |
| Observer events (`rt.Observe`) | 8 | Yes, as far as known. Not built. **Unmeasured** |
| JavaScript host boundary (`JsError`, Promise, runner forms) | 17 | Only after the host-neutral error of decision 6 |
| A Scope shared between fibers | 3 | Yes, with scheduler-held scopes. Not built. **Unmeasured** |
| JS or Go representation forms: `all` over a record with a `__proto__` label, generator do-blocks, the zero Effect | 3 | They have no meaning on this target |
| `nan-in-data` | 1 | **No.** The expected result must change |

`qcase` files a case under the first reason it meets, so a services case can hide a
second problem. A scan of every node tag in `cases.json` found one more: `same`,
reference identity, which one services case uses ("repeated service reads return the
provided object by identity", expected `[true, true, true]`). The BEAM exposes no
identity for an immutable term, so this case holds only if a service value is held by
reference (a process or a `make_ref` tag), not as a plain term. That is a choice in
the service encoding, not a changed result, and it is **unmeasured**. No case outside
`nan-in-data` holds a NaN, an infinity or a non-integer number.

### Scheduling: guaranteed and observed

The Erlang documentation gives one ordering guarantee: "if an entity sends multiple
signals to the same destination entity, the order is preserved"
([Processes, "Delivery of Signals"](https://www.erlang.org/doc/system/ref_man_processes.html)).
It says nothing about whether scheduling is deterministic, with one scheduler or with
many. `qfree` ran four shapes 10,000 times each with bare `spawn`, `erlang:yield/0` and
`exit/2`, and no baton:

| Shape (from `cases.json`) | 8 schedulers | `+S 1` |
|---|---|---|
| A queued child runs before the yielder continues: `[child, main]` | 10,000 of 10,000 | 10,000 of 10,000 |
| Two fibers alternate: `[a1, b1, a2, b2]` | 9,828 of 10,000; three other orders | 10,000 of 10,000 |
| A child killed before it starts never runs | 10,000 of 10,000 | 10,000 of 10,000 |
| Two senders to one receiver arrive in send order | 9,991 of 10,000 | 10,000 of 10,000 |

With one scheduler the BEAM gave the expected order every time, but no document
promises it. Timers, I/O and the reduction budget (4,000 reductions before a forced
switch, [`erlang:bump_reductions/1`](https://www.erlang.org/doc/apps/erts/erlang.html#bump_reductions/1))
can change it. A deterministic Quill on the BEAM must own its run queue. That is the
baton, at 1.3 to 1.4 µs a hand-off.

Concuerror explores many interleavings of real Erlang processes
([parapluu/Concuerror](https://github.com/parapluu/Concuerror)). So "OTP gives no way to
test concurrent code" is false. What the baton gives instead is one fixed order, the
same in tests and in replay, at the cost above.

### Measurements

**Effect steps, in one VM** (`qbench steps`: medians of 15 after 3 warm-ups; node:
`js-bench.mjs`, the same method):

| Workload | BEAM, 8 schedulers | BEAM, `+S 1` | JS runtime on node | Cited |
|---|---|---|---|---|
| `qChain(100000)`: 100,000 `flatMap` closures, built and run | 12.7 ms | 11.2 ms | 10.3 ms | node 19.3 ms on the study's day |
| The same, as the main fiber on the scheduler | 13.6 ms | 12.5 ms | — | — |
| Direct-style loop of 100,000 steps, check in the process dictionary | 1.5 ms | 2.3 ms (min 1.2) | — | Go direct style 1.02 to 1.09 ms |
| The same, check in `atomics` | 4.0 ms | 3.6 ms | — | — |
| 256 fibers × 256 steps | 13.7 ms | 10.1 ms | 5.8 ms | — |
| 2 fibers × 50,000 `YieldNow` | 143.9 ms | 131.4 ms | 11.8 ms | — |
| 50,000 message round trips, no scheduler | 51.9 ms | 44.2 ms | — | — |
| Memory per fiber parked on a Deferred (100,000 fibers) | 3,396 bytes | — | — | JS 1,498 bytes; goroutine 4,216 bytes |

**Whole processes** (hyperfine; peak RSS and instruction counts from its JSON).
"Tuned" is `+S 1 +A 0 +SDcpu 1 +SDio 1 +P 1024 +Q 1024 +t 65536`:

| Program | Wall median (min) | Peak RSS | Instructions |
|---|---|---|---|
| node, hello | 39.9 ms (32.0) | 45.1 MiB | 97 M |
| erl, hello | 211.2 ms (174.1) | 61.0 MiB | 715 M |
| erl tuned, hello | 158.0 ms (143.8) | 35.5 MiB | 649 M |
| node, emitted `file_fanout` | 58.2 ms (50.3) | 51.5 MiB | 171 M |
| erl, `qfanout` | 219.4 ms (191.5) | 61.2 MiB | 727 M |
| erl tuned, `qfanout` | 157.7 ms (144.4) | 35.7 MiB | 659 M |
| node, emitted `fold-generic`, n = 10,000,000 | 103.6 ms (98.9) | 130.3 MiB | 523 M |
| erl, `fold-generic`, Array as a tuple | 1,009.2 ms (839.0) | 699.7 MiB | 3,673 M |
| erl, the same, Array as a list | 721.8 ms (690.9) | 539.6 MiB | 3,208 M |
| erl, the same, Array as an OTP `array` | 1,454.1 ms (1,309.4) | 834.5 MiB | 6,088 M |
| erl, a 10,000,000-step effect loop | 954.5 ms (916.4) | 61.5 MiB | 4,739 M |
| erl tuned, the same loop | 755.8 ms (744.7) | 35.9 MiB | 4,751 M |
| erl tuned, a 1,000-step loop | 158.0 ms (148.3) | 32.6 MiB | 658 M |

`beam.smp` is an 11 MB dynamically linked executable, and it needs the `kernel` and
`stdlib` applications (6.9 MB and 14 MB on disk).

**The fold, apart from building the range** (`qbench fold_split`, medians of 15;
node: `fold-split.mjs`, medians of 5):

| Array held as | Build the range | Fold alone |
|---|---|---|
| node, JS array | 61.2 ms | 33.1 ms |
| tuple | 222.3 ms | 147.3 ms |
| list | 146.2 ms | 111.9 ms |
| OTP `array` | 446.1 ms | 197.1 ms |

The fold runs in the form the emitter writes today: a dictionary of the protocol's
members and one call through it (`$dict0.fold(...)` over `$Array.fold`). A tuple is the
representation the emitter would need, because `Array` indexes in constant time, and a
list cannot. The fold alone is 4.5 times slower than node in this run (an earlier trial
run gave 7.9 times: 134 ms against 17 ms). The whole program takes 7.0 times node's
instructions, which is the criterion's measure.

`bench/fold-generic.quill` no longer compiles: the checker's rule S31 makes `fold`,
which calls a foreign `range`, return an Effect. `run.sh` measures a copy that takes
the array as an argument. The work measured is the same.

**Go numbers are cited, not re-run.** `spike/native-go` does not exist, so no Go-emit
measurement exists. The Go rows come from
[native-runtime.md](native-runtime.md#measurements), measured on another day under
another load. Node's numbers moved between the two days (`qChain` 19.3 ms then,
10.3 ms now; the fold program 447 ms then, 104 ms now), so read across the two documents
with care.

### Against the spike's pass and fail conditions

| Condition | Result |
|---|---|
| Pass: the same literal expected results on the ported subset | Met: 106 of 106, and 0 mismatches in 212,000 repeat runs |
| Pass: the native-runtime kill criteria on the I/O program | Not met. See the CLI criteria below. These criteria do not decide a server target |
| Pass: every kernel member that needs a language change is listed | Met: floats (NaN, infinities), strings (UTF-16), the host error. Library costs: data-map keys and order. Kernel work, with no language change: masks against exit signals, a monitor per fiber, a shared Scope, early host wakes |
| Fail: an expected result has to change | **Fired:** `nan-in-data` |
| Fail: CPU throughput misses the criteria | **Fired:** `fold-generic` at 7.0 times node's instructions, against at most 0.5 times |
| Fail: deterministic scheduling cannot hold | Not fired with the baton. Bare BEAM order is not deterministic with 8 schedulers |

The CLI kill criteria of
[native-runtime.md](native-runtime.md#the-first-slice-and-its-kill-criteria), recorded
as facts:

| Criterion | Pass if | BEAM result |
|---|---|---|
| Binary | static, one file, ≤ 5 MB | Fails: an 11 MB dynamic `beam.smp` plus `kernel` and `stdlib` |
| Start and RSS | ≤ 1/5 of node on `file_fanout` (10.2 ms, 10.1 MiB) | Fails: 157.7 ms, 35.7 MiB tuned |
| Effect step | `qChain(100000)` ≤ 1/4 of the JS runtime (2.6 ms today) | Fails with closures: 11.2 to 12.7 ms. A direct-style loop takes 1.5 to 2.3 ms, but the emitter would have to compile `qChain` to a loop |
| Deep loop | 10,000,000 steps, RSS < 50 MiB | Passes with tuned flags: 35.9 MiB. Fails with default flags: 61.5 MiB, of which the boot alone is 61.0 MiB |
| Higher-kinded fold | ≤ 1/2 of node's instructions | Fails: 7.0 times |
| Agreement | every `file_fanout_test.go` assertion | **Unmeasured.** `driver.mjs` is not ported. On the good fixtures the output is the same bytes as node's. On a missing root the message text differs (`Error: enoent` against node's `ENOENT: no such file or directory, scandir ...`), which is the host-error question again |

### Server criteria to derive (unmeasured)

The target program for a BEAM back end is a long-running server: a notes graph shared
per group, group chat as in tavern (an Elixir and Phoenix application), and atproto
Spaces. None
of these criteria is measured. Each one needs a threshold before the next study, so the
answer can fail. The natural baseline is the same measure on tavern's Elixir code:

- Processes and connections per GiB. The spike gives one input: 3.3 to 3.4 KB per parked
  fiber, against 327 words (2.6 KB) for a bare process
  ([Efficiency Guide, "Creating an Erlang Process"](https://www.erlang.org/doc/system/eff_guide_processes.html)).
- Fan-out latency: one message to every member of a group.
- Crash isolation per group: one group's defect does not stop another's work, under
  real supervisor shutdown.
- Hot code upgrade. The BEAM keeps two versions of a module. When a third is loaded,
  "the old code and any processes lingering in it are terminated"
  ([Compilation and Code Loading](https://www.erlang.org/doc/system/code_loading.html)).
  An effect value is a closure, so how long-lived fibers survive an upgrade is open.
- Nanoseconds per effect step under a server load, not a micro-benchmark.

### The counter-argument

A BEAM developer already has three things:

1. **OTP**: links, monitors and supervisors. They give structured lifetimes and
   restart policy, and they have decades of production use.
2. **Gleam**: a sound statically typed language on the BEAM, with typed `Result`
   errors, typed `Subject`s for messages, and a JavaScript target. Its FAQ declines an
   effect system ("The compiler performs a limited amount of effects tracking
   internally") and lists "Exception based error handling" as not planned
   ([FAQ source](https://github.com/gleam-lang/website/blob/main/pages/frequently-asked-questions.djot)).
   An exit reason is `Abnormal(reason: Dynamic)`
   ([process.gleam](https://github.com/gleam-lang/erlang/blob/main/src/gleam/erlang/process.gleam)).
3. **Elixir**: v1.20 type-checks every program by inference, with no annotations yet
   ([v1.20 release](https://elixir-lang.org/blog/2026/06/03/elixir-v1-20-0-released/);
   [design paper](https://arxiv.org/abs/2306.06391)).

The BEAM also has effect-row languages: Saga infers effect rows and compiles handlers to
Core Erlang ([saga](https://github.com/dylantf/saga)), and hirð has effect rows, typed
actors and OTP supervision ([hird](https://github.com/no-materials/hird)). Cure carries
kernel-checked refinements ([cure-lang](https://github.com/cure-lang/cure-lang)). So
"typed language on the BEAM" and "effect rows on the BEAM" are both taken.

Quill's candidate answers, as drafted before the council:

- (a) The capability row turns tavern's rule "every domain operation takes a Scope"
  (tavern's `docs/design/scoped-reads.md`, a separate project) into a type error.
- (b) The typed error channel crosses fiber boundaries: a join returns the child's typed
  failure, interruption and defect as one Cause.
- (c) The checker holds facts from effects (`ensure`, `requires`), determinism by type,
  and derived decoders ([#checker-knows-effects](../design.md#checker-knows-effects)).
- (d) Deterministic, replayable scheduling for tests of concurrent code.

### The council on the counter-argument

Three members read the evidence and the draft: gpt-6.2-sol (codex), claude-fable-5-2 and
opus (claude). All three returned **SHIP WITH CHANGES**: both verdicts hold, and the
counter-argument was overstated. The record is on task `ts-2777a5`. Their objections, all
accepted:

- **(a) uses the wrong baseline.** In Gleam, an opaque `Scope` that only the
  authentication module can build makes a forgotten check a compile error, with no
  effect system ([opaque types](https://tour.gleam.run/advanced-features/opaque-types/)).
  An opaque grant type that the permission check returns covers by-id loads too. The
  row adds two things. First, inference: no `Scope` parameter to thread by hand.
  Second, a direct database call shows up in the row. The second rests on the
  unvalidated rule that a module which touches the host is its own service, and it holds only for
  code written in Quill. tavern's three direct `Repo` calls were in the Phoenix web
  layer. The real rival is "Saga or hirð plus a convention for facts".
- **(b) stops at the fiber boundary.** `qrt` has no monitor or link. A probe confirmed
  the effect: a fiber killed from outside hangs the scheduler, or leaves its joiner
  waiting with no defect. Under real supervision a process is shut down with `shutdown` and
  then `kill`, and no mask holds against `kill`. Crash isolation and "finalizers run"
  were never tested together.
- **(c) has a lifetime problem.** tavern drops its permission snapshot because roles go
  stale after a ban or a timeout, and it decides again inside each transaction. A
  checker fact "the reader is a member" is the same snapshot unless the fact ends with
  one transaction. The design must say how long a fact lives.
- **(d) is half true.** Concuerror exists. What Quill offers is one fixed order, the same in
  tests and in replay.
- **The spike measured an architecture a server does not want.** One baton uses one
  core. Two alternatives keep OTP as the only process model:
  1. One OTP process per group, with Quill's fiber runtime inside it as an interpreter,
     as on JS. This gives a fixed order per group, parallel groups and one supervisor
     per group. It needs no baton, no early-wake hold and no copy at fork.
  2. Direct-style code on plain OTP processes, with the baton kept for tests only.
     Rows and facts do their work at compile time, and the emitted code is plain Erlang.

  The cost gap between them is 11.2 to 12.7 ms against 1.5 to 2.3 ms per 100,000 steps.
- **Give the "not now" numeric thresholds**, so that it can fail.

Read of the counter-argument, after the council: what Quill might give a BEAM developer
is not on the BEAM. It is a compile-time property, a requirement row plus checker facts
in one language, and it can be tested on the JS target today. If Gleam with opaque
witnesses rejects the same bugs at a similar annotation cost, the BEAM case for this
program is gone. If Quill rejects bugs that Gleam can reject only by convention, a BEAM
target has a reason. Its form would be the second alternative above, not the baton.

### Recommendation

1. **No BEAM target now.** Two fail conditions fired (NaN, fold throughput). The server
   criteria are unmeasured, and the counter-argument's strongest claim has a cheaper
   rival.
2. **Run the decisive test first, with no BEAM work.** Write tavern's visibility rules
   twice. The first version is Gleam with an opaque `Scope` and opaque grants. The second is Quill
   on the JS target, with a requirement row and module-owned facts
   ([#layer-type](../design.md#layer-type);
   design.md "Opaque types, module-owned facts and assume"). Count which of tavern's
   recorded bugs each version rejects at compile time: the 3 handler bugs, the 7
   unscoped by-id call sites and the 3 direct `Repo` calls. Count the annotation cost
   too.
   **Run: it favours Quill narrowly** ([visibility-rules.md](visibility-rules.md)).
   Both refuse the unscoped reads and the write that skips its decision, and both
   accept the incomplete rule (H3), at about the same cost. Quill alone refuses a
   handler's call to a store that several contexts share (tavern's 2 `Repo` calls), and
   only where the handler's signature states a closed row. Both accept a handler that
   opens the store itself, and a host call.
3. **The candidate first slice, if that test favours Quill**: the group membership
   authority, "who may read what in a space". It is long-running and security-critical,
   and the capability row is what it would test. Build it as direct-style code on plain
   OTP processes, or as one scheduler per group. Measure it against the server criteria
   above, with tavern's Elixir code as the baseline.
4. **Language changes that hold for any non-JS target**: NaN and the infinities,
   UTF-16 strings, and a host-neutral error. These were decisions 5 and 6 of the Go
   study, and NaN is new here.

## Decision 2: the compiler language

**Verdict: stay on Go.**

- Nothing the BEAM gives helps a compiler (claim (a)). Gleam moved its compiler off
  Erlang for static types.
- A BEAM SDK does not need its compiler written in a BEAM language (claim (b)). Gleam,
  hirð and Saga ship Rust binaries.
- The main cost of a move: the playground runs the Go compiler as WebAssembly
  (`cmd/quill-wasm`, `playground/src/compiler/`), and the repository holds 63,714
  non-test lines of Go outside `spike/`. Gleam also compiles its compiler to WebAssembly for its browser tour
  ([compiler-wasm](https://github.com/gleam-lang/gleam/tree/main/compiler-wasm)), so a
  browser build is not specific to Go. A rewrite would buy nothing that the current
  build lacks.
- No evidence in this study supports a move to Rust, Erlang or Elixir. Self-hosting in
  Quill is a separate question, and this study does not answer it.

## Prior art

| Project | What it is | State, read 2026-12-08 |
|---|---|---|
| Gleam | Typed language, Erlang and JS targets; emits Erlang abstract format ([erlang-generation](https://github.com/gleam-lang/gleam/blob/main/erlang-generation/src/lib.rs)), not Core Erlang | Active |
| purerl | PureScript to Erlang; `Effect` is a function of no arguments ([Effect.erl](https://github.com/purerl/purescript-effect/blob/master/src/Effect.erl)) | Its README recommends the newer [purescript-backend-erl](https://github.com/id3as/purescript-backend-erl) ([purerl](https://github.com/purerl/purerl)) |
| Hamler | Haskell-style language on the BEAM ([hamler](https://github.com/hamler-lang/hamler)) | Last commit 2021-10-14. No stated reason for stopping |
| Alpaca | ML-style language on the BEAM ([alpaca](https://github.com/alpaca-lang/alpaca)) | Last commit 2019-04-07. README: the typer is "begging for a complete rewrite". No stated reason for stopping |
| Caramel | OCaml to Core Erlang ([caramel](https://github.com/leostera/caramel)) | Archived. No stated reason found |
| Firefly (was Lumen) | Ahead-of-time BEAM compiler aimed at WebAssembly ([firefly](https://github.com/GetFirefly/firefly)) | Archived. No stated reason found |
| Saga, hirð, Cure | Effect rows on the BEAM (Saga, hirð); kernel-checked refinements (Cure) | Active, small teams. Saga and hirð compilers are Rust, Cure's is Elixir |
| NVLang | Typed `Pid[τ]` and `Future[τ]` to Core Erlang, "within 7.5% of native Erlang", no effect tracking ([arXiv 2512.05224](https://arxiv.org/abs/2512.05224)) | Paper |
| Concuerror | Systematic testing of Erlang interleavings ([Concuerror](https://github.com/parapluu/Concuerror)) | Not archived; last push 2026-06-24 |
| AtomVM, Popcorn | A small BEAM that runs in the browser as WebAssembly ([AtomVM](https://github.com/atomvm/AtomVM)); Elixir in the browser ([Popcorn](https://popcorn.swmansion.com/)) | Active |

On Core Erlang as an emit target: the compiler documentation says "the exact format of
Core Erlang files is not documented, and can change between releases"
([compile, `from_core`](https://www.erlang.org/doc/apps/compiler/compile.html)).
`cerl`'s "API is not guaranteed to remain compatible between releases"
([cerl](https://www.erlang.org/doc/apps/compiler/cerl.html)). The 1.0.3 specification
was announced at an Uppsala address
([erlang-questions, 2004](https://erlang.org/pipermail/erlang-questions/2004-November/013621.html))
that no longer serves it. Gleam's choice of abstract format avoids that instability. Of
the four stopped projects, none states a reason, so this study draws no lesson from
why they stopped.

## Unmeasured

- Every server criterion: processes and connections per GiB, fan-out latency, crash
  isolation per group, hot code upgrade, nanoseconds per step under load.
- Free mode (no baton) as a production mode, and both architectures the council
  proposed.
- Services, layers, observers and the shared Scope on the BEAM (64 cases).
- Fibers under real supervision, and the cost of a monitor per fiber. The probe shows
  only that the spike fails without one.
- Atomic Ref modify for parallel fibers.
- The cost of normalising data-map keys.
- The `file_fanout_test.go` assertions, through a port of `driver.mjs`.
- Go-emit numbers: `spike/native-go` does not exist, so Go rows are cited.

## How to reproduce

`spike/beam-runtime/run.sh <out-dir>`, run through `heavy` on a quiet machine. It needs
`erl` and `erlc` (OTP 29), `node`, `go` and `hyperfine`. It builds the node baselines
from this checkout and writes every log and hyperfine JSON file into `<out-dir>`.
`summary.tsv` has the columns: command, median wall ms, minimum wall ms, median peak
RSS in MiB, and median instructions in millions.
