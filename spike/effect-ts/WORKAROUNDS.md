# The four workarounds, counted

The spike. Written deliberately in Effect-TS against `~/build/effect-v4`
(`effect@4.0.0-rc.115`) so the count is a measurement rather than an argument.

Every claim below is either a build-time assertion or a program that was run.
Line numbers in `~/build/effect-v4/packages/effect/` were read on 2026-09-30.

**The score: three of the four workarounds are still needed. The fourth is
avoidable, and the cost of avoiding it is itself a finding.** None of the three is
free, and two of them have a second consequence the record does not list.

---

## Summary

| # | Workaround | Needed here? | Where it bit | Cost |
|---|---|---|---|---|
| 1 | A second calling convention | **YES** | 5 combinators | Every arity-1 combinator is single-convention, so pipeline code is `.pipe`-shaped by fiat |
| 2 | String-keyed Context | **YES** | `src/host.ts:51,53` | The type checker refuses a mismatched capability and the runtime does not |
| 3 | Type-level programming for a decoder | **NO** | `src/domain.ts:44-214` | 169 hand-written lines for ten field descriptions |
| 4a | `R` marked covariant | **YES** | `probes/covariance.ts` | A requirements row is not a dependency |
| 4b | `E` erased at the boundary | **YES** | `probes/e-erased.ts` | Every entry point must catch by hand or lose the channel |
| 5 | Constructing a heterogeneous error union | partly | `probes/error-union.ts` | 1 line per case to declare, completeness only inside a combinator |

---

## 1. A second calling convention

**Needed. 5 combinators, 1 hard impossibility.**

Effect v4 has largely retired `Dual` as a construct: `Effect.ts` no longer imports
it. What remains is `Function.dual` (Function.ts:102) and - far more widely - the
shape is inlined into the declared overloads of the combinators themselves.

**Measured scale.** `1170` data-last overload sites across `83` files in
`packages/effect/src`; `Effect.ts` alone has `114`. `875` direct `Function.dual`
applications across `68` files.

| Where | File and line | What |
|---|---|---|
| The helper | `Function.ts:102` | `export const dual` |
| The impossibility | `Function.ts:120-124` | `case 0: case 1: throw new RangeError("Invalid arity")` |
| `Effect.map` | `Effect.ts:2426` | `(f) => (self)` and `(self, f)` |
| `Effect.forEach` | `Effect.ts:777` | `(f) => (self)` and `(self, f)` |
| `Effect.provide` | `Effect.ts:5882` | `(layer) => (self)` and `(self, layer)` |
| `Effect.catchTags` | `Effect.ts:2843` | `(cases) => (self)` and `(self, cases)` |
| `Context.get` / `getUnsafe` | `Context.ts:1033`, `Context.ts:988` | `(service) => (self)` and `(self, service)` |

Those five are the ones this program goes through; `Context.get` is `getUnsafe`
under a second name (`Context.ts:1033` is `export const get = getUnsafe`). The
number is not 5 in the library; it is the 1170 above.

**What it cost this program.** Three things, in order of size.

1. **Every single-argument combinator is single-convention.** `Function.dual`
   throws for arity 1, so the second convention does not exist there and the API
   has already chosen. `Effect.map` is data-last, so every transformation in this
   program is written `x.pipe(Effect.map(f))` or `Effect.map(f, x)`, chosen per
   line. `probes/calling-convention.ts:30-35` shows both shapes side by side.
2. **I could not make my own two- and three-argument functions dual without
   ceremony.** `analyse.leavesOf(samples, prefix)` and `domain.decodeSample(json,
   path, bounds)` are both natural `.pipe` targets and neither is, because making
   one dual means importing a helper whose entire purpose is to work around the
   host. Quill's design.md#parameter-lists (curried-canonical with derived uncurried forms) deletes this
   file rather than this choice.
3. **`Effect.forEach` is ambiguous at the call site.** Three call sites in
   `src/domain.ts` (162, 197, 213) each have the compiler pick between two
   overloads to work out whether `raw, fn` means `(self, f)` or `(f, options)`.

**Verdict: a pass for Quill.** design.md#parameter-lists makes one convention canonical and derives the
other, so no API carries two, and `Function.dual` has nothing left to fix.

---

## 2. String-keyed Context

**Needed. And it has a second consequence the record does not list.**

The row member in the type system is the service key's own type, so two
capabilities stay distinct *to the compiler*. The runtime slot is
`readonly key: string` (Context.ts:68) held in
`readonly mapUnsafe: ReadonlyMap<string, any>` (Context.ts:471), and nothing
connects the two.

| Where | File and line | What |
|---|---|---|
| The string identity | `Context.ts:68` | `readonly key: string` |
| The runtime join | `Context.ts:471` | `readonly mapUnsafe: ReadonlyMap<string, any>` |
| The hand-built overlay | `Context.ts:489-490`, `541`, `794` | `MaxDepth = 8`, `FlattenAfterBaseHits = 8` - a git-packfile trick, because a row union at run time has to be done by hand |
| The unguarded getter | `Context.ts:988` | `getUnsafe: <Services, S, I>(self, services: Key<I, S>): S` - **no constraint on `I`** |
| The documented gotcha | `Context.ts:168` | "Reusing the same key string for unrelated services makes them occupy the same slot in a `Context`" |
| This program | `src/host.ts:51`, `src/host.ts:53` | `Context.Service<Source, SourceShape>()("spike/Source")` and the same for `Render` |

**What it cost this program.** Two capabilities, two hand-written string keys
(`"spike/Source"`, `"spike/Render"`). Nothing derives them, nothing checks them,
and renaming a service is a find-and-replace with no compiler help.

**The consequence the record does not list.** `Context.get` constrains the key to
one the context type already mentions, so it refuses a mismatch *at the type
level*. The runtime does not refuse at all - it looks the string up and hands back
whatever is there.

`probes/slot-collision.ts` demonstrates it with two capabilities that are
unrelated in every way a type system can see - different shapes, different result
types, different error channels - and identified by the same string:

```
NetSource.key / FileSource.key               ["spike/Source","spike/Source"]
getUnsafe handed back                        file (it was asked for "net")
merged layers leave kind                     file
Context.get: type says                       refused (@ts-expect-error)
Context.get: runtime says                    no runtime error: the type checker refused and the runtime did not
```

That is the shape of the whole hole: the guarantee is a type-level fiction that
`mapUnsafe` does not enforce, and it is exactly the abstraction the language is
being asked to trust.

**Verdict: a pass for Quill.** design.md#service-keys derives the key from the declaration's type, so
there is no string to get wrong and no runtime map that can disagree with the type.

---

## 3. Type-level programming to get a decoder from a type

**NOT needed. 169 lines for ten field descriptions.**

The spike has no Schema, deliberately: design.md#preconditions is undecided and building against Schema
would assume the answer. So `src/domain.ts` reads every field by hand. This is
what that costs, and it is the number S1 exists to collect.

| Lines in `src/domain.ts` | Lines | What |
|---|---|---|
| 44-90 | 47 | six field readers: `field`, `asNumber`, `asString`, `stringField`, `numberField`, `arrayField` |
| 92-123 | 32 | four rules: timestamp shape, non-empty, ascending range, value in range |
| 125-214 | 90 | three decoders, of which one is recursive |
| **total** | **169** | **for ten field descriptions** |

Ten is the number of named fields in the document: `run`, `windows`, `name`,
`range`, `samples`, `kind`, `at`, `value`, `label`, `members` - six scalars and
four lists.

`probes/derived-decoder.ts` is the smallest decoder-from-a-type TypeScript accepts,
written to measure the workaround rather than to ship it. It is 205 lines, and it
works: `demo()` runs its ten descriptions against the real document and against the
broken one, and reports the failure at
`windows[0].samples[1].members[1].members[0].at` - the same location the
hand-written decoder in `src/domain.ts` reports.

Almost all of it is an ordinary function of ordinary data. **Exactly two constructs
are not:**

- `FieldsMatch` (probes/derived-decoder.ts:170-172), 4 lines - a conditional type
  over a mapped type, to check that a table of field descriptions matches the shape
  it claims to decode. Without it, nothing stops a `Field<number>` being attached
  to a `string` field.
- `Dispatch<T>` (probes/derived-decoder.ts:180-185), 6 lines - the recursion, which
  TypeScript cannot write as a conditional type at all, because a conditional type
  that refers to itself is a circular definition. The plain version is
  `decodeSample`, 4 lines, and it is an ordinary function.

**Two costs that surprised me, and both are findings.**

1. **The ADT needs two descriptions, not one.** `Sample` is a discriminated union,
   so a single description cannot fit both cases: `leaf` has `at` and `value`,
   `group` has `label` and `members`. The discriminant has to be read first
   (`decodeSample`, 4 lines). This is not a TypeScript limitation - the types do
   not say which fields a `Leaf` has - so it survives in any design, and it is the
   part of a decoder that no amount of type-level machinery removes.
2. **Error paths need a convention, and getting it wrong is silent.** My first
   version of `at` (probes/derived-decoder.ts:44-53) naively prefixed every error,
   and every path came out as
   `windows.windows.windows[0].range.range.range`. Nothing failed; the errors were
   just useless. The working rule is that combinators raise errors with an empty
   path, a callback owns the path of anything it delegates, and `at` skips a prefix
   that is already present. **A derived decoder that does not get this right is
   worse than a hand-written one**, and nothing in the type system complains.

Effect's own answer to the same problem is `Schema.ts` at 15463 lines, plus
`typeperf/` - a harness with regression gates on type instantiations, because the
workaround is expensive enough to need a budget.

**What a derived decoder would NOT remove.** The three domain rules (non-empty,
ascending range, value inside the enclosing window's range) are not derivable from
the types, and the ADT split above is not either.

**Verdict: a pass for Quill, and the largest single number in this document.**
design.md#type-level-interpreter makes a decoder-from-a-type an ordinary function of ordinary data. In
`probes/derived-decoder.ts` the reader, the combinators, the refinements, the
discriminating dispatch and the error type are already plain functions; the two
type-level constructs are the whole remainder, and under design.md#type-level-interpreter both become checks the
compiler runs. The two costs that surprised me above are costs Quill pays too, and
saying so is more useful than pretending the number is zero.

---

## 4. Variance lies

**Both halves needed, and both confirmed by compiling code.**

### 4a. `R` is declared covariant, and it is an input

`Effect.ts:117`:

```ts
export interface Effect<out A, out E = never, out R = never> extends Pipeable, Inspectable {
```

`A` and `E` are covariant, which is right. `R` is the row of requirements, and a
requirement is *consumed* by the computation, so `R` belongs on the
contravariant side - which is what `Context<in Services>` does at Context.ts:467.
It is declared `out`. (For contrast, `Layer.ts:54` declares
`in ROut, out E = never, out RIn = never`.)

`probes/covariance.ts:27-34`:

```ts
/** Needs `Nothing`, and says so. */
export const genuinelyNeeds = Effect.map(Nothing, (n) => n.tag)

/** Needs nothing at all. */
export const needsNothing = Effect.succeed("nothing required")

/** CONSEQUENCE. Under `out R` the empty row `never` is a subtype of every row. */
export const impostor: Effect.Effect<string, never, typeof Nothing> = needsNothing
```

**That compiles.** An effect that requires nothing is accepted where a consumer of
a capability is expected. Consequences a program pays:

1. **A requirements row is not a dependency.** `impostor` claims to require
   `Nothing` and does not. `Effect.provide(impostor, nothingLayer)`
   (`probes/covariance.ts:43-44`) ends with a row of `never` and builds, memoises
   and discards a layer, and the compiler cannot tell it from the honest one on
   the line above.
2. **The mismatch is absorbed by a string.** `Effect.Services<typeof genuinelyNeeds>`
   is the service key's own type; the runtime join is `mapUnsafe`, a
   `ReadonlyMap<string, any>` that checks nothing. See section 2.

### 4b. `E` is erased at the boundary

`Effect.ts:9030`:

```ts
export const runPromise: <A, E>(
  effect: Effect<A, E>,
  options?: RunOptions | undefined
) => Promise<A>
```

`E` appears in the parameter and never in the result. `probes/e-erased.ts` hands
the **same** effect to both runners:

| | Result | What a caller can say about a failure |
|---|---|---|
| `Effect.runPromise` (Effect.ts:9030) | `Promise<void>` | nothing; `catch` gets `unknown` |
| `Effect.runPromiseExit` (Effect.ts:9105) | `Promise<Exit<void, TheFourCases>>` | `_tag`, and `detail` narrows to `string` |

**What it cost this program.** Both entry points (`src/main-server.ts:22`,
`src/main-browser.ts:26`) must `Effect.catchTags` over all four cases *before*
`runPromise`, or the channel is gone. That is four handler lines plus a combinator
call at every exit from the typed world, and nothing enforces that you did it -
`Effect.runPromise` accepts any error channel and says nothing.

The honest form is available and cheap (`probes/e-erased.ts:80-92`): catch by tag
first, so what reaches `runPromise` has an error channel of `never`. The cost is
that the guarantee lives in a convention a person follows, not in a rule the
compiler applies - which is design.md#checked-error-boundary's whole point and the one thing this gets wrong.

**Verdict: a pass for Quill on both halves.** design.md#r-contravariant makes `R` contravariant where
consumed; design.md#checked-error-boundary says no function takes `Effect<A, E>` for arbitrary `E` and returns a
value that forgets it. Neither exists here in any form.

---

## 5. Constructing a heterogeneous error union (the fifth cost)

**Partly avoidable. 1 line per case to declare; completeness only inside a
combinator.**

The program needs four error types at once: two a host can raise (`NetFailure`,
`IoFailure`), one the parser raises (`JsonSyntaxError`), one the decoder raises
(`DecodeError`). R2 names the construction of such a union as the sharp edge.

**What it costs without Schema** (`probes/error-union.ts`, 97 lines):

| Cost | Lines | Note |
|---|---|---|
| Declaring the four | 16 | one class per case, across three files; no shared base, no registration, nothing connecting them |
| Naming the union | 1 | `type ProgramError = A \| B \| C \| D`. Nothing derives it; it can go stale |
| Handling all four | 8 | `src/main-server.ts:22-27` and `src/main-browser.ts:26-31`, once per entry point |
| Proving the four are handled | 0 | **the guarantee is a mapped type inside `Effect.catchTags`** |

`Effect.ts:2848` and `Effect.ts:2880` are the whole of that guarantee:

```ts
& (unknown extends E ? {} : { [K in Exclude<keyof Cases, Extract<E, { _tag: string }>["_tag"]>]: never })
```

A conditional type over a mapped type, per call site, that reconstructs "you
handled every tag" - the same reconstruction `Match.ts` performs in 2682 lines for
shapes rather than tags. And it only exists if you route your handler through
`catchTags`. `probes/error-union.ts:50-61` is a `switch` on `_tag` with no
completeness check, and it compiles; a fifth error type added by one person in one
decoder would reach it and be dropped.

**What Quill does not get free.** Row-polymorphic `E` does not make a union easy
to *construct* either. But the completeness half is free, because design.md#exhaustiveness makes `match`
on an ADT exhaustive by construction rather than by a mapped type per call site.

---

## A measured result that contradicts the design record

The record's item 4 lists `Match.exhaustive` as 2682 lines emulating exhaustiveness,
a language feature emulated in userland. This spike checked it, and for a
`_tag`-discriminated union TypeScript enforces exhaustiveness with no help at all,
by two separate mechanisms:

- a `switch` with no `default` over an unhandled case is **TS2366**;
- an `if` that narrows and then touches a property only the other cases have is
  **TS2339**.

Both are asserted in `probes/assertions.ts:48-67` by adding a third case to `Sample`
and watching both fire, so the file stops compiling if TypeScript ever stops doing
it. The shipped `analyse.leavesOf` uses the second mechanism and carries neither an
assertion nor a `default` arm.

**So design.md#exhaustiveness is cheaper for tag-dispatched ADTs than the record believes.** What is not
free is exhaustiveness over a *shape* rather than a tag, which is what
`Match.exhaustive` is for. The spike does not exercise that, so it is unmeasured
either way - and an unexercised feature is not evidence.

**A second negative result, about `Layer`.** design.md#row-entry-variance states that
`Layer<in ROut, out E, out RIn>` (Layer.ts:54) is "backwards on both row
arguments". `probes/covariance.ts:66-67` asserts the substitution a program
actually performs - "this layer stands in for that one" - and the compiler
**refuses** it, with an `@ts-expect-error` that stops the build if it ever stops
refusing. So the `ROut` half at least behaves correctly under structural
comparison. This spike does not settle the rest of the claim, and design.md#row-entry-variance's reasoning
about variance rather than assignability may be the disagreement.

---

## One source, two hosts

The brief asks whether this needs two interfaces. It does not, and the shape that
avoids it is worth recording because it is forced rather than chosen.

`Source.load` is declared over the **union of both hosts' failures**
(`src/host.ts:24-34`). The browser host can only raise `NetFailure`, the server
host only `IoFailure`, the type admits both, and neither host pays for the other's
case. That is what an honest two-implementation boundary looks like, and it is also
what a WIT interface is.

The cost: the row label must be the same in both hosts. Effect has no way to write
one program whose row is `{ net, render }` in one host and `{ file, render }` in
the other - a row is a union of labels, and a program that requires a union it
cannot name has no spelling. So the target-neutral names (`Source`, `Render`) are
forced, and `net`/`file` are two implementations of one of them.

Measured cost of the whole duality:

| | Lines |
|---|---|
| `src/program.ts` | 43 |
| `src/host-server.ts` (`file` + `stdout`) | 37 |
| `src/host-browser.ts` (`net` + `dom`) | 51 |
| `src/main-server.ts` | 30 |
| `src/main-browser.ts` | 34 |
| **difference between the two entry points** | **4 lines, naming no behaviour** |

The two hosts produce byte-identical output. `sh verify.sh` checks it with `diff`
and fails if they differ; it also checks the type checker, all four failure kinds
with their exit codes, and the 25-deep document. That script is the run log.

---

## What I know is weak

- **The `net` binding ran under Bun, not a browser.** `tools/serve.ts` is a Bun
  static server and `src/host-browser.ts` fell through to `console.log` because
  there is no `document`. The `document.body` branch of the `Render` binding is
  compiled but never executed.
- **The nesting in the shipped fixture is 3 deep; the proof is a generated one.**
  `data/run.json` nests three deep, because that is what a real document looks
  like. `bun tools/mkdeep.ts 25 > data/deep.json` nests twenty-five and the
  decoder handles it, so the recursion has no limit that 25 could have found.
  Still: 25 is a number, not a proof.
- **The `dispatch`, `parallel` and resource parts of Effect are untouched.** This
  spike measures one program, and a program that forks fibers or opens scopes would
  find more.
- **The type-level counts are greps, not an AST.** `1170` dual overload sites is a
  regex over `): (` followed by `self:`; the true number is higher, because some
  overloads are spread differently.
- **Four claims are `@ts-expect-error` assertions** - `probes/slot-collision.ts:70`,
  `probes/covariance.ts:66`, `probes/assertions.ts:52` and `:65` - which are only as
  good as the compiler continuing to behave. Each fails the build if that stops,
  which is the strongest form available without a test runner.
- **The workaround count is for one program.** A different program would find a
  different set. The number that transfers is the 1170 dual overloads and the 169
  decoder lines, not the tally.