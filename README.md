# Quill

Quill is a typed effect language that compiles to JavaScript. It takes the good parts of Effect-TS — typed errors, capabilities, structured concurrency — and puts them on a type system that expresses effect rows honestly, so the workarounds Effect needs for TypeScript become unnecessary. The compiler is written in Go, the runtime is a small JavaScript fiber scheduler, and the target is plain ES modules that run in any modern host.

## Build and test

```bash
# Go compiler and runtime tests
GOCACHE=/tmp/quill-go-cache ./script/safe-go-test.sh ./...

# JavaScript runtime tests
node --test runtime/js/*.test.js

# Playground end-to-end tests
cd playground && bun run e2e
```

The full gate runs Go tests first, then the JavaScript runtime tests, then the playground e2e suite serially with output teed.

## License

MIT License — see [LICENSE](LICENSE).

## Acknowledgements

Quill stands on the shoulders of the following work. Each entry names what Quill took from it.

### Effect-TS 4.0.0 (effect@4.0.0)
The semantic reference for the runtime (D59, D61, D64): fibers, Cause, scopes, scheduler, layered services, and the host callback model. Quill's runtime reimplements these semantics in 3.4 KB against 85 KB minified, measured at 71af592 (D50.1).

### Rows and effects
- **Leijen, "Koka: Programming with Row-polymorphic Effect Types" (arXiv 1406.2061)** — the foundational calculus for row-polymorphic effects (D1, D17, D58.2).
- **Leijen 2005, scoped labels** — error rows may hold a label more than once; a handler removes one occurrence (D39a).
- **Rémy-style AlgorithmW_Effects.hs** — row unification with lacks-sets (D17).
- **Tang and Lindley, "Rows and Capabilities as Modal Effects" (POPL 2026)** — rows and capabilities in one treatment (D58.2).
- **Tang et al., "Modal Effect Types" (OOPSLA 2025)** — modal effect typing.
- **"Backwards-Compatible Row-Based Exceptions in ML" (PLDI 2026)** — on the cost of row entry variance (D19.2).

### Inference and diagnostics
- **Balik, Jedras, Polesiuk, "Deciding not to Decide" (ESOP 2026)** — inference strategies.
- **Gordon and Yun, "Error Localization for Sequential Effect Systems" (SAS 2023)** — checker diagnostics.
- **Poulsen and van der Rest, "Hefty Algebras" (POPL 2023)** — what D16's direct type representation gave up.

### Contracts and refinements
- **Flanagan, POPL 2006** — no silent casts; refinement checks are explicit (D49).
- **Aebi and Furia, "Practical Range Refinement Types with Inference" (arXiv 2607.00824)** — interval and difference-bound decidable fragment (D49).
- **Lehmann and Tanter (POPL 2017)** — refinement typing.
- **Vazou, Tanter, Van Horn (OOPSLA 2018)** — Liquid Types.
- **Ada 2012 contracts; Moy, Dimoulas, Felleisen, "Effectful Software Contracts" (POPL 2024)** — precondition design (D18).

### Linearity
- **Tang et al., "Soundly Handling Linearity" (POPL 2024)** — linear types in effect systems.
- **van Rooij and Krebbers, "Affect" (POPL 2025)** — closest relative to D10's scope-based approach.

### Scopes
- **Lee, Xie, Kiselyov, Yallop, "Handling Scope Checks" (POPL 2026)** — scope safety.

### Runtimes
- **OCaml 5 effects (PLDI 2021)** — effect handlers in a mainstream runtime.
- **"Continuing WebAssembly with Effect Handlers" (OOPSLA 2023)** — for Wasm target (D69.3).

### Languages
- **Eff** — minimal semantics for algebraic effects.
- **Effekt** — lexical handlers, close to D60's layer design.
- **Unison** — abilities as values.
- **Gleam** (D21) — HM, typed FFI, exhaustive matching; Gleam declined effect tracking, exception-based errors, and linear types; Quill adds the typed error channel, the capability row, and the checked boundary.
- **Roc** (D70.1, D68.5) — default record fields, derived protocols by structure.

### Pattern matching exhaustiveness (D7)
- **Maranget, "Warnings for pattern matching" (JFP 2007)** — usefulness algorithm for exhaustiveness checking.
- **Rust's `rustc_pattern_analysis`** — splits slice patterns for exhaustiveness.

### Stack-safe recursion (D40b.1)
- **Stopify (Baxter et al., PLDI 2018)** — depth counter and capture at limit.
- **js_of_ocaml** — double translation (direct and CPS versions, chosen at run time).
- **Reynolds 1972** — defunctionalised continuations (D40b.1).

### Array pattern compilation (D42.7)
- **Leijen and Lorenzen, POPL 2023** — OCaml 4.14 `[@tail_mod_cons]` for tail-modulo-cons optimization.
- **Roc's seamless slices** — O(1) rest patterns via offset.

### Markup rendering model (D73)
- **fibrae (~/build/fibrae)** — components run once per mount, atom graph, template cloning.
- **Solid's compiler** — template cloning (D73.1).
- **Svelte 5** — compiler-known reactive state, weighed and not taken: D73.6 rejects implicit tracking.
- **Elm's Html** — model for the Elm-style library (D73.7).
- **Ur/Web** — typed XML (markup checked by the type system).

### Arity (D12, D40.2)
- **OCaml's `caml_call1`..`caml_callN`** — fixed-arity helpers, one per call.
- **js_of_ocaml's `caml_call_gen`** — general fallback testing `f.length === args.length`.
- **OCaml and ReScript** — arity from definition.
- **Fay** — measured removing currying as "a huge saving in size and performance" (D12).
- **PureScript working group** — "currying blocks Closure from doing its job" (D12).

### Lexer operator splitting (internal/syntax/parse.go)
- **rustc** — splits `>>`, `>=`, `>>=` when expecting a closing `>` of a generic type.

### FFI design (D42)
- **ReScript, Gleam, PureScript** — FFI binding-time design.
- **Effect 4's `tryPromise`; wasm-bindgen's catch** — error boundary conversion (D42.4).
- **WIT resources, Gleam externals, Koka extern, Effect.Service, ZIO 2 accessors, Bluefin, Roc** — FFI prior art.

### Scoped callback dispatch (D64.2)
- **cats-effect Dispatcher** — scoped callback dispatch.
- **Effect's Runtime.runFork** — over a captured context.

### Layer wiring by label (D46.1)
- **ZIO 2's provide** — layer wiring by label.
- **Futhark** — loops as folds over ranges (D46.2).

### ES module purity annotations (D32)
- **PureScript's bundles; purescript#2970** — ES module purity annotations.

### Derived decoders from types (D44.1)
- **Rust serde derive, aeson, ppx_deriving_yojson** — derived decoders from types.

### Proved array indexes (D49)
- **Checker Framework's Index Checker** — proved array indexes.

### Strict by default (D55)
- **Peyton Jones, "Wearing the hair shirt" (POPL 2003)** — strict by default.
- **GHC StrictData** — strict data by default.
- **PureScript, Idris 2, Koka, OCaml, Scala** — strict by default.

### Modular prelude (D70.2)
- **Rust lang items, no_std/no_core** — modular prelude.
- **Haskell NoImplicitPrelude/RebindableSyntax** — modular prelude.
- **PureScript** — modular prelude.
- **Gleam/Elm default imports** — modular prelude.

### Operator protocols per operator (D48.1)
- **Rust** — operator protocols per operator.

### Do-block emission as generators (D40.4)
- **Effect.gen** — do-block emission as generators.

### Structured concurrency (D59.1)
- **Kotlin, Trio, Java** — structured concurrency.

### Race semantics (D59.1)
- **OCaml Eio Fiber.first, ZIO race** — race semantics.

### Effect 4.0.0 concurrency fixes (D59.5)
- **#8607, #8585, #8412, #8472, #8569, #8568, #8619, #8512, #8427, #8437, #8443, #8457** — concurrency fixes.

### Memoized service defaults (D61.6)
- **Effect 4.0.0 Layer.ts MemoMap** — memoized service defaults.

### Effect row opening at each use (D62)
- **Koka src/Type/Operations.hs instantiateEx/extend (rev 046254c1); unifyLabels (src/Type/Unify.hs:425-452)** — effect row opening at each use.

### Trait abstraction coherence (D39)
- **Rust** — trait abstraction coherence.

### Other influences
- **github.com/yallop/effects-bibliography** — curated bibliography on effect systems.
- **Ada** — exhaustive variant records with `when others` (D7 ancestor); "a name means one thing" (D17 lacks-set).
- **Clojure** — error-handling culture as cautionary case (D22).