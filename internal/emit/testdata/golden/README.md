# D40 JavaScript targets

These hand-written modules are the target for D40. Each mirrors its named Quill source:
the source binding names and values are preserved, and type declarations have no JS
binding. Compiler-generated pure prelude helpers may appear as local implementation code.

## Decisions and conventions

- ADT and error values are flat objects with a string `_tag`, followed by fields in source
  order. This matches JS discriminated unions and keeps the values inspectable across the
  boundary. Errors remain data objects here; no example needs a captured stack. A type
  whose constructors are all nullary is a string-literal union instead (D45.1): `Red` is
  the JS string `"Red"` and its match is `switch (x)`. Errors are always objects. The
  emitter implements these data shapes; the calling convention is a later slice.
- Data matches use `switch` on `_tag`, the direct exhaustive JS form.
- A single-tag match on an Effect value uses `CatchTag`. A match with multiple error
  constructors uses one `Catch`: its handler receives the error value once, switches on
  `_tag`, and returns a re-failure unchanged if the source match is partial. This avoids a
  second handler catching an error raised from the first handler. The two matches in
  `f-finalized.js` and `emit-constructor-field-collision.js` are exhaustive, so they need no
  default branch.
- Functions emit at their definition arity. A partial call creates a closure at the call
  site. An over-saturated call first applies the defined arity, then applies remaining
  arguments to the returned function.
- Service methods are read at qualified call sites. `Service(label)` yields the
  capability, and the method is applied in Quill's curried convention. `run` wraps
  declared host methods in the same convention and lifts their plain results through
  `Sync(() => Ok(...))`; Quill-provided methods already return Effects. The host Map is
  installed at the external boundary; no module refers to a `host` global.
- The generator helper is named `gen`, matching the D40 generator form and keeping the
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
- D40a removes all recursive-group IIFEs. Function-only cycles emit as ordinary exported
  consts, and the value hazard example emits `w`, `g`, then `v` so delayed function reads
  happen only after the referenced value is initialized.
- The D37 callback has arity two on both sides after D40.2. Its emitted call passes the
  callback directly; the statically known adapter reduces to the same two-argument
  convention and has no work to do.
- List and Option examples import the shared `list` and `option` helper objects and alias
  them to the source namespaces `List` and `Option`. Their D40 calls use each helper's
  definition arity.

## Runtime imports used by the goldens

All imports below come from the two named modules; every import in a golden is listed.

| Name | Module | Signature | Availability |
| --- | --- | --- | --- |
| `Succeed` | `runtime/js/index.js` | `(value) => Effect` | Exists today |
| `Fail` | `runtime/js/index.js` | `(error) => Effect` | Exists today |
| `FlatMap` | `runtime/js/index.js` | `(effect, continuation) => Effect` | Exists today |
| `Catch` | `runtime/js/index.js` | `(effect, handler) => Effect`; handler receives the typed error value | Exists today |
| `CatchTag` | `runtime/js/index.js` | `(effect, tag, handler) => Effect` | Exists; reads the error's string `_tag` |
| `Sync` | `runtime/js/index.js` | `(thunkReturningResult) => Effect` | Exists today |
| `Ok` | `runtime/js/index.js` | `(value) => Result` | Exists today |
| `Service` | `runtime/js/index.js` | `(label) => Effect<capability>` | Exists today |
| `MapNew` | `runtime/js/index.js` | `() => MapValue` | Exists today |
| `MapSet` | `runtime/js/index.js` | `(table, key, value) => unit` | Exists today |
| `MapGet` | `runtime/js/index.js` | `(table, key, fallback) => value` | Exists today |
| `DataEqual` | `runtime/js/index.js` | `(left, right) => boolean` | Exists today |
| `gen` | `runtime/js/emitter.js` | `(generatorFactory) => Effect` | New in D40.4; drives a single-shot generator through Effect nodes |
| `list as List` | `runtime/js/emitter.js` | `List.fold(f, initial, list) => value` | Exists today; D40 changes it from curried to definition arity and reads flat list cells |
| `option as Option` | `runtime/js/emitter.js` | `Option.map(f, option) => option` | Exists today; D40 changes it from curried to definition arity and reads flat option values |

The current runtime's `Catch` passes the typed error value to the handler, not a Cause; the
multi-tag switch uses that contract. The current `CatchTag`, Map keys, `DataEqual`, `list`,
and `option` implementations use the previous tagged representation or calling convention.
Their D40 contracts accept flat `_tag` data and the listed definition-arity calls. Those
runtime updates belong to the runtime/emitter slices; this slice records the intended API.

## Files and rules exercised

- `d-adt-match.js`: `examples/d-adt-match.quill`; ADT, exhaustive switch, `pi`, and pure
  top-level call. This source sets `total` to `area(Rect { width: 2.0, height: 3.0 })`,
  which evaluates to `6.0`.
- `b-do-block.js`: `examples/b-do-block.quill`; three service capabilities in a do block.
- `j-do-failure.js`: `examples/j-do-failure.quill`; failure short-circuits and an Effect
  match handles the typed error.
- `f-finalized.js`: `examples/f-finalized.quill`; one Effect match handles both error tags.
- `list-prelude-fold.js`, `option-map.js`: their corresponding regressions and imported
  pure prelude helper calls.
- `effect-mutual-recursion.js`: `regress/effect-mutual-recursion.quill`; function-only
  mutual recursion without an IIFE.
- `emit-call-conventions.js`: `regress/emit-call-conventions.quill`; partial and
  over-saturated calls.
- `service-callback.js`: `regress/emit-service-callback.quill`; D37 callback passed to a
  service host function.
- `emit-constructor-field-collision.js`: `regress/emit-constructor-field-collision.quill`;
  `_tag` stays distinct from `tag` and `fields` through matches, errors, and map keys.
- `emit-hazard-order.js`: `regress/emit-hazard-order.quill`; value hazard ordering from
  D40a.
- `consumer.js`: imports `area` from `d-adt-match.js` and prints 20.

## Metrics baseline

`go test -v ./internal/emit -run TestEmitCorpusMetrics` prints, per accepted source module
in `examples/` and `regress/`, runtime-helper reference count, maximum delimiter nesting,
and emitted byte size, followed by totals (helper references and bytes summed; maximum
depth is the maximum across modules). These numbers measure today's emitter. Files that
do not parse or check are counted as skipped because they have no emitted module today.
