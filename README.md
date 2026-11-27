# Quill

Quill is a typed effect language that compiles to JavaScript. It takes the good parts of Effect-TS — typed errors, capabilities, structured concurrency — and puts them on a type system that expresses effect rows honestly, so the workarounds Effect needs for TypeScript become unnecessary. The compiler is written in Go, the runtime is a small JavaScript fiber scheduler, and the target is plain ES modules that run in any modern host.

## A first program

```quill
import "quill/prelude"

first : (Array<int>) -> Option<int>
first = xs -> Array.get(xs, 0)
```

`Option` and `Result` come from `import "quill/prelude"`. The [grammar](doc/grammar.md#10-builtins) lists the builtin members.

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

### [Effect-TS 4.0.0 (effect@4.0.0)](https://github.com/Effect-TS/effect)
The semantic reference for the runtime ([concurrency](doc/design.md#concurrency), [resource modules](doc/design.md#resource-modules), [ffi-architecture](doc/design.md#ffi-architecture)): fibers, Cause, scopes, scheduler, layered services, and the host callback model. Quill's runtime reimplements these semantics in 3.4 KB against 85 KB minified, measured at 71af592 ([runtime-performance](doc/design.md#runtime-performance)).

The runtime corpus also translates service and layer tests from
[Effect 4.0.2's Layer.test.ts](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/test/Layer.test.ts),
and `Effect.cached` tests from
[its Effect.test.ts](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/test/Effect.test.ts).
Case metadata names the original tests and revision, and separates translations
from native tests inspired by them. `THIRD_PARTY_NOTICES.md` includes their MIT
license.

The standard library translates two modules from Effect 4.0.2 (revision f9f7a5a):
[`Semaphore.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Semaphore.ts)
into `stdlib/semaphore.quill`, and
[`TestClock.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/testing/TestClock.ts)
into `stdlib/test_clock.quill` ([clock-capability](doc/design.md#clock-capability)).
The notices file includes their MIT license.

### Dates and zones
- **Howard Hinnant, [chrono-Compatible Low-Level Date Algorithms](https://howardhinnant.github.io/date_algorithms.html)** — `days_from_civil` and `civil_from_days`, which the page donates to the public domain, are written in Quill in `stdlib/time.quill` ([time](doc/design.md#time)).
- **[TC39 Temporal](https://tc39.es/proposal-temporal/docs/) and [java.time](https://docs.oracle.com/en/java/javase/21/docs/api/java.base/java/time/package-summary.html)** — the split between an instant, a calendar day with no zone, and a zone, and the zone as an explicit argument; no code is taken ([time](doc/design.md#time)).

### Proof-gap ledger
- **[Silk](https://github.com/silk-lang/silk) (MIT, commit ad16f91), `compiler/borrow-check-gap.txt` and `.github/scripts/check-borrow-gap.mjs`** — a generated file counts, per corpus program, the bodies its borrow checker leaves unchecked, and the gate fails on any difference until a script records it. Quill's [proof-gap ledger](doc/design.md#proof-gap-ledger) counts the claims its checker accepts without proof in the same way.

### Modules and authority ([resource-modules](doc/design.md#resource-modules))
- **Melicher, Shi, Potanin, Aldrich, ["A Capability-Based Module System for Authority Control" (ECOOP 2017)](https://doi.org/10.4230/LIPIcs.ECOOP.2017.20)** — Wyvern's split between pure modules and resource modules, with a module's authority visible in its interface; Quill infers the split from the body and shows the authority in R ([module-members](doc/design.md#module-members), [foreign-is-authority](doc/design.md#foreign-is-authority)).
- **Kilpatrick, Dreyer, Peyton Jones, Marlow, ["Backpack: Retrofitting Haskell with Interfaces" (POPL 2014)](https://plv.mpi-sws.org/backpack/)** — a signature with no implementation that something else fills, and an implementation checked against the signatures; Quill does not take its linking language ([bodiless-member](doc/design.md#bodiless-member), [provide-a-module](doc/design.md#provide-a-module)).
- **Bracha et al., ["Modules as Objects in Newspeak" (ECOOP 2010)](https://bracha.org/newspeak-modules.pdf)** — a module is an object made from its definition, with no static state and no global namespace; Quill makes the module the service and its body the default layer ([memoized-defaults](doc/design.md#memoized-defaults)).
- **Effect 4.0.2's (revision f9f7a5a) [`Layer.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Layer.ts) and [`Context.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Context.ts)** — `provide` builds a layer before the effect it provides; a `MemoMap` keyed by the layer value builds each layer once per build, and `Layer.fresh` builds its layer with a new `MemoMap`; `Context.Reference` computes its default at the first lookup. Quill builds eagerly by default, shares a build by the layer value, and offers `fresh(M.layer)` and `lazy(M.layer)` as layer functions ([provide-a-module](doc/design.md#provide-a-module), [build-strategies](doc/design.md#build-strategies)).
- **Effect 4.1.4's [`Layer.ts`](https://github.com/Effect-TS/effect/blob/effect%404.1.4/packages/effect/src/Layer.ts)** — `Layer` is a type of its own, apart from `Effect`, and `Layer.succeed` and `Layer.effect` make a layer from a value and from an effect. Quill takes the distinct type in its own `Layer<R, E, A>` order, with A the members, and the two constructors without the tag, because a provide key names the label ([layer-type](doc/design.md#layer-type)).
- **[The Three Laws of ZIO Environment](https://zio.dev/reference/service-pattern/the-three-laws-of-zio-environment) (ZIO 2)** — a service's own dependencies go to its constructor, and business logic reads services from the environment; in Quill a build step `name <- Ns` is the constructor and a member call reads its label where it runs ([build-captures](doc/design.md#build-captures)).
- **ZIO 2's `provide` macro, [automatic layer construction](https://zio.dev/reference/di/automatic-layer-construction)** — it reports at compile time a layer that nothing uses, as a warning; Quill refuses a provide key that nothing reads ([unread-key](doc/design.md#unread-key)).
- **[effect-smol](https://github.com/Effect-TS/effect-smol) (effect 4.1.4)** — a service class carries its default layer in a static `layer` field, as `McpServer.layer` in `src/ai/McpServer.ts`; Quill gives a resource module `Ns.layer` and refuses an export named `layer` ([namespace-imports](doc/design.md#namespace-imports)).
- **Effect 4.0.2's (revision f9f7a5a) [`Effect.cached`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/internal/effect.ts)** — an effect that runs once for every caller and keeps its exit, a failure included. `runtime/js/cached.js` translates it with no time to live, and a build step holds a setup that may fail in it ([build-failure](doc/design.md#build-failure)).

### Rows and effects
- **Leijen, ["Koka: Programming with Row-polymorphic Effect Types" (arXiv 1406.2061)](https://arxiv.org/abs/1406.2061)** — the foundational calculus for row-polymorphic effects ([effect-two-rows](doc/design.md#effect-two-rows), [r-lacks-set](doc/design.md#r-lacks-set), [r-is-a-record](doc/design.md#r-is-a-record)).
- **[Leijen 2005, scoped labels](https://www.cs.ioc.ee/tfp-icfp-gpce05/tfp-proc/21num.pdf)** — composing error rows merges a label; a handler removes one occurrence, so it may re-raise the tag it caught ([e-scoped-labels](doc/design.md#e-scoped-labels)).
- **Rémy-style AlgorithmW_Effects.hs** — row unification with lacks-sets ([r-lacks-set](doc/design.md#r-lacks-set)).
- **[Jones, "A theory of qualified types" (ESOP 1992)](https://web.cecs.pdx.edu/~mpj/pubs/esop92.html)** — a value union implies the compiler-owned predicate Distinct, stored in schemes beside protocol constraints ([value-unions](doc/design.md#value-unions)).
- **[Holzbaur, "Metastructures vs. attributed variables in the context of extensible unification" (PLILP 1992)](https://doi.org/10.1007/3-540-55844-6_141)** — the unifier suspends Distinct on a union's variables and wakes it at each bind ([value-unions](doc/design.md#value-unions)).
- **[Vytiniotis, Peyton Jones, Schrijvers, Sulzmann, "OutsideIn(X)" (JFP 2011)](https://doi.org/10.1017/S0956796811000098)** — a wanted constraint is kept until its variables are known, and generalisation keeps the ones over generalised variables ([value-unions](doc/design.md#value-unions)).
- **Tang and Lindley, ["Rows and Capabilities as Modal Effects" (POPL 2026)](https://arxiv.org/abs/2507.10301)** — rows and capabilities in one treatment ([r-is-a-record](doc/design.md#r-is-a-record)).
- **Tang et al., ["Modal Effect Types" (OOPSLA 2025)](https://arxiv.org/abs/2407.11816)** — modal effect typing.
- **["Backwards-Compatible Row-Based Exceptions in ML" (PLDI 2026)](https://doi.org/10.1145/3808303)** — on the cost of row entry variance ([row-entry-variance](doc/design.md#row-entry-variance)).

### Inference and diagnostics
- **Henglein, ["Type Inference with Polymorphic Recursion" (TOPLAS 1993)](https://doi.org/10.1145/169701.169692)** — why a recursive body sees one type without a signature ([let-rec](doc/design.md#let-rec)).
- **Balik, Jedras, Polesiuk, ["Deciding not to Decide" (ESOP 2026)](https://arxiv.org/abs/2510.20532)** — inference strategies.
- **Xie and Oliveira, ["Let Arguments Go First" (ESOP 2018)](https://doi.org/10.1007/978-3-319-89884-1_10)** — the type of an applied lambda's argument becomes its parameter's type, as a `let` binding does ([applied-lambda](doc/design.md#applied-lambda)).
- **Gordon and Yun, ["Error Localization for Sequential Effect Systems" (SAS 2023)](https://arxiv.org/abs/2307.15777)** — checker diagnostics.
- **Poulsen and van der Rest, ["Hefty Algebras" (POPL 2023)](https://doi.org/10.1145/3571255)** — what the [direct type representation](doc/design.md#parser-produces-types) gave up.
- **[Go's go/types (Go 1.27.3)](https://github.com/golang/go/tree/go1.27.3/src/go/types)** — one scope of objects keyed by name, and a qualified identifier resolved by a lookup in the imported package's scope; no code is taken ([checker-scope](doc/design.md#checker-scope)).

### Contracts and refinements
- **Bellman, ["On a routing problem" (1958)](https://doi.org/10.1090/qam/102435)** — shortest-path relaxation for difference constraints ([refinement-decider](doc/design.md#refinement-decider)).
- **Flanagan, [POPL 2006](https://doi.org/10.1145/1111037.1111059)** — no silent casts; refinement checks are explicit ([refinement-types](doc/design.md#refinement-types)).
- **Aebi and Furia, ["Practical Range Refinement Types with Inference" (arXiv 2607.00824)](https://arxiv.org/abs/2607.00824)** — interval and difference-bound decidable fragment ([refinement-types](doc/design.md#refinement-types)).
- **Lehmann and Tanter ([POPL 2017](https://doi.org/10.1145/3009837.3009856))** — refinement typing.
- **Vazou, Tanter, Van Horn ([OOPSLA 2018](https://arxiv.org/abs/1807.02132))** — Liquid Types.
- **Nelson and Oppen, ["Fast decision procedures based on congruence closure" (JACM 1980)](https://doi.org/10.1145/322186.322198)** — equality with congruence in the decider ([refinement-decider](doc/design.md#refinement-decider)).
- **Ada 2012 contracts; Moy, Dimoulas, Felleisen, ["Effectful Software Contracts" (POPL 2024)](https://doi.org/10.1145/3632930)** — precondition design ([preconditions](doc/design.md#preconditions)).
- **[Liquid Haskell specifications](https://ucsd-progsys.github.io/liquidhaskell/specifications/)** — literals, records and constructors as terms of a refinement predicate ([predicate-terms](doc/design.md#predicate-terms)).
- **Vazou et al., [Proof by Logical Evaluation in Liquid Haskell (POPL 2018)](https://arxiv.org/abs/1711.03842)** — a lemma proves its result by unfolding calls only as far as the known facts decide each branch, and gives the equations to the congruence decider ([lemmas](doc/design.md#lemmas), `internal/checker/unfold.go`).
- **Chakravarty, Keller, Peyton Jones and Marlow, ["Associated Types with Class" (POPL 2005)](https://doi.org/10.1145/1040305.1040306)** — an associated member of a class, here a predicate, that each instance defines and a use resolves by the instance ([protocol-facts](doc/design.md#protocol-facts)).
- **[Haskell 2010 Report, section 4.5.2](https://www.haskell.org/onlinereport/haskell2010/haskellch4.html#x10-910004.5.2)** — a binding with no signature infers the class constraints of its body and generalises them; its protocol-fact demands generalise the same way ([protocol-facts](doc/design.md#protocol-facts)).
- **Rondon, Kawaguchi and Jhala, ["Liquid Types" (PLDI 2008)](https://doi.org/10.1145/1375581.1375602)** — inferring a refinement for an unannotated binding from its body; here the inferred demand is the open protocol facts of the body ([protocol-facts](doc/design.md#protocol-facts)).
- **[silk, arithmetic fuzzer](https://github.com/silk-lang/silk/tree/main/integration/new-user/fuzz)** — `arithmetic.py` and `compare.sh` check a language against a reference model and flag any mismatch. `FuzzClosedFoldMatchesJavaScript` (`internal/decider/closed_fold_fuzz_test.go`) takes that approach: it holds the decider's closed int and float folds to the emitted JavaScript, run in node ([refinement-decider](doc/design.md#refinement-decider)).
- **Xi and Pfenning, ["Dependent Types in Practical Programming" (POPL 1999)](https://doi.org/10.1145/292540.292560)** — a type indexed by a pure value that erases; an alias takes a value parameter the same way. Here two uses are one type by the binding they name, as Scala decides a [path-dependent type](https://scala-lang.org/files/archive/spec/2.13/03-types.html), where Dependent ML asks a solver ([value-parameters](doc/design.md#value-parameters)).

### Linearity
- **Tang et al., ["Soundly Handling Linearity" (POPL 2024)](https://arxiv.org/abs/2307.09383)** — linear types in effect systems.
- **van Rooij and Krebbers, ["Affect" (POPL 2025)](https://robbertkrebbers.nl/research/articles/affect.pdf)** — closest relative to the scope-based approach of [no linear types](doc/design.md#no-linear-types).

### Operators and specialisation
- **Rust, [`std::ops`](https://doc.rust-lang.org/std/ops/index.html)** — one protocol per operator, so a type implements only the operators it has ([operator-protocols](doc/design.md#operator-protocols)).
- **Rust, [`std::ops::Mul`](https://doc.rust-lang.org/std/ops/trait.Mul.html)** — operands may differ and the instance determines the result type ([multi-parameter-protocols](doc/design.md#multi-parameter-protocols)).
- **[Jones, "Type Classes with Functional Dependencies" (ESOP 2000)](https://doi.org/10.1007/3-540-46425-5_15)** — multi-parameter protocols with a dependency that determines the output ([multi-parameter-protocols](doc/design.md#multi-parameter-protocols)).
- **GHC, [functional dependencies](https://downloads.haskell.org/ghc/latest/docs/users_guide/exts/functional_dependencies.html)** — the `| a, b -> out` spelling and improvement ([multi-parameter-protocols](doc/design.md#multi-parameter-protocols)).
- **GHC, [type families](https://downloads.haskell.org/ghc/latest/docs/users_guide/exts/type_families.html)** — associated type synonyms as the rejected alternative to fundeps for a determined output ([multi-parameter-protocols](doc/design.md#multi-parameter-protocols)).
- **PureScript, [multi-parameter classes and fundeps](https://book.purescript.org/chapter6.html#functional-dependencies)** — committing instance search from the determining side, and the multi-parameter orphan rule ([multi-parameter-protocols](doc/design.md#multi-parameter-protocols)).
- **Haskell, [numeric defaulting](https://downloads.haskell.org/ghc/latest/docs/users_guide/exts/type_defaulting.html)** — why Quill keeps numeric literals concrete rather than `Num`-overloaded ([multi-parameter-protocols](doc/design.md#multi-parameter-protocols)).
- **GHC, [`SPECIALISE`](https://downloads.haskell.org/ghc/latest/docs/users_guide/exts/pragmas.html#specialize-pragma)** and **Rust, [monomorphisation](https://doc.rust-lang.org/book/ch10-01-syntax.html#performance-of-code-using-generics)** — a constrained function used at a known type is copied for that type, so generic numeric code pays for no dictionary ([operator-protocols](doc/design.md#operator-protocols)).

### Scopes
- **Lee, Xie, Kiselyov, Yallop, ["Handling Scope Checks" (POPL 2026)](https://arxiv.org/abs/2601.18793)** — scope safety.

### Runtimes
- **[OCaml 5 effects (PLDI 2021)](https://doi.org/10.1145/3453483.3454039)** — effect handlers in a mainstream runtime.
- **["Continuing WebAssembly with Effect Handlers" (OOPSLA 2023)](https://arxiv.org/abs/2308.08347)** — for Wasm target ([wasm-where-measured](doc/design.md#wasm-where-measured)).

### Languages
- **[Eff](https://www.eff-lang.org/)** — minimal semantics for algebraic effects.
- **[Effekt](https://effekt-lang.org/)** — lexical handlers, close to [layers](doc/design.md#layer-type), which are effects at run time.
- **[Unison](https://www.unison-lang.org/)** — abilities as values.
- **[Gleam](https://gleam.run/)** ([gleam-plus-effects](doc/design.md#gleam-plus-effects)) — HM, typed FFI, exhaustive matching; Gleam declined effect tracking, exception-based errors, and linear types; Quill adds the typed error channel, the capability row, and the checked boundary.
- **[Roc](https://www.roc-lang.org/)** ([automatic-protocols](doc/design.md#automatic-protocols), [field-defaults](doc/design.md#field-defaults)) — default record fields, derived protocols by structure.

### The compiler's algorithms in the standard library ([stdlib-supplies-compiler-algorithms](doc/design.md#stdlib-supplies-compiler-algorithms))
- **Go's [`go/types`](https://pkg.go.dev/go/types) and [`types2`](https://github.com/golang/go/tree/master/src/cmd/compile/internal/types2)** — the standard library supplies the type checker, and the compiler keeps its own port.
- **Rust's [`ena`](https://github.com/rust-lang/ena)** — union-find with snapshots for type inference, published apart from the compiler.

### Pattern matching exhaustiveness ([exhaustiveness](doc/design.md#exhaustiveness))
- **Maranget, ["Warnings for pattern matching" (JFP 2007)](https://pauillac.inria.fr/~maranget/papers/warn/index.html)** — usefulness algorithm for exhaustiveness checking.
- **Rust's [`rustc_pattern_analysis`](https://doc.rust-lang.org/stable/nightly-rustc/rustc_pattern_analysis/index.html)** — splits slice patterns for exhaustiveness.
- **Garrigue, ["Programming with polymorphic variants" (ML Workshop 1998)](https://caml.inria.fr/pub/papers/garrigue-polymorphic_variants-ml98.pdf)** — a match with no catch-all closes an inferred union to the cases it names ([union-narrowing](doc/design.md#union-narrowing)).
- **Scala's [typed patterns](https://scala-lang.org/files/archive/spec/2.13/08-pattern-matching.html#typed-patterns)** — `n : int` takes the case of its type out of a union ([union-narrowing](doc/design.md#union-narrowing)).

### Stack-safe recursion ([stack-safe-recursion](doc/design.md#stack-safe-recursion))
- **[Stopify (Baxter et al., PLDI 2018)](https://khoury.northeastern.edu/~arjunguha/main/papers/baxter-stopify.html)** — depth counter and capture at limit.
- **[js_of_ocaml](https://ocsigen.org/js_of_ocaml/)** — double translation (direct and CPS versions, chosen at run time).
- **[Reynolds 1972](https://doi.org/10.1145/800194.805852)** — defunctionalised continuations ([stack-safe-recursion](doc/design.md#stack-safe-recursion)).

### Array pattern compilation ([arrays](doc/design.md#arrays))
- **[Leijen and Lorenzen, POPL 2023](https://doi.org/10.1145/3571233)** — OCaml 4.14 `[@tail_mod_cons]` for tail-modulo-cons optimization.
- **[Roc's seamless slices](https://www.roc-lang.org/docs/alpha3/Str/)** — O(1) rest patterns via offset.

### Markup rendering model ([markup](doc/design.md#markup))
- **fibrae (~/build/fibrae)** — components run once per mount, atom graph, template cloning.
- **Solid's compiler** — template cloning ([markup-templates](doc/design.md#markup-templates)).
- **Svelte 5** — compiler-known reactive state, weighed and not taken: [markup-explicit-derivation](doc/design.md#markup-explicit-derivation) rejects implicit tracking.
- **Elm's Html** — model for the Elm-style library ([markup-two-libraries](doc/design.md#markup-two-libraries)).
- **[Ur/Web](https://adam.chlipala.net/papers/UrWebPOPL15/)** — typed XML (markup checked by the type system).

### Arity ([parameter-lists](doc/design.md#parameter-lists), [arity-from-type](doc/design.md#arity-from-type))
- **[OCaml's `caml_call1`..`caml_callN`](https://ocsigen.org/js_of_ocaml/)** — fixed-arity helpers, one per call.
- **js_of_ocaml's `caml_call_gen`** — general fallback testing `f.length === args.length`.
- **OCaml and ReScript** — arity from definition.
- **Fay** — measured removing currying as "a huge saving in size and performance" ([parameter-lists](doc/design.md#parameter-lists)).
- **PureScript working group** — "currying blocks Closure from doing its job" ([parameter-lists](doc/design.md#parameter-lists)).

### Lexer operator splitting (internal/syntax/parse.go)
- **rustc** — splits `>>`, `>=`, `>>=` when expecting a closing `>` of a generic type.

### FFI design ([import-javascript](doc/design.md#import-javascript))
- **ReScript, Gleam, PureScript** — FFI binding-time design.
- **Effect 4's `tryPromise`; wasm-bindgen's catch** — error boundary conversion ([js-error](doc/design.md#js-error)).
- **WIT resources, Gleam externals, Koka extern, Effect.Service, ZIO 2 accessors, Bluefin, Roc** — FFI prior art.

### Scoped callback dispatch ([effect-callbacks](doc/design.md#effect-callbacks))
- **cats-effect Dispatcher** — scoped callback dispatch.
- **Effect's Runtime.runFork** — over a captured context.

### Layer wiring by label ([layer-wiring](doc/design.md#layer-wiring))
- **ZIO 2's provide** — layer wiring by label.
- **Futhark** — loops as folds over ranges ([range-folds](doc/design.md#range-folds)).

### ES module purity annotations ([pure-annotations](doc/design.md#pure-annotations))
- **PureScript's bundles; purescript#2970** — ES module purity annotations.

### Derived decoders from types ([derived-decoders](doc/design.md#derived-decoders))
- **Rust serde derive, aeson, ppx_deriving_yojson** — derived decoders from types.

### Proved array indexes ([refinement-types](doc/design.md#refinement-types))
- **Checker Framework's Index Checker** — proved array indexes.

### Strict by default ([strict-evaluation](doc/design.md#strict-evaluation))
- **Peyton Jones, "Wearing the hair shirt" (POPL 2003)** — strict by default.
- **GHC StrictData** — strict data by default.
- **PureScript, Idris 2, Koka, OCaml, Scala** — strict by default.

### Core and prelude ([prelude](doc/design.md#prelude), [core](doc/design.md#core))
- **Rust [lang items](https://rustc-dev-guide.rust-lang.org/lang-items.html)** — the compiler knows a fixed set of items that syntax refers to.
- **Haskell [RebindableSyntax](https://ghc.gitlab.haskell.org/ghc/doc/users_guide/exts/rebindable_syntax.html)** — the rejected alternative: syntax binds to the name in scope.
- **PureScript [`Prim`](https://pursuit.purescript.org/builtins/docs/Prim)** — the compiler gives only `Prim`, and each module imports its prelude.
- **[Haskell 2010, section 5.5.2](https://www.haskell.org/onlinereport/haskell2010/haskellch5.html)** — a name clash between imports is an error at the use, not at the import.
- **[Haskell 2010, section 4.3.2](https://www.haskell.org/onlinereport/haskell2010/haskellch4.html#x10-760004.3.2)** — method definitions in an instance bind no names in their bodies, so a method body reaches the top-level name ([protocol-declarations](doc/design.md#protocol-declarations)).

### Namespace imports ([namespace-imports](doc/design.md#namespace-imports))
- **[Go, import declarations](https://go.dev/ref/spec#Import_declarations)** — an import's package name lives in the file block and reaches only exported identifiers, as `m.Sin`.
- **[Elm, modules](https://guide.elm-lang.org/webapps/modules.html)** — `import Post as P exposing (Post)`: one module both qualified and with a few names bare, and a `Post` module built around a `Post` type, which is why a namespace may share a type's name.
- **[Gleam, modules](https://tour.gleam.run/basics/modules/) and [unqualified imports](https://tour.gleam.run/basics/unqualified-imports/)** — `as` renames a module, and qualified use is the default style.
- **[OCaml, modules](https://ocaml.org/manual/5.2/moduleexamples.html)** — dot notation for a structure's components, and `open` as the unqualified alternative.

### Field labels and array flattening
- [ECMAScript property names](https://tc39.es/ecma262/#prod-PropertyName) let reserved words name properties, as Quill's [field labels](doc/design.md#keyword-field-labels) do.
- [ECMAScript Array.prototype.flatMap](https://tc39.es/ecma262/#sec-array.prototype.flatmap) supplies the ordered, indexed flattening operation used by [Array.flatMap](doc/design.md#array-flat-map).

### String and int kernels ([core-kernels](doc/design.md#core-kernels))
- **[Elm's `String`](https://github.com/elm/core/blob/master/src/String.elm)** — the surface and its semantics, including `head` returning an optional value beside `length`.
- **[Rust's `str`](https://doc.rust-lang.org/std/primitive.str.html)** — bytes, characters and code points as three separate questions, of which Quill asks one.

### Float and int conversions ([float-int-conversion](doc/design.md#float-int-conversion))
- **[Rust's `f64::round`](https://doc.rust-lang.org/std/primitive.f64.html#method.round)** and **[OCaml's `Float.round`](https://ocaml.org/manual/5.3/api/Float.html#VALround)** — `Float.round` rounds half away from zero, as both do; `trunc`, `floor` and `ceil` take their names from the same two.
- **[ECMAScript `Math.round`](https://tc39.es/ecma262/multipage/numbers-and-dates.html#sec-math.round)** — the half-up rule Quill's `round` does not follow, and the host call it is built over.
- **[Haskell's `truncate`, `round`, `floor` and `ceiling`](https://hackage.haskell.org/package/base/docs/Prelude.html#v:round)** — the four-way split of float to integer conversion; Haskell's `round` rounds half to even, which Quill does not.

### Pipe and capture ([pipe](doc/design.md#pipe), [capture](doc/design.md#capture))
- **Gleam [pipelines](https://tour.gleam.run/functions/pipelines/) and [function captures](https://tour.gleam.run/functions/function-captures/)** — a pipe that passes its left side first, and a one-hole capture.
- **[Effect-TS `Function.dual`](https://github.com/Effect-TS/effect/blob/main/packages/effect/src/Function.ts)** — both calling conventions, which Quill gets at compile time.

### Declared operators ([operators](doc/design.md#operators))
- **[PureScript fixity declarations](https://github.com/purescript/documentation/blob/master/language/Syntax.md)** — an operator is an alias for a named function.
- **[Elm 0.19](https://github.com/elm/compiler/blob/master/docs/upgrade-instructions/0.19.0.md#removed-user-defined-operators)** — removed user-defined operators so every function has a readable name; Quill keeps the operator and requires the name.

### Operator protocols per operator ([operator-protocols](doc/design.md#operator-protocols))
- **Rust** — operator protocols per operator.
- **PureScript [Semigroup](https://pursuit.purescript.org/packages/purescript-prelude/docs/Data.Semigroup)** — one protocol for joining, here named Append.

### Do-block emission as generators ([do-as-generator](doc/design.md#do-as-generator))
- **Effect.gen** — do-block emission as generators.

### Structured concurrency ([fibers](doc/design.md#fibers))
- **Kotlin, Trio, Java** — structured concurrency.

### Race semantics ([fibers](doc/design.md#fibers))
- **OCaml Eio Fiber.first, ZIO race** — race semantics.

### Effect 4.0.0 concurrency fixes ([effect-concurrency-fixes](doc/design.md#effect-concurrency-fixes))
- **#8607, #8585, #8412, #8472, #8569, #8568, #8619, #8512, #8427, #8437, #8443, #8457** — concurrency fixes.

### Memoized service defaults ([memoized-defaults](doc/design.md#memoized-defaults))
- **Effect 4.0.0 Layer.ts MemoMap** — memoized service defaults.

### Effect row opening at each use ([rows-open-at-use](doc/design.md#rows-open-at-use))
- **Koka, commit [`d23ee7c`](https://github.com/koka-lang/koka/tree/d23ee7cd73737c1da7a7a5fa837a2806facc3d6b): `instantiateEx` ([src/Type/InferMonad.hs:233-235](https://github.com/koka-lang/koka/blob/d23ee7cd73737c1da7a7a5fa837a2806facc3d6b/src/Type/InferMonad.hs#L233-L235)), `extend` ([src/Type/Operations.hs:87-98](https://github.com/koka-lang/koka/blob/d23ee7cd73737c1da7a7a5fa837a2806facc3d6b/src/Type/Operations.hs#L87-L98)), the occurrence rule ([src/Type/Infer.hs:645](https://github.com/koka-lang/koka/blob/d23ee7cd73737c1da7a7a5fa837a2806facc3d6b/src/Type/Infer.hs#L645)), and `unifyLabels` ([src/Type/Unify.hs:418-450](https://github.com/koka-lang/koka/blob/d23ee7cd73737c1da7a7a5fa837a2806facc3d6b/src/Type/Unify.hs#L418-L450))** — effect row opening at each use of a name.

### Trait abstraction coherence ([protocols](doc/design.md#protocols))
- **Rust** — trait abstraction coherence.

### Pull-based streams ([stream](doc/design.md#stream))
- **Effect 4.0.2's [`Channel.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Channel.ts), [`Pull.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Pull.ts) and [`Stream.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Stream.ts)** — a stream opens a pull in a scope, the run closes that scope with its exit, `concat` closes the first side's scope before the second opens, and `splitLines` ends a line at LF, CRLF or a lone CR.
- **[ZIO 1.0's `ZStream`](https://github.com/zio/zio/blob/v1.0.18/streams/shared/src/main/scala/zio/stream/ZStream.scala)** — a managed resource that yields a pull of chunks, repeated until the pull signals the end.
- **[Rust's `futures::Stream`](https://docs.rs/futures/0.3.34/futures/stream/trait.Stream.html)** — a consumer-driven `poll_next` with an explicit end, after which the consumer does not poll again.

### Running a program ([process-capability](doc/design.md#process-capability), [server-host](doc/design.md#server-host))
- **Effect 4.0.2's [`ChildProcess.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/process/ChildProcess.ts) and [`ChildProcessSpawner.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/process/ChildProcessSpawner.ts)** — spawning as a service, an environment that replaces the host's unless asked to extend it, and a detached child by default.
- **Go's [`os/exec`](https://pkg.go.dev/os/exec@go1.27.4)** and **Rust's [`std::process::Command`](https://doc.rust-lang.org/1.100.0/std/process/struct.Command.html)** — how an explicit environment, the PATH search and the wait for orphaned pipes behave.
- **[Gleam externals](https://gleam.run/documentation/externals/)** — a function implemented for one target is a compile error on another.

### Network and console ([http-client](doc/design.md#http-client), [sse](doc/design.md#sse), [bytes](doc/design.md#bytes), [json](doc/design.md#json), [env-capability](doc/design.md#env-capability), [console-capability](doc/design.md#console-capability))
- **Effect 4.0.2's [`HttpClient.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/http/HttpClient.ts) and [`HttpClientResponse.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/http/HttpClientResponse.ts)** — a client as a service, a response body as a stream, and a status left to the caller.
- **Go's [`net/http`](https://pkg.go.dev/net/http@go1.27.4)** — a non-2xx status is not an error of `Client.Do`, and a response body must be closed.
- **The WHATWG HTML Standard's [event-stream parsing](https://html.spec.whatwg.org/multipage/server-sent-events.html#parsing-an-event-stream)** and **Effect 4.0.2's [`Sse.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/encoding/Sse.ts)** — the server-sent events decoder.
- **The WHATWG Encoding Standard's [UTF-8 decode](https://encoding.spec.whatwg.org/#utf-8-decode)** — a streaming decoder, U+FFFD for bad bytes, and one byte-order mark dropped.
- **[aeson](https://hackage.haskell.org/package/aeson)** — JSON parsed to an untyped value first, then typed by a decoder.
- **Go's [`os.LookupEnv`](https://pkg.go.dev/os@go1.27.4#LookupEnv)** and **Effect 4.0.2's [`Console.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Console.ts)** — an unset variable told apart from an empty one, and console output as a service.

### Other influences

- **[Conchon and Filliâtre's persistent union-find paper](https://doi.org/10.1145/1292535.1292541)** and **[OCaml 5.4 Map](https://github.com/ocaml/ocaml/blob/5.4/stdlib/map.ml)** inform the [persistent ordered-map design](doc/design.md#ordered-map).

- **[github.com/yallop/effects-bibliography](https://github.com/yallop/effects-bibliography)** — curated bibliography on effect systems.
- **[Ada](https://www.adaic.org/ada-resources/standards/)** — exhaustive variant records with `when others` ([exhaustiveness](doc/design.md#exhaustiveness) ancestor); "a name means one thing" ([r-lacks-set](doc/design.md#r-lacks-set) lacks-set).
- **[Clojure](https://archive.clojure.org/design-wiki/display/design/Error%2BHandling.html)** — error-handling culture as cautionary case ([no-catch-for-defects](doc/design.md#no-catch-for-defects)).
