# JavaScript targets for type-directed emission

These hand-written modules are the target for design.md#type-directed-emission. Each mirrors its named Quill source:
the source binding names and values are preserved, and type declarations have no JS
binding. Compiler-generated pure prelude helpers may appear as local implementation code.

## Decisions and conventions

- ADT and error values are flat objects with a string `_tag`, followed by fields in source
  order. This matches JS discriminated unions and keeps the values inspectable across the
  boundary. Errors remain data objects here; no example needs a captured stack. A type
  whose constructors are all nullary is a string-literal union instead (design.md#string-literal-unions): `Red` is
  the JS string `"Red"` and its match is `switch (x)`. Errors are always objects.
- Lowering is TYPE-DIRECTED (design.md#plain-js-for-pure-code). An expression whose type is not Effect emits as
  plain JavaScript; only Effect-typed expressions build runtime nodes. An Effect value is
  a plain JS value and is never run because of where it sits, so a generic function
  carries a description through unchanged. A pure binding therefore has no `program`
  property, which is what a JavaScript consumer can see.
- Top-level bindings are plain `export const name = <expr>;` in the hazard order
  (design.md#top-level-order): no IIFE, not even for a recursive group. A call initializer carries
  `/* @__PURE__ */`; a literal, lambda or constructor value does not.
- Functions take one declared parameter list. `(a, b) -> body` emits as `(a, b) => body`;
  `f(a, b)` supplies every parameter in one call. A function that returns a function keeps
  a nested arrow type and is called in two steps, such as `make(2)(3)`. The emitter uses the
  declared arity directly for calls through any function value. It does not inspect
  `Function.length` at run time.
- A self tail call becomes a `while (true)` loop with parameter reassignment, so pure
  tail recursion is not bounded by the JavaScript stack (design.md#stack-safe-recursion). The rewrite finds a
  self call in every tail position — its own shape, a match arm, a branch, a let body —
  and the walk that decides is the walk that rewrites, so a body with no self call in
  tail position never gets a loop. Every other pure recursion, mutual and non-tail alike,
  uses the JavaScript stack; Effect-typed recursion stays on the runtime's trampoline.
  That stack can overflow; the stack-safe fragment is opt-in
  (design.md#stack-safe-recursion).
- A match in STATEMENT position is a switch or an if/else chain: a function body, a
  switch arm, a let body that is the function's result, a branch. The corpus emits no
  IIFE over a switch (`TestNoIIFEOverASwitchInTheCorpus`). An IIFE remains only where a
  match is a true sub-expression that cannot be lifted: an argument of `seq(...)`, whose
  scrutinee must not be hoisted above the effects sequenced to its left. The type
  checker's own sources have three such sites and no others
  (`TestTypeCheckerSourcesKeepOnlyArgumentPositionIIFEs`).
- A local `let` lifts to `const`s of the enclosing body where evaluation order allows,
  and never out of a conditional branch (ts-423958).
- Data matches use `switch` on `_tag`, the direct exhaustive JS form.
- A match on an Effect value is one handler. A match that ends in a catch-all is a
  `Catch`; any other is a `CatchTag` that lists every tag its arms name, so the runtime
  raises any other failure again untouched and the handler's last arm needs no tag test.
  The handler receives the error value once and tests `_tag` arm by arm. One handler keeps
  an error raised by one arm from reaching a sibling arm.
- Service methods are read at qualified call sites. `Service(label)` yields the
  capability, and each method call supplies its full parameter list. `run` wraps
  declared host methods in the same convention and lifts their plain results through
  `Sync(() => Ok(...))`; Quill-provided methods already return Effects. The host Map is
  installed at the external boundary; no module refers to a `host` global.
- The methods `run` wraps are the HOST CONTRACT: what main's R still needs after every
  `provide` and every declaration default (design.md#host-contract), not a suffix on the declaration. The
  checker hands the labels over sorted, so `run` filters that one array to find what the
  host left out and throws once naming all of them, before main runs. A module with no
  contract emits no check at all.
- The generator helper is named `gen`, matching the design.md#type-directed-emission generator form and keeping the
  sequencing code close to ordinary generator syntax. Runtime imports retain the public
  names already used by the JS runtime instead of introducing golden-only aliases.
- Unit is represented as JS `null` when it crosses a declared function boundary. Thus
  source `io.getName(())` passes `null` to the host method: the service declaration has a
  real unit parameter. `Map.new(())` emits `MapNew()` because
  `Map.new` is a nullary intrinsic and uses unit only as the source-level call token; its
  runtime constructor declares no value parameter. This is the boundary rule: preserve
  values for declared parameters and erase the unit token for nullary intrinsics.
- `/* @__PURE__ */` annotates call expressions only. Lambdas, literals, and template
  literals have no purity comment.
- design.md#top-level-order removes all recursive-group IIFEs. Function-only cycles emit as ordinary exported
  consts, and the value hazard example emits `w`, `g`, then `v` so delayed function reads
  happen only after the referenced value is initialized.
- The callback has arity two on both sides (design.md#arity-from-type, design.md#effect-callbacks). Its emitted call passes the
  callback directly; the statically known adapter reduces to the same two-argument
  convention and has no work to do.
- Option and Array examples import their shared helper objects and alias them to the
  source namespaces. Their design.md#type-directed-emission calls use each helper's definition arity.
- A foreign member is DIRECT wherever the JavaScript shape and the Quill representation
  already agree, and converted only where the declared type says so (design.md#import-javascript). design.md#type-directed-emission made the
  shapes agree, so the conversions are two and both are visible in
  `emit-foreign-members.js`: a declared `Option<a>` result reads a host answer through
  `fromNullable`, and a member whose declared result is an Effect PERFORMS inside
  `Perform(() => call, typed)`.
  - A module member is imported once by its JavaScript export's name, aliased where the
    declaration renamed it (`trim as rename`), and a `default` member is a default import on
    its own statement. A global import names no package, so its member is the dotted path
    written in place (`Math.max(1.0, 9.0)`) and imports nothing. Only a member the program
    uses is imported.
  - A method is a member of its RECEIVER, and the receiver is its first argument (design.md#foreign-methods):
    `bump(counter)` is `counter.bump()`. A property is a read of the receiver and nothing
    else: `size(counter)` is `counter.size`. So neither imports anything: the receiver
    carries them. `as` names the JavaScript member for both, which is why `bump` and
    `bumpAgain` are the same call.
  - `Perform`'s second argument is the channel, read from the DECLARED error row: a host
    failure is a typed failure when that row holds the JsError case and a defect otherwise,
    including for a bare `e` (design.md#js-error). The row is readable because P26 leaves one
    row-variable hole per union and the checker binds each hole before it records the
    binding, so `(JsError)` is the case the author wrote.
  - A callback is a plain Quill lambda. One that runs an Effect does so through a runner
    made in the calling fiber (design.md#effect-callbacks); the emitter passes it unchanged.
  - A member call supplies its whole declared parameter list. A callback parameter is
    wrapped where it is bound, so the host receives a function that runs it.
  - A member with NO declared parameter is a READ: `Math.PI`, not `Math.PI()`, which would
    throw. A member whose result is an Effect is the exception, because an Effect is
    deferred and the read must happen when it runs, so it stays a call inside the thunk.

## Runtime imports used by the goldens

All imports below come from the two named modules; every import in a golden is listed.

| Name | Module | Signature | Availability |
| --- | --- | --- | --- |
| `Succeed` | `runtime/js/index.js` | `(value) => Effect` | Exists today |
| `Fail` | `runtime/js/index.js` | `(error) => Effect` | Exists today |
| `FlatMap` | `runtime/js/index.js` | `(effect, continuation) => Effect` | Exists today |
| `Catch` | `runtime/js/index.js` | `(effect, handler) => Effect`; handler receives the typed error value | Exists today |
| `CatchTag` | `runtime/js/index.js` | `(effect, tags, handler) => Effect`; handler receives a typed error whose `_tag` is listed | Exists; reads the error's string `_tag` |
| `Sync` | `runtime/js/index.js` | `(thunkReturningResult) => Effect` | Exists today |
| `Ok` | `runtime/js/index.js` | `(value) => Result` | Exists today |
| `Service` | `runtime/js/index.js` | `(label) => Effect<capability>` | Exists today |
| `MapNew` | `runtime/js/index.js` | `() => MapValue` | Exists today |
| `MapSet` | `runtime/js/index.js` | `(table, key, value) => unit` | Exists today |
| `MapGet` | `runtime/js/index.js` | `(table, key, fallback) => value` | Exists today |
| `DataEqual` | `runtime/js/index.js` | `(left, right) => boolean` | Exists today |
| `gen` | `runtime/js/emitter.js` | `(generatorFactory) => Effect` | New in design.md#do-as-generator; drives a single-shot generator through Effect nodes |
| `option as Option` | `runtime/js/emitter.js` | `Option.map(option, f) => option` | Data first over flat option values |
| `array as $Array` | `runtime/js/emitter.js` | `$Array.fold(array, initial, f) => value` | Data first over plain JavaScript arrays |
| `fromNullable` | `runtime/js/emitter.js` | `(value) => Option` | design.md#nullable-option, S23; the one conversion a declared `Option<a>` result gets: a host answer that is null or undefined becomes `{ _tag: "None" }` |
| `Perform` | `runtime/js/index.js` | `(thunk, typed) => Effect` | design.md#effect-members, design.md#js-error, design.md#sync-or-async; a whole host call: capture what it throws, then adopt what it answers, both on the channel `typed` names |
| `MakeRunner` | `runtime/js/index.js` | `() => Effect<Runner>` | design.md#effect-callbacks; the core member `makeRunner`, read off the running fiber; `RunWith`, `RunExitWith` and `ForkWith` take the runner |
| `Unreachable` | `runtime/js/index.js` | `(why) => never` | design.md#unreachable; the core member `unreachable`, whose precondition is false, so a checked program never reaches the throw |

The current runtime's `Catch` passes the typed error value to the handler, not a Cause; the
arm-by-arm tag tests use that contract. `CatchTag`, Map keys and `DataEqual` read flat `_tag`
data. `list` and `option` take definition arity and read flat values. `Map` and `Ref`
members are the runtime functions themselves (`MapNew`, `MapGet`, `RefGet`, ...), reached
directly: an alias would shadow the JavaScript `Map` the run boundary uses.

## Files and rules exercised

A golden here is HAND-WRITTEN output the emitter must reproduce (design.md#emitter-goldens). It is not a
recording of what the emitter currently does: a golden generated from the emitter checks
nothing. So:

- The PURE files are the acceptance test. `TestPureGoldensMatchByteForByte` compares the
  emitter's output with each one, byte for byte, and `TestD40PureGoldensRunUnderNode` runs
  each one under node.
- `b-do-block.js`, `f-finalized.js`, `j-do-failure.js`, and `service-callback.js` are
  hand-written EFFECT targets. The byte gate compares each with the emitter output. The
  first three exercise generator sequencing, failures, and finalizers; service-callback
  exercises the host callback boundary.
- `consumer.js` imports `area` from `d-adt-match.js` and prints 20. Hand-written, with no
  Quill source, so it is only run, never compared.
- `effect-mutual-recursion.js` and `emit-constructor-field-collision.js` are also
  hand-written byte-gated targets. The first checks plain mutual recursion. The second
  checks constructor identity fields and a do block whose final pure value is lifted.

- `d-adt-match.js`: `testdata/d-adt-match.quill`; ADT, exhaustive switch, `pi`, and pure
  top-level call. This source sets `total` to `area(Rect { width: 2.0, height: 3.0 })`,
  which evaluates to `6.0`. PURE.
- `emit-call-conventions.js`: `regress/emit-call-conventions.quill`; partial and
  over-saturated calls. PURE.
- `emit-foreign-members.js`: `regress/emit-foreign-members.quill`; every member kind in one
  module (value, `as`, `default`, `method`, `property`, `effect`, global by path) and both
  conversions (a declared `Option` result, and `Perform` on the typed and the defect
  channel). Its imports name `host-kit`, which exists nowhere in this repository, so it is
  compared byte for byte and NOT run; the behaviour behind it is run by `internal/emit`
  against `regress/foreign-fixture.mjs`, one regression per member kind.
- `emit-hazard-order.js`: `regress/emit-hazard-order.quill`; value hazard ordering from
  design.md#top-level-order, with no IIFE. PURE.
- `option-map.js`, `option-doubled.js`: their corresponding
  regressions and imported pure prelude helper calls. PURE. `option-doubled` is the brief's
  acceptance example, written out in full.
- `effect-mutual-recursion.js`: `regress/effect-mutual-recursion.quill`; function-only
  mutual recursion without an IIFE. Its name says effect, its body is pure recursion; it is
  the counterexample to "recursion needs an Effect".
- `emit-constructor-field-collision.js`: `regress/emit-constructor-field-collision.quill`;
  `_tag` stays distinct from `tag` and `fields` through matches, errors, and map keys.
  Its `main` uses `gen`, so it belongs to design.md#do-as-generator.

## Metrics baseline

`go test -v ./internal/emit -run TestEmitCorpusMetrics` prints, per accepted source module
in `testdata/`, `regress/`, and `program/`, runtime-helper reference count, maximum delimiter nesting,
and emitted byte size, followed by totals
(helper references and bytes summed; maximum depth is the maximum across modules). Files
that do not parse or check are counted as skipped because they have no emitted module today.
A module the emitter has no encoding for prints as a REFUSED row carrying the reason, so the
totals never read as complete when they are not. One such module exists: a protocol member
call whose dictionary is a parameter of its binding has no callee to emit, because
dictionary-passing emission does not exist yet.

Measured over the same 83 modules before and after design.md#type-directed-emission's type-directed lowering:

| | helper references | bytes | max nesting |
| --- | ---: | ---: | ---: |
| before (trampoline, `$force`/`$app`/`$adapt`) | 3461 | 102,020 | 29 |
| after (type-directed, statements in statement position) | 541 | 31,723 | 29 |

The deepest nesting is unchanged because it belongs to a let-binding chain in
`effect-value-positions.quill`, which is straight-line code rather than recursion. The
statement-position rule costs bytes rather than saving them: a match in a function body or
a switch arm is a switch statement, and a switch statement is longer than the IIFE it
replaced.
Over all 85 checked modules the total is 560 helper references and 32,884 bytes.
### What the statement-position rule costs on the stack

The type unifier's recursion cycle is six Quill functions calling each other: `unifyNodes`
→ `unify` → `unifyPrepared` → `unifyMemo` → `unifyRightVariable` → `unifyRemember` →
`unifyNodes`. Measured by running the oracle's deep-chain case to its overflow and counting
the frames of the RangeError (node v26.3.0, 984 KB stack):

| | frames per level | bytes per level | depth before the overflow |
| --- | ---: | ---: | ---: |
| with an IIFE per nested match | 9 (6 calls + 3 IIFEs) | 1520 | 631 |
| statements in statement position | 6 (6 calls) | 1768 | 543 |

Removing the three IIFE frames made the six remaining frames about 74% larger each, because
an inlined arm body puts its whole nested match in the enclosing function's frame. Three
frames fewer cost 14% of the depth. The trade is deliberate: the frames were frames the
source never asked for, and the boundary is recorded by `program/stack_boundary_test.go`
rather than hidden.
