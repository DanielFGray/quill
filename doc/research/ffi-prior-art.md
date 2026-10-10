# FFI prior art: trust, checks, generated bindings, and JS callers

Research date: 2026-10-09. FFI means foreign function interface: the declarations
through which Quill code calls JavaScript, and through which JavaScript calls Quill.

A "foreign declaration" below is a Quill `import foreign` member. A "boundary check" is
code that runs when a value crosses from one language to the other and tests it against
the declared type.

## Rust: `unsafe extern` blocks with `safe` items

[RFC 3484](https://github.com/rust-lang/rfcs/blob/master/text/3484-unsafe-extern-blocks.md)
(Motivation) says a signature in an `extern` block is an assertion the compiler "cannot
itself verify", and that it is "unreasonable to expect the caller ... to prove that the
signature is valid." The obligation sits at the block, so the block is written
`unsafe extern`. Writing one fires the `unsafe_code` lint (Guide-level explanation).

Inside the block, an item may be marked `safe` or `unsafe`; an unmarked item is
`unsafe`. A `safe` item "may be used directly from safe Rust code", and "the unsafe
obligation of ensuring that the signature is correct is discharged by the block that
declares the signature." An `unsafe` item adds caller obligations, but the block still
owns the signature (Guide-level explanation). The RFC example: `safe fn sqrt(x: f64)`
is safe for any argument, `unsafe fn strlen(p: *const c_char)` needs a valid pointer.

So Rust has two separate claims: "this signature is correct" (always the block author's
claim, always marked `unsafe`), and "any call is sound" (the stronger `safe` claim, per
item). The RFC rejected `trusted` as the keyword and rejected a default of `safe`, so
that a migration does not need an audit of every item (Alternatives). Rust 2024 makes
the `unsafe` keyword required ([edition guide](https://doc.rust-lang.org/edition-guide/rust-2024/unsafe-extern.html)).

## Elm: ports, flags, and no foreign code in packages

Elm's interop is flags (values given at start), ports (message channels to and from
JavaScript), and custom elements ([guide](https://guide.elm-lang.org/interop/)). There
is no call to a JavaScript function. [Ports](https://guide.elm-lang.org/interop/ports.html)
are available in applications only; this "ensures that application authors have the
flexibility they need, but the package ecosystem is entirely written in Elm."

Values are checked at the boundary. [Flags](https://guide.elm-lang.org/interop/flags.html)
("Verifying Flags") are checked at start against the declared type, and a mismatch is
an error on the JavaScript side ("fail fast"). Allowed types are Bool, Int, Float,
String, Maybe, List, Array, tuples, records and `Json.Decode.Value`; the guide says many
programs take a `Json.Decode.Value` and decode it in Elm.

Elm 0.19 limited "kernel" (formerly "native") JavaScript to the `elm` and
`elm-explorations` organisations. Evan Czaplicki's first-party statement,
["Native Code" in 0.19](https://discourse.elm-lang.org/t/native-code-in-0-19/826)
(11 March 2018), gives reliability ("if it compiles, it works ... Having arbitrary JS
in packages means giving this up"), portability (a future WebAssembly target),
security (packages cannot "put tricks" that harm users), freedom to change the
compiler's generated code, and "If the path exists, people will walk it." The
[limits page](https://guide.elm-lang.org/interop/limits.html) states the cost: a
"longer and harder path", and Elm cannot gain libraries quickly from JavaScript.

The ecosystem cost is reported by users, not measured by the project. The
[0.19 upgrade document](https://github.com/elm/compiler/blob/master/docs/upgrade-instructions/0.19.0.md)
does not mention the change. Kasey Speakman's
["Elm 0.19 Broke Us"](https://dev.to/kspeakman/elm-019-broke-us--khn) (22 August 2018)
reports that about 40 lines of native code (JSON coders and file upload) kept his team
on 0.18.

## WebIDL as a declaration source

WebIDL is the interface language in which web specifications declare browser APIs.

**webref.** [w3c/webref](https://github.com/w3c/webref) publishes IDL extracted from
specifications. The `main` branch holds raw extracts, refreshed every 6 hours, with no
validity guarantee. The `curated` branch applies hand-written patches and guarantees
that the IDL parses with webidl2.js, has no duplicate definitions, and names only
defined types. Curated subsets ship weekly as npm packages, among them `@webref/idl`.

Standard IDL carries no effect or failure information. In the curated `dom.idl` and
`html.idl` (3,846 lines, fetched 2026-10-09 from
[w3c.github.io/webref/ed/idl](https://w3c.github.io/webref/ed/idl/dom.idl)) there are
0 `[Throws]` and 0 `[Pure]` attributes. Exceptions are stated in specification prose.
The standard attributes `[SameObject]` (52) and `[NewObject]` (31) state object
identity, not purity.

**Gecko's IDL dialect.** Firefox adds implementation attributes
([Gecko WebIDL bindings](https://firefox-source-docs.mozilla.org/dom/webIdlBindings/index.html)):
`[Throws]` lets the C++ callee throw; `[Pure]` means the result stays the same until
code that affects DOM state runs; `[Constant]` means the value never changes. The JIT
uses `[Affects=Nothing]` with a narrow `[DependsOn]` for loop hoisting and common
subexpression elimination.

**wasm-bindgen's web-sys.** web-sys generates Rust bindings from `.webidl` files kept in
the repository ([rustwasm/wasm-bindgen](https://github.com/rustwasm/wasm-bindgen),
`crates/web-sys`, `crates/webidl`; read at commit a3696298, 2026-10-08). It does not
read webref. Of 654 files in `webidls/enabled`, 625 carry Mozilla's MPL header: they
are copies of Gecko's IDL. The contributor steps in `crates/web-sys/README.md` say to
copy IDL from the specification and "annotate the functions that can throw with
`[Throws]`" by hand. The enabled files hold 1,069 `[Throws]`, 312 `[Pure]` and 289
`[Constant]`; the generator reads `[Throws]` and ignores `[Pure]` and `[Constant]`.

The mapping, from the source and the guide (`guide/src/web-sys/`):

- `[Throws]` sets `catch`, so the Rust function returns `Result<T, JsValue>`.
  Constructors are always treated as throwing, because the IDL cannot mark them
  (`crates/webidl/src/util.rs`).
- A nullable type becomes `Option<T>`, or `js_sys::JsNullable<T>` inside a generic
  such as a Promise (`util.rs`). Files with an optional primitive argument fail to build
  and sit in `webidls/unavailable_option_primitive`.
- An overload becomes one function per signature: `fetch_with_str`,
  `fetch_with_request`, `fetch_with_str_and_init` (`function-overloads.md`).
- `BufferSource` and `ArrayBufferView` bind as `js_sys::Object` or `&mut [u8]`; the
  binding must "pessimistically assume that JS will modify all slices"
  (`type-translations.md`).
- Every type is a Cargo feature (1,727 in `Cargo.toml`); a method needs the features of
  its receiver and of each argument type (`cargo-features.md`). Unstable APIs are behind
  `--cfg=web_sys_unstable_apis` and do not follow semver (`unstable-apis.md`).

**TypeScript's lib.dom.d.ts.** It is generated by
[TypeScript-DOM-lib-generator](https://github.com/microsoft/TypeScript-DOM-lib-generator)
(read at commit 5d15e951, 2026-10-07). Its `package.json` depends on `@webref/idl`,
`@webref/css`, `@webref/events`, `@webref/elements` and `@mdn/browser-compat-data`.
The README's rule: a feature must be supported by two or more browser engines. Hand
corrections are large: `addedTypes.jsonc`, `overridingTypes.jsonc` and
`removedTypes.jsonc` hold 4,045 lines, and 61 `patches/*.kdl` files hold 1,665 more.

## Typed Racket: contracts at the module boundary, and their cost

[Tobin-Hochstadt and Felleisen, POPL 2008](https://doi.org/10.1145/1328438.1328486)
(read from the [authors' PDF](https://www2.ccs.neu.edu/racket/pubs/popl08-thf.pdf)),
§4.6: a typed module that imports from untyped code writes
`(require/typed mzscheme add1 (Number → Number))`, which "expands into contracts, which
are enforced as values cross module boundaries." An untyped opaque type is imported by
its predicate alone (`require/opaque-type`). Typed exports used by untyped code are
guarded by contracts automatically. §5.4: polymorphic types cannot be enforced by
contracts, so polymorphic untyped functions can be imported only at an instance type.

[Takikawa et al., POPL 2016](https://doi.org/10.1145/2837614.2837630) (read from the
[authors' PDF](https://www2.ccs.neu.edu/racket/pubs/popl16-tfgnvf.pdf)) measured every
typed/untyped mix of 12 programs. A first-order type becomes a predicate check; a
higher-order type becomes a wrapper that checks every later use, and the compiler "must
assume that any value could be wrapped" (§4.1). Worst-case slowdown against the untyped
program, per benchmark (Figures 4 and 5): sieve 114.47x, snake 121.51x, tetris 117.28x,
suffixtree 105.27x, synth 85.90x, quad 56.43x, kcfa 22.67x, gregor 4.72x, zordoz 4.33x,
mbta 2.53x, morsecode 1.95x, lnm 1.14x. Only 9% of suffixtree's 64 mixes are within 3x.
§7: "In the context of current implementation technology, sound gradual typing is
dead." The cost is at boundaries that values cross often: fully typed programs are not
the slow ones.

**Transient checks.** Transient semantics replaces wrappers with first-order shape
checks at each use in typed code. I could not read Vitousek, Swords and Siek,
[POPL 2017](https://doi.org/10.1145/3009837.3009849): the ACM PDF returned 403 and I
found no authors' copy. Its measured successor is
[Vitousek, Siek and Chaudhuri, DLS 2019](https://doi.org/10.1145/3359619.3359742)
(read from [arXiv](https://arxiv.org/abs/1902.07808)): Reticulated Python on CPython
slows "up to a 6× slowdown" as programs become fully typed; a static analysis that
removes redundant checks brings many mixes close to untyped speed, and on PyPy the
overhead reaches zero (abstract).

[Greenman, Lazarek, Dimoulas and Felleisen, Programming 2022](https://doi.org/10.22152/programming-journal.org/2022/6/9)
(read from [arXiv](https://arxiv.org/abs/2111.10411)) built Shallow (transient) Typed
Racket. §4.4: every mix runs within 6x of untyped, where Deep (contract) Typed Racket
often exceeds 20x; but Shallow is slower than Deep where much typed code rarely crosses
a boundary, because its checks are spread through typed code. §5.3: transient blame
(recording which boundary to blame) is "extremely expensive": six benchmarks time out at
10 minutes. It cites Reticulated's own figures of 6.2x average and 17.2x worst case on
fully typed code with blame.

[Greenman, PLDI 2022](https://doi.org/10.1145/3519939.3523430) (read from the
[NSF repository copy](https://par.nsf.gov/servlets/purl/10331159)), Table 2, worst case
against untyped: Deep up to 15000x (dungeon), 5800x (forth), 420x (fsmoo); Shallow at
most 31x (zombie), mostly 1.2x to 10x; a per-module choice of the two gives a median
worst case of 3x (abstract). Changing one bridge module of the MsgPack library from deep
to shallow cut its test time from 320 s to 204 s (§5.3.3).

## Refined TypeScript

[Vekris, Cosman and Jhala, PLDI 2016](https://doi.org/10.1145/2908080.2908110) (read
from [arXiv](https://arxiv.org/abs/1604.02480)) checks TypeScript with refinement types:
types with a logical predicate, such as `{v: number | 0 ≤ v}`, inferred with Liquid
Types and an SMT solver.

- **Subset and soundness** (§4.1): RSC removes four unsound TypeScript features. It
  checks for null and undefined where a non-null type is needed, uses correct function
  variance, checks overloads, and eliminates `any`. Every `any` in the benchmarks could
  be replaced by unions, intersections or checked downcasts.
- **Mutation** (§3, §4): a refinement may mention only immutable fields. Fields are
  marked Immutable, Mutable or Unique (a reference with no alias, which allows
  initialisation outside the constructor), after Immutability Generic Java. SSA
  translation gives flow sensitivity.
- **Reflection** (§4.2): value-based overloading (`typeof` tests) is checked by
  two-phase typing, through intersection types.
- **Verified** (§5): property accesses succeed, array accesses are in bounds, overloads
  are implemented, downcasts hold.
- **Code checked**: 2,522 lines from Octane (navier-stokes, splay, richards,
  raytrace), Transducers, D3 arrays, and 293 lines of the TypeScript compiler.
- **Annotation burden** (Figure 6): 529 annotation lines for 2,522 lines, about 1 per
  5. 63% are plain TypeScript types, 20% add mutability, 17% (91) state refinements.
- **Code changes** (Figure 7): 469 lines needed restructuring, 1,052 lines changed in
  total. navier-stokes needed hand-written "ghost functions" to state non-linear
  arithmetic facts; without them, checking timed out. Check time ran up to 473 s for
  navier-stokes.

## JaVerT

[Fragoso Santos et al., POPL 2018](https://doi.org/10.1145/3158138) (read from the
[authors' copy](https://www.doc.ic.ac.uk/~pg/publications/FragosoSantos2018JaVerT.pdf))
verifies functional correctness of ES5 strict-mode JavaScript in separation logic (a
logic that describes the heap in disjoint parts). JavaScript is compiled to JSIL, an
intermediate goto language, and verified against hand-written pre- and postconditions,
loop invariants and fold/unfold steps for user predicates, with verified specifications
of the language's internal functions.

- Limitations (§1): no `for-in` loops and no higher-order functions.
- Code verified (§6.4, Table 2): key-value map (23 lines of JavaScript, 9 specs,
  3.37 s), ID generator (16, 4, 0.73 s), priority queue (46, 10, 7.14 s), BST (70, 5,
  7.38 s), insertion sort (24, 2, 1.78 s), Test262 examples (113, 16, 3.46 s): 292
  lines in all. JSIL is 10 to 25 times the size of the JavaScript.
- The authors "estimate that users will only be able to annotate eventually up to
  thousands of lines of JavaScript code, not tens of thousands."

Its successors, [JaVerT 2.0, POPL 2019](https://doi.org/10.1145/3290379) and
[Gillian, PLDI 2020](https://doi.org/10.1145/3385412.3386014), add symbolic testing and
a multi-language platform. I read only the JaVerT 2.0 abstract and neither paper's
body.

## JavaScript callers: Gleam and ReScript

**Gleam.** `typescript_declarations = true` under `[javascript]` in `gleam.toml`
writes a `.d.ts` file for each module
([reference](https://gleam.run/documentation/gleam-toml-reference);
[v0.22 release](https://gleam.run/news/gleam-v0.22-released/)). From
`compiler-core/src/javascript/typescript.rs` and its snapshot tests
([gleam-lang/gleam](https://github.com/gleam-lang/gleam), main, file last changed
2026-09-10):

- Int and Float both print as `number`, Nil as `undefined`. List, Result, BitArray and
  UtfCodepoint are classes from the prelude `gleam.d.mts`, not TypeScript arrays or
  unions.
- A type variable used once prints as `any`; only a variable used twice becomes a
  TypeScript generic. `fn(a) -> String` gives `any`.
- A custom type is a class extending `_.CustomType`, whose constructor and fields are
  marked `@deprecated`, plus functions: `Mine$Mine(a, b)` builds, `Mine$isMine(value)`
  tests, and `Mine$Mine$a(value)` and `Mine$Mine$0(value)` read a field by label or
  index. Opaque and private types export no constructor.
- Gleam's [externals guide](https://gleam.run/documentation/externals/) states the
  import side: the compiler "cannot verify that the function implemented in the other
  language returns the specified types, or even that it exists."

**ReScript genType.** [genType](https://rescript-lang.org/docs/manual/typescript-integration)
writes `Color.gen.tsx` next to `Color.res`. A variant without payloads becomes a string
union; one with payloads becomes `{ TAG: "A"; _0: number } | ...`. The exported
function is the compiled JavaScript cast `as any`. "genType does not generate anything
runtime-related." It supports only in-source builds with a `.js` suffix.
`@genType.opaque` and `@genType.import` are listed as deprecated.

## Consequence for Quill

This section is design inference from the sources above.

**Q1. Who may declare foreign members, and how does an importer see it?** Two models
are measured. Elm restricts foreign code to applications and two first-party
organisations; it bought "if it compiles, it works" and paid in libraries (Czaplicki;
Speakman's 40 lines). Rust lets anyone declare, but the act carries a keyword
(`unsafe extern`) that a lint finds, so a crate's foreign authority is visible and
countable (RFC 3484). The sources disagree on cost, not on the principle: both put the
proof obligation at the declaration, and neither trusts the caller to discharge it.
For Quill, a Rust-style visible mark on every foreign block, plus a package-level
summary that an importer can read and deny, keeps libraries possible. Elm's rule is the
stricter fallback, and it would make `pub import foreign`
(design.md#foreign-export) application-only.

**Q2. Does a pure foreign member need a stronger mark?** No. Rust's `safe` and
Gecko's `[Pure]` and `[Constant]` mark purity because their signatures cannot state
it: `fn sqrt(x: f64) -> f64` says nothing about safety, and a WebIDL type has no effect
channel. Each mark adds a fact the type does not hold, and each marks a default. Quill
has no default to mark. An author writes `-> T` or `-> Effect<...>`, and each is an
explicit claim (design.md#foreign-purity). A Quill `pure` mark would be derivable from
the declared type, so it would add nothing the checker does not already know. A first
version of this note inferred the reverse; a `pure` marker was built on that inference
and reverted on 2026-10-09. What the sources do support is listing a package's purity
claims, which a tool can compute from the declared types (Q1).

**Q3. Check foreign results at run time?** Takikawa: wrappers on higher-order values
cost up to 121x where boundaries are crossed often. Greenman: first-order shallow checks
bound the worst case near 6x, with a median of 3x when mixed with deep checks, and blame
recording is the expensive part. Elm checks flags at entry. For Quill,
a first-order check derived from the declared type (design.md#derived-decoders) fits
values that enter once, such as a parsed result. A wrapper on every function crossing
does not fit hot paths such as WebGL calls. A per-declaration choice, unchecked or
checked, matches Greenman's deep/shallow result. No source measured a JavaScript host.

**Q4. Generate declarations from host specs?** Yes for the browser, with limits.
TypeScript generates lib.dom.d.ts from `@webref/idl`, and web-sys generates from IDL;
both need large hand layers: 5,710 lines of overrides in TypeScript, hand-added
`[Throws]` in web-sys. Standard IDL has no purity and no throw data, so a generator can
produce shapes, nullability (Option) and overloads (one member per signature, with
`as "js.name"` from design.md#js-names), but not Quill's purity or JsError rows. Gecko's
`[Pure]`/`[Constant]`/`[Throws]` hold exactly that data, under the MPL licence, for
Gecko's API surface only. Drafting from `.d.ts` (design.md#foreign-types-by-hand) has
the same gap.

**Q5. Check a JavaScript body against its declaration?** Possible for a small,
restricted subset at a high cost per line. RSC needed one annotation per 5 lines,
restructuring of 19% of lines, removal of `any`, and refinements only on immutable
fields. JaVerT verified 292 lines in all, without higher-order functions, and its
authors put the ceiling at thousands of lines. Glue code is mostly higher-order
(callbacks) and mutable host objects, which both tools handle least well. A checked
subset fits small pure kernels; it does not replace a trusted declaration for host
APIs. Quill's lemmas and `requires` give it RSC's solver-backed ingredients, but no
source checked a JavaScript subset against an effect row.

**Q6. How should JavaScript callers see Quill exports?** Gleam and ReScript both emit
declarations and no run-time code. Both lose information: Gleam prints single-use type
variables as `any` and Int and Float as `number`; ReScript casts the function `as any`.
Gleam marks its classes `@deprecated` in favour of generated builder, test and accessor functions. Quill's flat
`_tag` objects and string-literal unions (design.md#flat-data) are already TypeScript
discriminated unions, so a `.d.ts` can name them directly with no helper functions.
Typed Racket guards typed exports with contracts automatically; the Takikawa numbers
show that cost on often-crossed boundaries.

This note records prior art. It does not change the Quill design.
