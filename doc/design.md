# Quill design record

This record states the current design of Quill, by topic. Each entry says what the
language does, why, and whose work it borrows.

## How this record is kept

The record is the design as it is now, as a schema file is a database's tables as they
are now. A change rewrites the entry it changes into its new current state. It does not
append an amendment, a dated note or a list of earlier choices. The commit message says
what changed and why, so `git log doc/design.md` is the history.

An entry holds three things:

1. **The rule:** what the language does.
2. **The reason:** why, in the fewest sentences that still convince.
3. **The evidence:** a paper, cited by a link to its arXiv or DOI page; a shipped
   implementation in another language, named by its file or version and linked where it
   has a public page; or a measurement of ours in `bench/`. A person's preference is
   not evidence, whoever holds it.

Other content goes where it belongs. A measurement keeps its headline number here and
its full record in `bench/RESULTS.md`. A rejected alternative stays only when a reader
would otherwise propose it again. What is built, blocked or next is in the task store and in the
generated `doc/features.md`, never here.

An entry with no evidence says **Unsourced** and names the paper or measurement that
would settle it. Such an entry is provisional (AGENTS.md, "A feature nobody has
stress-tested is not load-bearing"), and the task store tracks the work to source it. An entry
that follows from other entries names them; it is as strong as they are.

Section 1 is different. It states the goals, which are not argued: every other entry is
judged against them.

Each entry has a name anchor, such as `#refined-types-are-nominal`. Code, tests and
other documents cite an entry as `design.md#refined-types-are-nominal`. A name stays
while its decision holds. When a decision is removed, its citations are removed or
pointed at the entry that replaced it, in the same commit.

Three other places hold parts of the design:

- [`doc/grammar.md`](grammar.md) is the authority for syntax. This record says why, and
  the grammar says what.
- `runtime/conformance/cases.json` is the contract of the runtime (AGENTS.md).
- `doc/features.md`, generated from `regress/`, says what compiles today.

---

## 1. Thesis and goals

<a id="effect-ts-in-the-language"></a>

### Quill is Effect-TS designed into its language

Effect-TS is an effect system written in a language that cannot express effect rows,
and many of its primitives work around TypeScript. Quill keeps the good parts of Effect
and gives them a type system that states them honestly, with interop with the
JavaScript ecosystem.

The evidence, read from the Effect repository at tag effect@4.0.0:

- `Effect<out A, out E, out R>` (Effect.ts) marks R covariant. R is an input and should
  be contravariant, as `Context<in Services>` (Context.ts) is.
- `Layer<in ROut, out E, out RIn>` (Layer.ts) has both rows backwards.
- `runPromise` erases E, so a program leaves the typed world with no warning.
- `Match.exhaustive` and the mapped-type assertion in `catchTags` rebuild exhaustiveness
  as library code.
- `Schema.ts` (15,463 lines) exists because the host cannot compute a decoder from a
  type. This is the largest single thing a language of our own buys back.
- Much of `internal/effect.ts` is dual surfaces, one data-first and one data-last.

<a id="interop-paid-per-declaration"></a>

### Interop is paid once per declaration

Pure data belongs to Quill: exact types, ADTs and exhaustive matching. Everything that
touches the host crosses a typed declaration, so the cost of interop is paid once for
each declaration, not once for each value, as Gleam's `@external`, ReScript's `external`
and PureScript's `foreign import` each type a host value once. [Type-directed
emission](#type-directed-emission) and [the JavaScript import rules](#import-javascript)
let most shapes cross unchanged.

Judge each part of Effect on its merits. JavaScript causes some of its ugliness (the
string-keyed Context) and some of its good design.

<a id="target-programs"></a>

### Target programs measure the language

The goal is a language that matches Effect 4 in semantics and performance, so that
Effect-TS in the playground can be replaced with Quill. Six programs measure it:

1. **The playground** (TypeScript with Effect 4). Its Effect surface by call sites:
   Schema about 250, Predicate about 37, Option and Result about 50, Layer, Context and
   ManagedRuntime about 12, and the Effect core.
2. **The noneuclid game**, 29,207 lines of TypeScript on Effect 4: Schema about 655 call
   sites, Effect 484, Layer 84, Stream 47, Context 21, PubSub 10 and Schedule 9. It adds
   hot numeric loops over typed arrays, WebGL through the FFI, streams, actors, and a
   server on Bun and SQLite. Quill is to be a viable language to write it in.
   `program/geometry` ports part of `engine/space`, and `program/geometry/DEFECTS.md`
   lists what that port cannot yet express.
3. **A program that fetches and transforms structured data** on either host. It needs
   [recursion](#let-rec), [type parameters](#type-parameters) and failures of different
   kinds.
4. **The compiler itself.** The self-hosted port in `program/compiler/` measures pure
   data structures (union-find, the unifier's undo trail, the closure of difference
   bounds), mutation through Ref, and array loops whose indexes must be proved. Its general algorithms are [supplied in the standard
   library](#stdlib-supplies-compiler-algorithms). The Go compiler stays the first
   stage of the bootstrap ([the compiler is in Go](#compiler-in-go)).
5. **An interactive terminal program.** `program/tasks` ports effect-smos, a task
   manager on Effect 4, Solid and opentui: an entry tree in SQLite, a clock, a
   keyboard-driven UI in the Elm style, and its tests. It measures services and
   layers at an application's edge, [markup](#markup) and the UI libraries,
   and facts that make a command unable to miss. `program/tasks/DEFECTS.md`
   lists what it cannot yet express.
6. **A web application with row-level authorization.** `program/posts` ports the
   authorization policies of effect-web-template: the database owns the rules, a
   generated schema module turns each policy into a [fact](#no-forged-facts), and the
   application demands those facts where a value leaves the database. It measures
   facts from effects, services and layers, and in-memory tests. Its README maps each
   SQL policy to the line that replaces it.

<a id="webgl-validates-ffi"></a>

The game's renderer and `examples/webgl` measure the designs for foreign imports and
services: opaque handles, methods, constants, nullable returns, overloads, typed arrays,
and hundreds of effectful calls per frame.

<a id="acceptance-test"></a>

### The acceptance test counts the workarounds a program did not need, and the facts the checker held

Write a target program the way one would write it in a language designed for it. Then
count the Effect workarounds it did not need:

1. Dual, a second calling convention.
2. A string-keyed Context.
3. Type-level programming to get a decoder from a type.
4. Variance lies: R covariant, and E erased at the boundary.

Then count the facts the checker held that Effect-TS cannot state
([the edge](#checker-knows-effects)): each `requires` met by a check, such as
`readFile` reachable only after `ensure`; each index or refinement the decider proved;
each test the checker reports deterministic. The first count says what Quill removes
from Effect, and the second says what it adds. A program whose second count is zero
has not shown the edge.

The program passes when it reads as an ordinary program and each workaround was
unnecessary or cheaper. A sound language that is unpleasant to use loses, so no
signature may need a row that its reader would not have written ([rows are
inferred](#rows-are-inferred)).

<a id="gleam-plus-effects"></a>

### Quill is Gleam plus a typed effect channel

Gleam is Quill's closest relative: small, Hindley-Milner, a typed FFI, exhaustive
matching and a JavaScript target. It has declined in writing exactly what Quill is built
on: effect tracking, exception-based errors and linear types (the gleam.run FAQ). Quill
is Gleam's instincts for language design plus the typed error channel, the capability
row and the checked boundary. Gleam's error messages set the bar for ours.

<a id="checker-knows-effects"></a>

### The checker knows what a program's effects established

Quill's edge over Effect-TS is not its syntax. The checker knows what a program's
effects established, and it holds the program to it:

1. **A fact comes from running a check, and a function can demand it.**
   `ensure(canRead(user, path), Denied { user: user, path: path })` gives the proof that
   `file.readFile` requires ([narrowing](#narrowing), [preconditions](#preconditions)).
   Effect cannot state this. Liquid Haskell, Dafny and F\* have refinements, but no
   fact that comes from an effect.
2. **A test whose services are all provided is deterministic, and the checker says
   so** ([determinism by type](#determinism-by-type)).
3. **A decoder derived from a refined type checks the predicate**, so a value from
   the outside world enters a refined type, named or inline, only through a check
   ([derived decoders](#derived-decoders)).

These claims hold only where a foreign declaration cannot lie, and a foreign declaration
lies only at an [`assume`](#assume), a site the compiler lists. So the rules for who may
declare a foreign member, and for which foreign results are checked, are part of this
edge, not interop work. A feature that adds to the edge is shown by a program that reads
as ordinary code ([acceptance test](#acceptance-test)), and its diagnostics are part of
its design ([diagnostics are design](#diagnostics-are-design)).

<a id="guarantee"></a>

### What an accepted program guarantees

This is the statement that the checker's tests and proofs hold it to. Each test oracle
below checks one clause of it, and a proof about the checker proves it for a model.

**The claim.** Take a program that the checker accepts, and run it under the conditions
below. Every run has these properties until it ends, stops on a defect, or runs out of
stack or memory:

1. **Types.** A value has the type that the checker gave its expression. A field read
   finds its field, a call gets the arguments that its type lists, and a match has an arm
   for the value ([exhaustiveness](#exhaustiveness)).
2. **Rows.** An effect fails only with a tag in its error row and reads only services in
   its requirement row. The error row of `main` is empty, so a typed failure never
   reaches the host ([main](#main-error-row-empty)).
3. **Facts.** Each fact that the checker proved holds where the checker used it: each
   `requires` at the call, each refined value against its predicate, and each index that
   the checker proved to be in bounds.

The claim does not say that a run ends. The checker proves termination only for a
[lemma](#lemmas) and the functions it unfolds. A call to any other function that never
returns delivers no value and no fact. A defect is outside the claim: a
throw in foreign code, an interruption, or a failed run-time check
([defects](#no-catch-for-defects)).

**The conditions.** Outside them the claim says nothing. Each condition is a place where
the checker trusts something it does not prove:

1. **The int contract.** Every int value and intermediate result is a safe integer
   and never `-0` ([numbers](#numbers-and-conditions), which says what each build tests). `-check-int`
   tests every int that crosses from the host: a foreign result, a callback's argument, a
   public function's parameter and a service member's answer, inside any shape the type
   names (the boundary walk in [numbers](#numbers-and-conditions)). Two places read nothing: a
   type with no constructor in scope, and a function that is a field of a host-made object
   (its later arguments and results go untested; see the limit in numbers).
2. **Each `assume` is true.** This covers a bodiless fact that its own module assumes, a
   foreign result that its declaration assumes, and a service check atom that a layer
   answers ([where a fact comes from](#no-forged-facts)). The compiler lists each site.
3. **Foreign code keeps its declaration.** A foreign member returns a value of its
   declared type and fails only as declared. The checker does not test plain foreign
   results at run time.
4. **A checked fact is history.** A fact from a check means that the check returned true
   when it ran, not that the external state still holds ([lifetime](#fact-lifetime)).
5. **A library's invariant holds.** A law that needs an invariant, such as the ordered,
   balanced tree of the [ordered map](#ordered-map), holds only for values that the
   library's own operations built. The public constructors can build a value that breaks
   the invariant.

`spike/proof-safety` holds three programs that the checker accepts and that break a
stronger claim, one each for conditions 1, 4 and 5.

**How it is tested.**

- [Checked run](#checked-run) tests clause 3 on each run: a failed assertion in an
  accepted program that meets the conditions is a checker or decider bug.
- `internal/gen` generates typed programs and compares each run with a reference
  evaluator, which tests clauses 1 and 2. Its mutants test the other direction: a
  program that breaks one typing rule must be rejected.
- The decider's fuzz test holds each entailment to an enumeration of small integer
  values.

No proof of the claim exists. A proof would cover a model of the checker. It would count
only when a test on generated programs ties that model to the checker.

<a id="speed-and-size-first"></a>

### The emitter optimises for speed and size first

The order is: runtime speed and bundle size, then readable and writable Quill source,
then readable emitted JavaScript. Readable output is given up whenever it costs speed or
size.

- <a id="wasm-where-measured"></a>The emitter [produces JavaScript text](#emit-js-text).
  A WebAssembly target is open only where it measurably serves speed or size. The
  candidate is kernels that [mutate local state](#local-mutation).
- <a id="js-callers-get-plain-functions"></a>An exported pure function stays a plain
  JavaScript function at [its type's arity](#arity-from-type), and it returns a plain
  value. A constrained function is the exception its type forces: it is genuinely
  polymorphic, so no plain wrapper can stand for it without defaulting the type
  variable, and the language has no defaulting. Its export takes one dictionary per
  constraint before its parameters, in constraint order, each dictionary a record of
  the protocol's methods — the same calling convention a Quill importer uses
  ([operator protocols](#operator-protocols)). The emitted module states that contract
  in a comment above the export, naming each constraint, so the host author reads it
  where they read the function. Specialised copies (`sum$int`) are compiler-internal
  and are not a host contract: whether one exists depends on the module's own uses. A [`stacksafe` export](#stacksafe-exports) keeps this: JavaScript sees the
  plain-arity `f`, and Quill importers call the hidden deep entry `f$d`. Under
  [`-check-int`](#numbers-and-conditions) a public binding keeps its definition as a local,
  and the module exports a wrapper of the same arity that tests the ints a JavaScript caller
  passes, in the parameters and in the arguments of any function it passes. Calls inside
  the module, and the hidden deep entry, stay unwrapped.
- [Stack safety](#stack-safe-recursion) is opt-in, and unmarked code pays nothing. A
  `let bounded` binding runs in constant stack. A `let stacksafe` group does not
  overflow the host stack, at +36.5% gzip on the unifier and parser together
  ([measured](#stacksafe-cost)). Other recursion is proportional to depth, as in OCaml.

---

## 2. Method

<a id="measured-by-programs"></a>

### A requirement is provisional until a program has measured it

Build each feature, use it on a real program, and find where it costs something. If
dropping a feature buys significant performance, drop it as a deliberate decision with
the cost stated. When two designs take about the same effort, prefer the one that opens
more doors. AGENTS.md carries this rule.

<a id="derive-grammar-changes"></a>

### Derive a grammar change before you apply it

A grammar amendment carries its own derivations, and the agent checks them before
applying it. A correction that changes two properties of a production at once and
derives neither is how earlier corrections went wrong. [Grammar rules found by
derivation](#grammar-rules-found-by-derivation) lists the results.

<a id="empty-search-is-a-claim"></a>

### A search that finds nothing is a claim about the search

Before you report that something is absent, confirm that the pattern matches something.
`rg -l` says whether a file matches, not how often.

<a id="diagnostics-are-design"></a>

### A feature's diagnostics are part of its design

A feature that the checker enforces is designed together with the message for each way a
program can fail it. The message names what is missing, what is known at that point,
and one way to supply it. The `requires` diagnostic in `program/facts/TARGET.md` is the
model. The variants of the feature's program test each message. Source: Czaplicki,
["Compiler Errors for Humans"](https://elm-lang.org/news/compiler-errors-for-humans)
(Elm, 2015), whose messages Gleam's follow.

<a id="names-change"></a>

### Names change when a real program shows they read wrong

Real programs exist in `program/` and `examples/`, so a rename is a normal change.

---

## 3. Types

<a id="effect-two-rows"></a>

### Effect has two row-polymorphic arguments

The type is `Effect<R, E, A>`. R is the requirements, a [record type](#r-is-a-record)
over a row; E is the error row; A is the value. R and E are both row-polymorphic, and
Rémy-style row unification unifies them. A match on an effect's failures discharges E,
`provide` discharges R, and one unifier serves both. A comes last so that Effect is a
Functor and a Monad in A ([protocols](#protocols)), as in ZIO.

<a id="singleton-error-row-syntax"></a>

### A singleton union stays a row in a row slot

`(Stop)` and the bare `Stop` denote a one-tag row when either appears in a row-typed argument such as
Effect's E parameter. In an ordinary type position, one-member parentheses group
the type. The parser uses the constructor parameter's kind to choose the meaning;
this lets a helper declare one failure without adding a fake tag or row variable.
A type argument also takes a union without parentheses: `Effect<never, A | B, int>` is `Effect<never, (A | B), int>`, and both parse to the same type. The bare `|` joins simple types only, and a `->` beside it is a parse error that asks for parentheses. Elsewhere (after `type T =`, inside braces, a refinement base, a function type) the parentheses stay. The printer writes the bare form in a type argument and the parenthesised form elsewhere.
The grammar records the same rule in [rows by hand](grammar.md#rows-by-hand).

<a id="r-contravariant"></a>

### R is contravariant where an effect consumes it

R is covariant only where an effect produces it, as a layer produces its services. E is
covariant. R is an input, and a function type is contravariant in its argument (Pierce,
_Types and Programming Languages_, 2002, chapter 15); Effect 4's `Context<in Services>`
states the same variance.

<a id="rows-are-inferred"></a>

### All three effect parameters are inferred

A place where a user must write a row by hand is a place where the design has failed.
Koka infers its effect rows with no annotation (Leijen, arXiv 1406.2061), so full
inference of rows is known to be possible.

<a id="parser-produces-types"></a>

### The parser produces types directly

A type written in source is a `types.Type` value. There is no untyped AST and no
elaboration phase. A parameter type that is not written is a type variable from the
start, and inference fills it. One representation serves the parser, the checker, the
[type-level interpreter](#type-level-interpreter) and the printer. A source type that
this representation cannot express is a design wall, not a reason for a second
representation.

**Unsourced.** No measurement compares this with a front end that elaborates an untyped
AST. Poulsen and van der Rest, "Hefty Algebras" (POPL 2023), describe what a separate
surface syntax buys; a count of the source forms this representation refused would
settle it.

<a id="r-lacks-set"></a>

### R holds each label once

Binding an R row variable copies the set of labels it must lack into a fresh tail
(Rémy, AlgorithmW_Effects.hs). So a capability cannot appear twice in R. Lacks
constraints on row variables are from Gaster and Jones, "A Polymorphic Type System for
Extensible Records and Variants" (Nottingham NOTTCS-TR-96-3, 1996).

<a id="e-scoped-labels"></a>

### Composing E merges a label; handling removes one occurrence

Composing error rows merges members that share a label, as R does: their payload
types unify and one member stands for the label. This is Leijen's rule for row
unification (Leijen 2005, ["Extensible records with scoped
labels"](https://www.cs.ioc.ee/tfp-icfp-gpce05/tfp-proc/21num.pdf)): unifying two rows that both carry label
l unifies the two l fields and the tails. Do-block
steps and match arms compose this way (`composeRows` has one merge path for both
row kinds; R keeps its lacks-set tail and E keeps a plain tail), so two raise
sites for one tag leave one member, and one handler arm handles every raise site
of the tag.

A label still occurs twice when a row variable is instantiated with a row that
already holds the label: a helper typed `Effect<r, (e | Boom), int>` called on an
action that raises Boom yields `Boom | Boom`. composeRows merges that pair when the
call is a do-block step, but not when the call stands alone, so one handler arm
handles the first form and `main` reports the second unhandled. Whether E should be
a set, as R is, is an open decision. What scoped labels still buy is the handler rule: a handler
removes ONE occurrence, so a handler that re-raises the tag it caught
type-checks — the caught occurrence is gone and the re-raised one stands in its
place. The printer shows E as a set. A case row carries no lacks: E admits any case,
and whether a value union can tell its cases apart is the Distinct predicate on the union,
not a constraint on its row ([#value-unions](#value-unions)). R keeps its [lacks-set](#r-lacks-set): E
records what may go wrong, and R is a set of handles on the world. When do-block composition
first became unification of open rows (before composition merged a label), 377 corpus
bindings gave 326 E and R rows identical to the previous rule, 39 that differed only in
variable names, and 11 with an extra open tail.

<a id="rows-open-at-use"></a>
<a id="effect-rows-open-at-each-use"></a>

### Effect rows open at each use

Opening a closed Effect row at Instantiation is subsumption: an effect with fewer
failures or requirements may stand where more are allowed. That is sound only where
every path to the Effect is positive. Polarity is the product of the variances on the
path: a function parameter flips; a constructor or type parameter applies its declared
`Param` variance (Covariant keeps, Contravariant flips, Invariant freezes so a closed
row stays closed); Effect's R follows [#r-contravariant](#r-contravariant); row entries
follow [#row-entry-variance](#row-entry-variance). A written closed row in a consumed
position stays closed. The argument's own rows are open at its own use, so a lambda
with fewer effects still fits a larger closed parameter row, and one with more is
refused.

A name whose type has no quantifier (a lambda or pattern binder, a top-level name that is
mutable or still being inferred) has one type, so all its uses share the
variables of that type, but each use still produces the type's Effects. A use opens the
closed rows of the positive Effects in the name's type, as Instantiation does for a let
binding, and it freshens no variable. So in `p0 -> ((v1, v2) -> p0(""))` with
`p0 : string -> Effect<R, never, bool>`, the use of `p0` has the result
`Effect<R | r, (e), bool>`, and `never` widens to the `(E0)` that the declared result
allows. Each use opens on its own, so one use does not widen another. The parameters of
`p0` keep their rows closed, so a handler parameter
`h : Effect<never, (A), int> -> …` still refuses an action that fails with `B`.

So `ap : (int -> Effect<never, (A), int>, int) -> Effect<never, (A), int>` instantiates to
`(int -> Effect<never, (A), int>, int) -> Effect<never, (A | r), int>`: the parameter stays
closed and the result opens. A type argument in an invariant or contravariant
parameter of a constructor (for example `Sink<a>` with `run: a -> …`) likewise keeps
a closed Effect closed, so a handler typed for `(A)` cannot be given `B` through that
hole. Sharing fresh tails by equal printed Effects is not the rule — it ties unrelated
Effects and still leaves a hole when the parameter and result differ in A or E.

A tail is closed at `main`, in layer dependency graphs, in module requirement
summaries and in public signatures. Without opening positive Effects, a function over
two effects that use different services cannot be typed. With it, do, acquireRelease,
zipWith, race and forEach are ordinary typed functions, and only the
[record form of `all`](#all-over-records) needs compiler-owned `Gather` evidence rather
than a source-written instance.

Source: Koka at commit `d23ee7c`.
[`src/Type/Operations.hs:87-98`](https://github.com/koka-lang/koka/blob/d23ee7cd73737c1da7a7a5fa837a2806facc3d6b/src/Type/Operations.hs#L87-L98)
`extend` opens the outermost function's effect when its tail is empty, and does not walk
into argument types.
[`src/Type/InferMonad.hs:233-235`](https://github.com/koka-lang/koka/blob/d23ee7cd73737c1da7a7a5fa837a2806facc3d6b/src/Type/InferMonad.hs#L233-L235)
`instantiateEx` applies `extend` to a type with no quantifier (a Rho, such as the type of
a lambda-bound name), and
[`src/Type/Infer.hs:645`](https://github.com/koka-lang/koka/blob/d23ee7cd73737c1da7a7a5fa837a2806facc3d6b/src/Type/Infer.hs#L645)
calls it for every variable occurrence, so each use of a monomorphic function opens its
effect. Koka puts effects on function arrows. Quill puts `Effect<R,E,A>` in the type, so Instantiation and SimplifyEffectRows
share one polarity descent (function arguments, constructor variance, Effect's R, row
entries) and open or close Effects only on positive paths. `unifyLabels` in
`src/Type/Unify.hs` is the row-unification counterpart.

<a id="row-entry-variance"></a>

### Row entries carry variance, and the printer is total

Every row entry carries the variance of its type, as a constructor argument does
(`types.Entry.Variance`). The unifier decides which row states are forbidden or
normalised. Print and Equal are total over every row that can be represented, and they
never normalise without saying so. Equal rows print identically. In a diagnostic, a free
row variable in the tail of a row prints as `...` (the cases the row may still gain), not
as an undetermined type `?`: `rest has type (B | ...)`.

<a id="one-row-variable-per-union"></a>

### A union holds at most one row variable

`(e | f)` parses, and the checker refuses it when both are rows. A row has one tail,
so the union of two open rows is not a row. This follows from [R holds each label
once](#r-lacks-set) and the row model it cites. The useful form is named cases plus one
tail: `(ParseError | f)`.

A bare variable in a union is read by its kind. A variable whose other uses make it a
row is the tail. In a row slot, a variable whose other uses make it a plain type is a
case, named by its binding. This is what lets [the proof `ensure`](#proof-values) write
`(check: Effect<r, e, bool>, err: f) -> Effect<r, (e | f), Proof<check>>` — `e` is the
tail and `f` is one more case. In a `*` slot, a plain type variable is refused as a case:
a [value union](#value-unions) case needs a run-time test, and a variable stands for any
type, so no test can tell it from the other cases. An error row needs no such test,
because E carries no Distinct: `err` raises any value, and E keeps scoped labels.
So in a `*` slot a bare variable is the tail or an error, and an alias reads it as the
tail: `alias U<e> = (int | e)` makes `e` a row parameter, and `U<e>` expands to
`(int | e)` with the argument as its tail.

<a id="value-unions"></a>

### A value union is a value of one case of a case row

A value union is one type form: `Union(ρ)`, "a value of one case of the case row ρ".
It has kind `*`. ρ is the same `RowCase` row an Effect's E slot holds, so the error row
and the value union are one concept: E holds the row, and a value drawn from E has type
`Union(E)`. A case's label is its type's name: a declared type's bare name, or `int`,
`string`, `bool`, `float`, `Array`. Its entry is the type, and the identity `(Module,
Name)` is the entry's `types.Con`; two different types under one label do not unify.
How the run time tells cases apart is a separate fact, the case's *tests*: `typeof` for a
primitive, `Array.isArray` for `Array`, the `_tag` of each constructor for a tagged type
(an error's one tag, or every constructor's tag of a multi-constructor type), and
"is a string" for an all-nullary type, whose values are strings. A union is written as it is now, and the
slot's kind chooses the meaning, as [#singleton-error-row-syntax](#singleton-error-row-syntax)
already chooses it: `(A | B)` or bare `A | B` in a `*` slot is `Union((A | B))`; in a row
slot it is the row. A closed union of one case is that case: `Union((B))` is `B`. The
resolver normalises it, so `(B)` never prints in a `*` slot. The same rule reads a bare
variable: one that fills a row slot (Effect's E) is a row variable, and each of its
occurrences in a `*` slot is `Union(e)`, so `orFail : (Option<a>, e) -> Effect<never, e, a>`
is the type the unsigned helper infers, and a union of no cases and only a tail prints as
`e`. A variable that fills no row slot stays a plain type variable.

**What a case may be.** A case must be told apart from every other case of its row at
run time, by a test the emitter already makes, because
[types erase](#types-erase) and adding a discriminant to every value costs bytes
everywhere ([#speed-and-size-first](#speed-and-size-first)). From [#flat-data](#flat-data):

| case type | run-time test | admitted |
|---|---|---|
| `error` declaration | `_tag === "Name"` | yes |
| `string`, `bool` | `typeof` | yes |
| `int` or `float` | `typeof === "number"` | one of the two per union; `int \| float` is refused |
| `Array<a>` | `Array.isArray` | one per union: two `Array` cases share one test, so `Array<int> \| Array<string>` is refused and is written `Array<int \| string>` |
| a `type` with two or more constructors that carry `_tag` | `_tag` in its constructor set | when no other case shares a constructor name |
| an all-nullary `type` | its values are strings | not beside `string` or another all-nullary type |
| a one-constructor `type`, a record, a function, `Unknown` | none | no: the diagnostic says the type has no tag at run time and asks for an `error` or a tagged type |

Measured against the equivalent ADT, a match on a union dispatches 1.5 to 3.1 times faster
and retains 2.0 to 6.0 times fewer bytes per value; the emitted match is 22% to 53% longer
([#union-narrowing](#union-narrowing); `bench/RESULTS.md`).

Two cases are admissible together when no test is shared between them; two cases
whose `_tag` strings are equal (`a.B` and `b.B`) share one. The check is a qualifier, as
in Jones's qualified types ([A theory of qualified types](https://web.cecs.pdx.edu/~mpj/pubs/esop92.html),
ESOP 1992): every `Union(ρ)` implies the compiler-owned predicate `Distinct(ρ)`. It holds
when every case of ρ has a test (`internal/types/cases.go`) and two entries share a test
only when they are the same label at equal types. The predicate is on the union, not on
the row: E shares rows with unions, admits any case, and keeps
[scoped labels](#e-scoped-labels), so an E row carries no Distinct. Nobody writes it, and
the printer never shows it (`internal/types/cases.go`).

- **Who owns it.** The unifier (`internal/types/cases.go`). A union is made only by
  `Unifier.Union`, or by a copy the unifier makes (instantiation, substitution, a
  rebuild of a type), and each union registers its Distinct constraint there. A
  constraint is suspended on the variables of its row, and each bind of one of those
  variables wakes it, as attributed variables wake their goals in constraint logic
  programming ([Holzbaur, Metastructures vs. attributed variables in the context of
  extensible unification](https://doi.org/10.1007/3-540-55844-6_141), PLILP 1992) and as
  OutsideIn(X) keeps a wanted constraint until its variables are known
  ([Vytiniotis et al., OutsideIn(X)](https://doi.org/10.1017/S0956796811000098), JFP 2011).
  A woken constraint that fails makes the unification fail, so the refusal points at the
  expression whose unification brought the case: an injection, an argument, a write to a
  cell, a member of a recursion group. A union written with cases that already fail is
  refused where it is written, and the checker replaces it with a fresh type, so every
  union that exists has passed Distinct and a copy of one cannot fail. Each constraint
  reports its own fault, so two faults on one line are two diagnostics. A refused
  constraint is marked failed when the checker reports it (`Unifier.Reported`), and a
  later bind does not wake it, so one fault is reported once. The mark follows the
  report, not the failed unification: a unification the checker tries and drops
  reports nothing. Registrations, suspensions and failed
  marks are on the unifier's trail, so an aborted transaction undoes them. Every
  error from the unifier becomes a diagnostic through one checker function
  (`reportUnify`), which marks the constraint.
- **Where it is stored.** When a declaration is solved, each constraint still open over a
  variable of the declaration's type, and stated by no union in that type, is kept in its
  scheme as a Distinct predicate, beside
  its protocol predicates, as Jones's qualified schemes keep theirs. The type alone cannot
  rebuild it: in `bad = v -> let u = lift(err(v)) in 1` the union is local and only its
  case `v` reaches the type. Instantiating the scheme copies each stored union, and the
  copy registers the constraint over the caller's variables. The scheme travels with an
  export, so a caller in another module is checked the same way. A constraint over
  variables of the environment (a cell's content, a recursion group not yet generalised)
  is not dropped: it stays suspended on those variables, and a later bind wakes it.
- **One checking unifier.** Only the checker's own unifier knows the run-time tests of
  the program's types, so only it checks Distinct. Every other unifier (the emitter's
  specialiser, a scratch match of protocol implementations) works on checked types and
  is made with the `Checked` option, which registers nothing.
- **No evidence.** Gather is stored the same way, but Gather has a dictionary
  (`GatherRecordDictionary`). Distinct has none: instantiation registers its union again,
  so it never enters a dictionary list and costs no parameter in the emitted JavaScript.

An error row shared with a union's tail grows the union: the bind of the tail wakes
Distinct, which sees the new case. The tests of a declared type travel with its exported
type shape, so an importer knows them whichever constructors it names.

**Reason.** Effect-TS `catchTag` returns `Effect<A | A1 | …, …>`: the handler's success
type joins the guarded one ([Effect.ts](https://github.com/Effect-TS/effect/blob/main/packages/effect/src/Effect.ts),
`catchTag`). TypeScript admits any type in a union and narrows by `typeof`,
`instanceof` and discriminant tests
([Narrowing](https://www.typescriptlang.org/docs/handbook/2/narrowing.html)); it can do
so because JavaScript values carry their tests. Roc and OCaml admit only tags
([Roc tutorial](https://github.com/roc-lang/roc/blob/main/docs/mini-tutorial-new-compiler.md):
`["eagle", 1]` is an error, the fix is to tag each item; Garrigue, ["Programming with
polymorphic variants"](https://caml.inria.fr/pub/papers/garrigue-polymorphic_variants-ml98.pdf), ML Workshop 1998).
Quill takes the rule between them: any type the emitted JavaScript already
discriminates, which is TypeScript's set restricted to what Quill's erased
representation keeps. It costs zero bytes per value.

**Rejected: MLstruct's Boolean algebra.** Parreaux and Chau, ["MLstruct: principal type
inference in a Boolean algebra of structural types"](https://doi.org/10.1145/3563304)
(OOPSLA 2022), infers principal types with unions, intersections and negations, with no
annotation. It replaces unification with subtyping constraints throughout, as MLsub
does (Dolan and Mycroft, ["Polymorphism, subtyping, and type inference in
MLsub"](https://doi.org/10.1145/3093333.3009882)). Quill's unifier is Rémy row
unification on a [persistent forest](#pure-unifier), and the row model carries R, E,
modules and records. Adopting MLstruct would replace that unifier and every rule built
on it. What Quill gives up: principal types with no annotation. A heterogeneous literal such as
`[1, "s"]` is still typed, as `Array<int | string>`, by the join of
[#union-joins](#union-joins), which is a rule at each branch merge and not a subtyping
relation.

<a id="union-joins"></a>

### A union forms by injection at a known expected type, and at a branch join

Injection, the plain-type rule below and the join (item 2) are built. The set row is
**accepted, not built** (ts-dfb16f). The join leaves its tail open: the polarity walk
that closes it on a positive path is not built, so a joined type prints as
`(int | string | ?)`.

There is no subtyping relation in the unifier. A union forms in two places:

1. **Injection.** Where a value of an admissible type τ flows into an expected type
   that resolves to `Union(ρ)` (an argument, an annotation, a field: the checker's
   `flow`; and each element of an array literal whose expected element type is a union), the checker unifies `Union((label(τ): τ | ρ'))`, with ρ' fresh and
   flexible, against the expected union. This is check mode in bidirectional typing
   (Dunfield and Krishnaswami, ["Bidirectional typing"](https://arxiv.org/abs/1908.05839)).
   Where the expected type is a variable, nothing is injected.
2. **Join.** Where siblings meet, the result is the join: the branches of an `if`, the arms of a value match and of an Effect match, and the elements of an array literal. The siblings' shapes unify first, with their refinements left out; a union is formed only where they do not unify. When they do, the join is a fresh result with an unknown set of refinements, a qualifier variable, at each position where a sibling holds a refinement, and an edge from each sibling to the result at each position, by the variance of that position ([subtype inference](research/subtype-inference.md), sections 3.2 and 9): a function result, a closed record field, a tuple element, an Effect success type and an `Array` element are covariant, a function parameter is contravariant, and a `Ref` or `Map` argument and an entry of an open record row are invariant. The solver runs at the end of the declaration and gives each variable the refinements that every sibling reaching it has, and those that a use demands. The decider guards an edge from a sibling that is an expression: where it proves a refinement of that expression with the facts known where that sibling was typed (an `if` branch under its condition or its negation, a `match` arm under its pattern and guard), the refinement is met there. Only the edge at the top of a sibling is guarded, since the sibling is one expression: a demand at a part of it, a record field or a function's result, is met only by a sibling part that has the refinement. So a refined type (nominal or inline) and its base join to the base, two refined types over one base join to the base, `{ a: R1 }` and `{ a: int }` join to `{ a: int }`, `x -> 1` and `x -> p1` with `p1 : R1` join to a function that returns `int`, `int -> int` and `R1 -> int` join to `R1 -> int`, and `Array<R1>` and `Array<int>` join to `Array<int>`. A use of the result that needs a refinement is refused unless every sibling that reaches it has the refinement or the decider proves it for that sibling, and the message prints the path of edges from the sibling that lacks it, so `if c then 1 else p1` meets `R1` where `1` satisfies its predicate and does not where `-1` does not. The functions of two siblings that need different refinements of one base join to a function that needs a value proved to be both: a call passing such a value is accepted, and one passing a value that lacks one of them is refused. A `Ref` or `Map` argument and an open record row entry are invariant, so `Ref<R1>` and `Ref<int>` do not join: their edges run both ways, and the plain one reaches a demand for `R1` with no guard. A sibling or a part of a record or tuple that is still an unknown unifies with the other's shape and keeps a position of its own, so it takes no refinement from the sibling and a lambda that is not applied at once is typed no more strictly than its uses require. An applied lambda has no unknown parameter ([#applied-lambda](#applied-lambda)).
 Two Effects join their requirement rows by unification, with refinements kept: a module label names one surface ([#module-label](#module-label)), so a join never widens a refined member of that surface to its base. A subtype step keeps them the same way: where a value meets an expected Effect or Layer, at any depth, the requirement rows unify with their refinements, so a row variable beside another label, as in `k : Effect<N | r, e, a> -> Effect<N | r, e, a>`, takes a module's surface whole (`regress/row-variable-beside-label-refined-accepted.quill`). The elements of an array literal fold: the first non-spread element is the accumulated type, each later one joins it, and each spread then unifies with `Array<fold>`, so a spread never meets an empty fold and `[...xs, port]` and `[port, ...xs]` have one element type. The join of two other types that do not unify is the union of their case sets: a union operand contributes its cases, a plain operand one case, and the cases go into a new row, so the result does not depend on whether a branch was annotated and no branch's own row is extended. Equal labels merge and unify their entries, which is the merge [#e-scoped-labels](#e-scoped-labels) already performs (`composeRows`). The tail is an operand's open tail (two open tails unify), a fresh one when both operands are plain, and closed when every operand union is closed. Two Effect values join their success types, and compose their requirements and error rows. For an Effect match, the success type is the join of the guarded success type and each handler arm's. At generalisation the tail closes on a positive path, by the polarity walk of [#effect-rows-open-at-each-use](#effect-rows-open-at-each-use). Siblings that already unify stay that type, so every program the agree rule of ts-398b14 accepts keeps its type. A case with no run-time test (a record, a function, `unit`, a one-constructor `type`) is refused with the [Distinct](#value-unions) message where the siblings meet. So `[1, "s"]` is `Array<int | string>`, and `[A { x: 1 }, B { y: 1 }]`, with `A` and `B` declared tagged types of different declarations, is `Array<A | B>`; `[{ a: 1 }, { b: 2 }]` is refused. Source cannot write a record with a `_tag` field (field names are lower-case), so a tagged value comes only from a declared constructor, an `error` or a `type` of two or more constructors.

One rule joins at every branch merge, as TypeScript does. A branch mismatch is therefore
reported at the first use of the value that refuses the union, and that diagnostic names
the branch each case came from.

**Unifying a plain type with a union.** `unify(τ, Union(ρ))`, for τ not a variable and
not a union, unifies ρ with `(label(τ): τ)`, the closed one-case row. A flexible tail in
ρ closes to the empty row; a rigid tail cannot ([#rigid-and-flexible](#rigid-and-flexible)).
So `rest : (B | ρ)` passes to `describe : B -> string` when ρ is an inference variable,
and is refused when ρ is a declared `e`.

**The row must be a set.** A value of `Union((Boom | Boom))` is a value of one case;
two occurrences of one label mean nothing for a value. So this design takes option (a)
of ts-60cfa9: E is a set, as R is, and a handler that re-raises the tag it caught adds
the label back. This rewrites [#e-scoped-labels](#e-scoped-labels) when the slice lands.

<a id="union-narrowing"></a>

### A union is taken apart by match, and only by match

**Checked and emitted** (ts-59d2df, ts-9ca281). The emitter dispatches by the test of each
case's kind (below).

A value match accepts a `Union(ρ)` scrutinee (S3). Each arm takes one case out of the
union:

- A constructor pattern takes the case of its constructor's type, a literal the case of
  its literal's type, and an array pattern the `Array` case.
- A typed pattern (P60), `n : int -> …`, takes the whole case of its type and binds the
  value at that type, as Scala's [typed pattern](https://scala-lang.org/files/archive/spec/2.13/08-pattern-matching.html#typed-patterns)
  `case n: Int` does. `_ : int` binds nothing. Its type is any case type with a run-time
  test, the same test [Distinct](#value-unions) compares, so a typed pattern can also take
  a whole ADT case: `c : Color`.

Taking a case out unifies the union's row with `(T | fresh)`, where `T` is the case's
type. Unifying the whole union with `T` would instead put `T` into a union. So a closed
row without `T` refuses the pattern, a declared tail cannot take `T`, and a tail open to
inference gains `T`, which wakes Distinct where the case arrives.

A typed pattern needs a scrutinee already known to be a union. If an unannotated
scrutinee became a union by its typed patterns, `match v { Red -> …, n : int -> … }`
would give `v` a type that depends on the order of the arms. A typed pattern's type names
no type variable: Quill has no type annotation inside a body, so no rule yet scopes a
variable written there. An `Array<b>` case is matched with array patterns instead.

There is no `typeof` expression and no flow-sensitive narrowing of a variable by an
`if`: [#narrowing](#narrowing) is about checks, and a second narrowing mechanism would be
a second channel.

Exhaustiveness runs through the existing usefulness checker
([#exhaustiveness](#exhaustiveness)). A union column splits into one case per case of ρ,
and each case states one column of the case's own type. A typed pattern covers that
column whole; a constructor, literal or array pattern stands in it and is split there by
its own type's rule, so a partial `Color` case names the missing `Blue`. A closed ρ is a
finite signature. A tail that is not closed adds one case that only a catch-all arm
covers, so a rigid tail needs `_` or a binding. A flexible tail with no unguarded
catch-all arm is closed to the empty row by the match, as OCaml infers a closed upper
bound for a match on [polymorphic variants](https://caml.inria.fr/pub/papers/garrigue-polymorphic_variants-ml98.pdf).
A missing case with no pattern of its own is named by its type: `missing _ : B`.

**Emit.** The match compiler tells the cases of a column apart wherever it opens one: the
scrutinee, a constructor field, an array element, a tuple element. Each refutable pattern
has a *kind*, the test [Distinct](#value-unions) compares: `typeof` string (a string, a
literal, or a constructor of an all-nullary type), `typeof` number, `typeof` boolean,
`Array.isArray` (an array or tuple pattern, or an `Array` typed pattern), or an object
(a tagged constructor, read by `_tag`). A column whose patterns have more than one
kind, or any typed pattern, becomes one `if` / `else if` chain in that order, the object
kind last because its test is broadest. Each branch holds the rows of its kind plus the
catch-all rows in source order, so the first matching arm wins, and the existing switch
for that kind finishes the dispatch: `switch (v) { case "Red": … }` for the string
constructors, `switch (v._tag) { … }` for the tagged ones. A typed pattern has taken its
case out by its branch, so it binds the value and tests nothing more. Catch-all rows form
the default branch (`default:` of a `_tag` switch, or the final `else`); with none, the
last kind needs no test, because the checker proved the match exhaustive. A column of one
kind and no typed pattern emits as before, so a match on a union of tagged types is the
same `_tag` switch an ADT match emits. A typed pattern names `int`, `float`, `string`,
`bool` or `Array<…>`: the test of a declared type (`c : Color`) is not in the checked
program, which the emitter refuses by name (ts-9ca281 records the wall).

Against the equivalent ADT, a union of strings and a tagged error matches 2.2 to 3.1
times faster and retains 2.0 times fewer bytes per value, and a union of `int` and
`string` matches 1.5 to 1.8 times faster and retains 6.0 times fewer, at the price of a
`score` function 22% to 53% longer in emitted source ([bench/RESULTS.md](../bench/RESULTS.md#value-union-dispatch-versus-an-equivalent-adt),
Node v24.22.1, one million values).

<a id="catch-all-binder"></a>

### The catch-all binder holds what the earlier arms left

**Built.** `regress/effect-match-catchall-*`, `regress/value-match-nested-rest-accepted` and `regress/value-match-catchall-*` hold the cases below.

**Effect match.** In `match e { A {..} -> …, rest -> … }` with `e : Effect<r, ρ, a>`, `rest` has type
`Union(ρ − {A})`, with the same tail as ρ. No tail is dropped.

- `ok(rest)`: the success type is that union; one closed case prints as the case.
- `err(rest)`: the error row is `ρ − {A}` itself, so `rest -> err(rest)` against a
  declared `(B | C)` type-checks.
- A nested `match rest { … }`: a value match on a union ([#union-narrowing](#union-narrowing)).
- `describe(rest)` with `describe : B -> string`: [#union-joins](#union-joins). With
  `e : Effect<never, (A | B | f), string>` declared, `f` is rigid in the definition and the
  call is refused; this is the program that showed the tail-dropping fix unsound.
- `rest` is a value union, so it is a union and carries [Distinct](#value-unions) on ρ − {A}. E admits a case
  with no run-time test, and two cases that share one; when ρ − {A} holds such a case,
  binding `rest` is refused, and the program must test that case before the catch-all.

The emitted binder is the caught failure value with no conversion (`const rest = $err`),
as now.

**Value match.** The rule is the same. When the scrutinee is a value union
([#value-unions](#value-unions)), a catch-all name (`rest -> …`) has the scrutinee's
union less every case an earlier arm covers whole. With one case left, `rest` has that
case's type. With none left, `rest` keeps the scrutinee's type and the arm is
unreachable (S27).

An earlier arm covers a case whole when it is unguarded and is either a typed pattern
(`x : T`) or a constructor pattern whose fields are all names or `_`. A guarded arm, and
a pattern that tests a field (`Loaded { port: 80 }`) or a literal, covers nothing, because
values of that case can still reach the catch-all. An or-pattern covers the cases its
alternatives cover.

A match over a declared ADT (`type T = A | B`) keeps `rest : T`: a constructor of a
declared type is not a type of its own. Only a value union has cases that are types.
`program/config-fallback` passes `rest` to a function that takes `(ParseError | Locked)`
after arms for `Loaded` and `Defaulted`.

<a id="rigid-and-flexible"></a>

### Declared variables are rigid inside their own definition

While the checker checks a declaration's body against its written signature, each type
and row variable the signature names, in its type or in its constraints, is a skolem: a
rigid constant that unifies only with itself and with a flexible variable made at the
same or a deeper level. Every other variable (inference, instantiation, the fresh tails
of [#effect-rows-open-at-each-use](#effect-rows-open-at-each-use)) is flexible, and plain
unification decides everything else; no variable carries a flag for where it was made.
Instantiating the generalised signature at a use replaces each skolem with a fresh
flexible variable. A flexible variable that would bind to a skolem made at a deeper level
is an escape, reported at the binding. The variables stay skolems until the body's
constraints are solved, because solving a constraint can bind a variable as surely as
the body can: `f : int -> a; f = Conv.conv` with only `Conv<int, int>` implemented is
refused. A declared type or alias parameter (`rigid/<owner>/<param>`) is a permanent
skolem of the same form.

So `f : a -> a; f = x -> 1` is refused, because the body would fix `a` to `int`, and
`h : Effect<never, (A | e), int> -> Effect<never, never, int>` with a body that handles only A
is refused, because it would bind `e` to `never`. A placeholder type of an unannotated
declaration is not written, so its variables stay flexible.

A module export names the skolems it holds, because the importing checker has its own
unifier and cannot ask the producer's. The importer keeps those names, so an imported
constructor or alias still replaces its parameters by name.

**Reason.** GHC skolemises a declared signature before checking the body (Peyton Jones,
Vytiniotis, Weirich and Shields, ["Practical type inference for arbitrary-rank
types"](https://doi.org/10.1017/S0956796806006034), JFP 2007, section 4); the
level-based escape check is Rémy's, explained by Kiselyov, ["How OCaml type checker
works"](https://okmij.org/ftp/ML/generalization.html). OCaml's own `'a` in a let
annotation is flexible, and it is a known trap; Quill takes GHC's rule.

<a id="type-parameters"></a>

### Type declarations take type parameters

`type Stack<a> = Empty | Push {...}`. Parameters are rigid in constructor field types.
Quill has both declared type parameters and inferred let-polymorphism, as Standard ML
and Haskell do. A reserved
applied type carries its declared arity to the parser.

<a id="constructor-lists-without-leading-pipe"></a>

### A constructor list may omit its first pipe

`type X = A { a: int } | B | C` declares the same constructor list as
`type X = | A { a: int } | B | C`. The first pipe is optional whether the first
constructor is fieldless or has named fields. Later constructors still need `|`
separators. Positional payloads remain unsupported. `UpperName where` and
`UpperName <` are a refined type's nominal base, not a constructor. The parser
uses one token of lookahead to identify the constructor. Empty named fields, as
in `A {}`, parse in either form.

<a id="protocols"></a>

### Protocols take higher-kinded parameters

- A protocol may have parameters that are type constructors. Kinds are inferred in the
  style of Jones 1995, "A system of constructor classes": a declared type states its
  arity, a variable applied to n arguments has n arrows, and an unconstrained kind
  defaults to Type. Row is a third kind, so a type parameter may be a row, as in
  `Fiber<e, a>`.
- A type constructor applied to fewer arguments than it takes leaves only its trailing
  parameters open, as in Haskell, so unification stays first-order. This is partial
  application at the type level only; [values are not curried](#parameter-lists).
- Coherence: one implementation for each protocol and tuple of determining type
  constructors, where the determining parameters are those no dependency assigns
  to an output. The orphan rule keeps the implementation with the protocol or a
  determining type. The prelude supplies opt-in instances for core types. [No
  implementation abstracts over a capability](#no-capability-abstraction).
- A function binding generalises with its constraints. A value binding with a
  constraint does not, as in Haskell's monomorphism restriction.
- <a id="monad-blocks"></a>`do` and semicolon blocks compose through any Monad. Effect blocks keep their
  generator lowering; generic blocks call the selected dictionary's `flatMap` and
  `of`. A block means its flatMap form, and [evaluation is strict](#strict-evaluation):
  the steps before the first bind are lets around the rest of the block, so they run
  when the block is evaluated, and a step after a bind runs inside the continuation, at
  each run. `{ let n = Ref.new(0); x <- e; ... }` makes one cell, however often the
  Effect runs. A step may rebind a name already in scope, and its value reads the
  binding it replaces. One block holds one kind: a step of another kind is refused with a message
  that names the block's first type and the step's, such as `a block cannot sequence
  Option<int> and Effect<…>`. A `do` block ends in a brace, so it is an operand of `|>`
  and of every binary operator, and takes no suffix without parentheses. The bare `fold` binding works over any Foldable, and the bare `tryFold`
  binding combines a Foldable with a Monad for effectful folds.
- A constraint compiles to a dictionary argument, an ordinary JavaScript object, unless
  the function is [specialised](#operator-protocols).

<a id="protocol-declarations"></a>

### Protocol declarations are record-shaped

- `protocol Mappable<f> { map: (a -> b, f<a>) -> f<b> }`
- `protocol Chainable<m> requires Mappable<m> { ... }`
- `implement Mappable<Array> { map = ... }`

(The core's own Functor and Monad have this shape; a program uses them and does not
declare protocols with those names.)

A protocol compiles to a dictionary, which is a record of its methods (Wadler and Blott,
"How to make ad-hoc polymorphism less ad hoc", POPL 1989), so its declaration is written
as a record type and its implementation as a record value.

An implementation method body has the same value-name scope as top-level code. The
method definitions do not bind names in that scope. A bare generic operation therefore
resolves to its top-level constrained binding and passes its dictionary, including when
the call is recursive. This follows Haskell 2010 section 4.3.2, where instance method
equations do not shadow the class method:
[Haskell 2010 Report, instance declarations](https://www.haskell.org/onlinereport/haskell2010/haskellch4.html#x10-760004.3.2).
Without a top-level binding, the bare name is unbound; the qualified protocol method
remains available.

<a id="protocol-facts"></a>**Protocol facts.** A protocol may declare a fact: a predicate
named for the protocol that each implementation defines, and that a method's
[`requires`](#preconditions) may name.

```
protocol Quotient<a> {
  fact nonzero(y: a),
  quot: (x: a, y: a) -> a requires nonzero(y)
}
implement Quotient<Rational> { fact nonzero(y) = y.num != 0, quot = (x, y) -> ... }
implement Quotient<float> { fact nonzero(y) = true, quot = (x, y) -> x / y }
```

1. A fact's parameters are typed by the protocol's parameters. Inside the protocol a
   method's `requires` names the fact bare. Everywhere else the name is qualified:
   `Quotient.nonzero(y)`. A fact is a predicate, not a value, and it is not a method.
2. A use is selected by the types of its arguments, as a call `Quotient.quot(x, y)` is.
   A written use takes any argument the predicate fragment holds
   ([refinement-decider](#refinement-decider)). An inferred use (item 5) holds a parameter,
   a literal, or a unary or binary term of those, so every inferred precondition can be
   written as a signature: `Quotient.nonzero(y)`, `Div.divisible(n, 2)`,
   `Div.divisible(n, (n + 6) % 12 + 12)`. The type of an argument binds the protocol
   parameters the fact mentions: a parameter has its declared type, and a term has the type
   the checker gives it. The checker types a signature's precondition once, when it reads
   the signature, with each parameter bound to its declared type, and records each fact
   use's argument types on the use. So `shifted : (n: int) -> int requires Div.divisible(n,
   n + 6)` selects the int implementation at every call, whether the caller is checked
   before or after the signature, and `Check.ok(n > 0)` selects the implementation for
   `bool`. A type that holds a type variable is not recorded, so a term of a generic type
   binds nothing: the use stays opaque and unprovable unless a constraint in scope
   selects. A constraint of that protocol in the
   signature supplies the parameters no argument binds. Two constraints that both match
   are an error that names both, unless an argument is a term with no recorded type: then the use stays opaque
   and no error is raised. A constraint that does not match is not a candidate.
3. Every implementation defines every fact of its protocol, written `fact name(params) =
   predicate`. The body is a pure predicate over its parameters, as a
   [module fact with a body](#module-facts-two-kinds) is. A missing body is an error that
   names the fact and the implementation, as is an unknown fact or a second body. A body
   that expands to itself, through other facts or predicate aliases, is an error.
4. Where the checker selects the implementation (a call of `Quotient.quot` at a known
   type, an operator use, a call of a constrained function at a known type), the demand
   expands to that implementation's body and the [decider](#refinement-decider) proves it.
   A fact defined as `true` makes no demand.
5. In generic code the implementation is not known, so the fact is opaque: it is known
   only from the function's own `requires`. A binding with a signature never gains a
   precondition it did not write: a wrapper that calls `quot` writes
   `requires Quotient.nonzero(y)`, and a caller of the wrapper at `Rational` meets
   `y.num != 0`. A function binding with no signature generalises its constraints
   ([protocols](#protocols)), and a fact belongs to its constraint, so a demand of its body
   that is open only because it names a fact of a constraint being generalised moves into
   the binding's inferred precondition, conjoined, over the binding's parameters.
   `half = n -> n / 2` is generic over `Div` and requires `Div.divisible(n, 2)`; at int `half(7)`
   demands `2 != 0` and `f = (a, b) -> a / b` rejects `f(1, 0)` with `f requires 0 != 0`.
   Every other demand is checked in the body. A demand that names something other than the
   binding's parameters (a local `let`, a lambda's own parameter, a pattern variable) cannot
   move into the type and is reported, with the name. A value binding is not generalised
   ([bare-method-binding](#bare-method-binding)), so nothing moves. In a recursive binding
   the inferred precondition is a known fact in the body, as a written `requires` is, and a
   recursive call demands it like any call. The precondition is part of the type: a `pub`
   binding exports it, hover and diagnostics show it, and
   [unification compares it after expansion](#preconditions). A user can write it back
   in a signature, because a written use takes the argument forms of item 2.
6. A fact is erased in emitted code. Dictionaries and
   [specialisation](#operator-protocols) do not change, and a fact adds no dictionary
   parameter. A [checked build](#checked-run) is the one exception: it adds each fact an
   implementation defines to that implementation's dictionary, as a predicate function
   (`$fact_nonzero`), and a function that requires an opaque fact calls it through the
   dictionary the function already receives (`dict.$fact_nonzero(y)`). A checked build
   keeps [specialisation](#operator-protocols): in a specialised copy the implementation is
   known, and the same call names the constant dictionary the copy's operators come from.

The design is that of an associated member of a class that each instance defines and a use
resolves by the instance: Chakravarty, Keller, Peyton Jones and Marlow, ["Associated Types
with Class" (POPL 2005)](https://doi.org/10.1145/1040305.1040306). Here the member is a
predicate, and the decider, not type unification, uses it.

The inference of item 5 has two sources. Haskell infers the class constraints of an
unannotated binding and generalises them ([Haskell 2010 Report, section
4.5.2](https://www.haskell.org/onlinereport/haskell2010/haskellch4.html#x10-910004.5.2)),
and a fact belongs to its constraint here. Liquid Haskell infers the refinement of an
unannotated binding from its body (Rondon, Kawaguchi and Jhala, ["Liquid Types" (PLDI
2008)](https://doi.org/10.1145/1375581.1375602)); what is inferred here is narrower, the open
fact demands of the body and no other predicate.

<a id="constraints-before-arrow"></a>Constraints come before `=>`, in signatures and in
implementations: `sum : Foldable<f> => f<int> -> int`, `implement Eq<a> =>
Eq<Option<a>>`. Generic operations are called bare, with their data argument
[first](#data-first): `map(xs, f)`.

<a id="bare-method-binding"></a>There is no form that imports a method. Declare a
generic operation as a top-level binding with a constrained signature, for example
`map : (Functor<f>) => (f<a>, a -> b) -> f<b> = Functor.map`. Without a signature,
`map = Functor.map` is a value binding, which is not generalised, and the diagnostic says
"add a signature or a parameter".

<a id="braces-are-records"></a>

### Braces in a type always mean a record type

In a type position, `{ x: int | r }` is a record type of value kind: the record
constructor applied to a row, as PureScript's `Record :: Row Type -> Type` is. Only the
tail after `|` is a bare row variable.

<a id="r-is-a-record"></a>Effect's R argument is a record type in the checker. The
capabilities an effect needs are exactly the type of the record that
[`provide`](#provide-over-records) supplies, so capability rows and record values are
one concept. Source: Tang and Lindley, "Rows and Capabilities as Modal Effects" (POPL
2026).

<a id="r-is-written-as-a-union"></a>Source writes R as a union, the same shape as E:
`Effect<Clock | Console | r, e, a>`. A capital name in R is a module, written by the
namespace name the file imports it under ([module label](#module-label)). A lower-case
name in R is a row variable. `never` is the empty R: `Effect<never, e, a>`, as `never`
is the empty E. Each part of the union adds its entries to one record, so to the
checker `Clock | r` is `{ Clock: <surface of the module> | r }`. Effect's constructor
marks R as a record slot, and the parser uses that mark to choose the reading, as it
uses the row mark for a bare tag in E ([singleton error
rows](#singleton-error-row-syntax)). The kind of R stays `*`. Every inferred R is a
record, so a declared R must be one too: a [rigid](#rigid-and-flexible) plain variable
could never equal `{ | r13 }`, and `measure : … -> Effect<r, never, int>; measure = … ->
ok(0)` would be refused. The printer writes an inferred R in the union form, each module
under the namespace name of the printing file, so a printed type reads as the author
wrote it. A module that the printing file does not import under a namespace prints as
the PascalCase of the base name of its file: `Effect<Clock | Console, never, int>`, and
`resource-module-tally.quill` prints as `ResourceModuleTally`. No type
names a module by its path, and Quill has no inline import form for a type, such as
TypeScript's `import(p).T`. When two modules in one diagnostic print under one name, as
two unimported modules with one base name do, the diagnostic says so, names both paths
as the file would import them, and tells the reader to import one of them `as Ns`.

**Limit until `service` is deleted.** The label of a `service` declaration is lower case,
so the union form cannot write it. A requirement row that holds only services is written
in the brace form, as the whole R: `Effect<{ io: Io | r }, e, a>`, `{ policy: … }`. R has
no form that holds a service and a module together, so a signature that needs both
cannot be written until ts-2b53dd deletes `service`, and the brace form of R with it.

A capital key alone in the brace form of R is the module's label, `Effect<{ PostStore },
e, a>`. Record fields are always lower case, so a capital key can only mean a module, and
the checker keys it by the module's identity. A lower-case label alone in a record type
is a service label with its surface, `{ sql }`, under the same limit. A namespace name
alone as a type outside R, as a type argument or a whole type, stands for the module's
members:
`Layer<Sql, never, PostStore>` is a layer that needs `Sql` and gives the members of
PostStore ([layer type](#layer-type)). A capital key in a record type outside R still
expands to the module's surface, and no program writes it since a layer has its own type;
it goes with the brace form of R.

<a id="tuples"></a>

### Tuples hold two or three values by position

`(a, b)` and `(a, b, c)` are values, `(int, string)` is their type, and `(p, q)` is a
`match` pattern. A tuple is a built-in type constructor of fixed arity (`Tuple2`,
`Tuple3`, declared by the compiler as `Array` is), so unification, generics and `==`
work as for any other constructor. A tuple is emitted as a JavaScript array, and a
pattern reads `value[0]`, `value[1]`. A tuple of four or more is refused with a message
that says to use a record, as Elm 0.19 does
([upgrade notes](https://github.com/elm/compiler/blob/master/docs/upgrade-instructions/0.19.0.md));
Gleam keeps tuples beside records ([tour](https://tour.gleam.run/data-types/tuples/)).
Constructor fields stay named. A tuple has
no field access: a name for a part comes from a pattern, so a part that needs a name in
more than one place is a record.

Cost: `(x, y) -> e` is a lambda and `(x, y)` a tuple, so the parser reads past the
closing parenthesis for `->`. The lookahead is bounded. The same holds in a type, where
`(int, string) -> T` is a function type and `(int, string)` a tuple type.

<a id="record-types"></a>

### Record types are either distinct or aliases

<a id="keyword-field-labels"></a>Field labels accept lower-case reserved words,
so a JSON property such as `type` can keep its name in a Quill record. Labels
are not bindings. A keyword label takes an explicit value or pattern after `:`;
only a LowerName can be a pun. This applies to record types, values, updates,
constructor payloads, patterns and dot access. Source: ECMAScript's
[IdentifierName property names](https://tc39.es/ecma262/#prod-PropertyName).
The catalog uses this rule for its image `type` field without a conversion.

- <a id="distinct-record-types"></a>**Distinct.** `type V4 = { x: float, y: float, z:
  float, w: float }` declares a new type. `V4 { x: ..., ... }` builds a value, and a dot
  reads a field. The declaration is a union with one constructor that takes the type's
  name. Protocols attach to it: `implement Add<V4, V4, V4>` gives `v + w`. A record with the
  same fields is not a V4.
- <a id="field-access"></a>**Field access on an inferred parameter.** A dot on a value
  whose type the checker does not yet know gives the value the constraint "has field x
  of type t" ([below](#deferred-field-constraint)). A record value meets it
  by unification. A single-constructor ADT meets it through its one constructor's
  fields, because its values are the untagged object those fields make: the emitter
  writes no tag for one constructor, so `.x` reads the same property. An annotated
  parameter of an open record type takes such a value too. A multi-constructor type
  has a tag and no record view, so the access is rejected with S8, which says to
  annotate the parameter with its type. The view applies only where the constraint is
  expected, and only one way: an expected record accepts a single-constructor ADT, and
  an expected ADT never accepts a record value, so a record with V4's fields is still
  not a V4. Prior art: GHC's `HasField "x" r a` constraint
  ([OverloadedRecordDot](https://ghc.gitlab.haskell.org/ghc/doc/users_guide/exts/overloaded_record_dot.html)),
  which GHC solves for every record type with field x. This language keeps S8 for
  multi-constructor types, which GHC accepts when the field is in every constructor.
- <a id="deferred-field-constraint"></a>**A field read on an unknown type waits for the
  type.** A dot on a value whose type is still an unsolved variable records the
  constraint "t has field x of type a" and gives the read a fresh type `a`. The checker
  solves the constraint as soon as `t` is known, by the shape `t` has: a named record or
  a single-constructor ADT gives the field's declared type, a structural record gives the
  row's field, any other type is the refusal "field access requires a record or
  single-constructor ADT", and a field the record lacks is the refusal "no such field".
  A named record stays nominal: it is never widened to a structural row to meet the
  constraint, so `column("id", p -> p.id)` checks against `Column<Post, int>` because
  `p` becomes `Post` before the read is solved, and a field `Post` lacks is refused at
  the read. The default: a constraint still unsolved when the enclosing declaration's
  inference ends becomes the open record `{ x: a | r }`, the row the read built before
  the constraint existed, so `getId = p -> p.id` keeps its type `{ id: t | r } -> t`
  and takes any two structural records with an `id`. A local `let` does not generalize,
  so a let-bound lambda's constraint waits for the use that fixes its parameter. A
  constraint solved late unifies the field's type with the type the read was already
  used at, so a read used at a base type before its record is known does not widen a
  refined field to that base; the declared type of the field must match. Prior art:
  GHC's `HasField` solves `HasField "x" r a` once `r` is a concrete datatype with field
  x in scope, and keeps the constraint in the function's type until then
  ([HasField](https://ghc.gitlab.haskell.org/ghc/doc/users_guide/exts/hasfield.html)).
  This language defaults an unsolved read to an open record where GHC keeps the
  constraint, because a Quill function type carries rows and no field constraints.
  OCaml ties each field label to the record type that declares it, and "if the type of
  the record or variant is known, OCaml can pick unambiguously the corresponding field"
  ([record and variant disambiguation](https://ocaml.org/manual/5.2/coreexamples.html#ss:record-and-variant-disambiguation)).
- <a id="type-and-constructor-share-a-name"></a>**Namespace.** The type and its
  constructor share the name, and `import { V4 }` brings both. The grammar's rule
  against duplicate declarations allows that pair and no other.
- <a id="type-aliases"></a>**Alias.** `alias Name<params> = Type` expands away in the
  checker. An alias cannot be recursive or be the target of an implementation. Error
  messages keep the alias name where the program wrote it. A lowercase
  `alias name(params) = predicate` names a [predicate](#predicate-aliases).
- <a id="value-parameters"></a>**Value parameters.** An alias parameter written with a
  type, `alias Located<tree: Array<Entry>> = { at: Path where p -> within(tree, p), entry: Entry }`,
  is a value, not a type. A use writes a value in scope there, `Located<tree>` in the
  signature `(tree: Array<Entry>, ...) -> Located<tree>`, and expansion writes that name
  in place of the parameter in every predicate of the target. That is the refinement a
  signature written inline has, so the dependent application rule does the rest: a call
  replaces `tree` by its own argument ([result facts](#result-facts)), and a forwarded
  parameter (`alias Day<u: Array<Entry>> = { due: Array<Located<u>> }`) is a name like
  any other. The checker reads the slot's kind from the alias declaration, local or
  imported, as it reads a row slot. A slot checks that its argument is a bare name, that
  the name is a parameter of the signature the use is written in (or a value parameter
  of the alias, in an alias target), and that its type is the declared one; a use
  anywhere else, such as a record field of a `type`, is an error naming the slot. Two
  expansions are one type when they name one binding: `Located<tree>` and
  `Located<other>` differ, as two Scala path-dependent types of different paths differ,
  and the decider never proves two values equal for a type. Nothing is emitted: an alias
  and an inline refinement erase ([types erase](#types-erase)). The value
  `assume(v, P)` carries `P` with `v` as its binder, so a record field or an array
  element built from it meets `Located<tree>` through a callback's type variable
  ([assume](#assume)). *Limits.* Only a bare name fills a slot (`Located<l.tree>` is not
  written); two names are two types even when equal (`let t2 = tree`); there is no
  nominal form, `type Located<tree: ...>`, which would need a term variable in the
  unifier and in constructor instantiation, and waits for a program that needs a protocol
  on the type or a same-shaped record kept apart (proposal in the ts-423704 log).
  *Prior art.* An index that is a value, pure and erased: Dependent ML
  ([Xi and Pfenning, POPL 1999](https://doi.org/10.1145/292540.292560)), which decides
  index equality by a constraint solver where this decides it by identity, as Scala
  decides a [path-dependent type](https://scala-lang.org/files/archive/spec/2.13/03-types.html).
- <a id="field-defaults"></a>**Field defaults.** A field of a record type may have a
  default value, which a construction may omit. Options bags and the [concurrency
  argument](#concurrency-argument) use it, so there is no separate kind of optional
  parameter. Source: Roc's default record fields, Elm's update of a defaults record,
  and OCaml's optional arguments.

Aliases only would allow no protocols on records and no protection between types of
the same shape. Distinct types only would leave long row types long. Source: Haskell
`data` and `type`, Rust `struct` and `type`, Elm, Gleam and OCaml.

<a id="no-capability-abstraction"></a>

### A capability cannot be abstracted over

A capability record holds functions that perform, and the world has one of each. A
capability is known by its label in R, not by its type, and [R holds each label
once](#r-lacks-set). An implementation generic over the shape of a capability and
instantiated twice would give one label two handles, which no row can hold.
[Coherence](#protocols) allows one implementation for each protocol and determining
type-constructor tuple, and it cannot pick between two handles that share a label. So higher-kinded abstraction
over protocols is over data types only. Code that is generic over the surface of a
capability at one instantiation is ordinary parametricity, and it is allowed.

<a id="type-level-interpreter"></a>

### The type level is quoted data, interpreted at check time

Types are data that the compiler stores. Compile-time evaluation is a function in the
host language that interprets that data, not a second type language. So the type level
cannot diverge, its errors are ordinary errors, and there is no second soundness
argument. A spike (`spike/typelevel`) showed that such an interpreter can compute,
decide a proposition and stop on false. Its first consumer is the [refinement
decider](#refinement-decider). [Derived decoders](#derived-decoders) do not need it.

<a id="refinement-types"></a>

### Refinement types and checked facts

An example: `type Port = int where p -> p >= 0 and p < 65536`. A _fact_ is a predicate
that the checker knows to hold at a point in the program.

1. <a id="no-silent-casts"></a>**A value that is not proven is an error.** The escape
   is a typed check: `Port.check(n) : Option<Port>`. There are no silent casts and no
   casts that throw (Flanagan, POPL 2006).
2. <a id="refinement-decider"></a>**The decider is our own.** It decides intervals plus
   difference bounds (`i - length(xs) < 0`) in polynomial time with no solver, inside
   the browser compiler. Every int sum, difference, negation and product with a closed
   factor reduces to one linear form: a constant plus an integer coefficient per atom
   (`internal/decider/linear.go`). An atom is a name, a call, a selection or a product
   of two non-constant terms. The closure holds the form as the term, so
   `a + (a + 5)` and `(a + 5) + a` are one term `2 * a + 5`, and `4 * a` is
   `a + a + a + a`. A coefficient, product or constant outside ±(2^53 - 1) keeps the
   expression whole. The difference graph reads the same form and nothing else. A
   comparison whose two sides differ by one atom, or by two atoms of coefficients +1
   and -1, and a constant is a difference constraint: `a - b <= k` is the edge
   `a <= b + k`, a bound on one atom is an edge to the constant zero, and a class that
   holds an int literal supplies that constant. Any other comparison gives each side
   an edge endpoint, the term of its non-constant part at the offset of its constant,
   so `2 * a + 5 <= b` is the edge `2 * a <= b - 5`. The decider solves the set by
   [Bellman-Ford](https://doi.org/10.1090/qam/102435) and
   tightens a strict int bound by one. `a <= b` with
   `b <= a` proves `a == b`. A class that holds a closed int also bounds each int name
   in it to that value for the interval fold, because `a == -5` merges `a` with `-5`
   and adds no comparison; so `-a == 5` follows. A bool equals `true` exactly when it
   holds and `false` exactly when its negation does, and the literal `true` is a demand
   every set of facts meets. Difference-graph bounds, offsets and distances are exact
   integers; an offset is an int within ±(2^53 - 1). Reassociating a sum is sound under
   the int contract below, which holds every int-typed term exact, and a proved int
   identity holds in a default build only while the program's ints stay in range
   ([numbers](#numbers-and-conditions) says what each build tests). Distances use
   [math/big](https://pkg.go.dev/math/big), not int64, because Bellman-Ford runs to its
   round limit when a negative cycle exists, and one walk can then sum more edges than
   there are vertices, each near 2^54, so no int64 bound holds. The decider assumes the [int contract](#numbers-and-conditions): an int-typed term
   is exact and never NaN, whatever its form (name, literal, arithmetic or call result).
   The checker's types decide whether a term is an int, never the shape of a literal:
   `x < 1` makes x no int. A field selection of an immutable value, `n.acc` or `n.a.b`,
   is a term of its field's type and the decider treats it as it treats a name of that
   type: it takes part in branch facts (the negated branch of an `if` included), in
   linear arithmetic (`-n.acc`, `0 - n.acc`) and in the strict-bound step. Two
   selections are one term when their base bindings and field paths are equal
   (`decider.Key`), so `n.a.b` and `n.b` are two terms and a fact about `n.acc` says
   nothing of `n.other`. A refined field holds its refinement in every selection of it,
   whatever binds the base (a parameter, a `let`, a match arm, a `do` step, a lambda
   parameter): when a demand is discharged, the checker reads the type of each selection's
   base then, so a base whose type is solved late has it too
   (`selectionTermFacts`). The checker's branch narrowing
   (`narrowBranch`) takes the same key and the same int test, so a refined int name
   is bounded by a branch condition as an `int` name is, and a selection feeds the
   interval bounds a range fold reads. A precondition inferred for an unannotated
   function lifts a selection of a parameter as it lifts the parameter
   (`liftArgument`): the divisor `n.a - n.b` gives `f` the precondition
   `n.a - n.b != 0` over its caller's argument. Four rules need an int and stay off for a float or a term of
   unknown type: the strict-bound step, the reading of `not (a <= b)` as `b < a`, the
   proof of `a <= b` from a refuted `b < a` or from `a` and `b` being one term (a NaN
   fails each), and the folding of `(t + 1) - 1` to `t`. A difference edge that carries
   an offset also needs an int base. Facts such as `n + 1 <= n` are contradictory for an int
   and prove any goal. An equality `a == a` fails for a float scalar, because the emitted `===` is false for
   NaN. It holds for a record, a union value or an array, whatever its contents, because
   the emitted `==` on those is `DataEqual`, which holds a NaN equal to itself and tells `-0.0` from `0.0` ([identity rule](#equality-and-identity)); so
   `lookup(t, q) == lookup(t, q)` over `Res<v>` is provable. It does not hold for a bare
   type variable: a fact over `x: a` is read at every instantiation, and `a` may be a
   float scalar. The `let` rule below uses this same test. The closure also knows
   [constructor equality](#lemmas) (item 4): two constructors never give equal values, and
   two values of one constructor, or two plain records, have equal fields. The field rule
   (`injectConstructs`) asks `Typing.NoFloat` of both field values. An entailed strict order, `a < b` or `a > b`,
   proves `a != b` for floats as well as ints: a true order has two non-NaN operands that
   differ. A weak order does not, since `a <= b` allows `a == b`.
   A weak order with a stated disequality gives the strict order: `a <= b` and `a != b`
   entail `a < b`, and `a >= b` and `a != b` entail `a > b`. This is a tightening rule,
   not a case split (the idea is the disequality handling of difference-logic solvers,
   Barrett, Sebastiani, Seshia and Tinelli, ["Satisfiability Modulo Theories", Handbook
   of Satisfiability, ch. 26](https://doi.org/10.3233/978-1-58603-929-5-825)). It holds for
   floats too, because an entailed weak order is true in emitted code only when neither
   operand is NaN. The weak order must be entailed and the disequality stated: a
   disequality derived from an order would make the two rules call each other. A refuted
   `not (a < b)` gives `b <= a` for ints only, since a NaN float makes both false.
   A stated int disequality is a linear fact. It is read through the same normalisation
   as the difference bounds: each side is a closure class plus a closed offset, so
   `x != y` is `x - y != c`. `n != 1` entails `n - 1 != 0` and `n + 2 != 3`, and
   `x != y` entails `y != x` and `x - y != 0` (`linearDisequality`). A disequality gives no
   bound, so it never becomes a difference edge. Floats are left out: a float step rounds,
   so a shifted disequality is not a fact about the same values.
   Every `Array.length(x)` term in a demand or a fact gets the fact `0 <= Array.length(x)`:
   one rule, because an array's length is non-negative for every value.
   It covers literals, ranges and array indexes, as the Checker
   Framework's Index Checker does. It lives with the [type-level
   interpreter](#type-level-interpreter). Source: Aebi and Furia, "Practical Range
   Refinement Types with Inference" (arXiv 2607.00824). It also decides equality with
   congruence: from `a == b` it knows `f(a) == f(b)`, by congruence closure ([Nelson and
   Oppen, JACM 1980](https://doi.org/10.1145/322186.322198)). It passes each equality it
   derives between the closure and the difference bounds. That join is sound and
   incomplete. The benchmark runs did not resolve any added cost: the [decider
   benchmark](bench/cmd/decider/main.go) checks the 223-file regress corpus in a median of
   ~0.14 s per full check, and the before and after medians overlap (see
   [bench/RESULTS.md](bench/RESULTS.md)). The corpus rarely uses equality, so this
   is not a measurement of equality-heavy programs.

   <a id="predicate-demands"></a>A call in a predicate meets its own `requires`. A `requires`
   clause and a `Proof<P>` goal are checked as a bool expression over the function's
   parameters, by the same code that checks a refined type's predicate or any other
   expression, so every call inside meets its demand there: `Array.at(xs, i)` needs
   `0 <= i and i < Array.length(xs)`, and a user function needs its own `requires`. The
   facts known at a call are the ones to its left: `and` and `or` short-circuit, so the
   right operand is checked under the left being true (`and`) or false (`or`), as an
   `if` branch is, in a predicate and in ordinary code alike. A `Proof` goal is checked
   with its `requires` clause known. Predicate aliases expand first, so an alias is checked
   at each use. The checker takes the expression from the `PredicateExpr` the parser keeps,
   and each predicate node keeps the source range it was read from (`types.Span`, the
   mirror of the syntax span, since `types` cannot import `syntax`). A range names its
   file (`Pos.File`, the name the parser was given), because an imported signature keeps
   the offsets of its own module. The checker quotes a range's text only from its own
   file, so no range from another module is read against this module's source. A demand
   that fails inside a predicate of this module points at the failing call and its text.
   A demand that fails at a call to an imported function reports at the call, in the
   caller's file, and names the file, line and column where the `requires` is declared,
   because the caller is the one place it can be fixed and the declaration is where the
   fix is written. Positions live in the predicate nodes rather than beside the `Func`,
   because a function type is copied, substituted and compared as a value, and the
   positions travel with those copies without a second channel. A node the checker builds
   has no range, and points at the signature as before. A fact atom, an Effect-valued check call such as
   `mayRead(user, path)` or a service method, reads as the bool it reports: a call whose
   result is `Effect<R, E, bool>` has type `bool` while a predicate is checked, because a
   predicate states what a successful check established, and the atom's own demand is
   checked like any call's (the same reading as the latent propositions of Typed Racket,
   Tobin-Hochstadt and Felleisen, [ICFP 2010](https://doi.org/10.1145/1863543.1863561),
   where a test's result is a proposition about its argument). A refined type's
   own predicate takes the same path already. The rule is Dafny's well-formedness of
   `requires`, which checks each clause under the clauses before it
   ([DafnyRef, requires clause](https://dafny.org/latest/DafnyRef/DafnyRef#sec-requires-clause)),
   and Liquid Haskell's well-formedness of refinements
   ([Vazou et al., ICFP 2014](https://doi.org/10.1145/2628136.2628161)).
3. <a id="refined-types-are-nominal"></a>**A refined type is nominal.**
   During inference, `Port` is its own type, identified by its declaring module and its
   name. Unifying `Port` with `int` fails, and a refinement inside a type argument follows
   the argument's declared variance: `Array<Port>` is an `Array<int>`, and `Ref<Port>` is
   not a `Ref<int>`. This nominality belongs to named refinements. The base may be a primitive or a
   record: `type Range = { start: int, end: int } where r -> r.start < r.end` is nominal
   like `Port`, with `Range.check` over the base record, field reads through a `Range`
   value reaching the base fields, and widening to the base record where a record is
   expected. An inline refinement — a [result fact](#result-facts) `bool where b -> b => P`,
   or a [proof](#proof-values) `Proof<P>` — is structural: its identity is its predicate,
   and it is checked by implication, never unified. A value meets one when its predicate,
   read with the value as the binder, follows from the facts known at that point: for
   `bool where b -> b => P` the value `v` meets it where `v => P` holds, so `x > 0`
   meets `b => x > 0`, `false` meets any `b => P`, and `true` meets it only where P is
   known. A literal's part is checked the same way (`{ b: x > 0 }`, `(x > 0, 1)`,
   `[x > 0, false]`), and a part that does not imply the predicate is refused.
   The subtype rule lives in one place, _flow_. Every point where a value meets an
   expected type goes through it: an argument, a declared binding type, a branch, a
   field, an element and a result. Flow lets a refined value widen to its base. Any
   other value enters a refined type only through `R.check`, through a derived Decode
   (which runs the same predicate `R.check` runs), or where the decider proves the predicate
   at that point. The proof alone decides, whatever the value's own type is: a plain
   `int`, another refined type, or an inline refinement enters `R` when `R`'s condition is
   proved from the facts in hand, and its type then only has to share `R`'s base. At run
   time, a refined value is its base value.
   A record, tuple or array literal met by an expected type flows each of its parts
   against the expected part, so `f = p -> { a: p }` with `p : Port` meets the result
   `{ a: int }`. An `if` or `match` branch and a call argument carry the expected type
   into a literal the same way. A part that is refused is named where it sits: the
   diagnostic points at the part and says `x expects int, but "y" has type string`,
   and a call adds which parameter the literal was destined for. A constructor field's type
   is the expected type of the literal given for it, as a parameter type is for a call
   argument. <a id="expected-type-flow"></a>The last expression of a block, `{ let x = e; last }` or `do { ...; last }`, carries the block's expected type the same way, so a member lambda in `ok({ store: { ... } })` at the end of a block takes its parameter types from the declared service surface, as it does in a plain `ok({ ... })`. Siblings with no expected type join under the same relation
   ([#union-joins](#union-joins)): `{ a: R1 }` and `{ a: int }` join to `{ a: int }`.
   **One subtype relation.** A refined type, nominal or inline, is below its base. The
   relation lifts through the fields of a closed record, the elements of a tuple, a
   function type, and an argument of a type constructor declared covariant: `Array<R1>`
   is an `Array<int>`, and `Array<R1 -> int>` is not an `Array<int -> int>`, since its
   element is a function whose parameter is contravariant. Only `Array`'s element, the
   elements of a tuple and an Effect's error and success types are declared covariant.
   Every other argument, of `Option`, `Ref`, `Map` and every data type a program declares,
   is invariant: `Option<R1>` is not `Option<int>` (subtype inference decision 9,
   [research/subtype-inference.md](research/subtype-inference.md)).
   In a function type the result is covariant and each parameter contravariant, and the
   direction flips again inside a parameter. So `int -> R1` is below `int -> int`,
   `int -> int` is below `R1 -> int`, and `{ a: int } -> int` is below `{ a: R1 } -> int`,
   while `R1 -> int` is not below `int -> int`. A function's `requires` precondition is
   part of its shape: two function types unify their preconditions, and relate their
   parts by the relation. Flow checks that a value's type
   is below the expected type, so a name `r : { a: Port }` meets `{ a: int }`; a join
   takes the least type both siblings are below, before any union is formed, and where
   a parameter flips the direction it takes the greatest type below both, which exists
   for a refined type and its base and not for two different refined types. This is
   sound because records and tuples are immutable, a function value cannot change, and
   a refinement is erased at run time: a function that accepts every `int` serves any
   caller that holds an `R1`, and a result that is an `R1` is an `int`. Narrowing is
   never implicit: a name `{ a: int }` does not meet `{ a: Port }`, because only a
   literal's part is an expression that can prove the predicate. An entry of an open
   record row is invariant: its tail is a variable the unifier solves, and a value written
   through it must keep its refinements.
   An unknown that meets a refined type takes the edges of that flow and no refinement of
   its own; the solver gives it the refinements every use agrees on at the end of the
   declaration ([subtype inference](research/subtype-inference.md), sections 3.2 and 9).
   So a `Ref.new(v)` with `v` refined, passed where a `Ref<bool>` is expected, is a
   `Ref<bool>`, and a cell read as `R0` after a plain value is written into it is refused,
   with the path from the written value to the read.
   Erasing refinements for inference and checking them in a later pass, as Liquid Types
   does, needs a rule for every expression form, and a missing rule is a hole.
   **Unsourced.** The cost of nominal refinements is the conversions a program writes.
   Measured 2026-10-10 and not settled. `program/geometry/*.quill`,
   `program/compiler/types/**/*.quill` and `examples/services/main.quill` declare no
   nominal refined type, so they hold zero `R.check` calls, zero widening sites and zero
   base-into-refined sites. `program/facts/services.quill` does not exist. The programs
   that declare one, `program/showcase/shipper.quill` and `program/showcase/types.quill`,
   hold three `R.check` calls and one widening (`types.quill:22`). A sample that small
   cannot price the cost, so the marker stays. Command: `quill check` cannot count these
   sites, so the count came from a checked-tree probe kept outside the repository.
4. <a id="fact-atoms"></a>**Atoms.** A predicate is `and`, `or` and `not` over atoms. An
   atom is an expression of type `bool`, or of type `Effect<r, e, bool>`. An atom of the
   second kind, a _check_, holds when that effect ran and returned true:
   `policy.isPublic(path)`. The decider decides a pure atom inside its fragment
   statically. Every other atom is known only where a check of it ran. The checker
   never inserts a check.
5. <a id="predicate-aliases"></a>**Predicate aliases.** `alias mayRead(user, path) =
   policy.isPublic(path) or policy.owns(user, path)` names a predicate. The checker
   expands it, and diagnostics keep its name. An alias of no parameters, `alias go() = …`,
   is called as `go()`, which passes the one unit argument. Where an alias body is a
   conjunction, a demand that names the alias is proved part by part, and a refusal names
   the parts that are not known: `requires goForLaunch(pad), of which weather.calm(pad) is
   not known here`. An alias declaration emits nothing. A call of a predicate that has a
   body, used as a value, is that body with the arguments substituted, so `if big(n)`
   narrows as `if n > 10` does and `Array.map(xs, x -> big(x))` is a bool per element. The
   checker makes the expansion once, for demands and for values; emit writes the checked
   body. The arguments must be pure, and an argument the body reads twice is bound once
   with a `let` unless it is a name, a literal or a field path. A predicate that names
   itself has no value to read.
6. <a id="narrowing"></a>**Narrowing.** Running a check, `ok <- c`, gives
   `ok : bool where b -> b => c`, joined with any result fact that the type of c
   declares. `if ok` makes the implied facts known in the then-branch. A false result
   proves nothing. `if e` on a pure predicate makes e known in the then-branch and
   `not e` known in the else-branch; a false `a or b` gives `not a` and `not b`, and a
   true `a and b` gives `a` and `b`, each as a fact of its own. The right operand of
   `and` is checked with the left
   known, and the right operand of `or` with the left refuted, because both skip it
   otherwise. A `match` arm knows its pattern's fact and its guard. A literal arm
   (an int, string or float literal, `true`, `false`, or an or-pattern of those) knows
   `scrutinee == literal`. A wildcard or variable arm knows `scrutinee != literal` for
   every literal arm above it that has no guard; a guarded arm can fall through, so it
   adds nothing for the arms below. The scrutinee must be a term the decider can key (a
   name, a selection, or a pure call); otherwise no arm learns anything, except that
   a bool scrutinee of any form narrows as an `if` on it: `true` knows the scrutinee,
   `false` its negation, and a wildcard or variable arm the opposite of the one value
   above it. That goes through the same call as an `if` branch, so a bound such as
   `c >= 0` also reaches a range fold in the arm. In the arm `Cons(h, t)` of `match xs`, the fact
   `xs == Cons(h, t)` is known; the tag fact is the constructor pattern's fact, and a
   constructor arm adds no negation to the arms below it. A lambda body knows the facts of
   the scope it is written in, because facts are about immutable values and the lambda
   captures those values: a fact that held where the lambda was made holds whenever it
   runs, even after it escapes. The other sources of a fact are in
   [item 11](#no-forged-facts).
7. <a id="result-facts"></a>**Result facts.** A checked pure function may return an
   inline refinement that states a predicate about its value: `(n: int) -> int where
   result -> result >= 0`. The checker checks every successful return path against
   that predicate.
   A trusted pure call makes the substituted predicate known while
   the enclosing expression is checked. A caller that binds the returned value keeps
   the predicate for that binding, and the local value uses the base type for ordinary
   operations. Operator typing reads an inline result through its base type while
   keeping the expression's checked type; that widening step adds no fact. Foreign
   calls and function parameters do not establish result facts. A call of a service
   member, `store.make(me)`, is trusted: every Quill layer that provides the service is
   checked to produce the facts its surface states
   ([#any-implementation-valid](#any-implementation-valid)). A service the host
   contract supplies is not checked at that boundary yet, which is a stated limit. On an Effect, the
   refinement is written on the success payload: `Effect<r, e, int where result ->
   result >= 0>`. The checker validates general integer
   payloads on each successful return path, then adds the fact after a checked Effect
   call is bound with `<-`. A deferred Effect created by a checked direct call keeps
   its result provenance through `let` aliases; the fact appears only when the alias
   is bound with `<-`. Effect values passed through parameters or stored in records
   still need provenance rules. Boolean implications remain conditional.
   A record-valued function can state a whole-record fact such as
   `{ value: int } where result -> result.value >= 0`. When the body returns a record literal, the
   checker reduces that field read to the literal field value for the return check.
   A checked call transfers the fact to a bound record, where a later field read can
   meet a `requires` clause. This does not refine record field types in storage.
   A boolean implication remains conditional: `(user: string, path: string) ->
   Effect<{ policy: { isPublic: (path: string) -> bool, owns: (user: string, path:
   string) -> bool } | r }, never, bool where b -> b => mayRead(user, path)>` states the
   right side only when the value is true, so each returned value owes the right side
   where it is true: a branch that returns `false`, or `x > 0` for `b => x > 0`, owes
   nothing more. Its R names the `policy` service, because
   the body that checks the rule calls it. Source: the latent propositions of Typed
   Racket (Tobin-Hochstadt and Felleisen, ICFP 2010), and TypeScript's `x is T`, which
   TypeScript trusts where Quill checks.
8. <a id="proof-values"></a>**Proof values.** `Proof<P>` is `unit where _ -> P`, a value
   that carries a fact as a result or a field. `proof` builds one where P is known, and
   P comes from the expected type. A do step or a `let` binding whose result is a
   `Proof<P>` makes P known for the rest of the block or the `let` body. A do step
   that runs an effect whose value is `Proof<P>` does the same, whether the effect is a
   call, a name, a field or a parameter. The fact is read from the effect's type, so
   the type has to carry P over bindings. Two rules put it there. A call's result type
   is the callee's with each argument substituted for the parameter it binds
   (the dependent application rule, Rondon, Kawaguchi and Jhala, "Liquid Types", PLDI 2008,
   [doi:10.1145/1375581.1375602](https://doi.org/10.1145/1375581.1375602), rule T-App).
   A pure argument (a name, any literal, a constructor or record value, an array,
   arithmetic, a select, a pure call) substitutes
   as a predicate whose names carry their binding IDs. Any other argument, such as an
   effect, a lambda or a call that is not pure, substitutes a fresh name that no
   written predicate uses, so a fact about it proves no goal. The same substitution
   applies to the parameters: argument k replaces parameter k in the type of every
   later parameter, so `reply(me, rows)` checks `rows` against `Array<Item where i ->
   mine(me, i)>`, and `reply(me + 1, rows)` does not. A service member call follows
   the same rule. A parameter's own Proof
   names the lambda's parameter bindings, so the body reads them by binding even where a
   `let` rebinds the spelling. A function type inside a parameter's type binds its own
   parameter names, so a name in its Proof is that function's parameter, never an
   enclosing binding. The one call that still reads its argument syntax is a call
   whose Proof is one parameter's check: the check's own result fact needs the argument
   expression to narrow. A demand is never a Proof parameter: a demand is
   [`requires`](#preconditions). Check-or-fail is a [prelude](#prelude-module) function, which a program imports and does not write:
   `ensure : (check: Effect<r, e, bool>, failure: f) -> Effect<r, (e | f), Proof<check>>`.
   It runs the check, then fails with `failure` or returns the Proof. Kotlin's
   [`require`](https://kotlinlang.org/api/core/kotlin-stdlib/kotlin/require.html) and
   [`check`](https://kotlinlang.org/api/core/kotlin-stdlib/kotlin/check.html) carry a
   contract that gives the same fact to the code after the call. Effect's
   [`filterOrFail`](https://effect.website/docs/error-management/error-channel-operations/)
   has the same shape without the fact. A guard form such as Swift's `guard ... else` would
   be syntax for it, and waits until more programs use `ensure`.
9. <a id="predicate-terms"></a>**Predicate terms use the expression grammar's pure
   literal values.** A predicate can contain integer, float, string and boolean
   literals, the unit value `()`, constructor or record values, and array literals. The
   unit value is the argument of a check that takes no input: `range.clear()` is the call
   `range.clear(())` ([#one-call-form](#one-call-form)), and prints as written. A checker converts
   syntax terms to predicate terms in one place, then adds binding identities and
   checks call purity. Predicate terms convert back to ordinary expressions before
   proof, so float equality keeps the IEEE rule of
   [equality and identity](#equality-and-identity), while record and array equality
   keeps data identity. Checked builds render these terms using the same data equality
   helper as ordinary expressions. This lets a predicate state an actual constructor
   case instead of naming it through a helper. Liquid Haskell also admits literals
   and data constructors in refinement predicates
   ([specification](https://ucsd-progsys.github.io/liquidhaskell/specifications/)).
10. <a id="implication"></a>**Implication without case splits.** A demand is met when it
   follows from the known facts by these steps: the same atom after substitution; an alias
   name, compared before its expansion and expanded after; `A and B` gives A; A gives
   `A or B`; declared result facts; the [equations the checker states](#let-equations);
   and the arithmetic and equalities of item 2. Only a pure call is an atom, so
   two calls are the same atom when both are pure and their functions are the same and
   their arguments are the same, or the facts prove them equal. A call is pure when
   its own type, read after unification, is neither an Effect nor a type variable; a
   selected call, a call to a local function and an application of a function value
   count by the same test. A call in a `requires` predicate
   is typed like any call: the callee is instantiated and unified with the argument
   types. A call whose type is a type variable is opaque, because it could be an Effect.
   The type is the contract: a foreign member's declared type states its effect, so
   `roll : unit -> int` declares a pure function, and the checker trusts the claim
   ([the proof-gap ledger](#proof-gap-ledger) counts each such member as `foreign-trust`).
   A host member's type holds no Effect (F1), so a host function that reads or changes
   state is not declared a function of a plain result that varies: the program calls it
   inside `sync` or `trySync` ([effect members](#effect-members)), where the bound result
   is a value. The checker queues
   each call's `requires` demand with the facts in hand and discharges every demand
   once all bodies of the module are inferred, so no demand reads a type that a later
   binding still decides. Facts that no
   value satisfies meet every demand, because the branch cannot run. A fact with no free
   variable is decided by evaluating it, because a closed pure condition has one value:
   `false`, `not true`, `0 != 0` and `1 < 0` are each a fact no value satisfies, so the
   else of `if true` and the then of `if 0 != 0` are dead as the else of `if not false`
   is. A closed condition under `let` or a lambda application is a term, not a fact
   that the decider evaluates. A demand that
   needs more is an error that names the facts in hand.
11. <a id="fact-lifetime"></a>**Lifetime.** A fact is known in its branch or in the rest
    of its do block, and it leaves that scope only as a Proof or a refined value. An
    inferred type drops a refinement that names a variable whose scope has ended. A
    `provide` of a service rebinds the service's label, so a fact that names the label
    is not known inside the provide. A fact from a check means that the check returned
    true when it ran. Later effects do not revoke that evidence. The evidence does
    not assert that external state still satisfies the condition. An operation that
    requires the condition to hold when it acts must enforce that guarantee through
    its service implementation, transaction, or database constraint. This is the
    successful-check contract of [gdp-ts](https://github.com/rauchg/gdp-ts/blob/main/skills/gdp-ts/references/limits.md).
    A pure fact refers to immutable data. When an operation changes the relevant
    structure, a proof about the original structure does not establish the fact for
    the result. Noonan's map API gives the changed key set a fresh name and supplies
    proof conversion where membership survives, section 4.3. Quill has no such
    conversion: a fact about the original structure does not carry over. The
    [prior-art comparison](research/gdp-fact-lifetime.md) records both mechanisms.
12. <a id="no-forged-facts"></a>**Where a fact comes from.** Trust is located, never
    ambient. The checker proves a fact in five ways:
    - A check that ran gives an effectful fact ([narrowing](#narrowing)).
    - Narrowing on a pure predicate, and the [decider](#refinement-decider), give a pure
      fact.
    - A pure `let` gives the definition of its own name, `name == value`
      ([let equations](#let-equations)). That equation restates the binding, so it is a
      decider fact.
    - A [fact with a body](#module-facts) (`fact canSee(who, post) = …`) is a pure
      predicate, so any module proves it by these same means, for example by filtering
      rows with the body.
    - Inside a [lemma](#lemmas), a call to a total function equals its unfolded body.

    A [Proof](#proof-values), a [result fact](#result-facts) and a `requires` carry a
    fact from one of these sources and introduce none of their own.

    A fact the checker did not prove has exactly three sources, each written at a place
    the compiler lists ([assume](#assume)):
    1. `assume` on a **bodiless fact**, written only in the module that owns the fact
       ([module-owned facts](#module-facts)).
    2. `assume` on a **foreign declaration's result**, which may state only a plain
       refinement of that result or a fact the declaring module owns.
    3. A **service's own check atom** in a member result, for example
       `Array<Post where p -> db.canSee(viewer, p)>`: a layer that implements the member
       has an unproved result obligation, paid by an `assume` in the module that owns the
       layer's fact. This is the trust the checker already gives a service's `true`
       answer.

    There is no `as`-style cast in an expression. A foreign declaration cannot return a
    `Proof` or a type that contains one: a `Proof` is a fact with no value to test, so a
    host cannot make one. The checker follows named type fields, substitutes generic
    arguments, and retains field shapes across imports even when only the type is
    imported. Recursive traversal retains argument properties that can change whether a
    field contains a Proof. A derived decoder checks pure predicates only. A foreign
    signature, a service member and a derived decoder may carry a
    [`requires`](#preconditions), which demands a fact of the Quill caller and asks
    nothing of the host.
13. <a id="let-equations"></a>**Equations the checker states.** A `let` whose value
    is pure (its type is not an Effect, its type equals itself as above, and every
    call in it is pure) makes `name == value` known in its body, with the name's
    binding identity. A `let` of an effectful value adds nothing. A `let` of a float
    scalar or of a value of a bare type variable adds nothing either, because the
    emitted `===` is false for a NaN. This is the singleton-type rule of Liquid
    Haskell (Rondon, Kawaguchi and Jhala, PLDI 2008,
    [doi.org/10.1145/1375581.1375602](https://doi.org/10.1145/1375581.1375602)).
    When a known equation `t == L` has an array literal L on either side, and
    `Array.length(t)` occurs in the demand or the facts, `Array.length(t)` equals
    `Array.length(L)`, and the literal's own length equation follows. A match arm
    states the length and the elements its array pattern matches. A record pattern
    that names only some fields, or none, gives the same fact in its arm: the
    omitted fields stand for fresh terms.

    Outside a [lemma](#lemmas), the checker never reads a function's body to prove a
    fact about a call to it. The one other use of a body is [closed
    evaluation](#closed-evaluation): it runs a body on literal arguments and states no
    equation.
14. <a id="lemmas"></a>**Lemmas.** A lemma is a top-level function, with one parameter list, whose result is
    `Proof<P>`. Its parameters stand for "every value", so the logic needs no
    quantifier. Its `requires` is the hypothesis, `match` and `if` are its case splits,
    and a recursive call on a smaller argument is its induction step:
    `keepsOldLink : (links: PLinks, a: int, b: int, x: int) -> Proof<pParent(pJoin(links,
    a, b), x) == pParent(links, x)> requires x != a`. A Quill program can then state
    and prove what its own functions do. The target program is
    `program/compiler/types/lemmas/unifier.quill`, which states the union-find
    properties of the Quill unifier.

    A top-level binding whose type is `Proof<P>` itself, such as `withinCap :
    Proof<count(3) == 3>`, is a proof constant, not a lemma. It has no parameters to
    stand for every value, so it needs no totality check, and a program passes it as a
    proof argument, which the rule against using a lemma as a value would forbid. The
    checker unfolds while it proves P, as item 1 does for a lemma.

    **Status.** Decided on 2026-11-03, and all slices are built. Slice 3, unfolding (items 1 to 3), is built
    (2026-11-05, `internal/checker/unfold.go`); `program/compiler/types/lemmas/unifier.quill`
    checks with no diagnostics and is in the gate (`program/unifier_lemmas_test.go`). The design was deliberated with two council
    members, and `tasks show ts-e332f4` records the rulings. An earlier version was
    built and removed on 2026-10-12, because no program used it. `git log
    doc/design.md` has that removal.

    1. **Unfolding.** While the checker proves the result of a lemma, and only then, it
       replaces a call to a pure top-level function by the function's body, with the
       arguments substituted. It takes an `if` branch only when the decider proves the
       condition or its negation. It takes a `match` arm only when the scrutinee is
       known to equal a constructor. A known fact that is a call, such as a `requires`,
       unfolds in the same way. The checker repeats this until nothing new unfolds,
       for at most 4 rounds and 128 steps. These caps are a safety limit. A proof that
       reaches one fails with a diagnostic that names the cap. Source: Proof by
       Logical Evaluation in Liquid Haskell ([Vazou et al., POPL
       2018](https://arxiv.org/abs/1711.03842)). Ordinary functions do not pay this
       cost.

       The checker tries unfolding only when the decider has not proved the fact, and
       only in a lemma: the lemma's proof tail and the `requires` of each call in its body.
       The unfolder states `call == value` as a fact for the decider, for a bool body as
       for any other, and decides nothing itself. A demand `call == true` or `call ==
       false` unfolds as the demand `call` or `not call` does. A match arm's variable
       reads as a selection `scrutinee.field`, a term of its field's type. The unfolder builds
       it for one constructor, so the selection records the type of that constructor's field
       (`constructorSelection`). A field of a union exists per constructor, so that selection also names its constructor (`Select.Constructor`), which is part of its term identity in the checker and the decider; two constructors that share a label at different types give two terms, and projection joins a selection only with the field of its own constructor;
       a checked source selection records its own. The decider then treats it as an int
       where the field is one. Each `if` condition is put to the decider as a fact to prove or refute, and each `match`
       scrutinee is put to it as `scrutinee == C { f: scrutinee.f }` for each constructor `C`
       of its type; the arm is taken only when exactly one is given. So
       congruence and [constructor equality](#lemmas) (item 4) apply to the new terms
       unchanged. Calls that decide a branch unfold inside the same round, so a round is
       one reading of every call the goal and the facts mention; a step is one call
       unfolded, which means its `requires` held and its body was evaluated. A cap counts as reached only when the proof then fails, and the diagnostic
       names it. A call that stays folded is an atom: a function value, a record field, a
       foreign, imported (only a function of the same module unfolds), core, protocol or
       lemma callee, a call whose `requires` is not known, and a call under a branch the
       facts do not decide. The diagnostic of a failed proof lists the last two as
       `cannot unfold f(x): why`. A body that calls one of its own variables, as `apply`
       calls `f`, is not unfolded at all ([item 5](#lemmas)). A value read while an operand
       is assumed (item 3) is stated as the implication `not assumption or call == value`.
    2. **A call unfolds only when its `requires` holds.** The callee's `requires` must
       be known for the arguments. A predicate can name a call that the program could
       not make, and its body says nothing about that call. Partial operations already
       demand their conditions (int `/` and `%` require `b != 0`, `Array.at` needs a
       proved index), and the decider keeps their results opaque.
    3. **`and` and `or` read left to right.** While the checker unfolds or checks
       descent on the right operand of `and`, it holds the left operand as a fact. On
       the right operand of `or`, it holds the negation of the left operand.
    4. **Constructor equality.** Two values of different constructors are not equal.
       `C { f: a } == C { f: b }` gives `a == b` only for a field whose type has the
       same equality in the checker and at run time: `int`, `bool`, `string`, and any data
       type (its `==` is `DataEqual` in both places). A `float` field and a bare type variable give no
       field equation. Data `==` at run time is `DataEqual`, where NaN equals itself
       and `-0` differs from `0`, but scalar float `==` is `===`
       ([identity rule](#equality-and-identity)).
       The rule lives in the decider's congruence closure (`injectConstructs` and
       `inconsistent` in `internal/decider/decider.go`), not in the checker. It is a
       congruence rule, not a case split, and it asks `Typing.NoFloat` of both field
       values. Distinctness holds for any two constructors, and a plain record follows
       the same field rule. Two constructors in one class make the facts false, so they
       prove any goal.
       A selection `v.f` of a value in one class with a construction that has the field `f`
       equals that field's value (`projectConstructs`), for a field the types show holds no
       float. Unfolding uses this to read the fields of a scrutinee it has decided.
    5. **Totality.** A lemma, and every function it unfolds or calls (helpers,
       imported functions, calls in predicates), must be pure and must terminate.
       Pure means it calls no service, check or foreign function. Exhaustive matches
       are already checked. Termination: each recursive group has one measure,
       chosen once for the group. The measure is either a structural descent on a
       variable that a match on the parameter binds, or an `int` parameter that falls
       by a positive literal and has a lower bound that the decider proves at the
       call. While the checker checks a group's descent, no result claim of that
       group is a fact. Otherwise a lemma that calls itself would prove its own
       contradiction. `bad : (x: int) -> Proof<x == x + 1>` with the body
       `let r = bad(x) in proof` is accepted today and must be rejected. An unfolded
       body that applies a function value keeps that application opaque. Termination
       is needed even if lemma calls stay in the emitted code: unfolding
       `let rec f = n -> f(n) + 1` would give `f(n) == f(n) + 1`, which proves
       anything. The check starts at each lemma and follows the calls in its body, its
       `requires` and its Proof predicate, then the same in each top-level function it
       finds, across modules. It does not follow a function value, a protocol method or a
       core function: a core function is a kernel, pure unless its type is an Effect. A
       foreign function has no Quill body, so the check cannot read its termination, and
       a lemma that calls one is rejected whatever its type. A group's measure
       takes the parameter positions in order, structural before falling int at each. A
       function that no lemma reaches is not checked (`internal/checker/totality.go`). A
       lemma may appear only as the callee of a direct call: any other reference to its
       name is rejected, because a lemma passed on is called where no descent check sees it.
       A non-lemma function that recurses only through a function value, as in
       `h = (x) -> Array.head(Array.map([x], h))`, is not checked for termination. This
       is sound only while unfolding keeps a call through a function value opaque, so no
       equation links `Array.map([x], h)` to `h(x)`; unfolding keeps that by refusing a body
       that calls one of its own variables.
    6. **Checked run.** `quill build -checked` keeps each lemma call and asserts its
       claim P after the call returns ([checked run](#checked-run)). A failed
       assertion of an accepted lemma, in a run that meets the
       [conditions](#guarantee), is a checker bug. The fuzz tests use this as their
       oracle. Built (2026-11-05). The claim is the result fact of the lemma's type, so
       it takes the path of an `assume`d binding's result fact: the checker types P in
       `Program.InlineTests`, keyed by the refinement and the parameters it names
       (`Binding.Lemma` selects the lemma bindings), and the emitter wraps the lemma
       in the same boundary guard, which lowers the typed test with the ordinary
       expression lowering (`factViolation`). `Binding.Clause` was not used: it is the
       test of a `requires` at entry, and P is a fact about the result, which the
       result-fact table already holds with the parameters in scope. The lemma keeps
       its body, and every call is covered once because the test is in the lemma's
       wrapper, where it returns. A failure throws the violation of
       [checked run](#checked-run) item 2: `RefinementViolation: <lemma> claims <P as
       written>; arguments {…}`, with the arguments keyed by parameter name. A Proof
       parameter has no value and is left out of the arguments. As in a result fact, a
       claim that names a fact with no body is tested on its decidable conjuncts only
       (`resultFact`). Two shapes stop the build with a named refusal: a lemma
       emitted as a shared loop, and a lemma that takes protocol dictionaries (the
       wrapper stands outside the body, where they are not in scope). A default build
       emits no test. `program/unifier_lemmas_test.go` runs four of the union-find
       lemmas on a small input under `-checked`; `unifier.quill` has no entry of its
       own, so the test adds a `main`.
    7. **Erasure.** A production build removes each direct call of a known lemma. It
       keeps the evaluation of each argument that is not a name or a literal, so an
       argument that does not return still stops the run. Built (2026-11-05). The emitter
       erases a call (`isLemmaCall`) when its callee is a name whose declaration the checker
       recorded in `Program.Lemmas`. `Program.Lemmas` holds what `isLemma`
       accepts, that is, the lemmas this module names and the imported ones; it is the one
       definition of a lemma, so a binding whose value is not a lambda is never erased, and a
       foreign member or a local has no entry. A default
       build lowers such a call to the proof value `null`, or to `(arg1, …, null)` when an
       argument is neither a name nor a literal; a `-checked` build keeps the call
       (item 6). A call through a local or parameter of function type stays. The checker
       rejects a lemma used as a value in every expression the program owns, main,
       implementation methods and test bodies included (`auditLemmaReferences`, over
       `expressionRoots`), so a call is the only way a lemma is referenced. A `pub` lemma
       stays in the module. The emitter has no dead-code pass, so an unreferenced lemma
       stays in the emitted module; a bundler's tree shaking drops it
       (`TestBundleDropsUnusedBindingsEmitterHelpersAndRuntimePrimitives` shows it for
       unreferenced bindings).

    **Slices, in order:** totality (5), constructor equality (4), unfolding (1–3),
    with `unifier.quill` in the gate, checked-run assertion (6), erasure (7). Done
    when `unifier.quill` checks with no diagnostics; when a false lemma, a lemma that
    does not terminate, and a lemma that calls a service are each rejected with a
    readable diagnostic; and when the gate cost is measured.

Decoding a refined type decodes the base and then checks the predicate. An index proved
to be in bounds gives `Array.at(xs, i)` with no Option. The target programs for facts are
`examples/services/main.quill`, `program/posts` and `program/tasks`, and for lemmas
`program/compiler/types/lemmas/unifier.quill`.
Abstract refinements, automatic inference of undeclared result facts and case splits
in the decider wait until a program needs them.

Sources: Noonan, ["Ghosts of Departed Proofs" (Haskell 2018)](https://www.iog.io/papers/ghosts-of-departed-proofs-functional-pearls), for facts as erased values.
Quill takes it with two changes: checks in place of names, and narrowing in place of proof
combinators. Constructors private to a module are [opaque types](#opaque-types), and a
bodiless fact is [owned by its module](#module-facts-two-kinds), as in Noonan's section
1.4. Also Lehmann and Tanter ([POPL
2017](https://doi.org/10.1145/3009837.3009856)); Vazou, Tanter and Van Horn ([OOPSLA 2018](https://arxiv.org/abs/1807.02132)); Rondon, Kawaguchi and Jhala, ["Liquid
Types" (PLDI 2008)](https://doi.org/10.1145/1379022.1375602); [rauchg/gdp-ts](https://github.com/rauchg/gdp-ts) (2026).

<a id="predicate-calls"></a>

### A refinement predicate calls the module's pure functions

Approved 2026-11-19 (ts-8154f6). `type IsoDate = string where s -> isCalendarDay(s)` is a
type whose predicate calls a function.

1. **Scope.** A predicate sees the pure top-level functions of its module and of what the
   module imports. The checker types the predicate after every value has its type, and it
   types the values that a predicate reaches before the other values, so a demand on a value
   of the type knows each callee's type. A call to an Effect function has the type Effect,
   and a predicate must be a bool, so it is refused as before.
2. **Meaning.** The decider reads the call as an opaque term, and congruence applies: equal
   arguments give equal results. `T.check` runs the predicate, so it runs the function, and
   a checked build renders it with the module's own binding. Nothing in the emitter changed.
3. **An importer reads the declaring module's function.** The predicate that an importer
   holds names each value with its declaring module (`syntax.Name.Module`), because the same
   spelling can mean another function in the importer. The importer does not type that call
   (the call stays an opaque term there), and [closed evaluation](#closed-evaluation) runs
   the declaring module's body.
4. **A type and a function that names it are a cycle.** If the predicate of `T` reaches a
   function whose type names `T`, `T` would be defined by a function that already assumes
   `T`. The checker refuses it and names the path: `refinement cycle: Day -> make -> Day`. A
   longer path through a second refined type of the module is refused in the same way.

Status: built. `program/tasks/entry.quill` states `IsoDate` this way
(`program/tasks/DEFECTS.md`, D2). Unvalidated: a predicate that calls a function of another
module is tested with two small modules (`internal/checker/closed_eval_test.go`), and
`program/tasks` has one module that declares a predicate function.

<a id="closed-evaluation"></a>

### A call on literals is evaluated at compile time

A call in a demand whose arguments are all literals names one value. The checker runs the
call, as the checked build would run it, and the decider reads the value:
`isCalendarDay("2026-10-15")` is `true`, and `isCalendarDay("2026-02-30")` is `false`.

1. **Three outcomes.** A value that is true meets the demand. A value that is false refuses
   it, and the diagnostic names the call: `"2026-02-30" is string, and IsoDate needs
   isCalendarDay(s). isCalendarDay("2026-02-30") is false.` A run that cannot continue
   leaves the demand unproved, with the ordinary message that offers `T.check`. The checker
   never guesses a value.
2. **The run ends, and the demand stays unproved, when** the budget runs out (20,000 steps,
   65,536 allocated string units and array elements, and 200 nested calls), or when it meets
   anything it does not reproduce exactly: a float, an effect, a protocol method or
   constraint, a `requires` other than the divisor facts of `/` and `%` (which the run
   tests where it divides), a kernel it does not list, an int outside ±(2^53 - 1), `-0`, a
   string that holds a lone surrogate, or an index or count outside a kernel's domain. The
   longest real call, `isCalendarDay` on a leap day, takes 87 steps.
3. **The kernels are read from the emitter.** `String.length`, `contains`, `startsWith`,
   `take`, `drop`, `dropEnd`, `split`, `join`; `Int.max`, `min`, `isNumeral`, `fromNumeral`,
   `parse`, `toString`; `Array.length`, `at`, `get`, `fold`, `any`, `all`, `filter`; and
   `Option.getOrElse`, `map`, `andThen`. Each follows the JavaScript in
   `internal/emit/kernels.go` (strings count UTF-16 code units, `%` takes the dividend's
   sign, `Int.isNumeral` is `^-?\d+$` and a safe int). This is a second table beside the
   emitter's, because the type-level interpreter (`spike/typelevel`) interprets types and
   not expressions, the unfolder of a [lemma](#lemmas) is symbolic and runs only the
   functions of one module, and `internal/gen/eval.go` runs its own tree and has no
   `String.split` or `Int.parse`. Evaluation is in `internal/checker/closed_eval.go`.
4. **A run is not a proof from a body.** The checker runs the body on closed values and
   states no equation. [Let equations](#let-equations) says that the checker reads no body
   to prove a fact about a call outside a lemma, and a run is the one other use of a body: a
   call with a name in its arguments is never run, and it stays an opaque term.
5. **The fold is every demand's.** `foldClosedCalls` runs on each conjunct before the decider
   reads it, so a `requires isSmall(3)` demand folds in the same way as a refinement. The
   [string length fold](#string-length-fold) is this rule's `String.length` kernel, and has
   no code of its own.

The method is proof by logical evaluation at its simplest case, a closed term (Vazou,
Polikarpova, Jhala and Peyton Jones, ["Refinement Reflection: Complete Verification with
SMT", POPL 2018](https://doi.org/10.1145/3158141)); the [unfolder](#lemmas) is the same
method for a term with names.

Measured on 2026-11-19: `quill check program/tasks/entry.quill` printed 20 diagnostics
before and 11 after. The nine that went are the unbound `isCalendarDay`, the predicate that
was not a bool, and seven literals. The 11 left are `Date` and `Zone` (D1, the standard
library), `within` (D3), and the `assume` of `format` (D2). `quill/time` ([time](#time)) then closed `Date` and `Zone`: the check printed 7 diagnostics before it and none after. Unvalidated: the budget numbers
rest on one function, and no measurement shows a predicate near them.

<a id="module-facts"></a>

### Opaque types, module-owned facts and assume

**Authorised 2026-10-28 (ts-513d24); `opaque type`, `fact` and `assume` are built, the label shorthand is not.** The build slices are filed in order:
`opaque type`, then `fact` with and without a body, then `assume` with the obligation
list, then the label shorthand ([#label-shorthand](#label-shorthand)). The target
program is `program/posts` (`schema.quill` and `posts.quill`), which parses end to end
and does not yet check: the label shorthand and the second record spread are built, and the remaining
gaps are in `program/posts/DEFECTS.md` (P8 to P13), each a task in the task store. The threat model is mistakes in the application's own code, not
untrusted code, so a test constructor such as `signedInAs` may stay beside the production
one.

1. <a id="opaque-types"></a>**Opaque types.** `opaque type Viewer = { id: UserId, role: Role, session: string }`
   declares a type whose constructor and fields only the declaring module may use, in an
   expression or a pattern (`Viewer { id: user.id, … }`, `v.id`). Other modules name the type and pass its values.
   `pub opaque type` exports the type, as `pub type` does; there is no export list, so
   `pub` is the only export form. An import of the name brings the type and its
   constructor flagged opaque, so a use of the constructor outside the declaring module
   reports "Viewer is opaque: only schema builds or reads it" for a construction, a
   pattern, a constructor named as a function value and a field access. A function that
   asks for a structural record (`{ id: UserId } -> …`) does not accept the type outside
   its module either, because that view would read the hidden fields. `opaque` takes a
   record or a constructor list, not a refined type. A value is
   the same JavaScript value as a plain type's, so an opaque type costs nothing at run
   time. It is not erased to its field: erasing a one-field wrapper (ts-5cc054 part 3)
   changes the representation of every type and stays a separate decision. A `derive
   (Decode)` clause or an `implement Decode<Viewer>` in the declaring module is the
   author's choice to let any module build a value by decoding; the checker does not
   forbid it. Holding a `Viewer` otherwise means that the declaring module built it, for
   example after verifying a session. Ids stay one-constructor types and are not opaque,
   so a test builds them. This is the abstract type of Gleam's `pub opaque type`, Elm's
   exposed `Type` without `Type(..)`, and OCaml's signature-hidden types. It is not the
   [opaque host type](#foreign-types-by-hand) of a foreign import, which has no
   constructor in any module. Source: Mitchell and Plotkin, ["Abstract types have
   existential type" (TOPLAS 1988)](https://doi.org/10.1145/44501.45065).
2. <a id="module-facts-two-kinds"></a>**Facts, in two kinds.** `fact canSee(who, post) =
   P` is a fact **with a body**: a pure predicate that any module proves by ordinary
   checking (narrowing, filtering, the [decider](#refinement-decider)). `fact
   isOwnerOf(who, org)` is **bodiless**: only the declaring module introduces it, and
   another module passes it, demands it with [`requires`](#preconditions) and tests it
   through a function the declaring module exports, whose result is a refined `bool`. The
   second kind is GDP's "library authors control proof creation" (Noonan, ["Ghosts of
   Departed Proofs"](https://kataskeue.com/gdp.pdf), section 1.4; the comparison is in
   [gdp-fact-lifetime](research/gdp-fact-lifetime.md)). A database library uses it to
   create facts on rows it fetched with a rule in the `WHERE` clause, while schema
   introspection, policy translation and query building stay out of the core.
   - **Grammar.** `[pub] fact Name(params) [= predicate]`. `fact` is a word only before a
     name and `(`. The parameters are untyped names the predicate reads, as in a
     [predicate alias](#predicate-aliases).
   - **With a body** a fact is a predicate alias that `pub` exports: an importing module
     expands it where a demand or a known fact names it, so narrowing proves it with no
     new rule. The expansion compares constructors by name, so a proof by narrowing imports the
     constructors it narrows on.
   - **Bodiless** a fact is an uninterpreted predicate: an atom the checker compares by
     name and argument identity and never expands.
   - **As a value.** A fact with a body called outside a demand is its body with the
     arguments substituted ([predicate aliases](#predicate-aliases)), so a fake store
     filters rows by `canSee(viewer, p)` and `if canEdit(viewer, p)` narrows as the body
     does. An imported fact expands in the importing module, which imports the
     constructors its body names. A bodiless fact named outside `requires`, a result
     refinement and a `Proof` is refused, because it has no run-time value.
   - **Owner.** A claim to establish a bodiless fact in a module that does not declare it
     (a `Proof`, a result refinement whose body proves nothing, or a service or foreign
     declaration that states the fact in a result) reports "only the owner introduces it".
     A service or foreign declaration outside the owner may name the fact in a `requires`,
     which only demands it. `assume` is the owner's one other source.
   - **Identity.** A fact is its declaring module and its name. Two modules may each declare
     `isOwnerOf`; a `requires` of one is not met by the other. Each type the checker
     elaborates tags the fact names in its refinements and `requires` with the declaring
     module, and the decider compares that tag with the name. A fact body is tagged in its
     own module before export, an owner check on a service or foreign result looks through
     body facts to the bodiless facts under them, and a checked build keys the facts it
     cannot test by module and name.
   - **Checked run.** `quill build -checked` tests the body of a fact where a `requires`
     names it and leaves untested each top-level conjunct that names a bodiless fact
     ([`assume`](#assume) states the limit). A [protocol fact](#protocol-facts) is tested
     the same way: where an implementation expands it, the check inlines the expanded
     body; where it stays opaque, as in generic code or an inferred precondition, the check
     calls the fact in the dictionary the function receives for the constraint the use
     names. The dictionary of every implementation carries its facts in a checked build.
     A use that no one constraint in scope names stops the build.
3. <a id="assume"></a>**`assume`.** `assume` states a fact the checker cannot prove.
   - **Where it is legal.** `assume` of a fact F is legal only in F's owning module, in
     a declaration (`assume postgresStores : …`) or in an expression
     (`assume(value, P)`) alike. In any other module a foreign declaration may assume
     only a plain refinement of its own result, or a fact its own module owns. A foreign
     member is written `assume name : Type` inside the block, and the member counts as one
     obligation. A check atom, such as an alias over a service's check, is no fact of the
     module, so `assume` of it is refused. The expression `assume(value, P)` gives the
     value the fact P (a bool value states P only when true). The term of the call is
     the term of `value`, so P is a known fact about `value` from the call on, in its own
     branch: `usel(assume(at, within(at)))` meets `usel`'s `requires within(at)`, and a
     record field of type `Path where p -> within(p)` takes `assume(at, within(at))`.
   - **What it accepts.** It accepts only the result facts the checker cannot prove, and
     it reports which: the declared type is checked against the body once, and a result
     refinement the body does not carry is taken as stated and listed. A named refined type
     in the declared result is taken the same way, when the module declares the type: the type
     is nominal, so its own module may state it (`assume fmt : (y: int) -> Day` in the module
     that declares `Day`), and every other module enters it only through its check. The
     obligation reads as the type's name (`assumed: fmt states Day`). An `assume` with

     nothing to state is refused as unnecessary. A refinement a call inside the body
     demands of its argument is not taken, so it still needs a proof. A refinement is taken only where the body returns the value (the body, a returned lambda's body, the argument of a returned value-passing call such as `ok` or `Layer.effect`, [#expected-type-into-a-call](#expected-type-into-a-call)), so a call argument never meets it. A layer body proves a member fact where the checker can: the in-memory `insert` builds
     its post with `author: Some { value: viewer.id }`, which proves `canEdit`. Its `select`
     filters by `canSee`, but `Array.filter` does not refine its result
     ([#array-predicates](#array-predicates)), so `select` stays an obligation.
   - **The obligation list.** The compiler lists every unproved result obligation with its
     location, one per obligation and not per keyword: an `assume postgresStores` counts
     once for each method of the layer whose result states a fact. A clean `quill check`
     prints the list, one line per obligation with its location (`-json` prints one object, `{"diagnostics": [...], "obligations": [...]}`). `program/posts` is designed for four
     (`SIGNATURES.md` there): three in the Postgres layer (`select`, `insert`, `isOwner`)
     and `isOwner` in the memory layer. It lists five: the in-memory `select` as well, for the reason above.
   - **Checked run.** `quill build -checked` tests each assumed result whose predicate is
     pure ([checked run](#checked-run)). A bodiless fact cannot be tested at run time. That
     is a stated limit: for it the list is the whole audit. The test reads the declared type of the `assume`d binding or foreign member and wraps its value (a function's result, a record field, an array element, an Effect's value, the members a Layer gives). A named refined type that the module declares is tested by the type's own predicate (`Day.holds`) where the declared type holds it in a result. A fact with a body, written in a declared type, is tested by its body, which the checker expands and types (`pub fact small(n) = n < 10` in `cmd/quill/checked_layer_test.go`). A checked build refuses the module, and names the binding, for a result fact it has no test for: one the checker could not type, one that reads an Effect, one that names a value other than the binder and the member's parameters, and one inside a shape the guard does not walk (it walks the shapes listed above). Two more shapes are refused in a checked build, each by name: the expression form `assume(value, P)` when P holds a conjunct a run could test (the checker drops the call, so emit cannot wrap it), and an `assume`d binding emitted as a shared loop (a linear array worker), where the wrapper has no place to stand. A release build emits both unchanged.
4. <a id="any-implementation-valid"></a>**Any implementation that satisfies a service's
   surface is valid.** A service whose surface states a fact needs no owning module for
   its layers. A bodiless fact is the exception: only its declaring module may state it in a service result ([item 2, Owner](#module-facts-two-kinds)). A fake cannot forge the fact, because its body must produce the refined
   result by a source in [item 12](#no-forged-facts). Three probes against the checker
   record that a fake cannot reach a fact through a type variable either: (a) a layer
   typed `unit -> int` is refused for a service member `unit -> int where n -> n > 0`
   (the refinement does not unify with `int`); (b) a layer typed with the refined result
   and the body `() -> 0` is refused for the same reason; (c) a member `unit -> a`,
   declared with a type variable, is chosen by the caller, so its result carries no fact
   and a later `requires n > 0` reports "not known here".
5. <a id="label-shorthand"></a>**Signatures stay positional.** `Effect<R, E, A>` and
   `Layer<R, E, A>`, with R written as a union. A module's namespace name alone as a type
   outside R is that module's members: `Layer<Sql, never, PostStore>`
   ([R is written as a union](#r-is-written-as-a-union), [module label](#module-label),
   [layer type](#layer-type)).

A module's checked interface also carries the *marked* bit of each [`stacksafe`
export](#stacksafe-exports): it is a fact the importing module's checker reads, as it
reads an opaque type's owner.

**What the decisions replace.**

| Rule | Which wins | Where the losing text stood |
|---|---|---|
| [#no-forged-facts](#no-forged-facts) said a pure fact comes only from narrowing, the decider or a lemma | the module-owned fact and `assume` ([item 12](#no-forged-facts)) | item 12 before this change |
| It also said a foreign member cannot return a refined value | `assume` on the result of a foreign declaration, for a plain refinement or a fact its module owns | item 12; `internal/checker/foreign.go` rejected every refined foreign result before the `assume` slice, and now rejects one with no `assume` |
| It also said a service member cannot state an effectful fact | a service's own check atom, with the unproved obligation on the layer | item 12; `program/facts/TARGET.md` diagnostic 5 |
| The round-1 decision of ts-7ccee5, that foreign refined results enter only through a derived decoder | `assume` | the ts-7ccee5 log of 2026-10-11 |
| "No constructors private to a module" in the sources paragraph of [refinement types](#no-forged-facts) | opaque types | that paragraph, now corrected |
| The earlier agent proposals: `assume` only on a foreign result; `assume` anywhere; owned services | the three items above (declaration and expression, only for the module's own facts; no owned services) | the ts-513d24 logs of 2026-10-12 and the task description |

<a id="preconditions"></a>

### Preconditions are checked

`requires P` after a function type demands the fact P at every call:
`measure : (user: string, path: string) -> Effect<{ file: { readFile: (user: string,
path: string) -> string requires mayRead(user, path) }, count: { countChars: string ->
int } | r }, never, int> requires mayRead(user, path)`. Its R names the two services
the body calls. P is a predicate over the [parameter names](#function-types).
`requires` binds more loosely than `->`, so it applies to the whole function type.

At a call, the checker substitutes the arguments into P, and P must [follow from the
known facts](#implication). An argument that is not a variable is bound first, as in
A-normal form. [Every call supplies every parameter](#one-call-form), so the call is the
one point where a demand applies. Inside the body, the function's own `requires` is a
known fact: the body may assume P, so it can call another function whose `requires P` it
satisfies.

A precondition is part of the function type, not a proof parameter
(design.md#proof-values): an alias such as `get = Array.at` inherits it because it is
in the type, and two function types unify only when their preconditions do. The core's
`Array.at` carries the bound `0 <= i and i < Array.length(xs)`, which the
[decider](#refinement-decider) discharges at each call.

<a id="precondition-discharge"></a>**One discharge path.** A demand is checked after the
enclosing binding's types are solved. A call and a binary operator describe the place of
the demand the same way: its span, the callee's name, the arguments, the callee's
parameter types and its constraints. `dischargePrecondition` and `deferDemand` take that
description, so an operator that selects a protocol method meets the method's demand
through the path a call takes, with no branch of its own. Before the decider reads a
demand, each [protocol fact](#protocol-facts) in it expands under the implementation
the parameter types select; a fact that selects none stays an atom that only an equal
atom entails, and an unproven demand is an error, never dropped.

**A refined argument is the same demand.** The predicate of a refined type, with its
binder replaced by the argument, is a demand on that argument. `refinementHolds` proves it
with `demandHolds`, the function that proves each conjunct of a `requires`: the same known
facts (branch conditions, strict bounds, facts chained through a second variable) and the
same decider. There is no weaker check for a refined argument. A parameter whose type is a
refinement, named or an inline value refinement such as `int where v -> v > 5`, also adds its
condition to the known facts of the body, as a `requires` does, so a
comparison that names it gives facts like one that names an `int`. A name the condition
mentions, such as `limit` in `p: int where v -> v > limit`, stands for that parameter's own
binding, so a shadowing name of the same spelling never matches it. A parameter of the
implication form `bool where b -> b => P` gives no fact yet: the decider holds no
conditional fact (ts-f87a2a).

**Unification expands facts.** Two function types unify when their preconditions are
equal after each protocol fact is expanded under the types known. When a fact in either
precondition selects no implementation yet, the comparison waits, as a demand does, and
runs once the module's types are solved, so the result does not depend on the order in
which inference meets the types. A fact that selects nothing even then equals only the
same fact applied to the same arguments. A precondition that expands to `true` equals no
precondition, so a method whose fact is `true` at `float` unifies with a function type
that has no `requires`. A method value, bound, passed or returned, keeps its demand: at a
type whose fact is not `true`, the function type does not unify with one that has no
`requires`. The comparison reads types and does not unify, so a waiting comparison
binds no variable. A comparison that fails after waiting is reported at the unification
that began it.

`requires` is the form of a demand, and a binding with no signature has one other source:
the open [protocol-fact](#protocol-facts) demands of its body, which the checker moves into
the binding's type as an inferred precondition. A binding with a signature gains no demand
it did not write. On a service member or a foreign declaration,
it demands the fact of the Quill caller and asks nothing of the host.
An effectful fact meets this demand as evidence that its check succeeded. The
[lifetime rule](#fact-lifetime) states the limit on external-state guarantees.

Sources: [Ada 2012 contracts](https://www.adaic.org/ada-resources/standards/). Moy, Dimoulas and Felleisen, ["Effectful Software
Contracts" (POPL 2024)](https://doi.org/10.1145/3632930). [Liquid Haskell](https://github.com/ucsd-progsys/liquidhaskell)'s dependent function types.

<a id="unreachable"></a>

### unreachable marks a dead branch

The prelude member `unreachable : (why: string) -> a requires false` is the typed form of
a branch that cannot run. Its `requires false` is an ordinary [precondition](#preconditions),
so a call is accepted only where the facts in scope [imply](#implication) false, which is a
branch the [decider](#refinement-decider) proves dead. `if n > 0 then n else if n <= 0 then 0
else unreachable("dead")` is accepted; `n -> unreachable("live")` is refused with
`unreachable requires false, which is not known here`. The result type is a free type
variable, so the call fits any position.

A call emits as a call of the runtime's `Unreachable`, which throws `new Error(why)`. No
checked program reaches the throw: it is what a wrong proof would surface as.

Source: LiquidHaskell's `die :: {v:String | false} -> a`, "Typing Dead Code" in the
"Refinement Types" chapter of the [LiquidHaskell tutorial](https://ucsd-progsys.github.io/liquidhaskell-tutorial/book.pdf).

<a id="checked-run"></a>

### Checked run

`quill build -checked` tests the checker's proofs again at run time. Each demand the
checker discharged becomes an assertion. An assertion that fails in an accepted program
that satisfies the proof assumptions means a proof was wrong, in the checker or in
the [decider](#refinement-decider). An assumption failure is reported separately. The
source of this idea is Executable Refinement Types ([arXiv 1403.3336](https://arxiv.org/abs/1403.3336)).

1. **What is asserted.** Each `requires` clause of a top-level function is tested at
   function entry, over the clause's own parameter names. A tail-recursive body tests it
   again at the top of each loop iteration, so a self tail call is tested too. Each
   parameter of a nominal [refined type](#refined-types-are-nominal) is tested with that
   type's `check` at function entry. A refined type declared in another module is
   tested with the `check` of its declaring module: the declaring module exports the
   type when it is `pub`, and the checked module imports it. The predicate is emitted
   once, in the declaring module, and no other module copies it. The effect of a function is built when the function
   is called, so an effectful function tests its demands at that call, which is the call
   the checker proved. A clause that reads an Effect, such as a service method, has no bool
   at that call. The function's own Effect tests it as its first step: the Effect reads
   the services the clause names, throws the violation when the clause is false, and only
   then runs the body. The test therefore runs exactly when the body would, and an Effect
   that is never run checks nothing. `and` and `or` read the right operand only when the
   left leaves the answer open, as in a pure clause, so a bound on the left still guards
   a read on the right.
2. **How a failure shows.** The assertion throws an `Error` named `RefinementViolation`.
   Its message names the function, the clause or the refined type, and the arguments:
   `RefinementViolation: <function> requires <clause>; arguments {…}`, or
   `RefinementViolation: <function> expects <type> (<predicate>); arguments {…}`. The
   predicate is the text as written where the type is declared, so an imported type shows
   the declaring module's clause. Inside a runtime step
   the runtime takes the throw as a defect, as it takes any throw: `$run()` returns an Exit
   whose cause is a `Die` holding a [JsError](#js-error) with that `name`
   ([emitted compiler names](#emitted-compiler-names)). The build adds no
   exit code. A program's `main` does not call `process.exit`, so node's status for a
   defect is unchanged.
3. **The flag.** `quill build -checked` sets `inspect.Input.Checked`, which selects
   `emit.EmitCheckedModule`. Without the flag the emitted text is the production text,
   byte for byte. A test builds a program both ways and compares the two.
4. **A clause the emitter cannot render stops the build.** The checker types the tested
   conjuncts of a `requires` clause as one bool expression over the function's parameters
   (`Binding.Clause`), after it has expanded predicate aliases and the protocol facts an
   implementation defines. The emitter lowers that expression as it lowers any other: a
   call is a call (a top-level function, a function selected from a parameter such as
   `r.holds(a)`, an unconstrained generic function), a constructor is a constructor, and a
   function that takes protocol dictionaries gets the dictionaries the checker resolved for
   the clause's call, as a body call does. A protocol fact that no implementation expands
   is called through the dictionary of the constraint that defines it
   ([protocol facts](#protocol-facts) item 6). The checker does not prove that a called
   function terminates, so a clause that calls one that loops makes the checked run hang at
   that call; the hang is visible, and a production build has no clause to run. `==` and
   `!=` follow the expression rule: `===` when both operands are scalars, and `DataEqual`
   otherwise, since `===` on two data values compares identity. `Array.at(xs, i)` is an
   index read, `(xs)[i]`. The checker accepts a read only when the conjuncts before it
   entail its bounds ([index reads](#predicate-demands)), and JavaScript `&&` and `||` skip
   the right side in the same order, so the emitted read never sees an index out of range.
   A clause that reads an Effect is lowered by the same expression emitter, with each
   Effect it reads sequenced in source order before the test over their results
   (item 1). Only a function that returns a value, not an Effect, stops the build when its
   clause reads one: it has no Effect to test the clause in. A clause the checker could not
   type also stops the build. The other predicates a checked build tests are typed the
   same way and lowered by the same expression emitter: the result facts of an `assume`
   declaration or foreign member, the refinement of a derived Decode, and the body of an
   implementation's fact. There is no second renderer. The checker types each one where
   it reads the predicate and keeps the tree beside the data the emitter holds at the use:
   a fact body is a field of the implementation's `CheckedFact` (`Test`), typed in each
   module that emits it, since a core operator's facts are emitted into every module. An
   inline refinement sits inside a type, which cannot hold an expression, so
   `Program.InlineTests` maps an `InlineSite` to its `CheckedClause`. The site is the
   refinement as printed plus the types of the enclosing parameters its predicate names,
   which is all the typed test depends on and all the emitter has at a guard. A path
   through the declared type would need the checker and the emitter to walk that type the
   same way; a site does not. A derived refinement names only its binder, so its site
   needs no scope. A predicate with no entry has no testable conjunct. One with an entry
   and no tree, or a tree that reads an Effect, stops the build. A derived Decode also
   stops at a conjunct that names a bodiless fact, since the decoder mints a refined
   value from the whole test.
   The stop names the predicate and the reason. It is never skipped.
   The emitter does not stop at the first such demand: it records each one it cannot test
   (`emit.Module.Refused`) and leaves it out, and the build then fails with the first.
   [The proof-gap ledger](#proof-gap-ledger) counts them all.
5. **Not covered yet.** Lambdas and local functions. A refined field inside a record or
   a union.
6. **What the test asserts.** `TestCheckedRun` (in `cmd/quill`) builds each ACCEPTED
   regress file with a `main`, and each program entry with a `main`, in checked mode. It
   runs the build under node and calls each exported function with boundary inputs for
   its parameter types: 0, 1 and -1 for int; the interval ends of a refined int, each
   plus and minus one; both booleans; the strings `""` and `"a"`; empty and one-element
   arrays. A `RefinementViolation` that names the function the driver called is that
   export's own contract. The driver cannot know that its arguments meet the contract, so
   the test records it and does not fail on it. A `RefinementViolation` that names any
   other function means an accepted call broke a proof, and the test fails. A separate
   non-vacuity test calls an export with an input its `requires` forbids, from JavaScript,
   and expects the throw. The test skips a program exactly when the ledger counts a
   `checked-refused` for it, read from the same function the ledger uses
   (`gaps.Count`), and for a skipped program it requires the checked build to refuse.
   The three programs that import the
   host package `host-kit` run against `cmd/quill/testdata/host-kit`, which the test
   installs as `node_modules/host-kit` beside the build.

<a id="proof-gap-ledger"></a>

### Proof-gap ledger

`doc/gaps.md` counts, for each program of the corpus, the claims the checker accepted
without proof. The corpus is every ACCEPTED file in `regress/` and every file in
`program/*/` that the compiler accepts. A program's line counts its own module and every
module it imports, the set a build compiles. Only `go run ./cmd/quill-gaps -o
doc/gaps.md` writes the file, as `quill-features` writes `doc/features.md`. A test in
`cmd/quill-gaps` counts the corpus again and fails on any difference, a rise or a fall,
naming the program, the kind, and the old and new count. Only a program with a
nonzero count has a line. A program with no line has zero counts, so a count that rises
from zero adds a line and one that falls to zero removes it, and the test still fails on
every rise and fall. A line whose program is gone, or whose counts are all zero, fails
too. Silk lists every program because a CI run may be filtered to part of the corpus;
Quill's test always counts the whole corpus, and a line for every program would make each
new accepted case a ledger change that records nothing. Coverage and mutation testing cannot see a checker that stops checking while the
program still passes. The ledger makes that change a visible difference in review.

1. **`assume`.** Each `assume name : Type` declaration, a binding or a foreign member,
   and each `assume(value, P)` expression ([assume](#assume)). A declaration counts once
   however many result facts it states (`checker.Program.Assumptions`).
2. **`opaque-application`.** Each application of a function value (a parameter, a
   lambda, a field) in a function that a lemma reaches. The totality check does not
   follow one, so what it calls is read for neither purity nor termination
   ([lemmas](#lemmas) item 5). A function that two lemmas reach counts once
   (`checker.Program.UnfollowedApplications`).
3. **`checked-refused`.** Each demand or result guard that `quill build -checked`
   cannot test: a refined parameter, a `requires` clause, an `assume` result guard, an
   `assume` expression, or a function emitted as a shared loop ([checked run](#checked-run)
   item 4). It counts at the emitter's decision to refuse (`emit.Module.Refused`).
4. **`foreign-trust`.** Each host function a module declares in an `import foreign`
   block without `assume`: its declared type is the only evidence that a call to it is
   pure ([implication](#implication) item 10). A runtime or core block is the compiler's
   own and does not count. The count is made where the checker binds a member's type
   (`checker.Program.ForeignTrusted`).
5. **No kind for a foreign result.** A foreign member that states a fact about its
   result without `assume` is a checker diagnostic ([no-forged-facts](#no-forged-facts)),
   so such a program is not in the corpus and has nothing to count.

The ledger took its shape from the borrow-check gap file of
[Silk](https://github.com/silk-lang/silk) (MIT, commit ad16f91): `compiler/borrow-check-gap.txt`,
one line per corpus program with the bodies its borrow checker leaves unchecked,
written only by `.github/scripts/check-borrow-gap.mjs update`, and failing CI on any
difference. Its rule is that a checker that stops checking a body must not quietly turn
a rejected invalid program into a gap. Quill counts different gaps and keeps the rule.

<a id="types-erase"></a>

### Types erase, except in derived implementations and constructor tags

[Derived decoders](#derived-decoders) and [automatic protocols](#automatic-protocols)
are the derived implementations. They are opt-in, and dead-code elimination removes the
ones a program does not use. Runtime reflection is not chosen, because it puts metadata
in every value and costs bundle size in every program. TypeScript, Gleam and PureScript
also erase types.

---

## 4. Effects, errors and services

<a id="exhaustiveness"></a>

### The compiler checks every match for exhaustiveness

Maranget's usefulness algorithm decides value matches over constructors, booleans,
arrays, and literal values (["Warnings for pattern matching", JFP 2007](https://www.cambridge.org/core/journals/journal-of-functional-programming/article/warnings-for-pattern-matching/3165B75113781E2431E3856972940347)). It handles nested constructor and array patterns, integer, float, and string literals, `_`, guards, and `|` patterns. An arm is unreachable when earlier unguarded arms cover its pattern. A guard never adds coverage because it may fail for any value that reaches it. The same rule applies to each alternative of an or-pattern.

Float literal patterns use numeric equality. `0.0` matches both positive and negative zero. No float literal matches NaN. A float match needs `_` or a binding arm to cover NaN. Integer and string literal patterns also need a catch-all because their domains are open. A nullary ADT such as `Stage` keeps constructor patterns such as `Load`. A quoted string pattern matches a plain `string`. `_` is allowed and free. Tooling that reports when `_` absorbs a new constructor remains the separate work in ts-a9d4a2.

An arm adds its pattern facts while checking its body. A literal arm adds `x == lit`. A nested pattern adds the constructor equation for the whole nested shape, such as `x == Some { value: Point { x: px } }`. An array pattern adds its length constraint and an index equation for each fixed element; `[a, b]` gives `length(xs) == 2`, `xs[0] == a`, and `xs[1] == b`, while `[a, ...rest]` gives `length(xs) >= 1` and `xs[0] == a`. An or-pattern adds the disjunction of its alternatives' facts. A guard adds its boolean condition after the pattern facts hold. These facts must keep their binding identities, so the decider can use them in a later demand.

Effect matches keep their row-based meaning. An unguarded constructor arm handles
a whole error tag. A binding name or `_` handles all remaining tags, and an
or-pattern may combine whole tags. A nested field test, a literal test, or a
guard cannot remove only some values of an error type from E. Those patterns are
invalid on an Effect. This preserves S2's result-row rule. The match's success type
is the join ([#union-joins](#union-joins)) of the guarded effect's success type and
each handler arm's: arms that agree keep that type, and a handler of another type
makes the union of both. A declared plain success type then refuses the union where
it is declared.

The emitter compiles value patterns to a decision tree in which a constructor tag is tested at most once on any path (["Compiling Pattern Matching to Good Decision Trees", 2008](https://cambium.inria.fr/~maranget/papers/ml05e-maranget.pdf)). It groups tests so a later test does not repeat a tag test already established by an earlier branch. The tree costs both runtime tests and emitted bytes, so its split order follows [speed and size first](#speed-and-size-first), with generated size and execution time measured before a heuristic is preferred. Maranget's paper describes the same trade-off: decision trees can avoid repeated tests, while poor sharing can grow code size.

The F6 WebGL path performs each effect only after the earlier resource succeeds.
A new pattern can destructure the `Shader` inside `Option` when it is available:

```quill
match shaderOption {
  None -> ok(None),
  Some { value: Shader { program: program, angle: angle } } -> do {
    meshOption <- createMesh(gl),
    match meshOption {
      None -> ok(None),
      Some { value: mesh } -> renderFrame(gl, Shader { program: program, angle: angle }, mesh)
    }
  }
}
```

This syntax does not remove the matches that guard later resource-creating
effects. The caller also needs a `Shader` value, so it would rebuild that record
before calling `renderFrame`. The branch ladder follows the current effect order.
Nested patterns reduce field matching when code can use the extracted fields
directly. They do not solve F6's main cost. In the geometry port, the numeric
branch in `landmarkKinds` becomes:

```quill
landmarkKinds = (address, centerDistanceR) -> match centerDistanceR {
  distance if distance <= landmarkMaxCenterDistanceR -> [ArmillaryKind],
  _ if worldwideLandmark(address) -> [ArmillaryKind],
  _ -> []
}
```

The second guard runs only when the first comparison fails, as in the current
nested boolean matches. These examples are design evidence and are not compiled
in this round.

<a id="checked-error-boundary"></a>

### The error boundary is checked

Effect's `runPromise` returns a Promise that has forgotten E. Quill has no such
function. A typed error that a program does not handle stops the build at
[`main`](#main-error-row-empty).

<a id="main-error-row-empty"></a>

### The error row of main must be empty

A file that declares `main` is a program. The rule reads the inferred E of `main`, so
nothing is annotated. It follows from [the checked error
boundary](#checked-error-boundary). `testdata/f-finalized` and `testdata/g-rejected` are the matched
pair.

<a id="main-is-reserved"></a>

### main is reserved for the main declaration

`main` may be bound only as the head of the main declaration, so a program cannot
satisfy the boundary by binding a `main` that does nothing.

<a id="no-catch-for-defects"></a>

### No combinator catches a defect or an interruption

A defect is a bug, and an interruption is cancellation, so neither is a failure to
recover from. Effect's catchAll and catchAllDefects have no Quill counterpart. Clojure's
culture of catching Throwable is the warning. A `die` in ordinary code is a finding
about the design. Midori separated bugs, which abandon, from recoverable errors, which
are checked, and found that the split made both cheaper (Duffy, "The Error Model", 2016).

<a id="layer-type"></a>

### A layer has its own type, and its dependencies travel only in R

A layer of a module is a `Layer<R, E, A>`: a build that needs R, may fail with E, and
gives A, the members of the module it supplies. Layer is a core type with Effect's
parameters and variances, and it does not unify with Effect, so a provide tells a layer
from a read of a module by its type. At run time a layer is an Effect that gives A, so
the memo by the layer value, `fresh` and `lazy` work on it unchanged ([build
strategies](#build-strategies)). A map over its members does not: the memo and `fresh`
know a layer by its identity, and a lazy layer gives a cell, not the members. So the
runtime maps a layer with `MapLayer`, which keeps a fresh layer fresh and gives a lazy
one a cell over the mapped layer, and a checked build guards an assumed layer this way
([checked run](#checked-run)). The parameters keep the order of Quill's
`Effect<R, E, A>`, not that of Effect's `Layer<ROut, E, RIn>`
([`Layer.ts`](https://github.com/Effect-TS/effect/blob/effect%404.1.4/packages/effect/src/Layer.ts#L56), effect 4.1.4), which serves TypeScript's
default parameters, and A is the members, not a union of tags.

A namespace name, or `Self` inside a module, in a type outside R stands for that
module's members, as a type argument or as a whole type: `Layer<Sql, never, PostStore>` needs Sql and gives PostStore's
members, and `Layer<never, never, Self>` gives this module's members ([self](#self)). A
type of the same name wins ([namespace shares type
name](#namespace-shares-type-name)). In R the name is the module's label, as in an
Effect. `Ns.layer`, the default layer of a resource module, is `Layer<R, E, Ns>`, where R
is what its build steps read and E is what they may fail with. `quill/layer` makes the
others:

- `succeed : a -> Layer<never, never, a>` gives members that need no build, as
  `Layer.succeed({ local: ignored -> ok(zone) })` in `quill/time`'s `testLayer`.
- `effect : Effect<r, e, a> -> Layer<r, e, a>` runs a build each time a provide builds
  the layer, as `Layer.effect(setup(10))`, where `setup` is an
  `Effect<never, never, Counter>` that makes a Ref and gives the members that read it
  (`regress/layer-effect-accepted.quill`).
- `fresh` and `lazy` take a Layer and give one ([build strategies](#build-strategies)).

`succeed` and `effect` are Effect's `Layer.succeed(tag, value)` and
`Layer.effect(tag, build)` ([`Layer.ts`](https://github.com/Effect-TS/effect/blob/effect%404.1.4/packages/effect/src/Layer.ts#L827) and
[line 1039](https://github.com/Effect-TS/effect/blob/effect%404.1.4/packages/effect/src/Layer.ts#L1039), effect 4.1.4) without the tag, because a provide key
names the label a layer supplies ([provide a module](#provide-a-module)). Everything a
layer needs, a module or a host capability, is in R. `provide` discharges what its keys
give and leaves the rest in its own R.

A layer of services, under a lower-case key, is still `Effect<Needs, e, { Provides }>`:
its value is a record keyed by the services it gives. It goes with the service
declaration.

**Stated cost.** A fake does not say which module it supplies: `Layer.succeed({ bump:
... })` holds no label, so a missing member is reported at the provide key, not at the
fake. A fake written at a provide key is checked against that key's surface
([expected type into a call](#expected-type-into-a-call)). `effect` is the identity in the runtime, so each use costs a call. A value is a
layer or an Effect, never both; no program needs both. **Measured 2026-11-26** with
`wc -c` on the unminified JavaScript of the six regress mains whose output changed,
against the record form: each default layer is label length + 8 bytes shorter (37
bytes for a module whose label is `resource-module-counter.quill`), each provide key
label length + 4 bytes shorter (33 bytes for that label), and each build makes one
object fewer. A hand-written layer is longer: `quill/env.js` grows by 27 bytes, because
`testLayer` imports `succeed` from `quill/layer.js` (334 bytes), which the program then
also emits. A bundler drops both when no test reads `testLayer` ([self](#self)).

<a id="expected-type-into-a-call"></a>

### A call's expected type gives its arguments their expected types

Where a call has an expected type (a binding's signature, a record field's type, a
provide key), the checker unifies the callee's result with it before it infers each
argument, reads the parameter's type under that unification, and undoes the
unification. The argument is inferred against what it reads, and the call keeps the type
its arguments give it, which then meets the expected type by the subtype rule as any
value does. This is local type inference, where the expected type picks the callee's type
arguments (Pierce and Turner, ["Local type
inference"](https://doi.org/10.1145/345099.345100), TOPLAS 2000), and the hint is a
contextual type, as in TypeScript, not a binding the call keeps.

So `Layer.succeed({ ... })` and `Layer.effect({ db <- Sql; ok({ ... }) })` under
`Layer<…, Self>` check their record against the module's surface: each lambda takes its
parameter types and its `requires` clause from the member's signature, and a member whose
signature states a result fact must prove it. A capital key of a provide's record
literal gives its value the expected type `Layer<_, _, M>`, with M the surface of the
key's module, so `provide { PostStore: Layer.succeed({ ... }) }` needs no typed binding
for the fake. A value-passing call is one whose type is `a -> F<…, a>` or
`F<…, a> -> G<…, a>` with no constraints (`ok`, `Layer.succeed`, `Layer.effect`). By
parametricity it returns the value it is given (Wadler, ["Theorems for
free!"](https://doi.org/10.1145/99370.99404), FPCA 1989), so `assume` looks through it:
`assume postgres : Layer<Sql, never, Self> = Layer.effect({ ... })` lists one obligation
for each member the build's record cannot prove, as an assumed Effect does
([#assume](#assume)).

Three details hold the rule to what the argument shows:

1. **An Effect or a Layer unifies only its value.** The requirement and error rows of a
   step are composed into its block's rows ([#e-scoped-labels](#e-scoped-labels)), not
   equal to them, so unifying them would bind a label row that the rest of the block
   extends.
2. **An expected type that is still a variable says nothing**, and the parameter is the
   argument's expected type.
3. **The Host mark of the value is kept** ([#foreign-host-type](#foreign-host-type)). A
   checked lambda's result and a literal's part take their expected type with the Host
   mark of the value carried onto it (`types.CarryHost`), so a Host function that
   `sync(() -> makeParse(()))` passes on stays marked under `parse : string -> int`.

**Stated cost.** A mismatch moves from the binding into the argument. Under
`bad : Option<string>`, `Array.get([1, 2], 0)` is reported at `1` and `2`, with the
clause "get expects Array<string> for argument 1 to give Option<string>", and under
`bad : Array<string>`, `Array.map([1, 2], x -> x + 1)` is reported at the lambda's
body. This is the trade-off of check mode in bidirectional typing (Dunfield and
Krishnaswami, ["Bidirectional typing"](https://arxiv.org/abs/1908.05839)).

<a id="layer-wiring"></a>

### Layers are wired by label and built once per provide

Services are built once, and a user does not manage that. The checker builds the
dependency graph from what each layer needs and provides. The runtime builds the
services in dependency order and releases each one with the scope of its provide. A
missing service, two layers that give one service, and a cycle are compile errors that
name the service. Source: ZIO 2's `provide`, which is a macro there and a checker rule
here.

<a id="provide-over-records"></a>

### Provide works over records

`provide <record> in <effect>`:

    appLayers = { dbLayer, usersLayer, ordersLayer }
    main = provide appLayers in server
    testMain = provide { ...appLayers, dbLayer: fakeDb } in server

Substitution in tests needs the set of layers to be a value, as ZIO 2's `provide`
takes its layers as values. Wiring by label is a
checker rule whatever the syntax, so a special form is honest about being special.

<a id="record-update"></a>Record update is `{ ...base, f: e }` or `{ ...base, ...other }`. An update replaces
fields that exist and may change their type. It does not add a field, as in
PureScript's record update. In the second form, `other` is a record whose fields are a
subset of the base's, and each one replaces the base's field of that name; a field the
base lacks is refused, as in the first form. A closed row emits an explicit literal,
`{ a: base.a, b: base.b, f: e }`, with one shape and no iteration over properties; the
second form binds `other` once and reads each of its fields. Only
an open row copies.

A base of a named record type T, a `type` with one constructor whose payload is a record
(`type Post = { id: int, body: string }` included), gives a value of T built with T's
constructor, in the same explicit-literal form. The base is bound once and each field
that is not updated is read from it. Each updated field is checked against the type T
declares for it, with T's type parameters instantiated afresh for the result, so a
`Box<int>` updated at its `a`-typed field may give a `Box<string>`, as in Haskell's
record update, and a field whose declared type names no parameter keeps its type. In the
second form `other` is a named record or a structural record, and its fields must be a
subset of T's. A type with several constructors has no record update and is refused, since
its fields differ by case. Prior art: OCaml `{ p with f = e }`, Rust `T { f, ..p }`,
[Haskell's record update](https://www.haskell.org/onlinereport/haskell2010/haskellch3.html#x8-490003.15).

<a id="service-keys"></a>

### A module label's runtime key comes from the module's identity

No program writes a string key, as Effect's Context makes programs do. The label is the
module's identity ([module label](#module-label)), so the key cannot be written wrong.
In the emitted JavaScript the key is the module's output path, relative to the output
root, such as `store/posts.quill`: two modules with one base name in two directories get
two keys, and the key holds no directory of the machine that built it. A service label
is its own key.

<a id="capability-record-surface"></a>

### A capability holds a record surface

A row entry's value is a record of functions:
`{ file: { readFile: string -> bytes, sizeOf: bytes -> int } }`. For a module label the
record holds the module's members ([resource modules](#resource-modules)). A host provides
a coherent surface, and adding a function does not add a capability.

<a id="resource-modules"></a>
<a id="services"></a>

### A module that touches the host or holds state is its own service

    -- quill/clock: a resource module. Its body is the default layer.
    import runtime { Now : unit -> Effect<never, never, int>, Sleep : int -> Effect<never, never, unit> }
    pub now = (u) -> Now(u)
    pub sleep = (ms) -> Sleep(ms)

    -- a caller
    import "quill/clock" as Clock
    stamp = (u) -> Clock.now(u)          -- Effect<Clock, never, int>

**Provisional. UNVALIDATED:** the checker and the emitter build this form, and a test
program of four modules runs it under node (`TestResourceModulesRunUnderNode`), but no
real program is written in it yet. The standard library's `quill/clock`,
`quill/test_clock`, `quill/env`, `quill/http`, `quill/time`, `quill/process`,
`quill/console` and `quill/test_console` are in this form, and their tests pass. Moving
`program/posts` and `program/tasks` to module form validates this entry or changes it
([a requirement is provisional](#a-requirement-is-provisional-until-a-program-has-measured-it)).

A function that touches the host or reads module state is a member of its module's
service. The module is the service, its body is the default layer, and host authority
shows in R. So the type of a program lists everything the program can reach.

1. <a id="module-members"></a>**The checker infers which exports are members.** An
   export is a member when it touches a foreign import or reads module state (item 3),
   directly or through a private function of its module. To touch a foreign import is
   to call or read a member of an `import foreign` block, or of an `import runtime`
   block, that is not marked `pure` (item 6). The block can be the module's own or a
   `pub` block it imports ([foreign export](#foreign-export)). A module with a member or
   a build step (item 3) is a resource module, and no top-level value makes one any
   other way (grammar.md S35). A member returns an Effect (grammar.md S31), and a member
   that calls a host function enters Effect through `sync` or `trySync` ([entry
   forms](#effect-members)), so every member call has an R for the label to sit in. A
   pure export stays a direct call with nothing in R, so the emitter can inline it.
   <a id="over-label"></a>A value that reaches its own module only through the
   module's public members, directly or through another such value, is not a member:
   it is a value over the label. It calls those members through the module's own
   label, so `Self` is in its R, and it is not part of the surface. `run` in
   `quill/process` calls `spawn` and `Clock.sleep`, so its R is `Self | Clock`, and a
   fake that supplies `spawn` alone runs the real `run`. The split is inferred, and no
   signature states it. A build step calls the members directly, because the build
   makes the label: a build step that reads a value over the label is refused
   (grammar.md S36). A member that reads one is refused too, because the surface it
   would read holds it (S15). A member reads the labels of its calls when it runs
   ([build captures](#build-captures)), so `twice`, which calls `tick` twice, where
   `tick` calls `Clock.now`, has R `Self | Clock`, and an importer that imports the
   module as `Tick` reads `Tick.twice` at `Tick | Clock`. The module's own `main`
   supplies the label from the build it runs (item 3), with the members of that build
   as they are, so the label leaves main's R and nothing takes its place. A runner's
   [entry](#run-entry) supplies the label in the same way. A module's own test calls
   every pub member through the label, as a value over the label does, so `Self` stays
   in the test's R ([tests](#test-is-an-effect)).
   Nothing in the source marks a member, because a written mark is a promise that the
   checker would then have to check against the body ([rows are
   inferred](#rows-are-inferred)).
2. <a id="module-label"></a>**A resource module has one label, its identity, and a file
   writes it by the namespace name it imports the module under, or as `Self` inside
   the module.** The checker keys the label by the module's resolved path ([module
   paths](#module-paths)), so no module declares its label. After `import "quill/clock"
   as Clock` a file writes `Effect<Clock, never, int>`, `Layer<never, never, Clock>` and
   `provide { Clock: fake } in body`; after `import "./b/store.quill" as Replica` it
   writes `Replica`. To write a
   module in a signature, a file imports it `as Ns`. Rows compare labels by identity:
   two files that import one module as `Clock` and as `C` write one label, and two
   modules whose files are both named `store` are two labels. An inferred R prints each
   module under the printing file's namespace name ([R is written as a
   union](#r-is-written-as-a-union)). A call of a member from another module puts the label
   in the caller's R. The entry for the label holds the module's [record
   surface](#capability-record-surface), which is the members' signatures, facts
   included. A member and a build step call their own module's members directly, with
   no label; a [value over the label](#over-label) calls them through it. A member is
   polymorphic as a top-level function is: a type variable in its signature belongs to
   that member alone, and a call instantiates only the member it selects. A member whose
   result is `Effect<r, …>` puts its own requirement beside the label in the caller's R
   ([js-error](#js-error)). A layer that supplies the module supplies members at least as
   general as the signatures, so a `wrap` of `int -> Array<int>` does not supply
   `a -> Array<a>`.

   <a id="self"></a>**Inside a module, `Self` names the module** in a type: in R it is
   the module's label, `Effect<Self, never, int>`, and as another type argument it is
   the module's members, `Layer<never, never, Self>` ([layer type](#layer-type)). So a
   layer that supplies the module stays in the module it supplies, as `testLayer(vars)` in `quill/env` and a production layer function such
   as `postgres(url)` do, and its type says that it gives the whole surface. From
   outside, `Self` is the module itself, and prints under the importer's name for it:
   after `import "quill/env" as Env`, `Env.testLayer(vars)` has type
   `Layer<never, never, Env>`, and `provide { Env: Env.testLayer(vars) }` supplies
   it. `Self` is a reserved name, valid only in a type, as a provide key and in
   `Self.layer`, the module's own default layer, which a test of the module provides as
   an importer provides `Ns.layer` ([tests](#test-is-an-effect)). So it is never a
   value alone, a namespace or an imported name (grammar.md P19s), and a module with no member
   has no label to write (S15). A module does not read its own label whole: a [value
   over the label](#over-label) reads only its members, and an importer reads the
   module whole with `name <- Ns` ([build captures](#build-captures)). The surface that `Self` stands for is
   the members, which member inference finds once their bodies are typed, so the
   checker types a value whose signature writes `Self`, each value over the label,
   and each value that reads one of these after every other value of the module. Such a
   value cannot be a member: the surface it reads would hold it. Prior art: Effect writes a layer on its tag class, as in
   `static layer = Layer.effect(this, ...)` and `Effect.Service<Self>()`
   ([Effect](https://github.com/Effect-TS/effect)), where `this` and `Self` name
   the service the class declares. **Measured, 2026-11-26:** a test layer in a production
   module costs a bundled program nothing. A program that imports `quill/env` and calls
   `Env.get`, built by `quill build` and bundled by `bun build --minify --target=node`
   (bun 1.4.5), is 17,428 bytes (5,813 at `gzip -9 -n`) with `testLayer` and 17,424
   (5,818) without it. bun drops the unused `testLayer` and its import of
   `quill/layer`, and the 4 bytes are the minifier joining declarations differently.
   Unbundled, `testLayer` and its import add 247 bytes to `quill/env.js`. A heavy test layer moves to a sibling file only if a measurement
   shows a bundler keeping it.
3. <a id="memoized-defaults"></a>**The module body is the default layer, and a builder
   builds it once, before its body.** A module's build steps are its build, and what
   they make is module state. The build runs once per builder, and every member reads
   what it made, so `entries <- ok(Ref.new([]))` gives every member one Ref. <a
   id="build-steps"></a>A build step is a top-level `name <- effect`. It runs the Effect
   when the module builds and binds its value. The error of a step enters the E of the
   builder (item 4), and a step makes its module a resource module. `name = e` keeps its
   meaning: when `e` is an Effect, the binding is that Effect value and runs nothing.
   Only a build step makes module state. A top-level value that is not a function, and
   whose evaluation uses a Ref or a Map (the two mutable core types), calls a foreign
   member not marked `pure`, or reads a build step, is refused, exported or not
   (grammar.md S35): write `cell <- ok(Ref.new(0))` for `cell = Ref.new(0)`, and `sum <-
   sync(() -> add(2, 3))` for `sum = add(2, 3)`. So no top-level value runs the host or
   makes state without `<-`, and a module holds no hidden top-level state: a program
   that needs state writes a resource module. A top-level do block of type Effect, such
   as a layer, runs none of its steps when it is bound, so it is a constant; a do block
   of another monad runs its first step when it is evaluated, and the checker tells the
   two apart by the block's type. A build step is never exported: module state is
   reached only through members, which close over the build, and the parser refuses `pub
   name <- e` (grammar.md P17i). A build step runs on each build, so a `fresh(M.layer)` build
   makes new module state. Every other top-level value is a constant, evaluated once
   when the module loads and shared by every build. A top-level layer such as `fixed =
   Env.testLayer(vars)`, which item 9 passes to a provide, is a constant: to bind a
   layer makes an Effect value and runs nothing. The split is written: `<-` marks each
   build step. A builder builds the defaults that its body needs: `main` builds once per
   run each label that is left in its body's R after every provide, a `provide` builds
   the modules it is given ([layer wiring](#layer-wiring)), and each `test` builds its
   own, so two tests share no state
   ([tests](#tests)). A module's own `main` is a builder of that module: it builds its
   default before its body, and its direct calls of the members read that build. A
   [value over the label](#over-label) that main calls reads the same build, because
   main supplies its own label from it. A runner that runs another value of the module
   by name builds it as `main` does ([run entry](#run-entry)). A module whose members
   have no default cannot call them from its own `main`. A module's own test reads the
   module as an importer does ([tests](#test-is-an-effect)), so the module's default is
   one more default the test builds, or a provide supplies. By default a build is eager: the builder builds every default in
   its R before its body starts, in dependency order, as Effect's `provide` builds a
   layer before the effect it provides runs, and releases each build in reverse order
   when its body ends. So no read waits on an eager build, and a reader owns no part of
   one: to interrupt a reader neither releases nor rebuilds the build. Code inside the
   builder shares its builds, as the handlers of `program/posts` share one store; the
   MemoMap in Effect's Layer.ts builds a layer once in the same way, however many
   dependents share it. **Stated cost:** an eager default is built when its label is
   in the builder's R, also when the branch that reads it does not run.
   <a id="build-strategies"></a>Another strategy is a layer function over a module,
   given to a provide. `quill/layer` has two. `fresh(M.layer)` is a layer that no provide
   shares, so each key it is given under is a build of its own, as Effect's
   `Layer.fresh` builds its layer with a new MemoMap. `lazy(M.layer)` builds `M` at the
   first read of its label: the provide builds nothing for it before the body, and the
   first member call, or the first build step that reads it as `name <- M` ([build
   captures](#build-captures)), builds it in the provide's Scope, under the provide's
   services. Every later read, and every read that arrives while the build runs, waits
   on that one build, and the release runs when the provide's body ends. Effect's
   `Context.Reference` computes its default "lazily and cached on the reference" in the
   same way. Effect's `Layer.suspend` is not this strategy: it only delays the choice
   of a layer, and its provide still builds that layer before the body. `lazy` takes
   only a module whose build cannot fail ([build failure](#build-failure)). The tests
   of `program/signup` use both strategies. **Stated cost, measured 2026-11-22:** a
   service read checks whether the provided value is a lazy cell, and a provide of more
   than one layer builds through a memo. `bench/interleaved-runtime.mjs` gives 35.20 ms
   for 100,000 service reads against 35.41 ms before (9 samples, ranges 28.50–41.88 and
   28.27–46.20 ms), so no cost shows. Over the 20 programs under `examples/` and
   `program/` with a `main`, bundled by `bun build --minify --target=node` (bun 1.4.5),
   the total grows by 2,166 bytes to 341,121 (0.64%; 853 to 114,206 at `gzip -9 -n`):
   150 to 152 bytes for each program that reads a service, which bundles the lazy cell,
   338 for `program/posts`, which also has a provide of several layers, and 0 to 5 for
   the rest. A keyed `LayerMap` waits for a program that
   needs one ([layer resources](#layer-resources)). Sources:
   [`Layer.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Layer.ts) (`fresh`, `suspend`, `MemoMap`) and
   [`Context.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Context.ts) (`Reference`), Effect 4.0.2, revision f9f7a5a.
4. <a id="build-failure"></a>**A build may hold a resource and may fail, and its error
   belongs to the builder.** A build step may call `acquireRelease`, and the release
   runs when the builder's body ends. A build step may fail, and its error enters the E
   of the builder: `main`, the `provide` that builds the module, or the test. It never
   enters the E of a member call. So `lazy(M.layer)` takes only a module whose build cannot
   fail, whose layer's E is `never`: a lazy build runs at a read in the middle of the
   body, where a failure belongs to neither the read nor the provide, and the checker
   refuses any other module. A setup that may fail and that a module wants to put off
   stays in the module as a cached effect: a build step holds `setup <-
   cached(connect(url))`, with `cached` from `quill/resource`, and each member that
   needs it runs `setup`. The first run does the setup; every later run, and every run
   that arrives while it runs, answers with the same exit, a failure included; and the
   member's E holds the error, where the caller handles it. `cached` translates
   Effect's `Effect.cached` ([`internal/effect.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/internal/effect.ts), Effect
   4.0.2, revision f9f7a5a) with no time to live, and `program/signup`'s Directory
   uses it. A default that can fail under `main` puts its error in main's E, so
   [S4](#main-error-row-empty) makes the author handle it: the author provides the
   module inside a `match` that handles the error. A test's E is any row (grammar.md
   S24). Effect's `Layer.effect` types a layer's failure at the same place, in the
   error of the effect that provides the layer.
5. <a id="build-captures"></a>**A call reads its labels when it runs, and a build step
   reads a module once.** A member that calls `Clock.now` reads Clock when the call
   runs, so Clock is in the member's R and in the R of each caller, in the module and
   in every importer. A provide around any caller reaches the call: an importer that
   calls `Tick.tick` inside a provide of a test clock runs `tick` on the test clock. A
   module that wants a dependency fixed when it is built reads it in a build step.
   `clock <- Clock` reads the provided module once, at build, and binds its surface;
   members call `clock.now(())`, and Clock leaves their R and stays in the R of the
   build, where the builder supplies it. A namespace used as a value is this read in
   every position ([namespace imports](#namespace-imports)). So the author chooses for
   each dependency: a call that reads it where it runs, or a build step that reads it
   once. `quill/process` reads Clock where `run` runs; `program/signup`'s Directory
   reads its Source in a build step, and SlowSource reads its Clock there. A layer gets
   the build-step shape when it calls a dependency's members while it builds and its
   members close over the answers: `serverLayer` reads `config`'s port when it builds,
   and a caller of `server.describe` needs only `server`. Prior art: the first two of
   ZIO's three laws keep a service's own dependencies out of its interface and pass
   them to its constructor, and the third lets business logic read services from the
   environment ([The Three Laws of ZIO
   Environment](https://zio.dev/reference/service-pattern/the-three-laws-of-zio-environment));
   a build step is the constructor, and a call is the business logic. Effect reads a
   service in a layer's build with `yield* Clock`
   ([effect-smol](https://github.com/Effect-TS/effect-smol)). A module tests the read
   on a test clock by providing itself and the clock together, in its own file as
   `provide { Self: Self.layer, Clock: TestClock.layer } in stamp(())`, or from an
   importer as `regress/module-build-step-accepted.quill` does. The provide builds the
   module under its other keys ([layer wiring](#layer-wiring)), as Effect writes
   `TickLive.pipe(Layer.provide(TestClock))`.
6. <a id="foreign-is-authority"></a>**Every foreign import in user code is authority.**
   A user module that touches a foreign import is a resource module, so its label in R
   says that the program reaches the host through it. Only the compiler's own
   `quill/<name>` modules may mark a foreign or runtime member `pure` (grammar.md P19q,
   S30). A `pure` member reaches no host and
   no state outside the call, so to touch it does not make a function a member: the
   operations on a Ref that a function makes for itself are `pure`. A user module cannot
   write `pure`, because the claim that a host call holds no authority is the authority
   that the mark would hide. **Stated cost:** a
   user module that binds `Math.cosh` is a resource module too, and a program that calls
   it needs a grant for that module. Wyvern makes the same split between pure modules and
   resource modules, and has its type system identify "which objects provide
   capabilities to sensitive resources" (Melicher et al.); Quill infers the split from
   the body instead of a declaration.
7. <a id="host-contract"></a>**The host contract is a grant list, one entry for each
   module.** A module takes its authority from the host when its default touches a
   foreign import, or when it has a member with no body (item 8). The label of such a
   module that is left in main's R is a contract entry. The embedding program passes a
   grant list that names each module it allows, by identity, with an implementation for
   each module that has no default. The checker reads a grant list too, and refuses a
   program whose contract names a module that the list does not grant. So an embedder
   that allows only `quill/console` refuses a snippet that needs more, before the
   snippet runs. A run whose grant list lacks a contract module fails at start, and the
   failure names every missing module. The contract comes from the R of `main` alone,
   and no module declares it, because a module cannot know which program it ends up in.
   **Unsourced:** the grant list of a build that names none; a server build that grants
   every module would keep today's programs as they are.
8. <a id="bodiless-member"></a>**A `pub` signature with no body is a member with no
   default.** `pub send : Request -> Effect<never, (RequestFailed), Response>` with no
   binding (grammar.md P17a) declares a member that only a provide or the host supplies.
   A private signature with no binding is refused (grammar.md S32): no provide or host
   can reach a private name, so nothing could supply it.
   A module with such a member has no default layer, because a label is supplied whole:
   one layer gives every member of the module. Quill has no service declaration. A
   signature already states a member's surface, and a second form for the same surface
   is a second concept with nothing of its own to say. Backpack's signatures are the
   same idea: a module that states types and no implementations, which linking fills.
9. <a id="provide-a-module"></a>**A capital key in a provide names the label it
   supplies, and its value is the layer that supplies it.** In `provide { Clock:
   TestClock.layer } in body`, the key names the label, Clock, and the value is
   TestClock's default layer, which the compiler makes from the module body
   ([namespace imports](#namespace-imports)). The value is a Layer ([layer
   type](#layer-type)). A namespace alone is a read of the provided module, an Effect,
   so it does not unify with a Layer, and the message names `TestClock.layer`
   (grammar.md S18). The Layer's A is the members it gives, and the checker matches them
   against the label's signatures, facts included, so a test module that breaks a
   member's result fact is refused. The value may hold more members than the label
   (width): TestClock has `adjust` and `setTime` beside Clock's `now` and `sleep`. A
   Layer gives one module, so a lower-case key, which takes a layer of services and
   supplies every service its record holds, refuses a module and names the capital key
   to write (grammar.md S18). One provide builds each layer value
   once, however many labels it supplies: `provide { Clock: TestClock.layer, TestClock:
   TestClock.layer } in body` gives the body one test clock, which its `Clock.sleep` and its
   `TestClock.adjust` both read. The run keys each build by the layer value, as the
   MemoMap of Effect's [`Layer.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Layer.ts) (Effect 4.0.2, revision f9f7a5a) keys
   a build by the layer's reference. So two keys share a build when their values are
   one value, `M.layer` or a named layer such as `x = TestClock.layer`, and two calls
   of a layer function, such as `memoryStore(a)` under two keys, are two values and two
   builds. A provide makes one memo for each run of it, so two runs share nothing. A
   provide builds each module it names with its other keys in force, eagerly or
   lazily, so `provide { Tick: Tick.layer, Clock: TestClock.layer, TestClock:
   TestClock.layer }` builds Tick on the test clock.
   <a id="unread-key"></a>A key that neither the body's R nor another key's layer
   reads supplies nothing, and the checker refuses it (grammar.md S18). The message
   names where the label was read instead: in the build of a module that the body reads
   and the provide does not name, which its builder builds outside the provide, or in
   this module's own build, which runs before the body. A tail of the body's R is not a
   read: a provide passes the tail through and supplies no label to it. A value wider
   than the label's surface stays allowed, because the rule is about keys. ZIO 2's
   `provide` macro reports an unused layer at compile time as a warning ([automatic
   layer construction](https://zio.dev/reference/di/automatic-layer-construction),
   [ZIO environment, episode
   3](https://softwaremill.com/zio-environment-episode-3/)). Quill refuses it, because
   a fake that reaches nothing makes a test that checks nothing. Code reads a provided
   module through its members, or whole with `name <- Ns` ([build
   captures](#build-captures)). An implementation that takes
   arguments is a layer function, `memoryStore(fixture)`. Two instances of one
   implementation, such as two pools, are two thin modules, each a file whose body
   builds one instance. Quill has no functors:
   a module is not a function of other modules. Backpack fills a signature by linking
   packages, with "explicit interfaces and recursive linking", which is a second
   language over modules; a layer function is an
   ordinary function, and a thin file covers each fixed instance.
10. <a id="defaults-stay-in-r"></a>**A label stays in R when a default supplies it.**
    Quill's type says that the code reads the clock. Effect's `Context.Reference` never
    appears in R.
11. <a id="provided-default-calls"></a>**A member call is a service call until a
    measurement says otherwise.** When `main` builds a module's own default, each call
    of its members could be a direct call. [Speed and size first](#speed-and-size-first)
    asks for that, so the cost of the service call against a direct call is measured
    on `bench/` and `program/posts` before the emitter specialises it. **Unsourced**
    until that measurement exists.
12. <a id="run-entry"></a>**A runner runs any entry with the defaults its run reads
    built, as `$run` runs main.** An entry is `main`, or a value of the module that is
    an Effect and needs no dictionary. The checker lists each entry
    (`Program.Entries`) with the labels its run reads: the binding's R, the build's R
    when the run builds the module. A run that supplies the module's own label
    ([over-label](#over-label)) supplies the members as they are, so the labels they
    read are already in the binding's R. The binding's own type does not change, because importers and tools read it. Every
    module exports `$entry(name)`. It gives the entry's Effect with each default in that
    list built first, and `$run` runs `$entry("main")`, so main and every other entry
    are built by the same emitted code. An entry that the build makes is a pick of a
    fresh build; an entry that supplies its own label outside the build builds the
    module and supplies the label with that build's members as they are. For a name that is not an entry, `$entry` gives `undefined`. The
    runner does not build defaults: the emitter is the one place that knows which
    defaults a run reads. The playground's picker lists the bindings that inspection
    marks `runnable`, which are the entries. `$entry` does not check the [host
    contract](#host-contract): the runner supplies the host from its recorded stubs,
    and a label that they lack shows as a lookup fault in the run; `$run` checks it.
    One build shape serves production and the runner. **Stated cost:** over the 20
    programs under `examples/` and `program/` with a `main` that `quill build` accepts
    and `bun build --minify --target=node` (bun 1.4.5) bundles with the runtime,
    `$entry` adds 1,428 bytes to 337,527 (0.42%; 553 to 112,800 at `gzip -9 -n`), 68 to
    93 bytes for each program. Unbundled, all their emitted modules grow by 2,642 bytes
    to 79,081. A module with no entry exports `function $entry() {}`.

Prior art. Wyvern's modules are "first-class, statically typed capabilities", and a
module's authority shows in its interface, so a reader can examine "the capabilities
passed into and out of a module based only on the module's interface" (Melicher, Shi,
Potanin, Aldrich, ["A Capability-Based Module System for Authority
Control"](https://doi.org/10.4230/LIPIcs.ECOOP.2017.20), ECOOP 2017). Backpack gives
Haskell signatures with no implementation that a package fills, and checks each module
against its interfaces (Kilpatrick, Dreyer, Peyton Jones, Marlow, ["Backpack:
Retrofitting Haskell with Interfaces"](https://plv.mpi-sws.org/backpack/), POPL 2014).
Newspeak has "no static state … nor is there a global namespace": a module is an object
made from its definition, and it can hold state ([Bracha et al., "Modules as Objects in
Newspeak"](https://bracha.org/newspeak-modules.pdf), ECOOP 2010). Effect's
[`Effect.Service`](https://github.com/Effect-TS/effect) declares a service and its
default layer in one definition, which is the four parts Quill's capabilities write by
hand.

<a id="clock-capability"></a>

### Time is a clock capability

`now`, `sleep` and timeouts need `Clock` in R. `stdlib/clock.quill` (`quill/clock`) is a
module with two members,

    pub now : unit -> Effect<never, never, int>
    pub sleep : int -> Effect<never, never, unit>

with time in integer milliseconds since the epoch. A `sleep` of 0 or less completes at
once. A program imports the module as `import "quill/clock" as Clock` and writes
`Clock.now(())`. The module's body is its [default](#memoized-defaults), so a program
that provides nothing reads the host's time.

1. **The real clock is the module's default** ([resource modules](#resource-modules)):
   its members call two runtime members, `Now` and `Sleep`. `Sleep` is a runtime effect
   member that sets a timer in its registration and clears it in its cleanup, so an
   interrupt cancels the timer. A Promise returned from a plain service member cannot
   cancel its timer, because an interrupted fiber only stops waiting ([sync or
   async](#sync-or-async)).
2. **The test clock is Quill library code** (`stdlib/test_clock.quill`, `quill/test_clock`)
   over Ref, Deferred and `stdlib/semaphore.quill`. It is a module whose members `now`,
   `sleep`, `adjust` and `setTime` read its own module state, so it supplies two labels:
   `provide { Clock: TestClock.layer, TestClock: TestClock.layer } in body` builds one clock at time
   0 for both ([provide a module](#provide-a-module)).
   `sleep` registers a latch at `now + ms`, and a sleeper that is interrupted removes
   itself from the schedule. `adjust(ms)` and `setTime(t)` hold a one-permit semaphore,
   so concurrent calls wake sleepers in one total order. Each first waits with `Settle`,
   then takes sleepers in `(deadline, registration order)` order, sets `now` to the
   deadline, completes the latch, and settles again.
3. **`Settle` waits for quiescence, which means no runnable fiber.** The scheduler wakes
   settlers only when its queue is empty, and wakes one settler per pass, then drains the
   queue again before it wakes the next or reports idle. Waking all at once would let a
   second settler run while the first still forks fibers. A fiber that a woken sleeper
   forked has therefore registered its own sleep before the next sleeper wakes. A fiber
   parked on a host operation is not runnable, so quiescence says nothing of it: a test
   that mixes this clock with a real Promise or a real timer cannot assume `adjust`
   waited for it. `YieldNow` re-queues the calling fiber behind the queued ones and
   orders two ready fibers.
4. **A sleeper no `adjust` wakes is a reported deadlock only when nothing else is
   outstanding.** A latch is a machine wait. The run reports `PARKED_FOREVER` when main
   has not finished, nothing is runnable, no settler waits and no host operation is
   outstanding; with a host operation outstanding the run waits. A lone settler is woken,
   not parked forever. Effect's TestClock instead logs a warning after one real second.
5. **A test provides the host clock by name.** A test builds no default that reaches the
   host (grammar.md S24), so a host test writes `provide { Clock: Clock.layer }`, as
   `stdlib/process_host_test.quill` does. `runtime/js/clock.test.js` covers `Now` and
   `Sleep` with stubbed timers, and the cross-module default is covered by an emit test.

Sources: Effect's [`TestClock.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/testing/TestClock.ts)
and [`Semaphore.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Semaphore.ts)
(Effect 4.0.2, revision f9f7a5a), adapted in `stdlib/test_clock.quill` and
`stdlib/semaphore.quill`; `adjust`'s wake order and the settle after each wake are
taken from the first. Quill's quiescence wait replaces its single `yieldNow`, which
does not reach a descendant that a woken fiber forks.
**Unsourced.** No program uses `sleep` yet; the first program with an idle timeout
shows whether integer milliseconds are enough or a duration type is wanted.

<a id="time"></a>

### Dates, instants and zones: `quill/time`

**Provisional.** One program reads it (`program/tasks`), and none reads the host zone at
run time yet ([a requirement is provisional](#a-requirement-is-provisional-until-a-program-has-measured-it)).
`stdlib/time.quill` is the module `quill/time`. It answers one question: which calendar
day is it, for a person in a zone, and what is the day after it?

1. **Three kinds of value, as both prior libraries keep them apart.** An *instant* is an
   `int`, milliseconds since the epoch, as [the clock](#clock-capability) reads it. A
   `Date` is a day on the proleptic Gregorian calendar with no time of day and no zone.
   A `Zone` is a region's rules for turning an instant into a local day. Temporal has
   `Temporal.Instant`, `Temporal.PlainDate` and a time-zone identifier for the three;
   java.time has `Instant`, `LocalDate` and `ZoneId`. Both split them because a
   calendar day has no length in milliseconds: a day is 23, 24 or 25 hours long where a
   zone changes its clocks, so adding days to an instant is a different operation from
   adding days to a date. `plusDays` works on a `Date` only, and a zone never enters
   it.
2. **What each gets right for Quill.**
   - Temporal: the only ambient read is `Temporal.Now.timeZoneId()`; every other
     operation takes the zone as an argument. `quill/time` does the same. `inZone(ms,
     zone)` is pure and takes the zone, and the host zone is the module's one
     member, `local`, below. Temporal also says the offset is a fact the time-zone database
     holds (`getOffsetNanosecondsFor`), not something a library computes.
   - java.time: `LocalDate.toEpochDay` and `ofEpochDay` make a date a count of days from
     1970-01-01, which `Date` holds. `Clock` injection (`Clock.fixed`, `ZoneId.systemDefault`)
     makes the host zone replaceable in a test, which `testLayer` does.
     The proleptic ISO calendar is the one calendar; so is Quill's.
   - Left out, on purpose: time of day, durations, `ZonedDateTime`, other calendars,
     and the conversion from a local date and time back to an instant. That conversion
     has gaps and overlaps where clocks change, and no program here needs it.
     The first program that needs it decides what a gap yields.
3. **`Date` is an opaque type over a day count.** `opaque type Date = Date { days: int }`
   ([opaque types](#opaque-types)). Every `int` is a real day, so no `Date` is
   invalid and `plusDays` has no month or leap year to get wrong. `date(year, month,
   day)` is the one constructor that can refuse (`Option<Date>`), and `yearOf`,
   `monthOf` and `dayOf` read a date back. The cost: a record literal `{ year, month,
   day }` is not a `Date`, and the names are functions, not fields.
4. **Calendar arithmetic is Quill, not the runtime.** `daysFromCivil` and
   `civilFromDays` are Howard Hinnant's
   [days-from-civil and civil-from-days](https://howardhinnant.github.io/date_algorithms.html),
   written in `stdlib/time.quill`, with a floor division, because Quill's `/` truncates
   toward zero ([int division](#int-division)) and a day before 1970 needs the floor. The
   tests compare 7 days with the values `Date.UTC` gives, sweep two spans of 4000 days that cross year 0, the epoch and year 9999 for a round trip, and fail when `floorDiv` is replaced by `/`.
5. **The offset of a zone comes from the host, and it is the only host call.**
   `runtime/js/zone.js` has `ZoneKnown(id)`, `ZoneOffset(id, ms)` and `LocalZone()`,
   over `Intl.DateTimeFormat`, which reads the host's tz database. `ZoneOffset` formats
   the instant in the zone and reads the wall clock back as if it were UTC, so the
   offset has the database's own precision to the second, including the local mean time
   before 1900 and an era before year 1. A formatter takes 70 µs to build and one call
   of `ZoneOffset` takes 7 to 10 µs once it is cached (node, 100,000 calls, 2026-11-19,
   one run), so `inZone` is not for a hot loop. Caching each zone's transitions is the
   fix if a program shows the cost; none does yet
   ([speed and size first](#speed-and-size-first)). A browser host that lacks a zone
   answers `ZoneKnown` false, and a `Zone` can only be made by `utc`, `zoneNamed` or
   the host's own zone, so `ZoneOffset` never sees an unknown identifier.
6. **The host zone is a capability.** `local : unit -> Effect<never, never, Zone>` is
   the module's one member, and its default reads the host's zone, as [the
   clock](#clock-capability) does. The pure exports stay direct calls with nothing in R
   ([module members](#module-members)). A test provides `testLayer(zone)`, as `provide {
   Time: Time.testLayer(kolkata) } in ...` ([Self](#self)), so a test that depends on
   "today" holds on every machine. A test that reads the host's own zone provides the
   default by name, `provide { Time: Time.layer }`, as for the clock;
   `runtime/js/zone.test.js` covers the runtime side. The runtime contract here is those
   unit tests and not `runtime/conformance/cases.json`, as for `Now` and `Sleep`.
7. **`IsoDate` moved here from `program/tasks`.** `type IsoDate = string where s ->
   isCalendarDay(s)` and `isCalendarDay` are `quill/time`'s, and so are the two
   functions that cross between a `Date` and a calendar-day string: `utcDay : IsoDate
   -> Date` and `toIsoDay : Date -> IsoDate`. A refined type is nominal
   ([assume](#assume)): only its declaring module may state it, so the one `assume` that
   a formatted date is a calendar day (`toIsoDay`) lives here and not in each program.
   The limit is stated in the type: `IsoDate` has a four-digit year, so `toIsoDay` is
   right for years 0000 to 9999 and writes an ISO 8601 expanded year (`+010000`) outside
   them, which is not an `IsoDate`. A checked build tests it. `toIsoInstant` writes any
   year in the form JavaScript's `toISOString` does.
8. **Names read under the `Time` namespace.** A file imports the module as
   `import "quill/time" as Time` and writes `Time.inZone` and `Time.utc`
   ([namespace imports](#namespace-imports)). A braced import of `IsoDate` or `Zone`
   beside it keeps a type that recurs bare. No name carries the module as a prefix: the
   member is `Time.local` and its test layer is `Time.testLayer`.
   `program/tasks/entry.quill` keeps its own `isoDate`, `addDays` and `instant`, each a
   one-line call into the module.

**Measured, 2026-11-19.** `quill check program/tasks/entry.quill` printed 7 diagnostics
before (`Zone` undeclared, `Date` unbound four times, `Zone` unbound twice) and none
after, with three assumed obligations listed: `locate`, `check`, and `toIsoDay`, which
replaced entry's own `assume format`. Its tests: 8 of 9 pass. The failing test hits a
separate emitter defect (ts-ea20a6: a rest pattern's binder is dropped when a lambda
in the arm captures it); the `isoDate` and `addDays` tests pass.

Sources: TC39 [Temporal](https://tc39.es/proposal-temporal/docs/) and
[`java.time`](https://docs.oracle.com/en/java/javase/21/docs/api/java.base/java/time/package-summary.html),
for the three-way split, the explicit zone and the injectable clock; Howard Hinnant,
[chrono-Compatible Low-Level Date Algorithms](https://howardhinnant.github.io/date_algorithms.html),
for the day count; ECMA-402's
[`Intl.DateTimeFormat`](https://tc39.es/ecma402/#datetimeformat-objects) for the host's
zone rules. **Unvalidated:** the local-zone capability, because no program has read it
yet; `program/tasks/main.quill` would be the first.

<a id="layer-resources"></a>

### A reference-counted cache holds a layer's build, and a Scope is a value

**Provisional. UNVALIDATED:** no program in `program/` needs a keyed or refreshable
cache. A multi-tenant program, with one pool or file handle per key and an idle
timeout, would validate or remove this entry
([a requirement is provisional](#a-requirement-is-provisional-until-a-program-has-measured-it)).

1. **A Scope is an explicit handle, and it is not in R.** The standard library exposes
   make, close, run-in-scope, add-finalizer and fork-in on a `Scope` value, and a
   bracket, `usingScope`. Like `scoped` and `acquireRelease`, these leave R unchanged:
   the run installs a root Scope, so an ambient scope always exists, and a borrow made
   there lasts until `main` ends without the type saying so. Closing a scope runs its
   finalizers. The types do not stop later use of a value that escaped the scope, and a
   finalizer added to a closed scope runs at once. A scope made by hand is attached to
   nothing and is not closed when `main` ends, so the code that makes it closes it on
   every exit. **Unsourced:** whether a Scope should appear in R; Effect's `Scope.Scope`
   does. A program that leaks a root-scope borrow would show it.
2. **One cache, `RcMap<k, a, e>`.** `get(map, key)` borrows the entry for a key in the
   ambient scope: the first borrower builds it, concurrent borrowers share the build,
   and each borrower's scope close drops one reference. An entry has an idle policy,
   `Release | After { millis } | Forever`: at the last release it closes at once, after
   the delay, or never. `invalidate` detaches an entry; borrowers keep it valid, and the
   last release closes it. `RcRef` is an `RcMap` with the key fixed to `unit`; the two
   state machines have the same observable behaviour for zero, finite and infinite idle
   time, invalidation, shared first build, and close of the owner.
3. **The idle timer is one fiber per idle entry.** A borrow does not cancel it. At each
   pass it sleeps a positive remainder, or, when the deadline has passed, closes the
   entry if nobody borrows it and the entry is still attached, or ends if somebody does.
   It clears its own record in the step that decides, and the next release that brings
   the count to zero starts a new one with a deadline counted from that release.
4. **The cache runs under the services of `make`.** `make` keeps the lookup's
   requirements in its own R, captures the services in force, and runs every lookup and
   the idle timer under them. `get` has an empty R. A shared build therefore does not
   depend on which borrower arrived first. Effect overlays the first borrower's services
   on the make-time ones.
5. **A layer's build is an effect, so a `LayerMap` is an `RcMap` of layer results.**
   Effect's `contextEffect(key)` (an effect) is `use`, and its `get(key)` (a layer) is
   `effect(use(key))` with `effect` from `quill/layer` ([layer type](#layer-type)).
   A module takes no type parameters, so a program writes a thin module whose members
   are `use`, `useOption` and `invalidate` over one map, and `surface(map)` builds the
   value. A layer makes the map and provides it; the map closes with the `provide` that
   built it. `LayerRef` is the same over `RcRef`.
6. **A preload is a second step, and its error belongs to the builder.** `make` cannot
   fail. `preload(map, keys)` fails with the lookup's error, so a failed preload fails
   the build that calls it, and the error enters the E of that build's builder
   ([build failure](#build-failure)). Quill has no conditional error
   type, so Effect's `preloadKeys` option, which types `make`'s error by its presence,
   becomes the second step. A keyed lookup over a union of cases is a `match`; a
   `fromRecord` that indexes a record by a key variable does not exist, since
   [indexing has no syntax](#no-index-syntax).
7. **The bindings are in `stdlib/resource.quill`, and two forms were tried on compiled
   programs.** A foreign `method` member binds a runtime class when its arguments are
   plain values: `Deferred` await, succeed and done, and `Scope` close, run under
   `quill test`. A `method` whose type holds an Effect is not a host binding at all
   ([F1](grammar.md)): `Scope.addFinalizer` takes a finalizer that returns an Effect, so
   `scopeAddFinalizer` is a runtime member of the module (design.md#runtime-block).
   `Captured<r>` works as a foreign type
   with a row parameter when the row is a variable: `captured : unit -> Effect<r, never,
   Captured<r>>` and `withCaptured : (Captured<r>, Effect<r, e, a>) -> Effect<never, e, a>`
   check, build, and run, in the declaring module and in an importer. Two limits: a
   written closed row as the argument, `Captured<{ tag: ... }>`, is refused
   (`kind mismatch: found *, expected Row`), because a braced type in an argument
   position is a record; and a `Captured` that leaves the `provide` that made it, to be
   used under a sibling `provide`, fails to check: the outer R keeps the label. A
   capture is therefore used inside the `provide` that made it, under a nested one.
   **Unvalidated** for a stored `Captured` (`RcMap`'s own field): a field type must name
   the row by a variable.

Sources: Effect's
[`RcMap.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/RcMap.ts),
[`internal/rcRef.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/internal/rcRef.ts),
[`LayerMap.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/LayerMap.ts) and
[`LayerRef.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/LayerRef.ts)
(Effect 4.0.2, revision f9f7a5a), whose tests are the contract.

<a id="no-linear-types"></a>

### There are no linear types

Scopes and brackets (acquireRelease) cover what linearity buys in a language with a
garbage collector, and full linearity would break every Effect API worth keeping.
Mutation is [local](#local-mutation) instead. Sources: Tang et al., ["Soundly Handling
Linearity" (POPL 2024)](https://arxiv.org/abs/2307.09383); van Rooij and Krebbers, ["Affect" (POPL 2025)](https://robbertkrebbers.nl/research/articles/affect.pdf).

<a id="local-mutation"></a>

### Mutation is local, in kernels

A function may mutate the arrays and typed arrays it creates, in loops. The checker
proves that no mutable value escapes, so callers see a pure function and the emitter
writes a plain JavaScript loop. Long-lived buffers live in Effect state, and a frame
step runs a kernel on them. Reusing immutable updates in place would need reference
counts or linear types. Sources: Launchbury and Peyton Jones, ["Lazy Functional State
Threads" (PLDI 1994)](https://doi.org/10.1145/178243.178246), which is Haskell's `runST`, and [Koka](https://koka-lang.github.io/koka/doc/index.html)'s local variables.

<a id="kernels"></a>A kernel is `local do { ... }`: a do block in a Local monad, through
do over [any Monad](#protocols). Mutable arrays exist only inside it, and the result
must be immutable. A loop is `Seq.fold` over a range. The emitter compiles Local to
straight JavaScript statements and for-loops, never closures.

<a id="concurrency"></a>

### Concurrency takes Effect 4's semantics

The reference is the released effect@4.0.0 tag. Read it with
`git show effect@4.0.0:<path>`, because a checkout's working tree may be ahead. Cite
Effect by name, not by line number.

1. <a id="fibers"></a>**Fibers, combinators and Cause:**
   - `forkChild` attaches the child to the parent's scope and interrupts it when the
     parent ends (structured concurrency: Smith, "Notes on structured concurrency, or:
     Go statement considered harmful", 2018; Kotlin, Trio and Java). `forkIn(scope)`,
     `forkScoped` and `forkDetach` opt out. A child's failure stays in its exit until
     `join` or `await` observes it.
   - `Fiber.join`, `Fiber.await`, `Fiber.interrupt` (which waits for finalizers) and
     `interruptAll`.
   - `all` and `forEach` fail fast. On the first failure, they interrupt the effects
     that started and skip the ones that did not. A result mode collects every outcome.
   - `race` settles on the first success and interrupts the losers. It fails only when
     every side fails, and it reports every reason. `raceFirst` settles on the first
     effect to finish. `zipWith` takes a concurrency.
   - `timeout` needs the [clock](#clock-capability).
   - `uninterruptible`, `interruptible` and `uninterruptibleMask(restore)` are public.
   - Cause is a flat list of reasons (Fail, Die, Interrupt), so when two children fail
     together, both are reported.
   - There is one thread, with deterministic scheduling. Workers are out of scope.
   - Queue, Semaphore and Latch are [library code](#runtime-kernel). Deferred is
     native, for the reason that section gives.
2. <a id="all-over-records"></a>**`all` over different types takes a record.** The core
   protocol `Gather<input, output> | input -> output` carries ordinary qualified
   evidence; its automatic closed-record rule derives
   `Effect<R1 ∪ R2, E1 ∪ E2, { user: User, posts: Array<Post> }>` from
   `all({ user: fetchUser(id), posts: fetchPosts(id) }, { concurrency })`. Quill cannot
   map over a row, so the checker supplies compiler-owned `Gather` evidence for a
   closed record of Effects (open records, non-Effect fields and unrelated containers
   are rejected), as it types `provide`. Emission calls native `All(Inherit, record)`,
   and `withConcurrency` installs the caller's concurrency so `Inherit` resolves on
   the fiber. The homogeneous array helper is the ordinary `allArray` over `forEach`.
3. <a id="concurrency-argument"></a>**Concurrency is an argument:**
   `type Concurrency = Sequential | Bounded { limit: int } | Unbounded | Inherit`,
   declared in `stdlib/concurrency.quill`. Values are the ordinary Quill ADT shape
   (`{ _tag: "Sequential" }` / `{ _tag: "Bounded", limit }`, and so on); the native
   scheduler reads that representation directly. Inherit reads the fiber-scoped
   default that `withConcurrency` sets. It is a field of an options record whose
   [default](#field-defaults) is Sequential, as in Effect. Until field defaults land,
   callers write the options record explicitly. `forEach` and `race` are ordinary
   Quill wrappers over the native scheduler, reached through the
   [canonical runtime foreign module](#import-javascript).
4. <a id="race"></a>**Race takes one value type:** `race : (Effect<r, e, a>,
   Effect<r, e, a>) -> Effect<r, e, a>`. Quill's unions hold named cases only, so
   `A | A2` cannot be written. `raceEither` is library code over `race` and `map`.
   Source: OCaml Eio's `Fiber.first`, and ZIO's `race`.
5. <a id="effect-concurrency-fixes"></a>**Effect 4.0.0's concurrency fixes** name the
   failures that our runtime is tested against:
   - #8607: race losers left running when the race ends during startup.
   - #8585: a failure lost during concurrent interruption.
   - Queue: #8412, #8472, #8569, #8568 and #8619 (a lost wakeup at taker registration,
     parked takers and offers after a yield, batch takes that hang after termination,
     interrupted offers after the end, and the batch-taker wake loop).
   - #8512: disposal kept uninterruptible.
   - #8427: a throwing onExit keeps the original failure.
   - Performance: #8437, no success Exit between continuations; #8443, fibers release
     memory they no longer need; #8457, forked scopes do not register a finalizer only
     to leave it.

<a id="runtime-kernel"></a>

### The runtime is a kernel, and coordination types are Quill library code

The runtime keeps `callback` (which parks a fiber and hands out resume, and whose
registration may return a cleanup Effect that runs on interruption), Ref, masks, fork,
Scope and Deferred, the clock members `Now` and `Sleep`, `YieldNow` (which orders two
ready fibers), `Settle` (which parks a fiber until the queue is empty; one settler wakes per pass) and `Captured`
(which copies a fiber's services so that an effect can run under them later).
Deferred is native because the lowering of [lazy builds](#build-strategies) needs
it before a standard library exists. Semaphore, Latch, Queue, the test clock and the
[resource caches](#layer-resources) are written in Quill, as a standard library that
the Go compiler compiles. The tests and conformance cases of the native versions are their
specification. Effect 4.0.0 writes `Semaphore.ts` and `Queue.ts` the same way, as
library modules over a few internals.

<a id="stream"></a>

### A stream is a pull of chunks, opened in a scope

**Provisional.** No program uses a stream yet. [`quill/process`](#process-capability)
reads a process's output as a stream and tests it against real processes. An HTTP
response body and the server-sent-event decoder are its next users. A program over
these validates or changes this entry ([a requirement is
provisional](#a-requirement-is-provisional-until-a-program-has-measured-it)).

`stdlib/stream.quill` (`quill/stream`) declares

    pub type Step<a> = Chunk { items: Array<a> } | End
    pub type Stream<r, e, a> = Source { open: Scope -> Effect<r, e, Effect<r, e, Step<a>>> }

1. **A stream opens a pull in a scope.** `open` acquires what the stream needs in the
   scope it is given and answers the pull, an Effect run once per step. A pull answers
   a `Chunk` or `End`. A chunk may be empty, and `End` is the only end signal; a
   consumer does not pull after it. The pull is one Effect value run again at each
   step, so state it reads is bound inside its `do` block.
2. **End is a value, not an error.** Effect's `Pull` signals the end with `Cause.Done`
   in the error channel, and ZIO 1's pull fails with `None`. In Quill the error row is
   a row of tags, so an end tag would join every stream's `e` and each stage would
   remove it with an Effect match. A `Step` costs one object per chunk instead.
3. **Elements travel in chunks.** `map` and `filter` run one array kernel per chunk,
   and a source that reads a buffer at a time pays the pull once per buffer. This is
   Effect's and ZIO's choice; the measurement below is the reason.
4. **The surface.** Constructors `fromArray`, `fromPull` and `fromReader(acquire, read,
   release)`; stages `map`, `filter`, `mapEffect` (in order, one at a time), `take`,
   `concat` and `splitLines`; runs `fold`, `collect` and `forEach`. A file imports the
   module as a [namespace](#namespace-imports), so a run reads `Stream.collect(s)`.
5. **A run owns one scope.** Each run is a [`usingScope`](#layer-resources): it makes
   a scope, opens the stream in it, pulls until `End`, and closes the scope with the
   run's exit, so a resource closes when the run succeeds, fails, or is interrupted.
   `fromReader` registers `release` with `acquireRelease` in the stream's scope, so
   acquiring cannot be interrupted before the release is registered. `concat` opens
   its first stream in a child scope, closes that scope when the first ends, and only
   then opens the second, so a resource does not outlive the part of the stream that
   reads it; the parent scope also closes the child, because a second close does
   nothing. `take` never pulls past its count. `stdlib/stream_test.quill` proves each
   of these, and dropping the release registration or the early close fails six and
   two of its tests.
6. **Back-pressure is the pull.** Nothing is produced until the consumer pulls, and no
   stage buffers. A host source that has its own pull needs no queue: a process's output
   is read through node's `readable.iterator()`, whose buffer stops reading the pipe at
   its high-water mark ([process](#process-capability) item 5). A source that only
   pushes (a callback with no pause) needs a bounded queue between the callback and the
   pull; the first such source adds it ([Queue is library code](#runtime-kernel)).
7. **Text.** `splitLines` cuts a stream of strings at `"\n"`, `"\r\n"` or a lone
   `"\r"`, as Effect's `splitLines` and the [WHATWG event-stream
   format](https://html.spec.whatwg.org/multipage/server-sent-events.html#parsing-an-event-stream)
   do; a `"\r\n"` split across chunks is one line end, and the end of the text ends a
   last line that is not empty. Decoding bytes to text is [`decodeText`](#bytes),
   over the runtime's UTF-8 decoder; Quill has no `bytes` kernels.
8. **`collect` is linear.** Arrays are immutable and a `do` block cannot mutate, so
   appending each chunk with spread is quadratic. The run conses chunks onto a list,
   reverses it, and turns it into an array with a [tail-modulo-cons
   builder](#arrays) that compiles to one loop, then joins the chunks with
   `Array.flatMap`.
9. **Measured** (`bench/stream.mjs`, `bench/RESULTS.md`), summing 1 to 1,000,000:
   the hand-written recursive Effect loop (a Ref read and write per step) took a
   median of 12,842 ms, the stream with one element per pull 13,365 ms, and the stream
   with the elements in one chunk 20.6 ms, at load average 23 to 28 with five samples
   each. The two per-element ranges overlap (9,045–20,506 and 10,747–16,395 ms), so
   the run does not resolve the stream's cost over the loop; an earlier single probe
   at lower load measured about two times, which is the two Effect steps a
   one-element pull pays. Chunking is what makes a stream cheap.
10. **Limits.** A stream's type cannot name a written row: `Stream<{}, never, a>` and
    `Stream<r, (Boom), a>` are refused with "kind mismatch: found *, expected Row". A
    signature can name R and E only by variables, and a declared `e` is rigid, so a
    function whose stream fails with a named error is left unannotated: its inferred
    type works across modules, and the run that consumes it is written as an Effect,
    `Effect<never, (Boom), Array<a>>`. A binding whose type holds a `Ref` is not
    generalised, so a helper that builds a stream from a `Ref` argument cannot keep R
    and E open. Each `concat` leaves one finalizer on the run's scope until the run
    ends.

Sources: Effect 4.0.2 (revision f9f7a5a)
[`Channel.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Channel.ts)
(`fromTransform`, `runWith`, `concatWith`, `splitLines`),
[`Pull.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Pull.ts)
and
[`Stream.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Stream.ts),
whose stream is a channel of non-empty arrays; ZIO 1.0's
[`ZStream`](https://github.com/zio/zio/blob/v1.0.18/streams/shared/src/main/scala/zio/stream/ZStream.scala),
`ZManaged[R, Nothing, ZIO[R, Option[E], Chunk[O]]]`, the same shape as `open` here;
and Rust's [`futures::Stream`](https://docs.rs/futures/0.3.34/futures/stream/trait.Stream.html)
(0.3.34), whose `poll_next` is consumer-driven and whose `Ready(None)` ends the stream,
after which the consumer does not poll again.

<a id="process-capability"></a>

### Running a program is a process capability

**Provisional.** Validated by its tests and by no program yet; `program/evalbot` is the
first user, and it validates or changes this entry.

`stdlib/process.quill` (`quill/process`) is a [resource module](#module-members) with
one member:

    pub alias Command = { program: string, args: Array<string>, env: Env, cwd: string, stdin: string }
    pub type Env = Inherit | Only { vars: Array<Var> }
    pub type Status = Exited { code: int } | Signaled { signal: string }
    pub alias Process = { stdout: Effect<never, never, Step<Bytes>>, stderr: …, wait: Effect<never, never, Status>, kill: Effect<never, never, unit> }
    pub spawn : Command -> Effect<never, (SpawnFailed), Process>
    pub run : (Command, Limits) -> Effect<{ Self, Clock }, (SpawnFailed), Outcome>

1. **The surface is small, and the rest is Quill over it.** The module has one member,
   `spawn`. A Process is two pulls, a wait and a kill. `collect` is a function, and
   `run` is a [value over the label](#over-label): it calls `spawn` through the module's
   label and sleeps on [`clock`](#clock-capability), so the scripted process and the
   test clock exercise the same `run` that production runs. The node:buffer members are
   `pure`, because they read and make buffers and touch nothing else; without the mark,
   `collect` would be a member, and a fake would have to supply it.
2. **A process belongs to the scope that spawned it.** `spawn` registers a release on
   the current scope with `acquireRelease`, so no caller holds a process that nothing
   ends. The host's release kills the group, then destroys all three pipes and waits
   for each to close, so a closed scope holds none of the child's descriptors; the
   scripted release kills. The destroy is needed: a child that floods its output
   until the kill leaves node's buffer full, the stream is never read to its end, and
   its descriptor stays open. Measured in node 26.13.0 before the destroy was added:
   two timed-out runs of `yes` left two descriptors open. The wait is needed too:
   without it a descriptor goes only when the host next turns its event loop, after
   the scope has closed. A pipe that has already closed has already emitted `close`
   and would never emit it again, so the release reads `closed` after the destroy
   and waits only when the close is still to come; the destroy, the read and the
   listener run in one turn of the scheduler, so no close falls between them. A
   process that left the group (`setsid`) and holds the pipe is let go of the same
   way. A pull after the destroy rejects with `ERR_STREAM_PREMATURE_CLOSE`, which is
   why the destroy is in the release and not in `kill`: `kill` may come while a
   caller still reads. Effect
   4's `ChildProcessSpawner.spawn` also requires a `Scope`, and its finalizer ends
   the process.
3. **The environment is explicit.** `Only` is the child's whole environment, and
   `Inherit` passes the host's. Effect 4 replaces the inherited environment when `env`
   is given and merges only with `extendEnv`. Go's `Cmd.Env` inherits when it is nil.
   Rust's `env_clear` drops the inherited environment. A program name without a slash
   is searched on the PATH that the command names, as node (libuv) and Rust on Unix do.
   With no PATH, the C library's default path is searched, not the host's PATH. Go's
   `LookPath` searches the parent's PATH instead. Write an absolute path, or name
   PATH in `Only`.
4. **Output is bytes, cut before decoding.** Each pull answers a chunk of `Bytes` (a
   node Buffer), and `End` once the pipe closes. A cap must count bytes, and a string
   counts UTF-16 units ([strings](#string-operations)). `collect(stream, cap)` and
   `run` keep the first `cap` bytes and count the rest as `dropped`. Only then do they
   decode the kept bytes as UTF-8, so a cut inside a character decodes it as U+FFFD.
   barkeep also keeps the first 8 KiB, but counts the rest in lines (its
   `docs/design/eval.md`, "Reply"). A line count of the rest is not built: evalbot,
   its first user, decides whether it needs one.
5. **The pull is the host's own pull, with no queue.** A pipe is read through node's
   `readable.iterator()`. Each `next()` reads from the stream's buffer, which fills
   to its high-water mark and then stops reading the pipe. So a slow consumer stops
   the child at a full pipe, and [stream item 6](#stream) needs no Quill queue for this
   source. Measured: a child writes 10 MB to stdout and then a line to stderr, and the
   consumer pulls one chunk and waits 1 s. The child stays blocked, with 64 KiB held in
   node 26.13.0 (one high-water mark) and 176 KiB in bun 1.4.4, and it finishes once
   the consumer pulls the rest. The method is stable since node v24.0.0 and
   v22.17.0 ([node
   docs](https://nodejs.org/docs/latest-v26.x/api/stream.html#readableiteratoroptions)),
   and bun has it. A pipe read that fails rejects `next()`, which `promise` makes a
   defect: a failed read of a pipe is a broken host, not a result a caller handles.
6. **The kill reaches the whole group.** The child is spawned `detached`, so it leads
   a new process group. `kill` sends SIGKILL to the negative pid, which names that
   group, so a grandchild dies with it. The kill sends no signal when the pid is 1 or
   less: −1 names every process the host may signal, and 0 names the host's own
   group. A group that is already gone makes `process.kill` throw ESRCH, and the kill
   ignores that. The scope's release kills the group even after a clean exit, so a
   background child does not outlive the run. Limit: the kernel does not reuse a
   group's id while a member lives, but once every member is gone, a new process
   can take the pid and lead a group of its own, and a late release then signals that
   unrelated group. A pidfd would close the gap, and node 26's `child_process` and
   `process` docs name none. Go's `os.Process.Kill` and Rust's `Child::kill` signal
   only the one process. Rust has a group kill only on nightly
   (`ChildExt::kill_process_group`), and a dropped Rust `Child` keeps running. Effect 4
   spawns `detached` on Unix by default.
7. **`run` is the whole job.** It spawns the command and reads both outputs while it
   waits for the exit, and it races all of that against `clock.sleep(timeLimit)`. When
   the limit comes first, it kills the group, waits for the status, and answers
   `timedOut: true` with what the outputs held before the kill. It does not drain the
   pipes after the kill, because a process that left the group could hold them open
   forever. `timedOut` keeps the time-limit kill apart from any other SIGKILL, which
   barkeep's reply needs ("killed at the N s time limit").
8. **Start and wait settle on events in one scheduler turn.** `spawn` waits for the
   `spawn` event, and `events.once` rejects on the `error` event, so a program that
   cannot run fails with `SpawnFailed` and is never given a pid. `wait` reads
   `exitCode` and `signalCode` before it listens for `exit`, because an exit that has
   already happened is not emitted again. Nothing can fall between the read and the
   listener: the [scheduler drains synchronously](#host-drives-scheduler). A listener
   on stdin's `error` keeps EPIPE from ending the host when a child exits without
   reading its input.
9. **The test layer scripts a process.** `Process.testLayer(command -> script)`, given
   as `provide { Process: Process.testLayer(script) } in body`, answers
   each spawn with a `Script`: chunks for each output, and `Some(status)`, or `None`
   for a process that runs until it is killed and then ends as `Signaled { signal:
   "SIGKILL" }`. A script can read the command, and it can fail the spawn.
10. **Tests.** `stdlib/process_test.quill` covers `run`, the cap, the time limit (under
   [`quill/test_clock`](#clock-capability)) and the scope's kill over the scripted
   process. `stdlib/process_host_test.quill` runs real processes under node: both
   outputs, the exit code, the explicit environment, stdin and cwd, a child that
   ignores a megabyte of stdin, a cap over 100,000 bytes, a death by signal, a spawn
   failure, a time limit that kills a grandchild, and a timed-out flood that leaves
   the host with as many descriptors as before. The grandchild test reads `/proc` to
   prove the grandchild is gone, and fails if the kill signals the pid in place of the
   group. The descriptor test fails if the release does not destroy the pipes. It
   counts the host's descriptors from the host itself (`/proc/self/fd`), settled
   until two counts agree, on both sides of the flood: a child spawned to count
   holds its own pipes in the host while it runs, and node lets go of the child's
   ends of those pipes only when its event loop turns, so a count taken through a
   child varied with the machine's load (25 before, 20 after, pinned to one core)
   and the test flaked on a release that had let go.
11. **Limits.** A field read does not open the closed rows of its Effects, and a use of
    a name does ([rows open at each use](#effect-rows-open-at-each-use)). So
    `fromPull(p.stdout)` fixes R to `never` against a declared `Stream<r, e, Bytes>`.
    The pub accessors `stdout`, `stderr`, `wait` and `kill` therefore bind the field
    to a name first, and a caller uses them, not the fields. A caller of `run` must
    import `process` and `clock` by name, because a service default resolves only
    through the importer's own scope. Both gaps are filed as bugs. Output is a node
    `Buffer` declared as its own `Bytes`, not the core's [`bytes`](#bytes); moving
    it is filed.

Sources: Effect 4.0.2 (revision f9f7a5a)
[`ChildProcess.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/process/ChildProcess.ts)
(`env`, `extendEnv`, `detached`) and
[`ChildProcessSpawner.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/process/ChildProcessSpawner.ts)
(the spawner service, and a handle with `stdout`, `stderr`, `exitCode` and `kill`);
Go 1.27's [`os/exec`](https://pkg.go.dev/os/exec@go1.27.4) (`Cmd.Env`, `LookPath`,
`WaitDelay`, whose note says that orphaned subprocesses can hold the pipes open);
Rust 1.100's [`std::process::Command`](https://doc.rust-lang.org/1.100.0/std/process/struct.Command.html)
(`env_clear`, and the PATH search on Unix) and
[`Child`](https://doc.rust-lang.org/1.100.0/std/process/struct.Child.html) (`kill`, no
`Drop`); Go's [`os.Process.Kill`](https://pkg.go.dev/os@go1.27.4#Process.Kill). The spec for evalbot's limits and reply is
barkeep's `docs/design/eval.md`, a sibling project with no public home yet.

<a id="bytes"></a>

### bytes is a Uint8Array, and UTF-8 is the runtime's codec

**Provisional.** Used by [`quill/http`](#http-client); `program/evalbot` validates it.

`bytes` is the core's opaque byte-array type. Its value is a `Uint8Array` in every
host, so a foreign declaration passes it as one. `stdlib/bytes.quill` (`quill/bytes`)
gives it `size`, `encode : string -> bytes`, and the stream stage
`decodeText : Stream<r, e, bytes> -> Stream<r, e, string>`. It declares no type of its
own, so a body, a pipe and a file read are one type.

1. **The codec is bound through `import runtime`.** A foreign import cannot call a
   constructor, and every UTF-8 codec the web platform has is a class (`TextDecoder`,
   `TextEncoder`). `runtime/js/text.js` makes them and exports plain functions:
   `Utf8Decoder`, `Utf8Decode(decoder, bytes, more)` and `Utf8Encode`, as
   [quill/time binds zone.js](#time) (decision on task ts-7c5aa4: no compiler change).
   A decoder holds the bytes of a character that a chunk cut short, so making one and
   feeding it are Effects; `encode` is pure.
2. **A cut character decodes once.** `decodeText` opens one decoder per run of the
   stream, decodes each chunk with `more` true, and flushes at `End`. Bytes that are
   not UTF-8, and a character the stream ends inside, decode as U+FFFD; one byte-order
   mark that opens the stream is dropped. That is the [WHATWG UTF-8
   decode](https://encoding.spec.whatwg.org/#utf-8-decode), which the event-stream
   format requires.
3. **Tests.** `runtime/js/text.test.js` tests the codec: a character cut across
   chunks, invalid bytes, a character cut at the end, the byte-order mark, two
   decoders apart, and a lone surrogate. `stdlib/bytes_test.quill` tests the stage.
   Decoding each chunk without `more` fails three tests across `bytes_test` and
   `http_host_test`. The codec has no case in `runtime/conformance/cases.json`, whose
   vocabulary is Effect programs; its contract is its unit test, as `zone.js`'s is.
4. **Limit.** `quill/process` still declares its own `Bytes` (a node `Buffer`, which
   is a `Uint8Array`) with node-only operations; moving it onto `bytes` is filed.

<a id="http-client"></a>

### An HTTP client is a capability, and a body is a stream

**Provisional.** Validated by its tests; `program/evalbot` is the first user.

`stdlib/http.quill` (`quill/http`) is a module whose one member is `send`:

    pub alias Request = { method: Method, url: string, headers: Array<Header>, body: Option<string> }
    pub alias Response = { status: int, headers: Array<Header>, body: Effect<never, (BodyFailed), Step<bytes>> }
    pub send : Request -> Effect<never, (RequestFailed), Response>

1. **`send` answers at the headers.** The Response comes as soon as the status and
   headers arrive. `body(response)` is the body as a [stream](#stream) of [`bytes`](#bytes), and
   `text(response)` the same stream [decoded as UTF-8](#bytes), so a stream of
   server-sent events reads as `Sse.decode(Http.text(response))`. `header(response,
   name)` compares names without case.
2. **A status is an answer, not a failure.** A 404 or a 500 is a Response. `RequestFailed`
   means no response came (a refused connection, a bad URL); `BodyFailed` means a body
   broke off before its end, which a long stream meets when its connection drops, so it
   is a typed error a caller can catch and reconnect after, not a defect as a process
   pipe's failed read is. Go's `Client.Do` returns no error for a non-2xx status, and
   Effect's `HttpClientResponse` leaves the status to `filterStatusOk`.
3. **A Response belongs to the scope that sent it.** `send` registers a release on the
   current scope that cancels the body's reader; the host then closes the connection.
   Go asks the caller to close `Response.Body`; here the scope does it. Measured in
   node 26.13.0: after `reader.cancel()`, the server's response reports `closed`.
   `stdlib/http_host_test.quill` proves it, and fails when the release does nothing.
4. **The module's default is `fetch`, in every host.** fetch refuses a body on GET and
   HEAD, so the init with a body and the init without are two declarations of `fetch`
   ([JavaScript names](#js-names) are for overloads). A request body is text; a byte
   body waits for a program that sends one.
5. **The test layer serves replies.** `testLayer(request -> reply)`, provided as
   `provide { Http: Http.testLayer(serve) }` ([Self](#self)), answers each send with a
   status, headers and the body's chunks as `bytes`, so a test can cut a character
   across chunks; it can read the request and fail it with `RequestFailed`.
6. **Tests.** `stdlib/http_test.quill` covers the layer, `header`, and events read
   through `text` and `Sse.decode`. `stdlib/http_host_test.quill` starts a `node:http`
   server on a free port of 127.0.0.1 in each test: a POST with headers and a UTF-8
   body echoed back, a GET with no body answered 404, a refused connection, the
   scope's release closing a body the server never ends, a send interrupted while it
   waits for headers closing the connection, and an event stream written
   in four writes, one cut inside a field name and one inside a two-byte character,
   read to its end. No test reaches the outside network.
7. **Interruption aborts the fetch, and there is no timeout.** `send` makes an
   `AbortController` through `import runtime` (`runtime/js/abort.js`: `AbortNew`,
   `AbortSignalOf`, `AbortRun`; the FFI has no constructor, [process-capability item
   11](#process-capability)), passes its signal in `fetch`'s init, and registers
   `AbortRun` with `OnInterrupt` on the wait for headers. An interrupted send, such as
   one that loses a race to `clock.sleep`, aborts the fetch and the host closes the
   connection; once the headers have arrived the scope's release (item 3) cancels the
   body, so the abort covers the wait that release cannot. A send that answers is
   never aborted. `stdlib/http_host_test.quill` proves it against a server that never
   answers, and fails when the abort is removed. A caller sets a timeout by racing
   `send` against [`clock.sleep`](#clock-capability). **Limits.** A function that returns
   `body` or `text` has no signature, because a declared E is rigid ([stream item
   10](#stream)). A fiber that waits on a Deferred which only a host callback completes
   is reported as parked forever, because a listener is not an outstanding host
   operation; the host test waits on node's `close` event as a Promise instead. An
   HTTP server meets this first, and it is filed.

Sources: Effect 4.0.2 (revision f9f7a5a)
[`HttpClient.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/http/HttpClient.ts),
[`HttpClientResponse.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/http/HttpClientResponse.ts)
(`filterStatusOk`, a body as a stream) and
[`FetchHttpClient.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/http/FetchHttpClient.ts);
Go 1.27's [`net/http`](https://pkg.go.dev/net/http@go1.27.4) (`Client.Do`: a non-2xx
status is not an error, and the caller closes `Response.Body`).

<a id="sse"></a>

### Server-sent events decode a text stream

**Provisional.** Validated by its tests, the spec's own examples among them;
`program/evalbot` reads Tavern's event stream with it.

`stdlib/sse.quill` (`quill/sse`) declares

    pub alias Event = { type: string, data: string, lastEventId: string, retry: Option<int> }
    pub decode : Stream<r, e, string> -> Stream<r, e, Event>

1. **The parser is the spec's.** `decode` follows the [WHATWG event-stream
   interpretation](https://html.spec.whatwg.org/multipage/server-sent-events.html#event-stream-interpretation)
   line by line over [`splitLines`](#stream): a blank line dispatches, a line that
   starts with a colon is a comment, a name ends at the first colon, one space after
   the colon is dropped, data lines join with "\n", an empty data buffer dispatches
   nothing and resets the event type, an `id` holding NUL is ignored, `retry` takes
   ASCII digits only, and a block the stream ends inside is discarded. One byte-order
   mark that opens the text is dropped, as the grammar allows.
2. **The last event id and the reconnection time are state, carried on each event.**
   The spec keeps both across events, so every Event carries the values in force when
   it was dispatched. Effect's `Sse.decode` fails the stream with a `Retry` instead;
   here a reconnection time is data, and a stream that sets one goes on.
3. **Text in, not bytes.** `decode` takes text, so it serves any source; the caller
   decodes bytes first with [`decodeText`](#bytes), which the spec requires to be the
   UTF-8 decode. It works in every host.
4. **Tests.** `stdlib/sse_test.quill` runs the spec's four example streams with the
   events the spec says they dispatch, then the edge rules above, a text cut inside
   a line and inside a CRLF, and a consumer that takes two events pulling twice.
5. **Limit.** A pending event and a pending line grow without bound. Effect's decoder
   fails with `EventTooLarge` past 10 MiB (`maxEventSize`); a bound needs `splitLines`
   to bound its pending line too, and is filed.

Sources: the WHATWG HTML Standard, [parsing an event stream](https://html.spec.whatwg.org/multipage/server-sent-events.html#parsing-an-event-stream);
Effect 4.0.2 (revision f9f7a5a)
[`Sse.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/encoding/Sse.ts).

<a id="json"></a>

### JSON text is parsed to Unknown, and a derived Decode types it

`stdlib/json.quill` (`quill/json`) declares `parse : string -> Effect<never, (InvalidJson),
Unknown>` and `stringify : Unknown -> string`, the host's `JSON.parse` and
`JSON.stringify`, in every host. Parsing and typing are two steps: `parse` gives the
[Unknown](#pure-decode) a [derived Decode](#derived-decoders) checks, and `stringify`
writes what a derived Encode made. `parse` is an Effect because the host reports bad
text by throwing, and only `trySync` catches a throw. It is pure, so it has no service
and no test layer; `stdlib/json_test.quill` tests it with a derived Decode and Encode.
This is aeson's split of `eitherDecode` into parsing to a `Value` and `fromJSON`
([aeson](https://hackage.haskell.org/package/aeson)), and Go's
[`encoding/json`](https://pkg.go.dev/encoding/json@go1.27.4) decoding into an `any`.

<a id="env-capability"></a>

### Reading an environment variable is a server capability

`stdlib/env.quill` (`quill/env`) is a module whose one member is `get : string ->
Effect<never, never, Option<string>>`, and its default is the host. `get` reads
`process.env` at each call, and answers `None` for a variable the host does not set
and `Some("")` for one set empty, as Go's
[`os.LookupEnv`](https://pkg.go.dev/os@go1.27.4#LookupEnv) tells the two apart.
`testLayer(vars)` serves a fixed list, as `provide { Env: Env.testLayer(vars) }`
([Self](#self)). The module imports `node:process`, so a browser build refuses it
([S29](#server-host), `regress/host-browser-env-rejected.quill`). Typed configuration,
as Effect's
[`Config.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Config.ts)
has, waits for a program that needs more than a string.

<a id="console-capability"></a>

### Writing lines for a person is a console capability

`stdlib/console.quill` (`quill/console`) is a [resource module](#module-members) with
two members, `log : string -> Effect<never, never, unit>` and `logError`, of the same
type: `log` writes a line to standard output and `logError` to standard error, through
the host's `console`, and in a browser both go to the developer console. The second
member is not named `error`, because `error` is a reserved word that declares an error
type. `quill/test_console` is a sibling module with the same two members and `lines`,
which reads back every line written since its build, each as `Stdout` or `Stderr`. A
test gives it as `provide { Console: TestConsole.layer, TestConsole: TestConsole.layer } in body`,
as [`quill/test_clock`](#clock-capability) is given. The host's `console` is a foreign
global the module binds, and a module label is emitted as a key, not a binding, so
no label shadows it. This is Effect's
[`Console.ts`](https://github.com/Effect-TS/effect/blob/f9f7a5a16e1f7685b6653a71cd0265ad027c69df/packages/effect/src/Console.ts),
a service with `log` and `error`.

<a id="tests"></a>

### A test is an effect, and a property is proved when it can be

A Quill program tests a Quill program with `test` and `property` declarations in the
module under test or in a sibling file. A production build emits neither
([speed and size first](#speed-and-size-first)).

1. <a id="test-is-an-effect"></a>**A test is an Effect.** `test "name" = body` has the
   type `Effect<R, E, unit>`. A failed `expect` is an error in E. The services the test
   needs are the labels in R. The test is their builder, so it builds a fresh default
   for each one that has a default and holds no host authority ([memoized
   defaults](#memoized-defaults)), and `provide` ([provide works over
   records](#provide-over-records)) supplies a fake for the rest, as in Effect's TestClock
   and ZIO's `provide`. A test runs with no host and so grants no module ([host
   contract](#host-contract)). A test needs no mock library: a service is a record of
   functions. A test in the module under test reads that module as an importer does:
   it calls each `pub` member through the module's label, as a [value over the
   label](#over-label) does, so `Self` is one more label in its R, built fresh or
   supplied by a provide under the same rule. `provide { Self: Self.layer, Clock:
   TestClock.layer } in stamp(())` builds the module under the test clock, where
   `Self.layer` is the module's own default layer, as `Ns.layer` is an imported one's
   ([namespace imports](#namespace-imports)). A test that reads nothing of the module
   builds nothing of it. So a test reaches only what an importer reaches, and the
   checker refuses a test that reads a build step or a private member (grammar.md
   S38); a pure private helper is not a member and stays a direct call. Effect and ZIO
   test a service in the same way, through its interface, with its layer built under
   fake dependencies (`TickLive.pipe(Layer.provide(TestClock))` in
   [Effect](https://github.com/Effect-TS/effect)).
2. <a id="determinism-by-type"></a>**A run is deterministic when its host contract is
   empty.** Time, randomness, the file system and the network are services that take
   their authority from the host ([clock capability](#clock-capability)). A test that
   provides each of them leaves no source of nondeterminism, so a simulator with a
   seeded scheduler replays it exactly. The compiler reports "this test is
   deterministic" or lists the services still free.
   Deterministic simulation testing in practice relies on a convention that all input
   goes through the simulator; here the checker enforces it.
3. <a id="property"></a>**A property has a proof status and a runtime result.**
   `property "name" = (x: T) -> claim` states a claim for every x in its input
   domain. The [decider](#refinement-decider) tries to prove it. A test build also executes the same claim against the emitted program,
   whether or not the checker proves it. Both cases use the same generator and
   runner, with boundary values first ([generators](#generators)). A production
   build erases the property.

   The report keeps `proved` or `unproved` separate from the number of completed
   runtime evaluations. A false claim reports `counterexample` and fails the test,
   even when the claim is proved. The diagnostic gives the input, claim, source
   location, and seed needed to reproduce it. A violated proof assumption, such as
   an integer intermediate outside the [safe range](#numbers-and-conditions),
   reports an assumption failure. A false claim under satisfied assumptions is a
   proof/runtime disagreement. Test builds retain integer range checks.

   An empty input domain, exhausted generation budget, unsupported check, or timeout
   is reported explicitly with its completed evaluation count. A run with zero
   evaluations supplies no runtime evidence. The runner evaluates the boolean claim
   over the actual functions.
   This extends the gradual path from testing to verification in Seidel, Vazou and
   Jhala, ["Type Targeted Testing"](https://arxiv.org/abs/1410.5370), with runtime
   checks of proved claims against the emitted program ([checked run](#checked-run)).
4. <a id="generators"></a>**A generator is derived from the type.** The test generator is
   an [automatic protocol](#derived-and-automatic-protocols). For a [refinement
   type](#refined-types-are-nominal), the generator satisfies the predicate by
   construction, and the decider's interval ends give the boundary values first: for
   `Port = int where p -> p >= 1 and p < 65536` the first values are 1, 2, 65534 and
   65535. Luck's generators are predicates with a distribution, sound and complete for
   the predicate ([Lampropoulos et al.](https://arxiv.org/abs/1607.05443)); a generator
   written by hand is a predicate and a protocol instance.
5. <a id="witness-search"></a>**A failed query can search for a witness.** When the
   checker reports "not known here", a tool run (`quill check --witness`) may search for
   an input that breaks the claim and print it. The result is "unprovable, no
   counterexample in n" or a failing input. This is the counterexample role of
   [Nitpick](https://www.proof.cit.tum.de/~nipkow/pubs/itp10.html), for refinements.
6. <a id="rejects"></a>**A must-not-compile test is a form.** `rejects "diagnostic" { ... }`
   passes when the checker rejects the braced code with a diagnostic that contains the
   text. It tests the facts, preconditions and refinements themselves: the claim that
   `file.readFile` needs `mayRead` holds only if the compiler refuses the call without
   it. `program/showcase` holds the same idea for whole files. The braces are checked
   as a top-level value, with no requires clause in scope, so a call that a function
   body may make under its own `requires` is reported as unproven there; each form
   costs one extra check of the file set.
7. <a id="coverage"></a>**Coverage records proofs and runtime evidence separately.**
   The report for each refinement, precondition, and property records its proof
   status and completed runtime evaluation count. A proved claim with zero runtime
   evaluations differs from a proved claim tested on n inputs. Counterexamples,
   assumption failures, and incomplete runs retain their outcomes. A proof of a
   conditional claim retains its assumptions; testing it does not establish that
   every production caller satisfies them.

**Provisional.** No program has run this. The evidence program is the geometry port or
the playground port: every pure function there gets a property, every service gets a
fake, and the entry stands if a bug that a hand-written test missed turns up or the
fakes stay shorter than the code they replace. **Unsourced.** The cost of the generator
protocol on build time, and the size of the simulator's scheduler, are not measured. In
part 3 the decider proves only the facts of [implication](#implication): linear
arithmetic, equalities and the atoms in hand.

I found no arXiv paper that ties deterministic simulation testing to an effect or
capability type (searches for effect handlers with simulation, and capability injection
with simulation, returned practitioner write-ups only). Part 2 may be new; that is a
claim about the search, not about the field.

---

<a id="observability"></a>

### Spans and metrics are opt-in runtime events

Quill records spans only where a program names a boundary. A span carries its name,
parent span, start and end time, status, attributes, and events. The runtime stores the
active span in the fiber, so a child fiber can inherit its parent without a global
current-span variable. Log annotations are span attributes copied onto events. Fiber
names label the fiber record and appear in a fiber dump. A fiber dump is a snapshot of
the active fibers and their current span names.

Effect 4's `Tracer` API defines span creation, parent links, attributes, events, status,
and a default in-memory `NativeSpan`. The default tracer does not export its spans. Its
`withSpan` implementation still creates, times, and ends a native span when a program
uses that operation ([`Tracer.ts`](https://github.com/Effect-TS/effect/blob/effect%404.0.0/packages/effect/src/Tracer.ts#L637-L652),
[`internal/effect.ts`](https://github.com/Effect-TS/effect/blob/effect%404.0.0/packages/effect/src/internal/effect.ts#L5984-L6055)).
In a local Bun run, 5,000 executions of `Effect.succeed(1)` took a median 1.60 ms;
5,000 executions of the same effect wrapped once with `Effect.withSpan("bench")` took
12.99 ms. This measures the default native tracer with no exporter. An unannotated
effect pays no span creation cost. A named span costs about 8.1 times the tiny baseline
in this microbenchmark, so the absolute time matters more than the ratio.

The playground timeline already records calls, prints, host faults, and runtime trace
events. Runtime events are optional: constructors call `watching()` and store `null`
when no observer is installed. That null is the current event recorder's disabled path
([`observe.js`](../runtime/js/observe.js)). I measured 5,000 repeated failure and catch
pairs, which report 10,000 events when the observer is installed. Seven timed runs of
`Run` had a median 5.13 ms without the observer and 112.54 ms with it. The observed path
captures a JavaScript stack when each event node is built, then appends each event to an
array. The run time excludes program construction, so this does not include stack capture
cost. It also excludes stack parsing, worker message transfer, and the main-thread
timeline append. The result measures the runtime observer portion of the playground's
recorder, not its full cost. This observer path is too expensive for always-on detailed
tracing. Span recording must have a disabled branch that does not allocate span state,
read the clock, or capture a stack. The playground's per-run timeline stays bounded to
the run and can collect named spans only when tracing is enabled.

Use a prelude function over the existing effect value. Do not add a span syntax form or
create spans for every named function. A program names the work that has meaning to its
reader:

```quill
let mesh = buildMesh(vertices) |> withSpan("geometry.build")
```

`withSpan` wraps an effect and returns its result unchanged. It emits a span-start event
before the wrapped effect runs and a span-end event with its exit after it finishes,
including failure, defect, or interruption. The runtime assigns the parent from the
active span in the current fiber. This follows Effect's `withSpan` and ZIO's
`logSpan` without making every function call a span ([Effect tracing](https://effect.website/docs/v4/observability/tracing),
[ZIO spans and log annotations](https://zio.dev/reference/observability/logging)).

Service calls stay in the current fiber and inherit its active span. For a foreign
effect member, the runtime exposes the current trace context to the host adapter. The
adapter injects W3C `traceparent` and `tracestate` into outgoing requests, and extracts
them from incoming requests before it starts a Quill run. Do not rely on JavaScript
async-local state to cross the boundary. The [W3C Trace Context standard](https://www.w3.org/TR/trace-context/)
defines these headers. OpenTelemetry defines `TracerProvider`, `Tracer`, `Span`, and
context propagation as separate interfaces
([trace API](https://opentelemetry.io/docs/specs/otel/trace/api/),
[JavaScript SDK](https://opentelemetry.io/docs/languages/js/)).

### Metrics use named instruments and the same disabled path

The prelude has three instruments. A counter records a total that only increases. A
gauge records the latest value. A histogram records a value into configured buckets and
keeps count and sum. These match Effect's metric types and the useful core of ZIO metrics
([Effect metrics](https://effect.website/docs/v4/observability/metrics),
[ZIO metrics](https://zio.dev/reference/observability/metrics/)). Metric declarations
are inert until a program records a value. With no metrics observer, the record operation
does not allocate a per-fiber registry or retain samples. With an observer, counters and
gauges keep aggregates, and histograms keep bucket counts, count, and sum. They do not
store each sample. The 5.13 ms no-observer runtime measurement above is the current
disabled-path baseline. Quill has no metric recorder yet, so there is no measured
enabled-metric cost. Measure it before making metrics part of the runtime contract.

### Test failures carry the span path

`quill test` reports the failed test name, the error or defect, and the ordered span
names from the failure site to the test root. It includes source sites when present.
A fuzz failure adds the seed and minimized input before the same span path. Neither
report prints every event in the timeline by default. The test runner uses the same
bounded run recorder as the playground, so a failure keeps the trace even when the
worker stops at the failure.

### <a id="startup-failure"></a>A failure to start is one kind

The runner imports the entry module. That import links the program's modules and runs
their top-level code. When the import rejects, the run stops before any binding runs, and
the runner reports one kind of failure, `loadFailed`. It carries the error's message and,
when the error's stack gives one, the source position of the failing module.

The runner does not separate a missing file or a syntax error from a throw in top-level
code. `import()` reports both through one rejection, and that rejection carries no phase.
Stack frames and the module map's cache differ by loader, so neither tells the two apart
reliably. A top-level expression that can throw, such as an overflowing integer check,
therefore reports as a failure to start.

A throw from a `Run` step is different. It reaches the run as a defect, and the exit dies
with it.

### Export traces over the OpenTelemetry Protocol (OTLP) to Effect DevTools

The sibling `effect-devtui` checkout accepts Effect DevTools clients over WebSocket. Its
README shows `DevTools.layer()` and says that `@effect/opentelemetry` works when the
DevTools layer comes before the tracing layer. It does not document an OTLP receiver
([effect-devtui README](https://github.com/DanielFGray/effect-devtui/blob/main/README.md#opentelemetry-integration),
[WebSocket server](https://github.com/DanielFGray/effect-devtui/blob/main/src/server.ts)).
Keep the runtime independent of that transport. A host exporter converts runtime span
records and metric aggregates to OpenTelemetry data and sends OTLP/HTTP to
`effect-devtui`. The terminal interface needs an OTLP/HTTP receiver that accepts traces at `/v1/traces`
and metrics at `/v1/metrics`, then maps them into its existing span and metric stores.
The OpenTelemetry Protocol over HTTP defines those paths. The JavaScript SDK provides
HTTP exporters
([OTLP specification](https://opentelemetry.io/docs/specs/otlp/),
[JavaScript exporters](https://opentelemetry.io/docs/languages/js/exporters/)).

The runtime must provide trace and span IDs, parent IDs, names, start and end times,
status, attributes, events, resource identity, and counter, gauge, and histogram
aggregates. The host exporter needs a bounded queue and a shutdown flush. The DevTools
WebSocket path remains for Effect applications; it is not the Quill export protocol.

## 5. Syntax

[`doc/grammar.md`](grammar.md) is the authority. These entries record why.

<a id="literate-source"></a>

### Literate source keeps Markdown positions

A file named `*.quill.md` is a Quill module. The syntax package replaces every byte
outside a fenced `quill` block with a space and keeps line breaks unchanged. Fence
markers are also spaces. The compiler therefore reports the line and column from the
Markdown file without a source map. Blocks form one module in their written order.

A `quill` fence opens with three or more backticks followed by the exact info string
`quill`. It may have up to three leading spaces and trailing spaces or tabs. It closes
with at least as many backticks, up to three leading spaces, and only trailing spaces
or tabs. `Quill` and `quill title=x` are other info strings, so they are prose. Backtick
and tilde fences with other info strings, indented code, and HTML comments are prose.
Only an opener in prose starts a Quill block. A UTF-8 byte order mark at the start of
the file is blanked as prose, one space per byte. An unclosed block is a syntax
diagnostic at its opening line, with the original line as its snippet. Imports use the
full `.quill.md` path. No program uses this loader yet.

<a id="own-syntax"></a>

### Quill has its own syntax

Quill takes Effect's types, not TypeScript's grammar. `Effect.fn` is gone, and `do`
replaces generator syntax. The evidence is [Effect's own
workarounds](#effect-ts-in-the-language) for TypeScript's grammar.

<a id="parameter-lists"></a>

### A function takes a parameter list, and there is no currying

1. <a id="function-types"></a>**Function types.** `(a, b) -> c`. Parameter names are
   optional, and they erase: `(user: string, path: string) -> bool`. A name is in scope
   in the result type and in the [`requires`](#preconditions) clause. A type with one
   parameter may drop the parentheses, so `a -> b -> c` is a function that returns a
   function. Parentheses before `->` that hold `,` or `name :` are a parameter list.
   Parentheses that hold `|` are a union.
2. <a id="one-call-form"></a>**Lambdas and calls.** A lambda is `(a, b) -> body`, or
   `a -> body`. A call is `f(a, b)`, and it supplies every parameter. A call with the
   wrong count is an error that names the missing or the extra argument. `f(a)(b)` calls
   the function that `f(a)` returns. A function of no parameters takes `unit` and is
   called as `f()`, and it is written `() -> body`. Application by juxtaposition does not exist.
   <a id="applied-lambda"></a>An applied lambda `(x -> body)(arg)` is typed as `let x = arg in body` is
   ([#let-in](#let-in)): the arguments are inferred first, each parameter takes its
   argument's type, and the body is then checked, so no parameter is unknown there. This
   is the application mode of Xie and Oliveira, ["Let Arguments Go
   First"](https://doi.org/10.1007/978-3-319-89884-1_10) (ESOP 2018), where the argument's type flows to the function and
   `(λx. e) e'` needs no annotation; Dunfield and Krishnaswami's
   ["Bidirectional typing"](https://arxiv.org/abs/1908.05839) (section 6.5.1) names the same rule.
   [#data-first](#data-first) states the idea for a callback argument. A lambda that is not applied at once is not covered:
   its parameter is unknown until its uses and its callers are seen.
3. <a id="capture"></a>**Capture.** `add(1, _)` is the lambda `x -> add(1, x)`. A
   capture holds one `_`, written directly in a call's argument list, as in [Gleam's
   function captures](https://tour.gleam.run/functions/function-captures/). A call
   that leaves out an argument without `_` is still the wrong-count error. A `_` in a
   pattern or a type is not a capture.
4. <a id="data-first"></a>**Data first.** A function's main operand is its first
   parameter: `Array.map(xs, f)`, `Map.get(m, k, fallback)`, and the generic
   operations: `map(xs, f)`. Data first lets the checker learn the data's type before
   it reads the lambda, which a type-directed field access needs, and it puts a long
   lambda last.
5. <a id="pipe"></a>**The pipe is syntax.** `x |> f(a)` is `f(x, a)`: the pipe puts its
   left side first. `x |> f(a, _)` puts it where the `_` is. The parser rewrites both
   to a plain call, so a pipe costs nothing. With [capture](#capture), every function
   has both of Effect's calling conventions at compile time: `map(xs, f)`, `xs |>
   map(f)`, and the value `map(_, f)`. The pipe binds looser than every binary
   operator, so `a + b |> f(c)` is `f(a + b, c)`, and its right side is one call, so
   `x |> f(a) + b` is a syntax error: write `(x |> f(a)) + b`. In `x |> f(g(), _)` the
   emitted call is `f(g(), x)`, so `g()` runs before `x`; Gleam evaluates the piped
   value first, and the two differ only in the order of side effects.
6. **Emission.** The type's arity is the [JavaScript arity](#arity-from-type).

The pipe is syntax because no function can do its job: putting a value into an argument
list needs partial application, and a library operator costs a call. In Gleam, Elixir
and Roc the pipe is syntax that passes the left side first
([Gleam's pipelines](https://tour.gleam.run/functions/pipelines/)). Effect-TS writes
each combinator twice to get both conventions: the
[effect-ts spike](../spike/effect-ts/WORKAROUNDS.md) counted 1170 data-last overload
sites in `packages/effect/src` at effect@4.0.0, and `Function.dual` throws for a
function of one argument.

A capture is a lambda, so none of the costs of currying below apply to it: the call
inside the lambda supplies every argument, a `requires` clause applies at that call,
the lambda names its parameter, and no arity test runs.

Currying caused friction in every feature that met it: a wrong argument was reported as
two function types that failed to unify, a [`requires`](#preconditions) clause had no
defined point where it applied, facts need parameter names, and emission needed arity
tests at run time and fusion of call chains. Sources: [Roc](https://www.roc-lang.org/faq) and [Gleam](https://gleam.run/) have no currying,
and [Roc's FAQ](https://www.roc-lang.org/faq) notes that a first-argument pipe needs data-first functions. [ReScript 11](https://www.rescript-lang.org/docs/manual/migrate-to-v11/)
made uncurried functions its default. [PureScript](https://book.purescript.org/chapter10.html) needs `Fn2`, `mkFn2` and `runFn2` at
the JavaScript boundary. Fay measured removing currying as "a huge saving in size and
performance". [The PureScript working group: "currying blocks Closure from doing its
job"](https://discourse.purescript.org/t/what-is-the-state-of-the-art-minification-compression/1369).

<a id="grammar-rules-found-by-derivation"></a>

### Grammar rules found by derivation

- Member names in protocol declarations and module signatures are lower-case names. A function
  type's result is the whole type, so `a -> b -> c` is right-associative, and `:` stays
  the loosest type operator. A type signature is the standalone annotation, written
  once.
- A braced payload in expression position holds expressions (`label: expr`). The
  declaration form keeps types.
- The lexer's vocabulary is separate from the operator grammar. Binary operators are an
  explicit set, which excludes `->`.
- A typed pattern (P60) reads a SimpleType after its colon, not a Type. A Type would take
  the arm's `->` as a function arrow in `s : string -> s`. A SimpleType has no arrow, no
  bare union and no `where`, so the arm's `->`, an or-pattern's `|`, a guard's `if` and an
  element's `,` each end the pattern, and a union in it is written in parentheses
  ([#union-narrowing](#union-narrowing)).
- [`main` is reserved](#main-is-reserved) and [a union holds at most one row
  variable](#one-row-variable-per-union) were also found this way.

<a id="let-rec"></a>

### Recursion uses let rec, and the body sees one type

`let rec` is a top-level declaration. The checker infers the body with `f : t` assumed,
and then unifies it with the binding. So, inside its own body, an unannotated recursive
binding has one type, and inference needs no signature: inference of polymorphic
recursion is undecidable (Henglein, "Type Inference with Polymorphic Recursion", TOPLAS
1993). After the body is inferred, the binding generalises as any binding does, so
`len` serves a list of ints and a list of strings. A binding with a signature may use
itself at other types inside its body, as in Haskell.

Generalisation is sound for an Effect, because an Effect is a value that describes
work: using it at two rows is as safe as using `map` at two element types. The one limit
on generalisation is a mutable value: a binding whose type holds `Ref` or `Map` is not
generalised (`doc/grammar.md`, the value restriction).

<a id="operators"></a>

### Operators

- A declared operator is a name for a named function, with a fixity: `infixl 6 <> =
  append`. Its symbol is made of punctuation only. It emits as a direct call of the
  function, so it costs what the call costs.
- An operator crosses a module boundary only by name: `import "./vec" { (<>) }`.
- A function of two parameters may be used infix with backticks: ``a `max` b`` is
  `max(a, b)`, as in Haskell. The default fixity is left-associative at one level, and
  a fixity declaration may change it: `infixl 7 max`.
- A bare word is never infix. [`and`, `or` and `not`](#boolean-words) are the only
  words that act as operators without backticks.
- [`|>`](#pipe) is syntax, not a declared operator.

The word name gives each operator a name to search for and to call in a pipe. Requiring
the import to name the operator keeps a reader able to find where each symbol comes
from. Elm 0.19 removed user-defined operators so that every function has "a human
readable name that explains what it is meant to do"
([Elm 0.19 upgrade notes](https://github.com/elm/compiler/blob/master/docs/upgrade-instructions/0.19.0.md#removed-user-defined-operators));
the word name meets that reason and keeps the operator. The alias form is PureScript's
fixity declaration ([PureScript syntax: binary operators](https://github.com/purescript/documentation/blob/master/language/Syntax.md)).

<a id="let-in"></a>

### Local bindings use let and in, and blocks can bind values

`let a = e, b = f(a) in body` remains a local binding form. A brace group with a
semicolon at its own level is also a sequential block; braces without one remain
records, so `{ x }` is the punned record. Local bindings are monomorphic (Vytiniotis, Peyton Jones and Schrijvers, "Let should
not be generalised", TLDI 2010). A local recursive helper is a top-level [`let
rec`](#let-rec).

<a id="record-puns"></a>

### A field may pun its name

`{ label: e }` is a record value, and `{ users }` is `{ users: users }`. A constructor
payload and a field pattern pun the same way: `PostNotFound { id }` builds
`PostNotFound { id: id }`, and `Pressed { key, at } -> ...` binds `key` and `at`.

<a id="int-division"></a>

### Int division and remainder

`a / b` and `a % b` on ints follow JavaScript, because Quill runs there: the
quotient truncates toward zero (`-7 / 2` is `-3`), and the remainder takes the
dividend's sign (`-7 % 2` is `-1`). Each demands `b != 0`, since a zero
divisor gives NaN or Infinity and leaves the [int contract](#numbers-and-conditions).
The demand comes from the implementation the operator selects: core's `Div<int, int,
int>` and `Rem<int, int, int>` define their [protocol fact](#protocol-facts)
(`divisible`, `remainable`) as `y != 0`, so a use at int meets `b != 0` through the same
path as a call's `requires`. The float implementations define the fact as `true` and
make no demand, and `/` and `%` at float are JavaScript's. In generic code the fact is
opaque, so a function over `Div<a, b, c>` with a signature writes `requires Div.divisible(x, y)` and its
callers at int meet `y != 0`; a function with no signature [infers it](#protocol-facts).
The emitted code adds `0` to the result (`Math.trunc(a / b) + 0`), because JavaScript
returns `-0` for `-1 / 2` truncated and for `-2 % 2`, and no int may be `-0`. Unary minus
and `*` at int add the same zero: unary minus is `0 - a` and the product is `a * b + 0`, because
`-0` comes from `-a` at 0 and from `0 * -n`. `+` and `-` give `-0` only from a `-0` input, so with every other
source normalised they need no zero. `%` has the precedence and associativity of `*`
and `/`. User types may implement Div and Rem ([operator protocols](#operator-protocols)).
The decider treats an int `/` or `%` result as an opaque term. Strings compare through
the [`Ord` protocol](#ord), not through a separate function.

<a id="ord"></a>

### Ord: comparison through a protocol

`Ord<a>` is a core protocol with `lt` and `le`; `>` and `>=` swap the arguments of
those two at the use. int, float and string implement it. At those three types a
comparison emits the plain JavaScript operator with no dictionary. At any other type
with an Ord implementation the emitter calls the dictionary; at a type with none the
checker reports that there is no implementation.

String order is by UTF-16 code unit, which is what JavaScript `<` does. A locale-aware
order is a later named function (`String.collate`), not the Ord instance.
Float comparisons keep JavaScript semantics: any comparison with NaN is false. The
decider's treatment of float order (a weak order on floats does not prove equality or
inequality) is unchanged, and int comparisons keep the facts the decider uses today.
Automatic Ord for user types by declaration order remains separate
([derived and automatic protocols](#derived-and-automatic-protocols)); a user
`implement Ord<T>` is an ordinary protocol implementation.

<a id="numbers-and-conditions"></a>

### Numbers and conditions

1. `int` is a finite JavaScript number whose integer value is within ±(2^53 - 1).
   This is the int contract. Every int value and intermediate result must meet it,
   including results of `+`, `-`, `*` and unary minus. The checker rejects written
   int literals outside this range before JavaScript can round them. It checks
   the written integer exactly, including literals in type predicates.
   Decimal float literals keep their binary64 behavior.
   An int is never `-0`: JavaScript makes `-0` from unary minus at 0, from `*` with a zero and a negative
   operand, and from reading `"-0"`, so each of those is normalised where the emitter or the
   runtime makes an int (unary minus is `0 - a`, `*` adds `0`, `Int.parse`, `Int.fromNumeral`, `Int.fromFloat` and the `Float` conversions add `0`,
   a derived `Decode` adds `0`), and a foreign function that returns an int returns it as a value that is not `-0`.
   The decider relies on this: an int `==` is identity ([equality and identity](#equality-and-identity)).
   The decider assumes the contract: it treats int
   arithmetic as exact and never NaN, with no further proof, so a proof is sound for
   every program that meets the contract. A program that breaks it is outside the
   proofs, and the checks below find the break at run time. A default build tests
   none of it: it emits int operations unchanged, so a proved int identity holds in a
   default build only while the program's ints stay in range. A float and a term of
   unknown type have no contract, so no int-only rule applies to them. BigInt
   (proposed) is outside the contract: it has no range, and the decider does not
   treat it as an int.

   Two things can break the contract: an int `+`, `-` or `*` whose result leaves the
   safe range, and an int the host supplies. Every other Quill operation keeps it, so
   unary minus (which maps a safe int to a safe int) has no check of its own. `quill
   test`, the playground and `quill build -check-int` check both. They wrap each
   int-typed `+`, `-` and `*` with a helper that checks `Number.isSafeInteger` and
   throws an error naming the operation and operands. When an Effect step runs the
   operation, the runtime records the throw as a defect. The test runner builds each
   test Effect when it starts the test, so a pure expression in the test runs inside
   that defect boundary. The
   check tests each int that crosses from the host with one walk of the declared type,
   the boundary walk (`internal/emit/boundary.go`). The walk goes through an array
   element, a record field, a tuple element, an `Option` value, an Effect or Promise
   value, and the fields of every declared data type at its type arguments, and a failure
   throws an error that names the member. It runs in both directions of a function value:
   a function that a value carries across the boundary is wrapped so that the arguments
   the other side passes to it are tested when it is called. The sites are:
   - a foreign member's result;
   - the arguments a foreign member passes to a Quill function it was given (a callback);
   - the parameters of a top-level binding, which JavaScript calls (every top-level binding
     is a module export, `pub` or not): the module exports a wrapper of the same arity, and calls inside the module stay unwrapped
     ([js-callers-get-plain-functions](#js-callers-get-plain-functions));
   - the answers of a service member, and the arguments it passes to a Quill function it
     was given, at each read of the member in any module.

   A member that is also `assume`d in a `-checked` build gets one wrapper
   that does both tests. A default build emits these operations unchanged and wraps nothing.
   A foreign member that declares a type variable in its result is tested at the type its
   use gives the variable. A data type is read from its constructors, or from the shape an
   import carries when the importer did not name them. An opaque or foreign type has no
   constructor to read, and its ints go untested. A guard returns the value it was given
   unless it must wrap a function value inside it. A value the host made is never rebuilt,
   because it may have a brand, prototype getters or methods that read their receiver,
   and a copy or a proxy would lose them: its ints are tested in place and the same object
   is returned. The limit follows: a function that is a field, element or case field of a
   host-made object is not wrapped, and the ints it is later called with or returns go
   untested, as do the ints of an opaque or foreign type. A bare function value is wrapped,
   since a function has no receiver to lose. A value Quill made and hands to the host is
   plain data, so a record, tuple, `Option`, array or data value that holds a function to
   wrap is copied along that path. A function value that crosses in one direction always gets the
   same wrapper (a `WeakMap` per function type and direction in the module), so a host
   that matches callbacks by identity (`on(f)` then `off(f)`) finds its match. The wrapper
   is per module, and its messages name the site that first wrapped the function. A deep data value costs a recursion
   per crossing, which a check build accepts. Float and BigInt operations do not use the
   helper. The proposed Int32 and UInt32 operations wrap. The
   playground enables the check because it runs development code.
   [Number.isSafeInteger](https://tc39.es/ecma262/multipage/numbers-and-dates.html#sec-number.issafeinteger) implements
   the safe integer predicate. Bit-level code
   will use `Int32` and `UInt32`, whose operators wrap as C does (`(a + b) | 0`,
   `Math.imul`, `>>> 0`), as asm.js does (Herman, Wagner and Zakai, the asm.js
   specification, 2013). They are proposed ordinary types, through the [operator
   protocols](#operator-protocols). The decider's interval step drops any edge outside
   ±(2^53 - 1) that it computes by adding, subtracting or multiplying a non-constant.
   An int never needs this under the contract; the drop stays because it is
   conservative and protects a float bound, which has no contract. A float literal is a closed value,
   so a literal float argument meets a range demand ([float-int-conversion](#float-int-conversion)). A closed expression folds
   in binary64, as the emitted code runs it. The folded value is the runtime's
   binary64 value. It is an int only when every intermediate result is within
   ±(2^53 - 1): `(2^53 - 1 + 2) - (2^53 - 1)` folds to 1, not 2, and the proof holds of
   the 1 the program computes. An offset over an int is exact only inside that range,
   as the [linear form](#refinement-decider) states.
2. Every operator goes through an operator protocol. Int `/` and `%`
   (truncating) work on int, Int32, UInt32 and BigInt, and on float as JavaScript's `/` and `%`;
   user types may implement Div and Rem. `&`, `|`, `^`, `<<`,
   `>>` and `>>>` work on Int32, UInt32 and BigInt only, never on plain int.
3. `BigInt` is proposed as a [core](#prelude) type, because it has literals: a JavaScript bigint, with literals such as `123n` and an
   explicit conversion from int.
4. `if c then a else b` is sugar for a match on a bool, and `else` is mandatory.
5. <a id="equality-and-identity"></a>`==` on a float scalar is IEEE equality, emitted as `===`:
   `-0.0 == 0.0` is true, `NaN == NaN` is false, and `1.0 / -0.0` differs from
   `1.0 / 0.0`. So a float `==` is not substitutive. `==` on data (a record, a union
   value or an array) is identity: `DataEqual` holds a NaN equal to itself and tells
   `-0.0` from `0.0`, so equal data can replace each other. (Map keys and Cause
   deduplication still keep `-0` and `0` as one key.) The decider's congruence closure
   needs identity, so it merges two sides of a fact only when it is identity:
   a compiler-made equation (a `let` or a match arm without a float literal), an
   equation whose sides have an int, bool, string, data or refined type, or an equation with a nonzero
   float literal or int on one side. A stated or narrowed `==` between floats, or
   between values of a bare type variable, gives the difference graph the facts
   `a <= b` and `b <= a` and merges nothing; `a <= b` and `b <= a` merge a pair only
   when the pair is identity. No int is `-0`, because every int operation that JavaScript could make `-0` is normalised
   (unary minus, `*`, [`/` and `%`](#int-division), `Int.max`, `Int.min`, `Int.parse`, `Int.fromFloat`, the [`Float` conversions](#float-int-conversion), a derived `Decode`), and the
   [int contract](#numbers-and-conditions) forbids a foreign result of `-0`. `DataEqual` does observe a zero's sign, which is why
   that matters: a `-0` int would differ from `0` at run time where the decider merged them. So an int `==` is identity and needs no normalisation.
   Source: SMT-LIB keeps `fp.eq` (IEEE equality) apart from `=` (identity); Brain, Tinelli,
   Ruemmer and Wahl, [An Automatable Formal Semantics for IEEE-754 Floating-Point
   Arithmetic (ARITH 2015)](https://doi.org/10.1109/ARITH.2015.26) and the
   [FloatingPoint theory](https://smt-lib.org/theories-FloatingPoint.shtml).

<a id="boolean-words"></a>

### Boolean operators are words

`and`, `or` and `not` are keywords, as in Python and Lua. They take bool only, they
short-circuit, and no protocol overloads them, because no protocol can keep
short-circuit evaluation; Rust's `std::ops` has no trait for `&&` or `||` for the same
reason. They are
[core language items](#core), because short-circuit evaluation is control flow, as
`if` and `match` are. Lazy (by-name) parameters wait until a program other than `and`
and `or` needs them, because a function form costs a thunk per call.

<a id="strict-evaluation"></a>

### Evaluation is strict by default and lazy by opt-in

Laziness lives in Effect values, in Seq pull iterators, and in lazy parameters if they
arrive. Lazy by default costs a thunk for each expression not yet evaluated, leaks
space in kernels (foldl against foldl'), and fires defects where a value is forced
rather than where it is written. Reopen this only with a measurement. Sources: Peyton
Jones, ["Wearing the hair shirt" (POPL 2003)](https://simon.peytonjones.org/wearing-the-hair-shirt/); GHC's [StrictData](https://ghc.gitlab.haskell.org/ghc/doc/users_guide/exts/strict.html); [PureScript](https://www.purescript.org/), [Idris 2](https://github.com/idris-lang/Idris2),
[Koka](https://koka-lang.github.io/koka/doc/index.html), [OCaml](https://github.com/ocaml/ocaml) and [Scala](https://docs.scala-lang.org/).

<a id="no-index-syntax"></a>

### Indexing has no syntax

Use `Array.get(xs, i) : Option<a>` (`Array.head(xs)` is the first element), plus [array patterns](#arrays).
`match Array.get(xs, i)` compiles to a bounds check and allocates no Some. Kernels read
and write with the forms of [local do blocks](#kernels). A [proved
index](#refinement-types) needs no Option. **Unsourced.** Measured 2026-10-10 and not
settled. `program/geometry/*.quill` holds one index call, `Array.at` at `index.quill:4`,
and no `Array.get`. `quill check program/geometry/index.quill` accepts it. A copy with
its range bound loosened by one is rejected with "Array.at requires ... i <
Array.length(xs) ... not known here", so the decider proves that index. One site
supports the claim and does not settle whether syntax pays.

<a id="range-folds"></a>

### Loops are folds over ranges

The one loop is a fold over a lazy sequence: `Seq.fold(0..n, init, (acc, i) -> ...)`
compiles to a JavaScript for-loop over the bounds, as Futhark's loop is a fold. The
range `0..n` (P37h) is a value of the sequence type, half-open — `0` to `n-1` — and it
allocates nothing, so a deep range's stack use does not grow. A range is a loop form:
`Seq.fold` is its only consumer, so the checker rejects a range anywhere else. Tail
recursion covers the loops that a range does not fit, and a loop with two pieces of
state folds over a record. The `..` operator binds looser than comparison and tighter
than `not`, so `0..n+1` is `0..(n+1)`.

<a id="automatic-protocols"></a>

<a id="derived-and-automatic-protocols"></a>

### Derived and automatic protocols

- Eq, Ord, Hash, Show and the test generator are automatic, by structure, for every type
  that holds no function and no foreign value, as in Roc. Equality compares structure
  and is directed by the type, never by the emitted shape. Ordering follows declaration
  order. Printing writes Quill syntax. A module implements the protocol itself to
  override it, for example to keep an opaque type's invariant. The emitter emits an
  instance only where it is used.
- Decode and Encode have choices, so a type derives them with a trailing clause:
  `type T = ... derive (Decode, Encode)`. There is no standalone derive form. The
  parser lowers each name to an implementation with no methods, and the checker
  registers it as it registers a written implementation. A field is accepted when it
  is a primitive, a record, an array, an Option that does not nest another, a
  refinement over an accepted base, or a type with an implementation of the protocol.
  A function, a foreign value and a nested Option are rejected by name. Decode accepts
  a named or inline refinement over an accepted base: a named type runs its `holds`, and
  an inline predicate is rendered into the decoder with the same rule-after-fields
  semantics and expected text `{ start: int, end: int } (r.start < r.end)`. The body of a
  derived protocol is written by one walk, `Walk` in `internal/emit/derive.go`, which
  each derived protocol supplies with its own visitor. Encode writes each value in its
  [runtime representation](#flat-data): a record or a one-constructor type as a plain
  object, a union of nullary constructors as the constructor's name, any other union
  as its `_tag` beside its payload fields; a refinement as its base, and an Option
  field as no key for None. Decode writes four functions for each
  type: `check` validates before `build`, `build` runs only where `check`
  holds, `collect` lists every failing path, and `decode` joins them. Structural
  checks do not build decoded fields. A record refinement checks the built base;
  an adapter for a hand-written implementation calls its `decode`, so these checks
  can allocate. An Option field's absent key,
  undefined or null decodes to None, and unknown keys are stripped. A named refinement
  decodes as its base, then runs the type's `holds` predicate, the same one `check` runs.
  A failure names the type and its predicate, as `Port (p >= 0 and p < 65536)` or
  `Range (r.start < r.end)`. When the base is a record, the rule runs only after every
  field is valid; a broken field skips the record rule, and a broken rule reports at the
  record's path. Types that derive and refer to each other are not an initializer
  cycle: a derived function names its fields' dictionaries only inside its body, so
  defining a derived dictionary depends on none of them, and code that runs a derived
  function while the module loads depends on every dictionary the function reaches. A
  cycle of written implementations is still refused, with the position of one of their
  methods. A derive over a type parameter is refused for now. The shape of each
  type comes from `types.Describe`, which the checker and the walk both read. The emitter
  inlines primitives, arrays and options where the type is known. A dictionary is called
  only where a type parameter stands in for the type. No prelude primitive implementations
  are written for this. The design target is under 1 microsecond to decode valid data
  of about 2 kB. On the catalog product schema, the local medians were 3.30 µs
  valid and 4.19 µs invalid, compared with Effect Schema 4.0.2 at 12.92 and
  16.49 µs; gzip bundles were 6,410 and 26,921 bytes. The shared date/URL
  predicates and string-date contract make this a local comparison, not the
  upstream schema benchmark. Full measurements and limits are in
  [bench/RESULTS.md#catalog-decoding](../bench/RESULTS.md#catalog-decoding).

<a id="prelude"></a>

### The compiler knows a core, and a file imports its prelude

1. <a id="core"></a>**The core.** The compiler knows only the declarations that syntax
   or the host boundary gives meaning to. They are one fixed module, `core.quill`,
   written in Quill and embedded in the compiler, with foreign members for the runtime
   kernels. Every file sees the core, and no program replaces it. It holds:
   - the literal types `int`, `float`, `string`, `bool`, `unit`, `bytes`, `BigInt` and
     `never`, and `true` and `false`;
   - Array, with its kernels `length`, `at`, `fold` and `flatMap`; `Seq` and its `fold`;
   - `String`, `Int` and `Float`, with their [kernels](#core-kernels), and the [conversions between int and float](#float-int-conversion);
   - Effect, `ok`, `err`, `Exit` and `acquireRelease`;
   - `Unknown` and `JsError`, which the FFI needs; `proof`;
   - `and`, `or` and `not`;
   - the protocols that syntax calls: Add, Sub, Mul, Div, Rem, Neg, Append, Eq, Ord, Monad and
     the Functor it requires, and the element protocol of [markup](#markup), with their
     implementations for core types, except that the instances of Functor and Monad are
     in the [prelude](#prelude-module), because most of the types they serve (Option and
     Result) are declared there; and `Gather`, whose automatic closed-record evidence
     types [record `all`](#all-over-records).

   A match on an effect's failures is syntax, not a function.
2. **Syntax resolves by identity.** `+`, `==`, `do`, a literal and markup resolve to the
   core declaration itself, not to a name in scope. So membership in the core is what
   marks a language item, and no attribute marks one. Every literal type is in the core,
   so literal syntax binds in every file.
3. **Protocols are the way to extend syntax.** A program gives `+`, `==`, `do` or markup
   a meaning for its own type by implementing the protocol. It cannot rebind the name.
4. <a id="prelude-module"></a>**The prelude is an ordinary module.** `quill/prelude`
   holds Option, Result, `Array.get` (written over `at`, with the bound proved),
   `Array.map`, Ref, Map, Foldable, `ensure` and the generic operations. A file imports it as it
   imports any module: `import "quill/prelude"`. Its embedded Quill source joins
   the common module set for loading, checking, inspection and emission. Instances
   are available through a module's import closure, not through unrelated roots
   checked in the same call. The core uses nothing from the prelude.
   The prelude implements the core's Functor for Option, Result (`Result<e>`), Array and
   Effect, and Monad for Option, Result and Effect, so a `do` block over an Option or a
   Result needs no declaration in the program: the first `None` or `Err` ends the block.
   A program cannot declare a protocol named Functor or Monad, because the core owns the
   names. Option's functions are the namespace `Option`, which a file gets with the
   prelude: `getOrElse(option, fallback)`, `map`, `andThen`, and the tests
   `isSome(option)` and `isNone(option)`, each `Option<a> -> bool`.
   <a id="stdlib-modules"></a>The standard library is embedded the same way. Each `stdlib/<name>.quill`
   is the module `quill/<name>`, imported by that name (`import "quill/resource"`); a
   `_test.quill` file is not a module. A name that is embedded never resolves against the
   importer's directory. The compiler owns the module identity, which is the rule a
   compiler-only block such as `import runtime` needs.
5. <a id="import-all"></a>**An import without braces brings every public name.** A local
   declaration, or an import that names the item, wins over it. When two imports without
   braces bring one name, a use of that name is an error and the imports are not, as in
   [Haskell 2010, section 5.5.2](https://www.haskell.org/onlinereport/haskell2010/haskellch5.html).
6. **Implementations are keyed by declaration identity,** not by name, so a program's
   own Option and the prelude's Option are two types, each with its own implementations.
7. **Cost.** A core kernel keeps its direct emission. A prelude function emits one call,
   as the runtime helper behind Option's functions does today. **Unsourced:** the emitted
   corpus before and after the prelude moves into Quill settles it, and so does the
   compile time that an implicit prelude would add.

Rust marks each language item with `#[lang]` because `no_core` lets any crate supply
them ([lang items](https://rustc-dev-guide.rust-lang.org/lang-items.html)). Quill's core
is fixed, so the module is the mark. GHC's
[RebindableSyntax](https://ghc.gitlab.haskell.org/ghc/doc/users_guide/exts/rebindable_syntax.html)
binds syntax to whatever name is in scope. Quill rejects it: the protocols already
extend syntax, and a second way would stop the emitter from knowing that `+` at int is
JavaScript's `+`. The explicit import is PureScript's: the compiler gives each module
only [`Prim`](https://pursuit.purescript.org/builtins/docs/Prim), and the module writes
`import Prelude`.

<a id="array-flat-map"></a>`Array.flatMap(xs, (value, index) -> items)` joins
one output array per input element, in input order. It leaves input and callback
arrays unchanged, and its runtime loop is linear in the input plus output size.
The catalog uses it to collect decoded products and failing paths without repeated
copies of an accumulated array. Source: ECMAScript's
[Array.prototype.flatMap](https://tc39.es/ecma262/#sec-array.prototype.flatmap).

<a id="array-predicates"></a>`Array.filter(xs, p)`, `Array.find(xs, p)`, `Array.any(xs, p)` and
`Array.all(xs, p)` take a predicate `a -> bool`. `filter` keeps the accepted elements in
input order, `find` answers the first as an `Option<a>` (so it is bound with `get` and
`head` where `Option` is imported), and `any` and `all` stop at the first element that
decides: `any` of an empty array is `false` and `all` of an empty array is `true`. Each
is a runtime loop, so its stack use does not grow with the array, and each has a `D` form
for marked code ([stacksafe calls](#stacksafe-calls)). **Stated limit:** filtering does not
refine. `Array.filter(xs, p -> big(p))` is an `Array<a>`, never an `Array<a where big>`, because
the checker does not read a predicate's body as a claim about the elements it keeps.

<a id="namespace-imports"></a>

### A namespace import qualifies a module's names

`import "quill/time" as Time` binds each public value, type and constructor of the
module under `Time.`: `Time.inZone`, `Time.Zone`, `Time.IsoDate.check`. The module itself
stays flat: it declares `inZone`, and only the importing file writes the qualifier. A
file may import one module both ways, `import "quill/time" { IsoDate }` beside
`import "quill/time" as Time`, so a type that recurs stays bare and every function
names its module.

1. **Parsing.** `as` on the path's line names the namespace, a capital name (P19p).
   `Ns.Upper` is one qualified name in a type, an expression or a pattern (P2a),
   because nothing else puts a capital name after a dot. `Ns.lower` is a qualified name
   only when the file imports a namespace `Ns`; otherwise it is field access (P43), as
   in `String.length`. The parser reads the file's imports from its tokens before the
   main pass, so a use above its import reads the same.
2. **Checking.** A namespace import binds one namespace in the [module
   scope](#checker-scope): `Ns.name` means the public declaration `name` of the
   namespace's module. The scope holds one entry for the namespace, not one per
   member, so `Time.Zone` and a braced `Zone` are one identity and one object. A
   constructor's tag, a match's exhaustiveness and the label of an error row
   (`Effect<never, Geo.TooBig, int>`) use the name the identity was declared with, so a
   qualified constructor matches in the declaring module and a qualified error meets
   its bare spelling. A protocol may be qualified in a constraint and an `implement`
   head (`implement Geo.Sized<Box>`, P14d), and `Geo.Sized.size` names its method.
3. **A namespace writes its module's label.** In R and in a provide key, the namespace
   name is the module's label: `Effect<Clock, never, int>`, `provide { Clock: fake } in
   body` ([module label](#module-label)). As another type argument it is the module's
   members, `Layer<never, never, Clock>` ([layer type](#layer-type)). The checker keys the label by the module's
   identity, so the name an import chooses does not change the row: two files that
   import one module under two names write one label. Record fields are always lower
   case, so a capital key can only mean a module. A namespace also qualifies member
   calls, `Clock.now(())`.
4. **A namespace used as a value reads the provided module, and `Ns.layer` is its
   default layer.** For a resource module, `Clock` alone has type `Effect<Clock, never,
   surface>` in every position, and `clock <- Clock` binds the surface ([build
   captures](#build-captures)). `Clock.layer` is the module's default layer, which the
   compiler makes from the module body, and a provide, `fresh` and `lazy` take it
   ([provide a module](#provide-a-module)). No module exports a value named `layer`,
   because `Ns.layer` names a module's default (S37). A module with no member is
   refused too, so the name has one meaning in every module, and a module that gains
   a member does not change what its importers' `Ns.layer` names. Prior art: Effect 4 gives
   a service class a static `layer` field, as in `static readonly layer:
   Layer.Layer<McpServer> = Layer.effect(McpServer)(McpServer.make)` (effect 4.1.4,
   `src/ai/McpServer.ts:1484`; also `src/cluster/MessageStorage.ts:1331` and
   `src/cluster/internal/entityReaper.ts:58`;
   [effect-smol](https://github.com/Effect-TS/effect-smol)).
5. **Errors.** A namespace alone as a type, outside R, is a resource module's members
   ([layer type](#layer-type)), so `fake : Counter` is a record of Counter's members.
   The namespace of a module with no members is not a type (S11), so `f : Geo -> int`
   is refused with a hint to name a member. A module with a member that has no body ([bodiless
   member](#bodiless-member)) has no default, and `Mail.layer` is refused with the
   reason and the provide that supplies the label: `provide { Mail: fake } in body`
   (S11). A namespace of a module with no members, such as `x = Time`, is not a value
   and is refused with the same hint as a type (S11). `Time.nope` names a
   public member of the module or nothing (S15), and the report quotes the path as the
   import wrote it; a member that is not `pub` is refused the same way. `Geo.Dot` with
   no `as Geo` import is refused (S11). One namespace for two modules is refused at the
   import (S7), and so is one module under two namespaces, so a printed type has one
   name for each module.
6. <a id="namespace-shares-type-name"></a>**A namespace may share a type's name, not a
   name with members.** Without a namespace, the checker reads `Upper.lower` as a
   method of the protocol `Upper` (`Sized.size`) or as a field of the value `Upper`, which has a record type:
   a core namespace (`String.length`), the prelude's `Option` (`Option.map`), a
   refined type (`Port.check`) or a capitalized foreign value (`Math.floor`). A
   namespace with one of those names, declared in the file or imported, would give
   `Ns.member` two readings, and S7 refuses it at the import. A type, an alias, a
   constructor and an error have no members, so `import "quill/stream" as Stream`
   beside `{ Stream }` reads one way: `Stream.fold` is the namespace's and a bare
   `Stream` is the type. A shared constructor or error keeps its bare uses as well:
   `Dot` and `err(TooBig { … })` are the braced import's.
7. **Emission.** A namespace erases to the bindings it qualifies: the import line is
   `import { inZone as Time$inZone } from "./time.js"`, and only members the file uses
   are listed. `$` cannot start or continue a Quill name, so `Time$inZone` collides
   with no binding. A named import keeps each member a static binding, which the
   emitter's reference marking and a bundler's tree shaking both read; `import * as`
   would hand both an object. **Stated cost:** a member a file reaches both bare and
   through a namespace is listed on two import lines of one module,
   `import { area as Geo$area } from "./geo.js"` and `import { area } from "./geo.js"`.
   A label erases too: the runtime key is the module's identity ([service
   keys](#service-keys)), not the namespace text. A builder builds the module's default
   only when the label is in its body's R ([memoized defaults](#memoized-defaults)).
7. <a id="core-namespaces"></a>**The core namespaces are not module namespaces.**
   `String`, `Int`, `Float` and `Array` are core values the checker owns, with
   [kernels](#core-kernels) that emit in place, and `Option` and `Array.get` come from
   the prelude. They read like a namespace (`String.length`), and a module cannot be
   imported under one of their names (S7). They stay values: a kernel needs no import
   line, and `Array` gathers members from the core and the prelude, which one module's
   namespace cannot. Unifying them would cost every kernel call an import, and the
   [speed and size](#speed-and-size-first) rule refuses that.
8. **Names drop the prefix the namespace carries.** `quill/stream`'s runs are `fold`,
   `collect` and `forEach`, read as `Stream.collect`; they were `runFold`, `runCollect`
   and `runForEach`. A name that a namespace would repeat is renamed, with no alias left.

Prior art. Go binds an import's package name in the file block and reads a member as a
qualified identifier, `m.Sin` after `import m "lib/math"`, and only exported identifiers
are reachable ([Go spec, import declarations](https://go.dev/ref/spec#Import_declarations),
[qualified identifiers](https://go.dev/ref/spec#Qualified_identifiers)). Elm's
`import Post as P exposing (Post)` qualifies the module under `P` and exposes one name
bare, its `Post` module is built around a `Post` type, as `List` is around `List`, and
its guide recommends `exposing` "pretty rarely"
([Elm guide, modules](https://guide.elm-lang.org/webapps/modules.html)). Gleam names a
module by the last part of its path, renames it with `as`, and advises that "it is best
to use qualified imports" ([Gleam tour, modules](https://tour.gleam.run/basics/modules/),
[unqualified imports](https://tour.gleam.run/basics/unqualified-imports/)). OCaml reads a
structure's components in dot notation, `Fifo.add`, and `open` brings every identifier
of a module into scope, as Quill's [import without braces](#import-all) does
([OCaml manual, modules](https://ocaml.org/manual/5.2/moduleexamples.html)). Quill
differs from Go and Gleam in one place: the namespace is always written, because a
module path ends in a lower-case segment (`quill/time`) and a namespace is a capital
name, so a default would be a guess at the capitalisation.

<a id="core-kernels"></a>
<a id="string-operations"></a>

### Strings and ints are core kernels

`String` and `Int` are core namespaces beside `Array`, and every member of either is a
kernel: a function the emitter writes as the JavaScript its declaration names, with no
runtime helper between the call and that JavaScript. They exist because the language has
`++`, `==` and comparison over strings and nothing else, so each of these operations was
a foreign helper a program had to declare and trust: seventeen of them, plus two
`String.prototype` methods, on the programs ported so far. They are in scope in every
module with no import, and they are kernels rather than prelude functions so a call costs
one JavaScript expression and nothing else ([speed and size first](#speed-and-size-first)).

1. <a id="core-kernels-emit-directly"></a>**A kernel emits as the JavaScript it names.**
   `String.length(s)` emits `s.length`, `String.trim(s)` emits `s.trim()`, `Int.max(a, b)`
   emits `(Math.max(a, b) + 0)`, and so on: one expression, in place, with no import. The
   `+ 0` is the one [int division and remainder](#int-division) uses, because `Math.max` of
   two negative zeros is a negative zero and no int may be `-0`.
   A template places its arguments bare — a method kernel's receiver stands before the
   dot — so a substituted argument is parenthesised to postfix level: a compound
   receiver keeps its parentheses, and `String.length("ab" ++ "cde")` is
   `("ab" + "cde").length`, never `"ab" + "cde".length`.
   A kernel is a FUNCTION of its declared arguments, so a kernel that is only referenced
   (`sizeOf = String.length`) emits the same call lifted to a function of that arity, which
   is how a kernel reaches `Array.fold` whole. A member of either namespace the emitter
   does not know is refused, because the namespace name is the JavaScript global of that
   spelling and a read of it is a call that silently does something else.
2. <a id="code-units"></a>**A Quill string is a JavaScript string, so a count is a count
   of code units.** `length`, `take`, `drop`, `dropEnd`, `padStart`, `padEnd`, `repeat`
   and `chars` count and cut UTF-16 code units, and string order is by code unit, which is
   the [Ord](#ord) decision and the same one JavaScript `<` makes. `chars` returns the code
   units as one-element strings, so `Array.length(String.chars(s))` is `String.length(s)`
   for every string; a character above the basic plane is two elements. A code-point API
   is a later addition beside this one, never a change to it: a language that counts code
   units in `length` must not count characters in `chars`.
3. **A count is a count of what comes first, so a negative one is refused.** `take`,
   `drop`, `dropEnd`, `repeat`, `padStart` and `padEnd` each `requires n >= 0`, as `at`
   requires its bound ([preconditions](#preconditions)): the checker proves it where it can
   and refuses the call where it cannot, rather than reading the string from the other end.
4. **The semantics a host leaves open are stated here.** A pad brings a string UP TO a
   width and never cuts one, so a width below the string's own length leaves the string as
   it is. `lines` drops the one newline that ends the last line, so the lines of `"a\nb\n"`
   are two and not three. `words` cuts at a run of whitespace and drops what is left empty,
   so the words of `" "` are none. `replace` replaces EVERY occurrence: JavaScript's own
   `String.prototype.replace` replaces only the first, which no caller of that name
   expects, so the kernel names `replaceAll`. `split` keeps the empty pieces and `join`
   reads them back, which is what makes the pair a pair.
5. **`Int.max` and `Int.min` are `int -> int -> int`.** No `Float.max` or `Float.min`
   exists, because no ported program calls one and a float's `max` would have to answer
   the NaN question the [int contract](#numbers-and-conditions) keeps away from ints. The
   only conversions between the two types are the ones in
   [float-int-conversion](#float-int-conversion), so an int kernel never sees a value that
   is not an int.
6. **`String.head`, `Int.parse`, `Int.fromFloat` and `Float.parse` are prelude members, not
   core kernels.** Their result
   is `Option`, a [prelude](#prelude-module) type the core cannot name, so none is
   declared in `core.quill`. The checker merges their types into the `String`, `Int` and
   `Float` namespaces the way it merges `Array.get` into `Array`, only for a file that imports
   the prelude. `head` is the prelude expression
   `if String.length(s) == 0 then None else Some { value: String.take(s, 1) }`, and
   `parse` is `Some`/`None` over `Int.isNumeral` and `Int.fromNumeral`. The emitter writes
   each call inline, through the same kernel path the other String and Int members use,
   because those namespaces have no runtime object to hang a helper on (`Array` has one,
   which is why `Array.get` is a runtime helper). There is no second path: the checker
   merge and the kernel path are the existing mechanisms, and the only new fact is that
   these members name `Option`.
7. **Cost, measured on `program/catalog`, the one ported program that builds.** Its
   foreign block declares seventeen members; three of them are kernels now, so the block
   loses 114 bytes of declarations and `decode.mjs` loses its 50-byte `strLen`. The
   fourteen call sites that used them each state the fill they must now name, so the
   emitted module is 46 bytes LARGER and the source is 114 bytes smaller: a pad that names
   its fill is five bytes per call site, and that is the whole price. What the slice buys
   is not bytes: three of the seventeen unchecked promises about the host are gone, and a
   program that pads with a digit writes one call instead of a second function. A runtime
   helper was the alternative and nothing needs one: every member is one JavaScript
   expression, so there is no import and no bundle cost. Elm's
   [`String`](https://github.com/elm/core/blob/master/src/String.elm) is the prior art for
   the surface, down to `head` returning `Maybe Char`; Rust's
   [`str`](https://doc.rust-lang.org/std/primitive.str.html) is the prior art for counting
   bytes, characters and code points as three separate questions, of which Quill asks one.

<a id="int-parse"></a>
8. **A numeral is an optional `-`, then decimal digits, then a value in the safe-integer
   range.** `Int.isNumeral(s)` emits as `/-?\d+$/.test(s) && Number.isSafeInteger(Number(s))`,
   and `Int.fromNumeral(s)` emits as `Number(s)`, with `requires Int.isNumeral(s)`
   discharged where the checker proves it ([preconditions](#preconditions)), exactly as
   `Array.at`'s bound is discharged before the runtime reads the array. Leading zeros are
   allowed: they name the same integer. A leading `+`, whitespace, an exponent, a decimal
   point and a non-ASCII digit are not numerals. The range check refuses a digit string
   `Number` would round out of the safe range.

<a id="float-int-conversion"></a>
9. **Int and float convert by named functions, and a float that cannot become an
   int is refused or answered `None`.** `Int.toFloat(n)` is total and exact: every safe
   int is a binary64 value, and no int is `-0`, so the result is `n` itself and emits as
   `(n)`. The other direction has four rounding rules, each a core kernel that
   `requires -9007199254740991.0 <= x and x <= 9007199254740991.0`:
   `Float.trunc` (toward zero), `Float.floor` (toward negative infinity), `Float.ceil`
   (toward positive infinity) and `Float.round` (to the nearest int, **half away from
   zero**, so `round(2.5)` is 3 and `round(-2.5)` is -3). The range check also refuses
   NaN and both infinities with no separate `isFinite`, because every comparison with
   them is false. A literal argument meets the demand because the decider folds a float
   literal as a closed binary64 value, as it folds an int literal; a computed argument
   meets it by narrowing with the same two comparisons (`if x >= -100.0 and x <= 100.0`).
   An argument the checker cannot bound is refused, the way an unproved divisor is.
   `Int.fromFloat(x)` is the form for such a value: it truncates toward zero and answers
   `None` outside the range, including NaN and the infinities, so it makes no demand.
   `Float.parse(s)` answers `Some` for an optional `-`, decimal digits, an optional
   fraction and an optional exponent whose value is finite, and `None` otherwise (`".5"`,
   `"+1.5"`, `"NaN"` and `"1e999"` are `None`). It accepts `"-0"` as the float `-0`,
   because a float may be `-0`. No conversion to int returns `-0`: each adds `0`
   ([numbers](#numbers-and-conditions) item 1), and `round` does so for the `-1 * 0` it
   would make from `-0.4`.
   `Math.round` was not used as the rule because it rounds half up (`Math.round(-2.5)` is
   -2), which makes `round(-x)` differ from `-round(x)`; the emitted form is
   `Math.sign(x) * Math.round(Math.abs(x))`, which is exact because `Math.round` of a
   non-negative double is exact, including `0.49999999999999994`, which a `+ 0.5` then
   truncate would round up. Sources: Rust
   [`f64::round`](https://doc.rust-lang.org/std/primitive.f64.html#method.round) and OCaml
   [`Float.round`](https://ocaml.org/manual/5.3/api/Float.html#VALround) round half away
   from zero; Haskell's [`round`](https://hackage.haskell.org/package/base/docs/Prelude.html#v:round)
   rounds half to even, and ECMAScript's [`Math.round`](https://tc39.es/ecma262/multipage/numbers-and-dates.html#sec-math.round)
   half up, and neither is taken. Rust's `as` saturates and OCaml's `int_of_float` is
   unspecified out of range; Quill refuses or answers `None` instead of choosing a value.
   Unvalidated: no ported program converts yet, so these names are not stress-tested
   on a real program.

<a id="string-length-fold"></a>
10. **A string literal's length is folded like a numeric literal.** This is the
    `String.length` kernel of [closed evaluation](#closed-evaluation), which has the one
    rule for every call on literals (`foldClosedCalls`); a string with a backslash is not
    closed, because its escapes are not decoded. The checker rewrites
    `String.length("hello")` in a demand to the int `5` before the decider reads it, so a
    literal meets a refinement on `String.length` (`type Body = string where s ->
    String.length(s) >= 1`). The count is UTF-16 code units of the decoded literal,
    because the emitted `s.length` counts them (`"😀"` is 2); a name is not folded.

<a id="markup"></a>

### Markup is syntax, and the rendering model is a library

Quill has JSX-style markup, and the compiler knows nothing about reactivity.

1. <a id="markup-templates"></a>**Template plus holes.** A markup tree becomes one call
   of the element protocol, with its static HTML and its holes:
   `template("<button>Clicked <!> times</button>", [count])`. A library can then clone a
   prebuilt template, which is where Solid's speed comes from. The element protocol is in
   the [core](#core), and a rendering library implements it, so a program may supply its
   own renderer.
2. **A hole goes through a protocol that the library defines.** The library's
   implementation for a type decides whether a hole is live or static. A run-once
   library binds `Atom<a>` to its DOM position and writes an int once. At a known type,
   the use is a direct call.
3. **Components.** A capitalised tag calls the function of that name with a props
   record, whose `children` field holds the children. A lowercase tag is a host
   element. Markup starts only where an expression starts, so `a < b` stays a
   comparison. `<>...</>` is a fragment, `{...record}` spreads props, and text and
   whitespace follow JSX.
4. **Host props are records generated from WebIDL.** The handler type is a type
   parameter: `ButtonProps<h>`, with `onClick: h`. Each library fixes h. A run-once
   library uses an [effect callback](#effect-callbacks), and an Elm-style library uses a
   message. Omitted attributes are [field defaults](#field-defaults).
5. **No control-flow syntax.** `if` and `Array.map` go in holes. Live control flow is
   library components: Show over an `Atom<bool>`, and a keyed For.
6. <a id="markup-explicit-derivation"></a>**A derived live value is written:**
   `Atom.map(count, c -> c * 2)`. No read is tracked implicitly, so `count * 2` on an
   `Atom<int>` is a type error. Svelte 5's compiler-known reactive state was weighed and
   not taken for this reason.
7. <a id="markup-two-libraries"></a>**Two libraries, in Quill, on the same markup:** a
   run-once library on the fibrae model (components run once per mount, an atom graph,
   cloned templates, component lifetimes on fibers and scopes), and an Elm-style library
   (a model, an update, a view that reruns, and diffing). The element protocol serves
   the DOM and HTML strings.
8. **Measured, not argued.** The js-framework-benchmark app is written in both
   libraries and measured for size and speed against the published Solid and Elm
   numbers. The playground UI is then written in Quill, with the library that wins.
   Until that measurement exists, this entry is **unsourced** beyond its prior art.

Sources: fibrae (`~/build/fibrae`, its `doc/design/`), [Solid's compiler](https://github.com/solidjs/solid), [Elm's Html](https://guide.elm-lang.org/webapps/navigation), and
[Ur/Web](https://adam.chlipala.net/papers/UrWebPOPL15/) for typed XML.

---

## 6. Modules and the host boundary

<a id="modules-are-rows"></a>

### Modules are rows

A module's public row is the union of the R rows in the types of its public bindings. A
capability that a public function uses reaches every caller through that function's
type, and a private helper's use reaches callers through the public function that calls
it. So no capability that a caller runs is hidden. A [resource
module](#resource-modules) is the one case where a use does not reach callers: a
dependency that its build reads with `name <- Ns` is in the R of the builder, and a
caller's row holds the module's label ([build captures](#build-captures)). A module's
requirement summary is its
public row, plus the public row of each module it imports, plus the R of `main`. Tools
show the summary. The [host contract](#host-contract) comes from the R of `main` alone.
Module rows are inferred, not declared, because a declared row is a promise that the
compiler does not check against use. This follows from [rows are
inferred](#rows-are-inferred). The grammar states the import syntax.

<a id="module-paths"></a>

### Module identities and output paths

File builds identify each Quill module by its cleaned absolute source path. A relative
import resolves from its importer's directory. Absolute and relative spellings of the
same path load one module. This is a lexical path rule; it does not resolve symbolic
links. Virtual modules can use relative names in the same directory tree.

The loaded disk modules' common directory is the source root. Each output path is the
source path relative to that root, with `.quill` or `.quill.md` replaced by `.js`.
Source maps sit beside their JavaScript files. Builds reject sources that would write
the same output path. Every output stays under the selected output directory. The
entry can sit in a subdirectory: `source/app/main.quill` importing
`../lib/value.quill` produces `output/app/main.js` and `output/lib/value.js`.
Embedded modules keep their import names under that output root: the prelude
writes `output/quill/prelude.js`. They do not move the disk source root.

The same mapping serves the build command, the test command, the compiler's Node
test drivers and the playground. Inspection returns each source identity in `name`
and its output JavaScript path in `module`. Ordinary imports and protocol dictionary imports use the JavaScript
target relative to the importer. Removing one common prefix from every source path
preserves these distances, including imports above the entry directory. The runtime
import uses the supplied specifier.

Ordinary JavaScript imports contain only value names the emitted code references,
tracked by checked declaration identity. Types erase. Constructor
expressions emit inline as strings, tagged objects, or plain objects, according to
their checked representation. They need no JavaScript export binding. Imported
values take precedence over core foreign bindings of the same name.

<a id="checker-scope"></a>

### The checker resolves a name through one scope to one object per declaration

The checker answers "what does this name mean?" in one place. A module's scope maps
each name to the identity of a declaration (`DeclarationID`, its module and declared
name). An object, one per identity, holds the facts about that declaration: those
a name from another module can reach, and for a declaration of the file, what it
states beside them. The state of the check in progress is a third
thing, kept apart from both.

1. **The scope.** It holds the bare names of the module: its own declarations, the
   core, the prelude, and each name a braced or brace-less import brings. It also holds
   each namespace, as the public names of one module, and the names that two brace-less
   imports bring at different identities, which mean nothing (S15). The lookup rule is:
   a bare name is looked up in the bare names; `Ns.name` is looked up in the namespace
   `Ns`. A [namespace import](#namespace-imports) is that rule and one scope entry,
   not one entry per member, and `Time.Zone` and a braced `Zone` resolve to one
   identity and so to one object. The declared name is the identity's name, so a tag,
   a row label and exhaustiveness ask the scope for it (`declaredName`), not the text.
2. **The object.** It holds the facts about one declaration that an import can
   bring: its type and scheme, whether it is monomorphic, its constructor, the
   constructors of a declared type, its alias, refinement, fact or predicate alias,
   and whether an imported declaration is stacksafe-marked. An import writes each
   fact on the object of the declaration's identity, so every name of the
   declaration reads the same fact. Each name an import lists still localizes the
   declaration's type variables, and the object keeps the last; localizing once per
   declaration would renumber fresh type variables, which reach diagnostics.

   The facts that only the file's own declarations have, and that no import carries,
   are on the object as its `own` part: the signature and its predicates, whether
   the signature is `pub` or `assume`d, the aliases the written types name, and the
   body that a proof may unfold. A signature with no value also has an object, at
   the identity `DeclarationID{file, name}` that its value would have. No name in the
   scope means that object, so the checker checks the signature's type and reads
   nothing else from it. Its scheme still goes to whatever declaration the scope
   binds the name to (`ts-cbcd7d` asks whether to refuse such a signature).

   A member of an `import foreign` or `import runtime` block has its binding on the
   object too: the host, the JS name, the member kind and the elaborated type. The
   core's blocks write it on the core's objects and the file's blocks on the file's,
   so it is not part of `own`. An import does not carry it: to an importer, a member
   of a `pub import foreign` block is a Quill value. Every rule that asks whether a
   name is host code reads the object of the declaration the name means. A file's own
   `ok`, `err`, `expect` or `acquireRelease` therefore shadows the core's foreign
   member of that name, and to the result-fact trust rule, the stacksafe callee rule,
   the F2/F3 entry rule and lemma totality it is Quill code, as the same function
   under any other name is.

   Two tables stay outside the object. A service is keyed by its row
   label, which stays bare under a namespace. The
   [module facts](#module-facts-two-kinds) and the declared refinements are
   registries of every module the check reaches.
3. **The state of one check.** The members of the group being inferred, the unions
   not yet bound, the placeholders of written unions, where each case of a join came
   from, and the context of the expression being inferred (the facts known at this
   point, the result fact being enforced, the entry form) live only while `check`
   runs. They are one struct, `checkState`, beside the scope and the objects, so a
   reader sees which fields a finished module still carries.
4. **Files by concern.** The checker's code is split into one file per concern
   (expressions, calls, declarations, built-ins, names), and a test holds `checker.go`'s
   line count and the `Checker` field count at or below their current values.

`Scope` in `scope.go` is a different thing: the lexical scope of a checked tree, which
says whether an occurrence inside a body means a group member or a local that shadows
it. The module scope answers the question for the names a module declares and
imports; a local binding never enters it.

**Reason.** Before this structure, names resolved through 24 tables keyed by name, so a
new kind of name cost a write to each of them. Namespace imports (commit f597d9f) wrote an
`Ns.name` key into each table and recovered the declared name from the text at 18 sites.
Measured on 2026-11-19 against go/types, which is about the same size (24.9k lines
against 23.9k): function sizes match (p50 11, p90 38, p99 108 lines), but `checker.go`
was 7,214 lines against go/types' largest file of 1,387, and `Checker` had 77 fields and
476 methods against 29 and 199.

**Evidence.** Go's type checker keeps one `Scope` of `Object`s per package, keyed by
name ([go/types scope.go](https://github.com/golang/go/blob/go1.27.3/src/go/types/scope.go),
[object.go](https://github.com/golang/go/blob/go1.27.3/src/go/types/object.go)). A
qualified identifier `pkg.Name` resolves through the `PkgName` object in the file
scope to a lookup in the imported package's scope
([call.go, `selector`](https://github.com/golang/go/blob/go1.27.3/src/go/types/call.go)),
so an import adds one name, not one per member.

<a id="import-javascript"></a>

### Importing JavaScript

A declaration is its author's promise that a JavaScript value has a Quill type. The
compiler cannot check JavaScript. A call is direct wherever the JavaScript shape and the
Quill representation agree: numbers, strings, booleans, records, arrays, and functions
at their definition arity. The compiler converts only where the declared type determines
the conversion.

1. <a id="foreign-binding-time"></a>**Binding time.** A library is bound at build time
   with `import foreign js "pkg" { ... }`: a static import, called directly inside the
   module that declares it. That module is a [resource module](#resource-modules), so
   its members put its label in their callers' R, and a provide may swap the whole
   module at run time for a test. The compiler's own runtime is bound by an
   [`import runtime` block](#runtime-block), never by a foreign path.
2. <a id="foreign-syntax"></a>**Syntax:** `import foreign js "date-fns" { type Date,
   format : (Date, string) -> string }`. Opaque JavaScript types are `type Name`
   members. The other member forms are [methods and properties](#foreign-methods) and
   [JavaScript names](#js-names). A call enters Effect through the
   [entry forms](#effect-members).
3. <a id="foreign-purity"></a>**A host member describes a JavaScript value.** Its type
   holds no Effect (F1). A call that returns a plain value stands where any expression
   stands. A call that returns `unit` is a side effect, and it stands only in the thunk
   of `sync` or `trySync` (F3). A call that returns a `Promise<a>` stands only in the
   thunk of `promise` or `tryPromise` (F2). This is the trust of a `.d.ts` file, as in
   ReScript, Gleam and PureScript. The trust has a boundary: a member with a non-`unit`
   result is assumed deterministic when it stands outside an entry form, and a false
   declaration breaks congruence (`f(a) == f(a)` is then unsound). F3 cannot see a
   member that changes host state and returns a value; the author wraps its call in
   `sync`. Measured on the corpus ([bench/RESULTS.md](../bench/RESULTS.md#ffi-boundary-explicit-entry-forms-against-the-marked-call), measurement 6): of 62 host
   members, 19 return `unit` (F3) and 1 returns a Promise (F2); of the other 42, five
   have a side effect (the webgl `createShader`, `createProgram`, `createVertexArray` and
   `createBuffer`, which return a new host object on each call, and `getContext`, whose
   first call creates the canvas's context and whose later calls with the same type return
   it), and five read host state that other code can change. The author wrapped all six call sites of the five in `sync`;
   the checker enforced none. F2 and F3 report 0 diagnostics on the corpus, because the
   corpus was migrated with the rules. A declaration may state a fact about its result only by
   [`assume`](#assume), which the compiler lists.
4. <a id="js-error"></a>**Errors are JsError, and the entry form decides.** JavaScript
   has one failure channel for expected failures and bugs, and Quill has two. The
   core's JsError carries the name, the message, the stack and the original value.
   `trySync` and `tryPromise` make a throw or a rejection a typed failure, with
   JsError in E. `sync` and `promise` make it a defect, with E `never`. Host services
   follow the same rule. A throw anywhere else in a runtime step is also a defect holding
   a JsError built from the thrown value, so one throw has one representation. A JsError
   defect prints as `<name>: <message>` (`DefectText` in the runtime's cause module).
   Sources: Effect 4's
   [`tryPromise`](https://effect.website/docs/v4/getting-started/creating-effects), and [wasm-bindgen's `catch`](https://wasm-bindgen.github.io/wasm-bindgen/reference/attributes/on-js-imports/catch.html).
5. <a id="sync-or-async"></a>**Sync or async is written, not tested.** `sync` and
   `trySync` run a thunk that answers at once. `promise` and `tryPromise` run a thunk
   that answers with a `Promise<a>` and wait for it. An interrupted fiber stops waiting
   on a Promise and discards its result. The call of a service member declared to
   return Effect goes through the runtime's boundary (`Perform`), which tests the
   answer for a thenable once per call, as `await` does; a member declared with a
   plain result is lifted whole (`Succeed`). A service keeps this implicit boundary.
   A host method reached through a service value enters Effect with `sync` too: there
   is one way into Effect from a host call. Measured ([bench/RESULTS.md](../bench/RESULTS.md#ffi-boundary-explicit-entry-forms-against-the-marked-call), measurements 1,
   2 and 5): the marked call costs 174 ns more than a pure Quill call, in all 21 samples, and a
   `sync` call's excess over a pure call (80 ns) did not resolve; the difference between
   the two did not resolve (19 of 21 samples). Migrating the webgl
   example rewrites 63 lines and changes no line count. Its bundle grows 252 bytes
   minified (1.4%), probably because each of 37 thunks emits a closure (read from the
   emitted code, not measured), while a small foreign program's bundle shrinks 974 bytes
   (7.5%).
6. <a id="nullable-option"></a>**Nullable values.** Option stays tagged,
   `{ _tag: "Some", value }`, as Effect 4's Option is. A declared `Option<T>` at the
   boundary converts from null and undefined. A nullable Option would break on
   `Option<Option<a>>`.
7. <a id="arrays"></a>**The sequence type is an immutable JavaScript array, `Array<a>`.**
   There is no list type.
   - The builtins are `Array.fold`, `map`, `length` and `get`. The rest is written with
     them, with spread and with recursion.
   - A literal is `[1, 2, 3]`, and it may hold spread elements. `[x, ...xs]`,
     `[...xs, x]` and `[...a, ...b]` copy, in O(n). Fixed patterns, `[]`, `[x]` and
     `[x, y]`, compile to a length test and an index. A rest pattern `[x, ...rest]`
     needs a length of at least the fixed count, and `rest` is a copy. Element patterns
     nest, and [exhaustiveness](#exhaustiveness) covers them.
   - The compiler makes the two quadratic rest shapes linear. _Consuming_:
     `[x, ...rest] -> go(rest)`, with a rest that does not escape, walks one array with
     an offset, as [Roc's seamless slices](https://www.roc-lang.org/docs/alpha3/Str/) do. _Building_: `[f(x), ...go(rest)]` in tail
     position pushes into one output array, which is tail recursion modulo cons (OCaml
     4.14 `[@tail_mod_cons]`; [Leijen and Lorenzen, POPL 2023](https://doi.org/10.1145/3571233)). A rest that escapes is
     copied once, where it escapes. At 100,000 elements, sum falls from 12.3 s to
     0.2 ms (`bench/RESULTS.md`).
   - Rest as an O(1) view needs a wrapper that is not a plain JavaScript array.
     ReScript, PureScript and Effect-TS use the array, and Gleam's JavaScript lists
     show the cost of converting each value.
8. <a id="foreign-types-by-hand"></a>**Types are written by hand.** A tool on
   TypeScript 7.1's programmatic API may draft declarations from a `.d.ts` for a person
   to review. The hard part is mapping TypeScript types onto Hindley-Milner types.
9. <a id="foreign-export"></a>**Export.** `pub import foreign js ... { ... }` exports
   its members and its foreign types, and importers name them in an ordinary import
   list (Gleam, PureScript). The JavaScript import is emitted in the declaring module.
   A function that calls an exported member touches a foreign import, so it is a member
   of the caller's module, and the authority shows where the host is called
   ([module members](#module-members)).
10. <a id="foreign-type-service"></a>**A foreign value comes from a member that returns
    it.** A member returns an Effect ([module members](#module-members)), so a module has
    no member of type GL. A module that holds a GL context has the member `pub context :
    unit -> Effect<never, never, GL>`, with no body when the host or a provide supplies the
    context ([bodiless member](#bodiless-member)). **Unvalidated:** `examples/webgl` is
    not written in this form, and it would show whether one read per frame costs what a
    service read costs.
11. <a id="foreign-value-dot"></a>**A dot on a foreign value calls its members.**
    `g <- Gl.context(())` gives a value of type GL, and `g.clear(g.colorBufferBit)` calls
    a method of GL inside `sync`. The function that makes that call touches a foreign
    import, so it is a member of its own module. Two contexts at once are two values
    (Bluefin's argument).
12. <a id="value-provide"></a>**Value provide.** A provide form supplies a value with no
    layer, sketched as `provide Gl = context in e` (Effect's `provideService`, and
    Haskell's `let ?gl = v in`).
13. <a id="member-names-checked"></a>**Members are inferred, and a misspelled member is
    still refused.** `Gl.clear` is a qualified name, and S15 refuses a name that the
    module does not export, so inferring members gives up no check that a declaration
    gave.
14. <a id="foreign-host-type"></a>**A function a foreign call returns is a `Host` value.**
    A foreign import whose declared result type contains a function type has the type
    `Host (a -> b)`. A `Host` value is a JavaScript function whose real arity the
    declaration cannot check (`makeParse = () => parseInt` is declared arity 1, real
    arity 2). Unmarked code calls it as any function. [`stacksafe`
    code](#stacksafe-rules) does not call it and does not pass it to a marked function,
    because a depth argument appended to it would reach the host function as data. No
    conversion form exists: an unmarked named Quill function that calls the value is
    the way across. A foreign import used as a value is not a `Host` value; the emitter
    wraps it at its declared arity. The type prints as `Host (a -> b)`. It is a mark on
    `types.Func`, not a second type constructor: unification and `types.Equal` ignore it,
    so unmarked code calls and passes the value as any function, and the substitution
    carries the mark through a `let`, a record field, an array and a call. The checker
    marks every function inside the result type of a foreign signature (not the
    callbacks in its parameters, and not the requirements or error rows of an `Effect`),
    and carries the mark past a written type on a binding or a build step, because that
    type cannot say `Host`, and past the join of `if` and `match` branches, because
    unification keeps the type of the first branch. A foreign member whose result holds
    a function in a field of a declared type is refused, and so is a constructor that
    stores a Host value in such a field, because a written field type cannot say `Host`;
    a type parameter takes the Host type and needs no escape.

A combined block for foreign members and a service has no named type and allows no
reuse. A record service that wraps each member duplicated about 80 lines in the WebGL
example. The cost of a service read on each call is measured on `examples/webgl`.
Sources: [WIT resources](https://component-model.bytecodealliance.org/using-wit-resources.html), [Gleam externals](https://gleam.run/documentation/externals/), Koka's [`extern`](https://koka-lang.github.io/koka/doc/book.html), [Effect.Service](https://github.com/Effect-TS/effect), [ZIO 2 accessors](https://zio.dev/reference/service-pattern/accessor-methods), [Bluefin](https://hackage-content.haskell.org/package/bluefin-0.0.16.0/docs/Bluefin.html) and [Roc](https://www.roc-lang.org/).

<a id="foreign-methods"></a>

### Methods on opaque JavaScript objects are declared members

`method drawArrays : (GL, int, int, int) -> unit` emits `gl.drawArrays(a, b, c)`, and
the call stands in the thunk of `sync` (F3). `property` declares a read of a host value;
a read of a value that changes is wrapped in `sync` at its use. A method is called receiver-first, or with a [dot on a foreign
value](#foreign-value-dot). JavaScript objects are not records, because a Quill field
read is pure and constant, and host properties change. ReScript's `@send` binds methods
in the same way.

<a id="ffi-architecture"></a>

### The FFI architecture

1. <a id="effect-members"></a>**Four entry forms bring a host call into Effect.** A host
   member describes a JavaScript value and holds no Effect (F1). A program enters Effect
   with a thunk, so the call happens when the Effect runs:
   `sync : (unit -> a) -> Effect<never, never, a>`,
   `trySync : (unit -> a) -> Effect<never, (JsError), a>`,
   `promise : (unit -> Promise<a>) -> Effect<never, never, a>` and
   `tryPromise : (unit -> Promise<a>) -> Effect<never, (JsError), a>`. They are core
   items and emit the runtime's `CaptureSync` and `Perform`. `Promise<a>` is a core
   type that Quill cannot build or inspect: `promise` and `tryPromise` are its only
   consumers. A declared `Option<a>` converts at the member's own result, or at the
   value of a `Promise` after it settles (S23). Sources: Effect 4's `Effect.sync`,
   `Effect.try`, `Effect.promise` and `Effect.tryPromise`.
1a. <a id="runtime-block"></a>**The runtime is bound by `import runtime`, in compiler-owned modules only.**
   `import runtime { ... }` binds exports of the configured runtime module: opaque
   `type` members and functions, each with its signature in Quill source and `as` for a
   different export name. Nothing converts. An Effect result is a runtime value used as
   it stands, and a callback is passed unchanged, because Quill's runtime calls it, so
   its E is ordinary and travels in the member's own E. There is no `method`, no
   `property` and no marker (the `effect` marker is gone): a runtime operation on a Scope or a Deferred is a function
   (`ScopeClose`, `DeferredAwait`, `DeferredSucceed`, `DeferredDone`). Only the core and
   the embedded `quill/<name>` modules may write the block (S28); a disk copy of a
   standard library file is an ordinary module and is refused. `import foreign js
   "quill/runtime"` is refused too (S28). `acquireRelease` is the core's runtime member,
   not a compiler intrinsic. The clock's `Now` is an Effect, so the member `Clock.now`
   returns one. The decision and its council record are on task ts-474092.
2. <a id="effect-callbacks"></a>**A host callback is a plain function.** F1 refuses a
   host member whose callback returns Effect, so no dispatcher runs Quill Effects for
   the host. Effect enters a callback through a run form, and the callback is an
   ordinary Quill lambda: `t -> forkWith(runner, tick(t))`. Three core members make it
   (core items, runtime members):
   - `makeRunner : unit -> Effect<r, never, Runner<r>>` captures the scheduler, the
     current scope, the host row and the provided services of the fiber that runs it.
     Every call through the runner is a fiber of that scheduler, forked into that scope
     with those services, so a run lives and dies with the fiber that made the runner.
   - `runWith(runner, eff) : Promise<a>` resolves with the value. It rejects with a
     `RunFailure` that keeps the cause as `reasons`, a list of `{ _tag: "Fail", error }`,
     `{ _tag: "Die", defect }` and `{ _tag: "Interrupt", by }`, so the host can tell a
     typed failure from a defect from an interruption. `runExitWith(runner, eff) :
     Promise<HostExit<e, a>>` resolves however the run ends, with `{ _tag: "Success",
     value }` or `{ _tag: "Failure", reasons }`.
   - `forkWith(runner, eff) : unit` is for a host API that ignores what its callback
     returns. The run must have E never. An interruption is the scope doing its work and
     is silent; a defect is thrown from a microtask, which reaches the host's
     uncaught-error path as an exception in an event handler does.
   An unhandled failure ends a Node process: a `forkWith` defect is an
   `uncaughtException`, and a `runWith` rejection nobody awaits is an
   `unhandledRejection`. In a browser, both are reported as global `error` and
   `unhandledrejection` events.
   After the scope has closed, `runWith` and `runExitWith` reject with `RunnerClosed`
   and `forkWith` does nothing. A value or a failure would claim a result the program
   never produced. This replaces the dispatcher, which answered a call after close with
   a promise that never settles. For a requestAnimationFrame-shaped callback (node, a fake
   rAF, 10,000 calls, each running a small Effect), `forkWith` took 3.80 µs a call and the
   dispatcher 4.72 µs by median, but the paired per-sample difference did not resolve (20
   of 21 samples favoured `forkWith`; [bench/RESULTS.md](../bench/RESULTS.md#ffi-boundary-explicit-entry-forms-against-the-marked-call), measurement 4). The decision and its council record are on task
   ts-f03d75 (D3, D4).
   Sources: the [cats-effect Dispatcher](https://javadoc.io/static/org.typelevel/cats-effect-std_native0.4_3/3.6-0142603/cats/effect/std/Dispatcher.html), and Effect's
   [`Runtime.runFork`](https://effect.website/docs/v4/runtime) over a captured context.
3. <a id="host-drives-scheduler"></a>**The host drives the scheduler, and nothing
   polls.** When a host callback wakes a parked fiber, the scheduler drains
   synchronously inside that callback, as Effect 4's `callbackOptions` resumes. A new
   fork schedules a microtask drain. Run delivers the exit when `main` finishes.
   PARKED_FOREVER means "parked with no host operation outstanding", so a deadlock is
   still a defect. A defect thrown by a resumed fiber propagates out of the host's
   callback. 10,000 serial resolved Promises take 10.73 ms, against 14.16 ms for
   Effect 4 (`bench/RESULTS.md`). Against a value step in the same program, binding a Promise costs 0.69 µs in the runtime chain and 0.96 µs in Effect 4; a compiled Quill loop pays 1.15 µs with `promise`, 1.24 µs with `tryPromise` and 1.44 µs with the baseline's marked call, each resolved in all 21 samples. The differences between those rows did not resolve ([bench/RESULTS.md](../bench/RESULTS.md#ffi-boundary-explicit-entry-forms-against-the-marked-call), measurement 3).
4. <a id="js-names"></a>**JavaScript names.** Any member may name its JavaScript target
   with `as "js.name"`, for overloads, reserved words and paths.
   `import foreign js global { cosh : float -> float as "Math.cosh" }` binds globals,
   and a `default` member binds a default export. A path names a member of an object.
   On a global import it starts at the global object. On a module import its first
   segment names the export to import, once for every member under it, and the rest is
   read off that export, so the export is a method's receiver: `as "Buffer.from"` from
   `"node:buffer"` imports `Buffer`. An export whose string name holds a dot cannot be
   named. Sources: Gleam's
   [`@external(javascript, module, name)`](https://gleam.run/documentation/externals/), and ReScript's [`@val`, `@scope` and
   `@module`](https://rescript-lang.org/docs/manual/external/).

`err` and the match on an effect's failures are [core items](#prelude). No foreign
signature can state how to build an error-union case from a constructor label, or how
to narrow by label.

<a id="no-effect-ts-bridge"></a>

### There is no first-class Effect-TS bridge

Interop with Effect-TS, as with any JavaScript library, is an adapter: a JavaScript
module plus an `import foreign` declaration, written as a library. A sketch:
`type EffectTS<a, e, r>`, and `runEffectTS : EffectTS<a, e, r> -> Promise<a>`, entered with `tryPromise`, on
[host scheduling](#host-drives-scheduler). The language's duty is to make adapters easy to
write, and writing one measures that. Quill does not [compile to
Effect-TS](#pure-annotations). **Unsourced** until that adapter is written and its size
and cost are measured.

<a id="foreign-names-its-host"></a>

### A foreign import names its host

`import foreign js "pkg" { ... }` and `import foreign js global { ... }`. `js` is the
only foreign host, and a second is not planned. The member forms are shaped by
JavaScript and belong to the `js` host. Source: Gleam's `@external(javascript, ...)` and
`@external(erlang, ...)`.

The foreign host is the language a declaration talks to. Where the program runs, a
browser or a server, is the build host, a separate fact ([server host](#server-host)).

<a id="server-host"></a>

### A browser build refuses a module that needs a server host

A JavaScript program runs in a browser or on a server (node or bun), and only a server
has processes, a file system and the host environment. The checker's `Config.Host` is
the build host. Its zero value is the server, which accepts every module. The playground
compiles with `host: "browser"`, and a browser build refuses a module that needs a
server host (grammar S29):

    S29: quill/process needs a server host (node or bun), and this build is for the browser

1. **The need is derived from the code, not listed.** A module needs a server host when
   it declares `import foreign js "node:…"`, or when it imports a module that needs
   one. The checker walks the modules once in import order, so each module learns the
   need from its imports. No list of server-only module names exists to fall out of
   date: `quill/process` needs a server because it imports `node:child_process`, and a
   user module that wraps it needs one because it imports `quill/process`.
2. **The diagnostic stands where the author can act.** It names the imported module and
   the host, at the import, in each module the author wrote that brings the need in. An
   embedded `quill/<name>` module is not reported itself, because the author cannot
   change it.
3. **Limit.** A `global` foreign import is not read, so a module that reaches the server
   only through `global` (as `process.kill` does) is not detected. `quill/process` also
   names `node:` modules, so it is caught.

Tests: `internal/checker/host_test.go` (a server build reports nothing; a browser build
reports a direct `node:` import, an import of `quill/process`, and an import of a user
module that needs a server, and nothing for a module that uses only `global` and
`quill/stream`), and `playground/src/compiler/compiler.test.ts`.

Source: Gleam, where "an external function is only usable when compiling to a target
the function is implemented for", and a use of one from another target is a compile
error ([Gleam externals](https://gleam.run/documentation/externals/)).

<a id="target-neutral-host"></a>

### The host interface is target-neutral in shape

A module's [record surface](#capability-record-surface) is almost exactly a WIT
interface, and a JavaScript module is a plain object of functions, so one
representation could serve a JavaScript binding and a WIT binding.

---

## 7. Data representation

<a id="flat-data"></a>

### Data is flat, with _tag

A constructor is `{ _tag: "Rect", width, height }`. Quill names never start with an
underscore, so `_tag` cannot collide with a field. This is TypeScript's
discriminated-union shape and Effect-TS's convention, so an Effect-TS
`Data.TaggedError` has the same shape, and a JavaScript library can switch on `_tag`.
Classes are allowed where a change states a reason, such as an error that should capture
a stack.

- <a id="string-literal-unions"></a>A type whose constructors are all nullary is a
  union of string literals: `type Stage = Load | Call` is `"Load" | "Call"`, and a
  match on it is `switch (x)`. A type that mixes nullary constructors and constructors
  with fields keeps `_tag` objects, so Option is exactly Effect's Option. TypeScript and
  JavaScript APIs use unions of string literals everywhere, so these values cross the
  FFI and JSON with no conversion.
- <a id="field-order"></a>Each record type has one canonical field order. Every value
  of one type is emitted with its fields in that order, so V8 gives them one hidden
  class and reads stay monomorphic ("Fast properties in V8", v8.dev, 2017).
- A `type` with one constructor, including a [distinct record
  type](#distinct-record-types), emits as a plain object with no `_tag`. An `error`
  declaration keeps `_tag` whatever its count of constructors, because error rows and
  JsError match by tag.
- A user record is a plain JavaScript object whose keys are its field names.

Constructors and records cannot be confused, because equality is [directed by the
type](#automatic-protocols) and a match is compiled from types.

<a id="derived-decoders"></a>

### Decoders are derived from the type

Effect's Schema makes the schema value the source, because TypeScript erases types.
Owning the compiler inverts that: the type declaration is the one source, and the
compiler writes ordinary Decode and Encode implementations. Wire formats and refinements
(base64 bytes, Finite, NonEmptyArray) are small named types with implementations
written by hand. Decoding mostly validates the parsed value in place. Building a schema
from data at run time is given up. Sources: Rust's [serde derive](https://serde.rs/derive.html), [aeson](https://hackage-content.haskell.org/package/aeson) and
[ppx_deriving_yojson](https://github.com/ocaml-ppx/ppx_deriving_yojson).

- <a id="pure-decode"></a>Decode is pure:
  `Decode.decode : Unknown -> Result<DecodeError, a>`. The core type `Unknown` stands
  for any JavaScript value, and it also types FFI values that have no declared type.
- <a id="option-fields"></a>For a decoded Option field, an absent key, undefined and
  null decode to None. Encode writes no key for None. Deriving rejects
  `Option<Option<a>>` on the wire.
- <a id="decode-error"></a>DecodeError lists every failing path, with what was expected
  and what was found.

---

## 8. The emitter

<a id="emit-js-text"></a>

### The emitter produces JavaScript text

Emitted text imports npm libraries directly, as any JavaScript file does, and a `.js`
file plus a `.html` file runs in a browser with no toolchain, as the output of Gleam,
ReScript and PureScript does. A wasm artifact would put
a boundary between the program and npm. WebAssembly is open only [where it measurably
serves speed or size](#wasm-where-measured).

<a id="emitted-compiler-names"></a>

### Generated entry and helper locals use compiler-only names

Quill source names cannot contain `$`. Generated entry, runtime imports and emitter
helpers use `$`-prefixed local names. Source export names and declared JavaScript
targets stay unchanged.

1. A module with `main` exports `$run`. Embedders import `{ $run }`. Every module
   exports `$entry` ([run entry](#run-entry)), which `$run` calls for main. The name
   `run` remains available for a Quill export, not an alternate generated entry.
2. Runtime imports use aliases such as `Perform as $Perform` and `Run as $Run`.
   Emitter helpers use the same form, such as `option as $Option` and `gen as $gen`.
3. The existing binding allocator also renames source locals that would hide a
   JavaScript global used by emitted code, such as `Math`, `Map` or `Error`. Export
   aliases preserve the source name. Foreign imports reserve those global names
   when allocating their locals. These are local aliases, not forbidden Quill names.
4. A foreign `global` target reads properties of `globalThis`, not lexical source
   bindings. Every path segment is a property lookup, including a string-named root.
   The allocator protects the name `globalThis` itself through the same local aliases.
5. [`stacksafe`](#stacksafe-mechanism) reserves the depth parameter `$d`, the value
   `$S`, the driver `$deep`, the suffix `$g` for a generator copy and the suffix `$d`
   for a deep entry (`f$d`). Source names cannot contain `$`, so none of them clashes.
6. A name a [namespace import](#namespace-imports) binds is the local `Ns$name`:
   `Time.inZone` is imported as `inZone as Time$inZone`. It starts with the
   namespace's capital, and every other name with an inner `$` starts with a
   lower-case binding name, so none clashes.

`cmd/quill/foreign_pub_export_test.go` owns the executable contract. Its binding
module exports `Perform` and `run`, and its importer calls them through ordinary
Quill imports while JavaScript calls `$run`. The same program exercises native
JavaScript globals beside imported names and foreign bindings. Without separate
local names, duplicate declarations prevent loading or a source binding replaces a
required global.

For `internal/emit/testdata/golden/b-do-block.js`, this rule increases raw output
from 432 bytes at `b20ff69` to 486 bytes. Bun's minified bundles with external imports
are both 321 bytes. This is a single-program size check, not a runtime-speed result.

<a id="pure-annotations"></a>

### Emit ES modules with purity annotations

Mark every top-level call `/* @__PURE__ */`, and let esbuild or rollup remove dead code.
The mark is sound because no top-level value calls a foreign member or makes state:
those run in a build step, inside the module's build (grammar.md S35).
PureScript's bundles went from 110K to 82K with uniform pure annotations, and
PureScript 0.15 deleted its own bundler because its ES modules tree-shake better
(purescript#2970). Compiling to Effect-TS would forfeit [our runtime](#own-runtime) and
[the checked error boundary](#checked-error-boundary), and it would make the type level
a code generator for TypeScript.

<a id="type-directed-emission"></a>

### Emission is directed by types

1. <a id="plain-js-for-pure-code"></a>An expression whose type is not Effect emits as
   plain JavaScript. Only Effect-typed expressions build runtime nodes, and effects stay
   first-class values. Source: Leijen, "Type directed compilation of row-typed
   algebraic effects" (POPL 2017).
2. <a id="arity-from-type"></a>**Arity from the type.** `f = (a, b) -> body` emits
   `(a, b) => body`, and the call `f(a, b)` emits `f(a, b)`, whether f is a definition,
   a parameter or a field. No arity is tested at run time. A callback that crosses to
   JavaScript has its type's arity, so no adapter is needed at the boundary. One
   exception: a call from a [`stacksafe` function](#stacksafe-calls) to a Quill function
   value passes one more argument, the depth `$d`; a `Host` value is never called there. Sources:
   [ReScript 11's uncurried mode](https://www.rescript-lang.org/docs/manual/migrate-to-v11/), [Gleam](https://gleam.run/), and [OCaml's `caml_call1`..`caml_callN`](https://ocsigen.org/js_of_ocaml/).
3. Data: see [section 7](#flat-data).
4. <a id="do-as-generator"></a>An Effect block emits as a generator,
   `$gen(function* () { const x = yield* e; ... })`, as `Effect.gen` does, with the
   helper bound under a [compiler-only name](#emitted-compiler-names). A helper
   drives the generator through FlatMap. Effects are single-shot, so the single-shot
   limit of a generator costs nothing. The generator starts at the first bind, and the
   leading lets are emitted outside it ([monad blocks](#monad-blocks)). A step or let
   that rebinds a visible name gets a fresh JavaScript name; every other one keeps its
   source name. A block whose Monad is generic emits calls to
   its selected `flatMap` and `of` dictionary methods; the Effect path keeps the
   generator lowering for its smaller, faster output.
5. <a id="top-level-order"></a>**Top level.** Every top-level binding is a plain
   `export const`, in a topological order of the hazard graph. Cycles through functions
   only may come in any order. The checker rejects every group whose hazard graph has a
   cycle through a value, so no const is read before its line runs, and no IIFE is
   needed. `Program.Order` carries the hazard order.
6. Arrays: see [the sequence type](#arrays).
7. <a id="emitter-goldens"></a>**Validation.** Golden `.js` files, written by hand, that
   the emitter must reproduce, plus metrics over the corpus: runtime helper references,
   nesting depth and size. A golden pins the [fastest and smallest
   form](#speed-and-size-first), not the prettiest.

<a id="stack-safe-recursion"></a>

### Recursion is bounded by agreement, not by default

**The rule.** The emitter turns the recursion it can into loops, and emits the rest as
calls on the JavaScript stack. A self tail call becomes a loop, and the [linear rest
rewrites](#arrays) make builders into loops: constant stack, no marker, no size cost. Any
other recursive call is emitted as a call. The stack limit differs by host, Safari's is
the smallest, and a programmer cannot know it, so unmarked deep recursion overflows. This
is the language as it ships; OCaml ships the same fragment behind an opt-in, and its own
manual says it "is not necessary for basic correctness" (below), so Quill does not promise
what OCaml does not keep either.

**Two opt-in words, two promises.** A binding carries one marker, and each marker
promises one fact:

| Marker | Promise | The checker rejects |
|---|---|---|
| `let bounded` (P17d) | constant stack and no heap growth: the group is a tail-call loop | post-work, a call whose result the caller uses |
| `let stacksafe` (P17g) | the host stack does not overflow; the depth is limited by the heap | the escapes of [the stacksafe rules](#stacksafe-rules) |

Unmarked code is byte-identical to what the emitter wrote before `stacksafe` existed, and
pays nothing. The two words stay separate because `f(n - 1) + 1` keeps the second promise
and breaks the first. If `bounded` also meant the second, its post-work diagnostic would
turn into a silent switch to generator copies and their size, and an author who wrote
`bounded` for constant space would get linear heap with no message.

**The `bounded` promise.** `let bounded f` (P17d) promises that f and every member of its recursive
group run in constant stack: every call from a member to a member is in tail position, so
the group runs as one loop. The checker verifies the promise and rejects the binding when it
cannot hold. The promise covers the whole group, not the one binding, because the group is
what the emitter turns into a loop: a member left as `let rec` puts a call the loop cannot
make inside the promised chain, and the diagnostic names that member. A group of one member
needs no driver, since a self tail call is already a loop, so on one member the promise
costs nothing and buys the rejection. The emitter runs a promised group of several members as
one driver over the union of its parameters, with one wrapper per member, and refuses a
promised group it cannot plan rather than emitting it as calls that overflow.

Tail-modulo-constructor calls are NOT accepted yet. The emitter has no machine for them, so
accepting one would promise constant stack for a group that still calls; the diagnostic says
so instead. Three rules keep the promise true for what is accepted, and each was a wrong answer
before it was a rule:

- **A call is resolved by scope, never by name.** A local binding that shadows a member is a
  different function, so `let f = (x) -> 42 in f(n)` inside `f` is a call to the local. Matching
  on the name turned it into a jump that dropped the call and looped forever.
- **A parameter a nested closure reads is captured by value.** The closure runs when it is
  called, which is after the jump that reused its slot, so reading the slot gave the closure the
  next member's parameters. The driver binds such a parameter to a temporary at the top of the
  case. A self tail call is the same loop with one member, and the same rule holds there: the
  emitter binds a closure-read parameter to a temporary at the top of each iteration and the
  closure reads the temporary, while direct reads keep the slot. Without it, a closure passed
  to the self call read its own slot and called itself, and one capturing another parameter
  answered with the final iteration's value.
- **A transparent local alias is the same direct call; any other value use is refused.** `let next = count in next(n - 1)` resolves to the member, so the checker and driver share one resolved-call representation. `let box = { next: count } in box.next(n - 1)` stores the member as a value whose later invocation cannot be proven to become a jump, so the checker diagnoses that use. Locals reusing a member's name are renamed before aliases resolve, so a substituted reference cannot land in a local's scope — including `let count = count`, whose initializer still reads the outer member.

The promise is opt-in because [speed and size come first](#speed-and-size-first): measured on
`program/compiler/types/types.quill` with the driver's two mutual groups marked `let bounded`,
88,346 to 93,257 raw bytes and 13,666 to 14,469 at `gzip -9 -n -c`, +5.9% (`bench/RESULTS.md`,
which records the portable command and baseline). The
driver is off everywhere else, so a program that does not use the keyword pays nothing.

**The constructor case is tail-modulo-cons** (Bour, Clément and Scherer, arXiv
2102.09823; OCaml 4.14). OCaml keeps it on demand rather than automatic because a
constructor with two recursive-call fields is ambiguous and the machine cannot choose; and
because it preserves the original performance where a continuation-passing transformation
"incurs a measurable constant-factor overhead" (the OCaml manual). OCaml 5 moved calls off
the system stack onto a runtime-managed limit of at least 512 MiB, which is why its manual
calls the fragment optional. Quill cannot grow the host stack, so the fragment is the
whole of the guarantee.

The measured candidates (`bench/RESULTS.md`, and `bench/recursion/`):

| Candidate | Speed against plain recursion | Size | Status |
|---|---|---|---|
| `let bounded`, a tail group as one driver | 1.00 times | mutual driver +5.9% gzip on `types.quill` for its two groups, opt-in | never overflows where the checker accepted; TMC not accepted yet |
| [`let stacksafe`](#stacksafe), a depth argument and a generator copy past LIMIT | 0.93 to 1.17 times below LIMIT on the unifier and parser | +36.5% gzip on the unifier and parser together, opt-in | chosen; the unifier's deep cases pass at full depth in the prototype |
| Hand-optimised state machine (`c-cps.mjs`) | faster at depths 300 and 2,000 | 304 bytes per group; the corpus impact was never measured | the target shape; not a translation an emitter makes yet |
| Mechanical state machine (`c-machine.mjs`) | 0.77 to 1.00 times | `types.quill` gzip 12,815 to 27,407 bytes | rejected: compressed size doubles |
| Plain code, retried on overflow | 0.94 to 1.17 times | a fallback machine per group | the catch is reliable in Chromium, Firefox and WebKit; unsound for this language, because pure code mutates (`Ref` and `Map` writes), so a rerun repeats the writes |
| Depth counter (Stopify, PLDI 2018) | 0.77 to 1.20 times | +345% per group | its `try`/`finally` was unsound in Firefox |
| Closure trampolines | 1.6 to 26 times slower | — | rejected on speed |
| Pure recursion on the effect runtime | the 13.1 s oracle | — | rejected on speed |
| Growing the stacks | — | — | Node only, and fails at depth 20,000 |

Measured on the emit corpus (`bench/RESULTS.md`): 39 of 50 recursive groups emit with no
self call, and of the 11 that still do, 9 are in `program/compiler/types/types.quill`.
The target program's deep groups (unify, resolve, print, entriesMatch, adjust, freshRow)
are post-work recursion, so the `bounded` promise does not make them constant-stack: the
program marks them [`let stacksafe`](#stacksafe) and pays for the depth argument and the
generator copy.

The checker walks the syntax tree and the emitter walks the checked tree it is about to
write, so a group the checker accepts is planned a second time on the emitter's side. The two
must agree, and both reject rather than guess: the checker with a diagnostic, the emitter with
a refusal.

WebAssembly tail calls cover tail calls only, and Wasm stack switching (WasmFX) is not
yet standard. Sources: [Stopify (Baxter et al., PLDI 2018)](https://khoury.northeastern.edu/~arjunguha/main/papers/baxter-stopify.html); [js_of_ocaml](https://ocsigen.org/js_of_ocaml/)'s double
translation; [Reynolds 1972](https://doi.org/10.1145/800194.805852), defunctionalised continuations.

<a id="stacksafe"></a>

#### `let stacksafe`: a marked group does not overflow

**Authorised 2026-10-28 (ts-20e116).** The owner's decisions: the mechanism is opt-in,
unmarked code pays nothing; the author writes the marks and the checker checks them; the
keyword is `stacksafe`; a foreign function is a `Host` type that marked code cannot call
or pass on; a recursion cycle through a protocol instance method is rejected; a marked
export keeps a plain-arity JavaScript entry. The depth argument, the generator copy, the
rule names and LIMIT are the delegate's design, accepted with these decisions. The build
slices are filed in order under ts-20e116.

<a id="stacksafe-mechanism"></a>

1. **The mechanism.** A *marked group* is a set of top-level functions the author marks
   `let stacksafe`. Each marked function takes a trailing depth argument `$d` and has a
   generator copy. Its prologue is `if ($d > LIMIT) return $d === $S ? F$g(args) :
   $deep(F$g(args));`. Below LIMIT it runs as plain JavaScript and pays one integer
   compare and one `$d + 1 | 0` per call. At LIMIT it switches to the generator copy
   under one driver, `$deep`, which keeps the nesting in the heap as an array stack.
   `$S` (the value `Infinity`) tells a callee "return your generator, do not run it".
   The plain form and the generator copy are generated from one lowered representation
   in the emitter, so they cannot drift apart. The technique is js_of_ocaml's double
   translation with a depth counter; the argument, and not a global counter, carries the
   depth because it is per call and survives generators and re-entry.
2. <a id="stacksafe-calls"></a>**Which calls get the convention.** Inside a marked
   function:

   | Call | Convention |
   |---|---|
   | to a marked top-level function | `callee(args, $d + 1 \| 0)`; in the copy, `yield callee$g(args)` |
   | to a parameter, local, field or dictionary method | `f(args, $d + 1 \| 0)`; in the copy, `yield f(args, $S)` |
   | to a Quill import marked in its interface | the same |
   | to `foldD`, `mapD`, `flatMapD`, `filterD`, `findD`, `anyD`, `allD` | the helper takes `$d` |
   | to an unmarked top-level function, a foreign import or a native | unchanged |

   A lambda made inside a marked function is a deep function when it contains a call that
   takes the convention, and is left alone otherwise. `Array.fold`, `map`, `flatMap`, `filter`, `find`, `any` and `all`
   in the runtime are unchanged. Marked code calls `foldD`, `mapD`, `flatMapD`, `filterD`, `findD`, `anyD` and `allD`, the
   same loop with a `$d` and a generator twin. An unmarked callee ignores the extra
   argument and does not break, but it cannot carry the depth, so a path that leaves a
   marked group and returns to one would restart the count at 0. The path rule removes
   that case.
3. <a id="stacksafe-rules"></a>**The author marks, and the checker checks.** The compiler
   does not infer the closure of a group: the mark is a promise about cost, and the
   author should see it. Marking one member, or leaving out a function on a path between
   two marked ones, is a rejection that lists every missing name.
   - **Group rule.** Every member of a recursion cycle (a strongly connected component of
     the top-level call graph) that holds a marked function is marked. A generated worker
     (`$linearN`) takes the mark of the binding it came from, so a diagnostic never names
     a function the author cannot mark. A compiler dictionary (`$dict…`) is never in a
     user group.
   - **Path rule.** Every top-level function on a call path from a marked function to a
     marked function is marked, computed to a fixed point (marking one helper can expose
     the next). Without it, an unmarked helper between two marked groups restarts the
     count: a chain probe overflowed at depth 1000 on the default stack with unmarked
     helpers, and passed under one driver with them marked.
   - **Callback rule.** Marked code passes no function value to a foreign import: the
     host would call it, which is Quill to JavaScript to Quill recursion. The owner
     excludes it.
   - **Value rules.** Marked code passes a function value that can reach a marked
     function to no unmarked callee that is resolved, and an unmarked named or lambda
     value that reaches a marked callee to no marked function. Either drops `$d`, and
     the callee restarts at depth 0 on every level. A marked function named as a value in
     unmarked code enters through the plain-arity entry of
     [item 6](#stacksafe-exports), so it is an unmarked value under the second rule.
   - **Host rule.** A foreign import whose declared result type contains a function type
     has type `Host (a -> b)` ([item 13 of the foreign entries](#foreign-host-type)).
     Marked code does not call a `Host` value and does not pass it to a marked function.
   - **Instance rule.** A recursion cycle from a marked function through a protocol
     instance method and back into a marked group is rejected, and the diagnostic names
     the instance. The author routes the recursion through a marked top-level function,
     which the instance method calls. A probe confirmed the escape: a method that calls a
     marked named function passes at depth 100000, while `Eq` on a deep tree through the
     method overflows. An instance method cannot carry a mark; allowing one is open and
     is revisited after the first program uses the rule.

   The checker reads the callee of each call in marked code. A foreign import, a service
   method and a core native other than `Array` and `Seq` `fold`, `map` and `flatMap` run host
   code. A top-level or imported function that is not marked is an unmarked callee. A call
   through a parameter, a field or a dictionary has no callee the checker can name, so
   no value rule reads its arguments. An argument "can reach a marked function" when it names
   one, holds a lambda that does, or is a local bound to such a value. The second value rule
   (an unmarked named value that reaches a marked callee, passed to a marked function) has
   no case the path rule leaves open: a named function that marked code references and that
   reaches marked code is already a path member and must be marked.

   The rules are written against the call graph and the types, not against the syntax of
   one call. A shape rule on call syntax is not complete: probes of a let-bound
   `makeParse()` and a record-held `makeParse()` returned a wrong number with no
   diagnostic (5 and 6, where the plain build gives 12). The `Host` type exists because
   of that result.
4. <a id="stacksafe-foreign"></a>**The foreign edge stays strict.** A foreign call
   returning a function is the hazard: `makeParse = () => parseInt` is declared arity 1
   and has real arity 2, and a depth argument appended to it reaches `parseInt` as a
   radix. A foreign import used as a value is already wrapped at its declared arity by
   the emitter, so a global or a non-global name is safe as a value. The escape across
   the edge needs no wrapper: an unmarked named Quill function
   `parseOne = s -> makeParse()(s)`, outside every marked group, is an ordinary unmarked
   callee that marked code may call. An unmarked Quill function may be registered with the
   host as a callback and may call into a marked group: a probe ran such a callback on a
   depth-100000 input with a 100 KB stack. A marked group may not call out to the host and
   get called back (the callback rule), and may not hand the host a foreign function.
5. <a id="stacksafe-methods"></a>**Protocol instance methods.** A call to a protocol
   method takes the convention in the table of [item 2](#stacksafe-calls), and an
   instance method is an unmarked callee, so a path that does not return to a marked group
   is safe. The instance rule covers a cycle the checker can resolve at the call site.
   A cycle through a dictionary parameter of a polymorphic function is not resolved by
   the checker at the definition. The rule states the part it can see. It builds one graph
   of the module's bindings and instances: a binding has an edge to each binding and each
   instance its body names, and a binding that takes a dictionary has an edge to every
   instance a call site passes it. A cycle in that graph that holds a marked function and an
   instance is rejected, so the mono case (`Size.size(t)` on a named type) and the
   polymorphic case (a helper `sized` with a `Size<a>` dictionary, called with the instance
   at one site) are both rejected, and the diagnostic names the instance. A dictionary that
   no call site of the module names (one a value carries, or one that an imported function
   receives) adds no edge. A self-recursive instance with no marked function in the cycle is
   not the rule's concern: the prototype's overflow on `Eq` over a deep tree is that case, and
   only a marked instance method would fix it. The escape is a marked function that holds the
   recursion and does not use the instance, which the instance method calls.
6. <a id="stacksafe-exports"></a>**Exports and the module interface.** A marked function
   `f` emits two names: `f$d(args, $d)`, the deep entry that Quill callers use, and a
   plain-arity `export const f = (args) => f$d(args, 0)`, which JavaScript callers use. A
   marked export that was only `f(args, $d)` would have `.length` 2 and return a
   Generator for `$d = Infinity`, and `xs.map(f)` would put the index in `$d`. This is a
   wrapper on a Quill export, not on a function that a foreign call returned.
   The checked interface carries one bit per export: *marked*. It is a checker fact and
   a [module-owned fact](#module-facts) of the interface, not an optimisation hint. An
   importer reads it to choose `f$d`, and the value rules read it. The bit is mandatory:
   an importer that passes `$d` to an unmarked callee with no bit overflows with no
   diagnostic. Where an importer assumes a callee is marked and the library was built
   without the mark, the ES module link fails at load, because the named import `f$d` is
   missing.
7. <a id="stacksafe-limit"></a>**LIMIT is 1000.** The sweep (a marked unifier and a
   marked parser, LIMIT 1000 to 64000, cold and warm runs) found:

   | Engine | Plain recursion reached | Passes at LIMIT | Fails from |
   |---|---|---|---|
   | Chromium 156 | about 1950 to 2250 frames | 1000, 2000, 4000 | 8000 |
   | Firefox 157 | about 2340 to 4200 | 1000 to 8000 | 16000 (`too much recursion`) |
   | WebKit (Safari 27.2) | about 3500 to 13000 | 1000 to 8000 | 16000 (one cell), 32000 |

   LIMIT 1000 is about half the lowest plain depth seen and has a margin of 4 to 8 times
   on the engine with the lowest ceiling. The plain depths vary by 40% between runs on the
   same bundle, so the figures are a range and not a threshold. The host stack that a path
   of marked segments joined by unmarked code can use is bounded by LIMIT times the
   number of such segments. The path rule makes that number 1 for a path inside Quill.
8. <a id="stacksafe-cost"></a>**Measured cost** (prototype outside the repository,
   `bun build --minify`, `gzip -9`, with the unifier and parser groups of
   `program/compiler/types` marked and the six-builder test set left out; the unifier
   rewrite is `transform3.mjs` in the delegate's scratch directory, not a repository
   file). Build slice 7 re-measures the shipped emitter and records the figures in
   `bench/RESULTS.md`.

   | Build | gzip, plain | gzip, marked | Change |
   |---|---:|---:|---:|
   | unifier (57 deep functions) | 11,235 | 14,848 | +32.2% |
   | parser (9 + 2 lambdas) | 1,283 | 2,113 | +64.7% (+830 bytes) |
   | both | 11,891 | 16,226 | +36.5% |

   The depth argument alone is +6.5%; the generator copies are the rest. Below LIMIT the
   marked unifier runs 1.02 to 1.17 times the plain time and the marked parser 0.93 to
   1.06 times (load average 6, noise of 10%). A parser input nested 900 levels (past
   LIMIT in calls) takes 4.25 times as long: it runs the generator path. A marked function
   that calls an unmarked callee through a value runs 1.45 and 1.36 times the plain time
   below LIMIT and 8.33 times at depth 5000, timing the whole marked function. The oracle
   of 31 cases gives 29 identical results and 2 that now pass in the release build
   (`TestDeepChainUnifies`, `TestPathologicalDoesNotHang`). The cost of the `f` entry
   over `f$d` for a JavaScript caller is not measured.
9. <a id="stacksafe-prior-art"></a>**Prior art.** js_of_ocaml's
   [effects](https://ocsigen.org/js_of_ocaml/latest/js_of_ocaml/effects.html) and
   [tail calls](https://ocsigen.org/js_of_ocaml/latest/js_of_ocaml/tailcall.html): double
   translation and a depth counter. Kotlin
   [`DeepRecursiveFunction`](https://kotlinlang.org/api/core/kotlin-stdlib/kotlin/-deep-recursive-function/).
   PureScript [`MonadRec`](https://github.com/purescript/purescript-tailrec/blob/master/src/Control/Monad/Rec/Class.purs).
   Racket [Guide 2.3.4](https://docs.racket-lang.org/guide/Lists__Iteration__and_Recursion.html)
   and Chez segmented stacks, Hieb, Dybvig and Bruggeman, ["Representing control in the
   presence of first-class continuations" (PLDI 1990)](https://doi.org/10.1145/93542.93554).
   Scala.js [semantics](https://www.scala-js.org/doc/semantics.html): inherits the host
   overflow. [Stopify](https://khoury.northeastern.edu/~arjunguha/main/papers/baxter-stopify.html)
   (Baxter et al., PLDI 2018) and [Reynolds 1972](https://doi.org/10.1145/800194.805852).

**What this replaces.**

| Earlier text | Where it stood | Winner |
|---|---|---|
| "Every other recursive call is a call, and deep recursion overflows" | the rule above, before this change | the two-marker rule: it holds for unmarked code and is false for a marked group |
| The unifier's deep groups are rewritten as a worklist or pay for a frame stack | [Full-depth unifier restoration](#full-depth-unifier-restoration) and the candidate table's last notes | `stacksafe`: the groups are marked; the worklist is an alternative that was not chosen |
| "Such support is missing" (a compact opt-in emitter) | the same section | `stacksafe` is that support, at the cost of item 8 |
| "Compiler work required": extend `mutual.go` with return states | the same section | the depth argument and generator copy; `mutual.go` serves `bounded` only |
| `bench/RESULTS.md` "overflow is a programmer bug" | its recursion section | this entry, for marked code; the section stays as history |
| An exported function's `.length` is its type's arity | [js-callers-get-plain-functions](#js-callers-get-plain-functions) | kept: the marked export has a plain `f` and a hidden `f$d`; a `-check-int` wrapper keeps the arity |
| Arity is the declared arity at every call | [arity-from-type](#arity-from-type) | kept for every function except a call from marked code to a Quill function value, which has one more argument |

<a id="full-depth-unifier-restoration"></a>

#### Full-depth unifier restoration

The current oracle table executes 29 of its 31 cases. It skips
`TestDeepChainUnifies` and `TestPathologicalDoesNotHang`. A passing table run
therefore does not prove full-depth correctness. On Node v26.3.0, the unchanged
case modules fail with `RangeError`: the pathological case in `deepType`, before
binding its depth-20000 type, and the depth-2000 case in input registration.
Neither measurement reaches a successful depth-20000, 2000-binding result.

**Restoration design.** Use accumulator loops for builders. An accumulator holds
the result constructed so far. Keep the recursive algorithms for graph walks and mark
their groups [`let stacksafe`](#stacksafe), which runs their work after recursive returns
without host-stack growth. This is not an extension of the `let bounded` contract or
approval of the rejected mechanical machine. A typed source worklist (pending visits and
completion actions as data, processed in a tail loop) was not measured on the whole
program and is not chosen.

The table lists what each walk must preserve, whichever form it takes. These
requirements apply to arbitrary input graphs, not just the direction of one test's
function chain.

| Walk | Required form and preserved behavior |
|---|---|
| `plainChain`, `deepType`, `sharedChain` | Self tail calls with a constructed accumulator. `sharedChain` must put the same child in both fields, preserving identity and linear construction. `arrow` and `duplicate` are function calls, so constructor-only transformation does not apply to their current call sites. |
| `stones` | Self tail call with a string accumulator. All characters are `x`, so the result is independent of construction direction. |
| `bindBranches`, `manyBindings` | Self tail call with accumulated success. Evaluate every original unification in its original descending order, even after a false result. The current `both` is eager. Short-circuiting these operations would change state. Their full rewrite cost is unmeasured. |
| `registerType`, `registerKey`, `registerPair`, `registerArgs` | Pending child visits and completion actions, or emitted return frames. Mark nodes active before descent and complete after descent. Preserve cycle rejection, shared-node reuse, variable registration order, and the first error. Merely marking the group bounded fails because `registerKey` uses the returned result. |
| `adjust`, `adjustNode`, `adjustArgs`, `adjustEntries` | Ordered pending visits, or emitted return frames. Preserve the occurs check, level lowering, older-variable pruning, and undo entries. A codomain-only chain can follow tail edges, but a domain child has a pending sibling. That general group is not a tail group. |
| `unify` and its recursive helpers | Ordered pending pairs with path completion actions, or emitted return frames. Finish a child before its sibling, restore diagnostic paths, and retain the first mismatch and transaction rollback. Calls in a match scrutinee have work after returning. |
| `resolveSeen`, `resolveCell`, `resolvePairParts`, `resolveArgs` | Pending node completion and variable compression, or emitted return frames. Insert the output node into the memo before child visits, then fill its children. Trail variable compression after the recursive result returns. Constructor transformation alone does not handle `resolvePoint(u, cell, resolveSeen(...))` or `Ref.set` after descent. |
| `equalSeen`, `sameArgsSeen` | Ordered pending pairs, or emitted return frames, with the current shared-node memo and failure order. The pathological case compares resolved depth-20000 types, so fixing unification alone leaves this assertion exposed. |

The existing tail-modulo-constructor proposal can cover a recursive result stored
directly in a constructor field. It cannot cover registration's completion mark,
resolve's compression, or general matching on a returned result. In
`resolvePairParts`, both fields can recurse. Handling only one field leaves the
other direction dependent on the host stack. The printer is also a recursive
walk with string concatenation after descent. The two deep cases have empty
messages and do not call it, so this restoration does not prove deep printing.

**Measured builder cost.** Scratch modules used the current `types.quill` plus
one builder at a time, compiled at the same file path. Sizes compare the original
builder with its accumulator replacement, including any wrapper. Gzip uses
level 9. Durations are medians of five calls in one Node process and exclude
module load. The timing probes use the same accumulator forms with constant
leaves. A separate iterative check counted the exact depths and checked shared
child identity.

| Builder | Depth | Median duration | Raw byte change | Gzip byte change |
|---|---:|---:|---:|---:|
| `deepType` form | 20000 | 25.09 ms | +290 | +46 |
| `plainChain` form | 2000 | 0.97 ms | +259 | +35 |
| `sharedChain` form | 20000 | 7.72 ms | +150 | +1 |
| `stones` form | 2000 | 0.095 ms | +290 | +47 |

Building a full-depth input does not restore its walks. With those inputs built
outside the measured walk, `registerType`, `unify`, and `resolve` overflow on
both the depth-20000 codomain chain and the depth-2000 domain chain. `adjust`
and `equal` overflow on the depth-20000 chain. On the depth-2000 domain chain,
they complete in 38.37 ms and 50.40 ms respectively. All five walks overflow
on a depth-20000 shared chain. These are independent diagnostic calls, not the
complete oracle and not a successful pathological duration. A top frame in
Map hashing can occur after the caller has consumed the stack. The original
depth-2000 case's trace identifies the repeating registration frames directly.

The existing recursion measurement still passes its ten diagnostic subtests.
It reports the plain builder's first overflow at 8576, structural descent at
8944, and shared and deep unification probes at 544 on this run. These boundaries
describe this Node process, not portable language limits. Reproduction commands
and scratch logs for this investigation are recorded in the restoration task.

**Compiler work required.** `internal/emit/mutual.go` accepts only saturated tail
calls and serves `let bounded`; `stacksafe` does not extend it. The marked group
is emitted by the [mechanism](#stacksafe-mechanism), and the build slices under
ts-20e116 add the keyword, the checker rules, the emitter and the program that uses
them. The array-specific linear rewrite in `internal/emit/linear.go` does not supply
this graph traversal mechanism.

The earlier whole-program machine remains rejected: `bench/RESULTS.md` records
12,815 to 27,407 gzip bytes on `types.quill`, despite execution near parity.
That result fails [speed and size first](#speed-and-size-first); the marked groups
cost +36.5% gzip on the unifier and parser together, and only where the author
writes the marker. The restoration is done when all 31 cases execute without skips
and the original pathological case passes at depth 20000 and 2000 bindings in
release and `-checked` builds.

<a id="operator-protocols"></a>

### Arithmetic operators are protocols, one for each operator

Core declares Add, Sub, Mul, Div, Rem, Neg and Append, following
[Rust's operator traits](https://doc.rust-lang.org/std/ops/index.html).
Add, Sub, Mul, Div and Rem have a method `(a, b) -> out` and a functional dependency
`| a, b -> out`: the operand types determine the result type. Neg keeps
`a -> a`, and Append keeps `(a, a) -> a`. A user type implements each operator
it needs; the checker does not derive these implementations. A missing
implementation names the protocol and operand types. Div and Rem each declare a
[protocol fact](#protocol-facts) (`divisible`, `remainable`) that their method
requires, so an implementation states when its operator is defined, and a use
meets that demand where the implementation is selected.

Add, Sub, Mul, Div, Rem and Neg have int and float implementations. At int, `/`
truncates toward zero and `%` takes the dividend's sign, and their facts are `b != 0`
([int division and remainder](#int-division)); at float the facts are `true`. Append has string and Array
implementations. At string, `++` emits `a + b`; at Array it copies both operands
into `[...a, ...b]`, following PureScript's
[Semigroup](https://pursuit.purescript.org/packages/purescript-prelude/docs/Data.Semigroup).
The opt-in prelude supplies string division as split and function multiplication
as composition. Comparisons use core [`Ord`](#ord) at int, float and string.

The emitter rewrites the checked program before JavaScript emission, making
function copies for the primitive operator dictionaries selected by uses in that
module. This keeps the checker's types and dictionary choices authoritative and
reuses the scoped expression copier instead of checking each copy again.

Specialisation is partial: each dictionary position either supplies a known
primitive implementation or keeps its parameter. The copy substitutes the known
dictionaries and operand types, removes their parameters and call arguments, and
retains the other dictionary parameters in order. Arithmetic and comparisons then
emit plain JavaScript, including integer checks in a checked-int build. User
implementations remain dictionary calls. Copies pass their choices through calls
to other module functions; recursive calls with the same choices use the same
copy. Recursive typing groups finish their inferred constraints before the
checker selects dictionaries for their internal references.

One private copy replaces its generic function under the original name when all
uses select the same choices. Other copies append the per-position choices to the
name, such as `sum$int`, `sum$float`, or `mapThenFold$kept$kept$int`.
A public function keeps its generic version, dictionaries first: that is the
convention a Quill importer calls it by, and the host contract a JavaScript caller
reads above the export ([js-callers-get-plain-functions](#js-callers-get-plain-functions)).
A private function also keeps its
generic version when a use still needs it or when no module use selects a copy.
Function values with known choices refer to the same copies as direct calls.
Imported functions retain their generic calling convention because this pass
works within one module. Such calls still need inline primitive dictionaries.

The dictionary substitution and transitive copy selection follow
[GHC's SPECIALISE pragma](https://downloads.haskell.org/ghc/9.14.1/docs/users_guide/exts/pragmas.html#specialize-pragma),
which can retain some class constraints while fixing others. Collecting needed
copies before emission also follows
[Rust monomorphisation](https://rustc-dev-guide.rust-lang.org/backend/monomorph.html).
Unlike Rust's copies for every concrete type, this pass substitutes only primitive
operator dictionaries; it leaves user dictionaries as parameters.

Binary operators that need different operand types, or a result that is neither
operand, are [multi-parameter protocols with a determined output](#multi-parameter-protocols).

<a id="multi-parameter-protocols"></a>

### Operator protocols may take several type parameters, with a determined output

A protocol may relate several types, and name which of them the others determine.
The spelling is a functional dependency on the protocol header, after the type
parameters and before `requires` or the method record:

```
protocol Mul<a, b, out> | a, b -> out {
  mul: (a, b) -> out
}
```

An instance supplies the whole argument tuple, including the determined
parameter. The dependency asserts that the determining parameters pick at most
one `out`:

```
implement Mul<int, int, int> { mul = (a, b) -> a * b }
implement Mul<Vec2, float, Vec2> { mul = (v, s) -> Vec2 { x: v.x * s, y: v.y * s } }
implement Mul<b -> c, a -> b, a -> c> { mul = (f, g) -> x -> f(g(x)) }
implement Div<string, string, Array<string>> { fact divisible(x, y) = true, div = (s, sep) -> String.split(s, sep) }
```

**Why this spelling.** Quill protocols are [record-shaped dictionaries of
methods](#protocol-declarations). An associated `type Output` as in
[Rust's `Mul`](https://doc.rust-lang.org/std/ops/trait.Mul.html) would put a type
member beside method fields and need a projection form Quill does not have.
Functional dependencies keep methods as ordinary typed names, put determination
in the header, and reuse `ProtocolConstraint`, which already takes several type
arguments. The grammar change is one optional fundep clause on the protocol
declaration (`doc/grammar.md`):

```
P14b ProtocolDecl  ::= [ "pub" ] "protocol" UpperName TypeParams
                    [ Fundeps ]
                    [ "requires" ProtocolConstraint { "," ProtocolConstraint } ]
                    ProtocolMethods
P14k Fundeps       ::= "|" Fundep { "|" Fundep }
P14l Fundep        ::= VarName { "," VarName } "->" VarName { "," VarName }
```

`implement` and constraints stay as they are: `Mul<a, b, out>` and
`implement Mul<Vec2, float, Vec2>`.

**Coherence and the orphan rule.** An implementation is keyed by the protocol
and the constructor of each *determining* argument (the left-hand side of every
fundep), not by the determined output. `ImplementationKey` holds that tuple.
Two instances whose determining arguments unify but whose determined arguments
differ are a coherence error, because they break the dependency. The orphan rule
keeps the implementation with the protocol or with at least one of the types in
that determining tuple, as [PureScript does for multi-parameter
classes](https://book.purescript.org/chapter6.html#functional-dependencies).
Same-type primitive instances in core remain one entry each: `Mul<int, int, int>`,
`Mul<float, float, float>`.

**Inference.** A use of `*` introduces `Mul<a, b, out>` with independent operand
types and a fresh result type. An instance determines `out` once the operand
constructors are known. Equal determining arguments also imply equal outputs
before instance selection, so repeated uses share one constraint. A constraint
declared in the binding's signature takes part as one of those uses: under
`(Add<a, a, a>, Rem<a, a, a>) =>`, the inner `+` of `(n + m) % m` has output `a`,
so a `requires Rem.remainable(n + m, m)` checks. A function
with unresolved operands generalises with that constraint. A determined output
may be absent from the function's result without making its constraint ambiguous.
When unknown operands leave several possible instances in a rejected binding,
the diagnostic lists their heads and says `annotate operand types`. A concrete
missing pair reports, for example, `no implementation for Mul<int, Vec2, out>`.
Instance search does not infer operands from a known result or default them.

**Cost.** An operand type that only the result type fixes must be written.
For example, mapping over `None` needs a callback with an explicit `int -> int`
signature when its body is `x -> x + x`. The result annotation `Option<int>`
does not determine the input type of `Option.map`.

Quill's integer and float literals are already concrete (`2` is int, `2.0` is
float), so they do not carry a Haskell-style `Num a => a` obligation. `2 * x`
with `x: Vec2` searches for `Mul<int, Vec2, out>`, finds no instance, and reports
`no implementation for Mul<int, Vec2, out>`.

**Open: int literal beside a float operand.** The build does not widen an int
literal to float. Open: keep that rule, or widen a literal to float when exactly
one numeric instance matches. Under the rule kept, the program writes `2.0` or
implements `Mul<int, Vec2, Vec2>`.

**Instance heads with shared variables.** Variables may appear in more than one
argument of the head, including the determined output, so long as every variable
in a determined position also appears among the determining arguments (the
[coverage condition](https://doi.org/10.1007/3-540-46425-5_15)). Function composition is the test:
`implement Mul<b -> c, a -> b, a -> c>`; string split is
`implement Div<string, string, Array<string>>`.

**Specialiser.** The specialiser's primitive key is the protocol plus the
constructor of each determining operand. `int * int` and `float * float` still
select the core same-type instances and emit the plain JavaScript operator.
A mixed pair such as `Vec2 * float` keeps a dictionary call. Only primitive
operator choices produce specialised copies. Their names remain `product$int`
and `product$float`. A dictionary's export name is `__quill_dictionary_` followed
by the hex encoding of the protocol's module and name and of each determining
constructor in parameter order, so one operand pair has one name. See
[operator specialisation](#operator-protocols).

**Where instances live.** Decided: core keeps only the same-type primitive
instances (`int`/`float` for arithmetic, `string`/`Array` for Append as today).
Instances that change the result or mix operands for core types (string split,
function composition) live in `quill/prelude` and are opt-in by
`import "quill/prelude"`. A userspace type implements the protocols for itself
in the module that owns the type (or the protocol), under the orphan rule above.

**What this unlocks.** The same shape gives `Convert<a, b>` (no determined
parameter beyond the pair) and `Index<container, key, value>` with
`| container, key -> value`, without a second protocol mechanism.

**Measurement.** `program/geometry/point-reflection.quill` reflects a point
through a centre with `centre * 2.0 - point`. It is the only Vec2 scale site:
the geometry ports use V3 and V4. Scaling selects `Mul<Vec2, float, Vec2>` and
subtraction selects `Sub<Vec2, Vec2, Vec2>`. Both calls go through dictionaries
(`$dict0.mul(centre, 2.0)`, `$dict1.sub(…, point)`). Run under Node, `reflect` on
point `{ x: 1, y: 2 }` and centre `{ x: 4, y: 6 }` returns `{ x: 7, y: 10 }`.
The compose and split regress programs exercise shared function variables and
an Array output. A program that imports `quill/prelude` builds one shared
`quill/prelude.js` for all its importers. A program without that import builds
no prelude module, and its emitted JavaScript is unchanged.

**Decided.** Add, Sub, Mul and Div take the pair-and-output form. Neg and Append
stay single-parameter. Neg has one operand. A heterogeneous Append would overlap
itself at `Array<Array<a>>` (join or push), so its instance would be ambiguous.
Push stays a named function.

**Prior art.** Each source is a link, followed by the lesson it taught and the
cost it paid.

- [Rust `std::ops::Mul`](https://doc.rust-lang.org/std/ops/trait.Mul.html): the
  instance picks the result type through `Output`. Lesson: the operand pair
  determines the result. Cost: `Output` is an associated type, which needs a type
  projection that Quill does not have.
- [Jones, Type Classes with Functional Dependencies (ESOP
  2000)](https://doi.org/10.1007/3-540-46425-5_15): a dependency names the
  parameters that determine the others, and the coverage condition keeps an
  instance head decidable. Cost: a dependency only fires from an instance head,
  so an operand the program does not write stays unresolved.
- [GHC functional
  dependencies](https://downloads.haskell.org/ghc/latest/docs/users_guide/exts/functional_dependencies.html):
  the `| a, b -> out` spelling and improvement, where a matched instance fixes
  the output. Cost: improvement needs the determining types known, which is the
  source of the ambiguity errors above.
- [GHC type
  families](https://downloads.haskell.org/ghc/latest/docs/users_guide/exts/type_families.html):
  an output as a type-level function, with no dependency header. Cost: a second
  definition form beside protocols, so Quill did not take it.
- [PureScript multi-parameter
  classes](https://book.purescript.org/chapter6.html#functional-dependencies):
  instance search commits from the determining side. Lesson: the orphan rule
  must look at every type in an instance head. Cost: a pair of core types needs
  a module outside core, which is why the prelude holds the split and the
  composition.
- [Haskell numeric
  defaulting](https://downloads.haskell.org/ghc/latest/docs/users_guide/exts/type_defaulting.html):
  literals overloaded through `Num` need defaulting rules. Lesson: a literal's
  type is a guess the compiler makes. Cost: defaulting and its ambiguity errors,
  which Quill avoids by keeping literals concrete (see the open item above).

**Prior art.**

- [Rust `std::ops::Mul`](https://doc.rust-lang.org/std/ops/trait.Mul.html).
  Lesson: operands may differ and `Output` is an associated type the instance
  picks. Cost: associated types need projection; Quill takes the fundep spelling
  instead and keeps the operand/output flexibility.
- [Jones, "Type Classes with Functional Dependencies" (ESOP 2000)](https://doi.org/10.1007/3-540-46425-5_15).
  Lesson: multi-parameter classes without dependencies infer ambiguous or wrong
  types; a dependency makes the relation a partial function and improves
  inference. Cost: instance heads must satisfy coverage, and conflicting
  instances become coherence errors.
- [GHC functional dependencies](https://downloads.haskell.org/ghc/latest/docs/users_guide/exts/functional_dependencies.html).
  Lesson: the `| a b -> out` syntax and improvement rules Quill copies. Cost:
  fundep interactions with other extensions are subtle; Quill starts with one
  dependency direction on operator and conversion protocols.
- [GHC type families](https://downloads.haskell.org/ghc/latest/docs/users_guide/exts/type_families.html).
  Lesson: associated type synonyms are another way to determine an output from
  indices. Cost: a second type-level definition form and open/closed family
  rules; Quill does not take this for operators.
- [PureScript multi-parameter classes and fundeps](https://book.purescript.org/chapter6.html#functional-dependencies).
  Lesson: `| stream -> element` commits instance search once the determining
  side is known; the orphan rule allows the instance next to any argument type.
  Cost: without the fundep, `genericTail`-style programs leave parameters
  unsolved and fail late.
- [Haskell numeric defaulting](https://downloads.haskell.org/ghc/latest/docs/users_guide/exts/type_defaulting.html)
  (the Num problem). Lesson: overloaded numeric literals force a defaulting
  table and still surprise at `show (read "…")`-shaped ambiguities. Cost Quill
  avoids today by keeping literals concrete; the open literal-widen question
  above is the remaining edge.

Neg and Append stay single-parameter. Heterogeneous Append would overlap
join and push at `Array<Array<a>>`; push remains a named function. Add and Sub
use the same multi-parameter form as Mul and Div. Int-literal widening remains
open; the built rule keeps `2` as int and requires `2.0` for a float operand.

---

## 9. The runtime

<a id="own-runtime"></a>

### Quill has its own runtime, and runtime/js is the only one

Quill's runtime has its own fibers, Cause, scopes and scheduler, and it shares no state
with Effect's. [Measured against Effect 4](#runtime-performance), it is faster on
every workload measured, at 4% of the bundle size. `runtime/js` is both the specification and
the shipped code. Its contract
is `runtime/conformance/cases.json`, whose cases carry their expected results. An
Effect 4 runner is added as an independent oracle only if a disagreement comes up that
nobody can settle.

<a id="runtime-performance"></a>

### The runtime is measured against Effect 4

This answers the performance half of [the goal](#target-programs). Measured at 71af592,
Quill was about 2x faster than Effect 4 on recursive effect loops, 1.8x on catch by tag,
2.4x on brackets, 1.5x on 256 fibers and 2.1x on a mixed pipeline, and its bundle was
3.4 KB against 85 KB, minified. On the three workloads it lost then, it now takes 0.44
of Effect's time on long FlatMap chains, 0.61 on service lookup and 0.76 on resolved
Promises (interleaved, median of 9, `bench/RESULTS.md`). A loss against Effect is fixed
before the feature that causes it ships.

<a id="compiler-in-go"></a>

### The compiler is in Go

It compiles the standard library, which is written in [Quill](#runtime-kernel).
**Unsourced.** No measurement compares it with a compiler written in another language;
the playground runs it as WebAssembly, and its size and start time there would settle
it. The Go compiler is also the first stage of the bootstrap: it compiles the
self-hosted port in `program/compiler/` ([target program 4](#target-programs)), so a
feature that the port or its standard library uses lands in the Go compiler first.

<a id="pure-unifier"></a>

### The unifier's forest is persistent

The user chose a pure unifier backed by the standard library's
[integer ordered map](#ordered-map). Each operation returns a new forest value.
`program/compiler/types/types.quill` is still the shipped Ref
version; `pure_unifier.quill` is the experimental persistent version beside it.

**The list experiment.** `PUnifier` contains an immutable parent list, an immutable
list of variable entries, the node count, and the fresh-name supply. New entries
retain the preceding version. `pParent`, `pRoot`, and `pJoin` implement the running
parent forest.

`pUnifyAll` registers inputs, checks constructor and row kinds, unifies type and
row variables, checks occurrence and levels, propagates lacks constraints, and
returns the result with its new state. Registration detects structural cycles
and preserves shared work. Completed, active, pair, and resolution indexes are
also persistent lists. There are no Ref or Map writes to variable state.

Both versions receive the existing `Type` graph inputs, including their Ref-based
structural nodes. The prototype reads those nodes and builds resolved outputs
through the existing constructors; it does not modify input graph cells. This
experiment measures forest persistence with the same type representation. A new
immutable type-graph representation has not been measured here. The implementation
slice must address that representation before claiming complete graph purity.

Parent lookup reads at most n assignments; a new parent link takes constant time
and space. A walk of h parents costs O(n h). Variable-entry lookup is also linear,
so a sequence of new bindings can cost quadratically. Repeated updates increase
list length. These are reasons to measure the full unifier, rather than infer its
speed from a parent-only test.

**Rollback.** A saved immutable state is the rollback value. `pFinish` returns that
complete state after a failed attempt, including bindings, levels, lacks
constraints, and fresh-name supply. No undo trail or history array is needed.
Equality with the saved value includes every field. The prototype restores supply after
failure, while the shipped code retains it. This difference remains explicit in
the immutable-state slice. The oracle verifies rollback of bindings, levels,
constraints, and invented names.

**Measurements.** `TestPureUnifierOracle` runs the 29 oracle cases that execute
today against both versions. It shares the original case table, type-building
expressions, expected assertions, and diagnostic checks. The pure fixture calls
name each returned state explicitly. No mutable holder gives the prototype the
Ref version's calling convention. All 29 cases pass for both versions. One sample
per case sums to 591.296 ms for Ref and 486.839 ms for the persistent version, a
ratio of **0.823**. The short cases include module-evaluation cost, so the family
below provides the growth measurement.

`TestPureUnifierPathologicalFamily` uses the original pathological fixture shape.
It varies deep-type depth and binding count together; the shared-branch depth
remains 60. Both versions receive the same graphs and perform the same bindings
and final assertions. Times include module evaluation and execution after Node
starts. They exclude Go compilation and Node process startup. Family times are
medians of three separate Node processes, with alternating version order.

| Depth and binding count | Ref, ms | Persistent list, ms | List / Ref |
| ---: | ---: | ---: | ---: |
| 64 | 55.599 | 33.321 | 0.599 |
| 128 | 73.300 | 38.113 | 0.520 |
| 256 | 93.925 | 66.978 | 0.713 |
| 512 | 153.211 | 139.380 | 0.910 |
| 1024 | 287.572 | 406.441 | 1.413 |
| 1216 | 330.162 | 550.050 | 1.666 |

At 512 to 1024, Ref grows 1.88 times and the list grows 2.92 times. The relative
cost rises, consistent with the list's repeated linear scans. These finite
measurements do not prove an asymptotic order. In particular, the fixture builds
unary variable names with `stones`, which also adds growth to Ref's time.

The Ref version passes at 1216 and fails with `RangeError` at 1280 on the measured
64-step grid. The initial power-of-two probe fails at 2048. This is the largest
passing size found on that grid, not a portable host-stack limit. Depth 20000 and
the skipped deep-chain case remain independent full-depth correctness work.
Their restoration does not block comparisons on common passing inputs.

Reproduce the table with output outside the checkout:

```sh
GOCACHE=/tmp/quill-gocache script/safe-go-test.sh ./program/ -run '^TestPureUnifier' -v 2>&1 | tee /tmp/quill-pure-unifier-measure.log
```

Measure a particular size through the same Go runner:

```sh
GOCACHE=/tmp/quill-gocache script/safe-go-test.sh ./program/ -run '^TestPureUnifierPathologicalFamily$' -v -args -unifier-depth=1024 -unifier-samples=3 2>&1 | tee /tmp/quill-pure-unifier-1024.log
```

The separate `measure_ref_pathological.mjs` runner has been removed.

**Alternatives.** Conchon and Filliâtre's
[persistent union-find paper](https://doi.org/10.1145/1292535.1292541), also available
as the [authors' PDF](https://usr.lmf.cnrs.fr/~jcf/publis/puf-wml07.pdf), uses mutable
references and rerooting behind a persistent interface. That would retain the
gap between a pure model and mutable code which this change must remove.

A pure balanced tree written as Quill data gives O(log n) lookup and update per
parent step, and every update returns a new value. Current `Map.set` mutates its
argument, so it does not supply persistence. A concrete
implementation to inspect is [OCaml 5.4's persistent Map](https://github.com/ocaml/ocaml/blob/5.4/stdlib/map.ml).

A parent tree alone leaves the variable and visited lists' costs. Parent and cell
indexes can use integer identities. Name indexing needs a proved string order or
a pure string-key representation; Quill currently has no string ordering.
Structural visited indexes also need stable numeric node identities or a scoped
input-graph design. The ordered-map integration includes these costs. The user
chose the balanced tree after the list measurement. The coordinator presents its
measurements and proof cost before replacing the shipped Ref unifier.

**Existing text and precedence.** Correction Round 1 permits common passing inputs
for the speed comparison; it replaces this entry's earlier claim that depth 20000
must pass before any ratio can exist. The original task's full-depth Definition
of Done and its first report still contain that older requirement. Full-depth
restoration remains separate work, with its dependency on this comparison removed.

The supply-retention comment in `types.quill` remains accurate for shipped code;
the prototype's whole-state rollback restores supply. `DEFECTS.md` still claims
all 31 oracle cases pass at full depth; the measured 29-pass/two-skip result takes
precedence. The general-library requirement for union-find with undo still holds;
a persistent forest implements undo by retaining an old value.

<a id="stdlib-supplies-compiler-algorithms"></a>

### The standard library supplies the compiler's general algorithms

An algorithm that the compiler implements and that has a use outside a compiler is a
general module in the standard library: [ordered maps](#ordered-map), union-find with undo, unification, interval
propagation and difference bounds, strongly connected components and topological
order, and a pretty printer. The standard library supplies the module whether or not
the compiler uses it.

The self-hosted compiler uses the library module when a benchmark in `bench/` shows
that the general module costs it a negligible amount against a version specialised to
the compiler's types. Otherwise the compiler keeps the specialised version, and the
benchmark records the cost of the second copy.

Each module then has two users, the compiler and ordinary programs, so it is measured
on real code ([measured by programs](#measured-by-programs)), and the language grows
by what a compiler needs.
Prior art: Go supplies its type checker as [`go/types`](https://pkg.go.dev/go/types),
and its compiler keeps a separate port,
[`types2`](https://github.com/golang/go/tree/master/src/cmd/compile/internal/types2).
Rust's type inference uses union-find with snapshots from
[`ena`](https://github.com/rust-lang/ena), a crate published apart from the compiler.
**Unsourced:** what counts as negligible. The first benchmark, the ported unifier
against a unifier over a general term type, sets the threshold.

<a id="ordered-map"></a>

### Integer ordered maps are persistent AVL trees

General library modules live in `stdlib/`. The first is
`stdlib/ordered_map.quill`. Concurrent combinators live in
`stdlib/concurrency.quill` (`forEach`, `race`, `all`, `allArray`, `withConcurrency`, and the `Concurrency` constructors);
they privately bind native scheduler members through
an [`import runtime` block](#runtime-block). Resources live in `stdlib/resource.quill` (the
Scope handle), `stdlib/semaphore.quill`, `stdlib/clock.quill`, `stdlib/test_clock.quill`,
`stdlib/rcmap.quill`, `stdlib/rcref.quill`, `stdlib/layer_map.quill` and
`stdlib/layer_ref.quill` ([clock](#clock-capability),
[caches](#layer-resources)). A program imports a module by its path
relative to that program, for example
`import "../../stdlib/ordered_map.quill" { lookup, insert }` or
`import "../../stdlib/concurrency.quill" { forEach, race, Bounded }`.
This uses the existing file resolver. The embedded core and the planned
[prelude](#prelude-module) keep their separate roles.

The first ordered map has integer keys and generic values. Its operations are
`lookup`, `insert`, `remove`, `fold`, and `size`. Lookup returns a missing or a
found value. Insertion replaces an existing value at its key. Removal of a missing
key preserves the map. Fold visits keys in increasing order. Size counts entries.
Each update returns a new value and preserves every preceding map.

The representation is an AVL tree. Each node stores its subtree height, and the
two child heights differ by at most one. Insertion and removal restore this bound
with single or double rotations. Height comparisons use integer differences;
weight-based balance needs size ratios as well, so this module uses AVL balance.
The performance comparison still measures this choice against the list prototype
and the Ref unifier. It includes emitted size and remaining name and visited-list
costs, as required by the [pure-unifier decision](#pure-unifier).

Prior art: [Conchon and Filliâtre's persistent union-find paper,
section 1](https://usr.lmf.cnrs.fr/~jcf/publis/puf-wml07.pdf) describes the pure
integer-map alternative. [OCaml 5.4's Map](https://github.com/ocaml/ocaml/blob/5.4/stdlib/map.ml)
stores subtree heights and permits a difference of two. This module uses the
stricter bound of one and implements rotations from their tree equations.
No OCaml source code is copied or translated.

---

## 10. Deferred and open

<a id="deferred"></a>

### Deferred, each until a condition holds

- Fusion and transducers wait until the game's numeric code shows map and filter chains
  that allocate intermediate arrays. A fold over arrays and ranges is already a loop.
- Further derivable protocols (Equivalence, Arbitrary, JSON Schema) wait until a program
  needs one.
- A formatter, highlighting and an LSP wait until a target program of more than 2,000
  lines compiles with no change to the grammar. A CLI checker does not wait: it prints
  the compiler's diagnostics, and [tests](#tests) and [diagnostics are
  design](#diagnostics-are-design) need it.
- Streams, pub/sub and actors wait until the game port reaches code that uses them.

<a id="durable-workflows"></a>

### Durable workflows wait until a program needs them

Neither target program uses Effect's workflow package. When a program needs workflows,
these rules hold:

1. **Determinism is checked through R.** The R of a workflow body may
   hold only durable labels: activities, durable sleep and durable signals. A read of
   the real clock, of randomness, or of IO outside an activity is a type error. This is
   checkable because a [defaulted service stays visible in R](#defaults-stay-in-r).
   Effect leaves the rule to convention, and Temporal's TypeScript SDK checks it in a
   sandbox at run time.
2. **Recovery is replay from a journal.** After a crash or a suspension,
   the body runs again from the start, and each activity returns its recorded exit, as
   in Effect, Temporal and Restate. Snapshotting a continuation, as Golem does, breaks
   every execution in flight when the code changes.
3. **The determinism rule is a checker rule at a workflow boundary**, as the [error-row
   rule](#main-error-row-empty) is at `main`. [Rows open at each
   use](#rows-open-at-use), so a library signature would accept a body that reads the
   clock.
4. **Derived, not written.** Payloads, results and errors encode through [derived
   Decode and Encode](#derived-decoders). Journal keys come from declarations or call
   positions, not [string names](#service-keys).
5. The [deterministic single-thread scheduling](#fibers) is what lets replay reproduce
   concurrency inside a workflow.

Open: whether the rest is library code with only item 3 in the language; how an
activity's requirements reach the worker without entering the body's row; whether
journal keys come from names or call positions; versioning of executions in flight;
compensation; storage.

<a id="open-questions"></a>

The queued design rounds live in the task store, one task each.

---

## 11. Prior art

Each entry names its sources. The Acknowledgements of [`README.md`](../README.md) list
every work Quill borrows from, with the entries that use it.
