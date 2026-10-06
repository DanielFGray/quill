# Quill design record

This record states the current design of Quill, by topic. Each entry says what the
language does and why.

## How this record is kept

The record states the design as it is now. When a decision changes, its entry is
rewritten in place, and the commit message says what changed and why. `git log
doc/design.md` is the history. An entry never carries an amendment that contradicts its
own text.

AI coding agents write most of Quill, under the direction of the project lead. "(project
lead)" marks a decision that the project lead chose. An entry without that mark records
a choice that an agent derived from a rule it was authorised to apply.

Comments in the code and the tests cite an entry by a short label such as `D49`, or
`D49.3` for the third item of that entry. Each label is an invisible anchor in this
file: `doc/design.md#d49.3` opens the item. A reader of this record does not need the
labels. A label stays while its decision holds. The section [Old
citations](#old-citations) at the end maps each retired label to what replaced it.

Three other places hold parts of the design:

- [`doc/grammar.md`](grammar.md) is the authority for syntax. This record says why, and
  the grammar says what.
- `runtime/conformance/cases.json` is the contract of the runtime (AGENTS.md).
- `git log` records what is built. This record does not say what is built or what is
  next.

---------------------------------------------------------------------------------------
## 1. Thesis and goals

### Quill is Effect-TS designed into its language

Effect-TS is an effect system written in a language that cannot express effect rows,
and many of its primitives work around TypeScript. Quill is "Effect-TS if JavaScript were
designed with it in mind from the start": the good parts of Effect, a type system that
states them honestly, and interop with the JavaScript ecosystem.

The evidence, read from the Effect repository at tag effect@4.0.0 on 2026-09-30:

- `Effect<out A, out E, out R>` (Effect.ts:117) marks R covariant. R is an input and
  should be contravariant, as `Context<in Services>` (Context.ts:467) is. The runtime
  joins them through a string-keyed map.
- `Layer<in ROut, out E, out RIn>` (Layer.ts:54) has both rows backwards.
- `runPromise` (Effect.ts:9030) erases E, so a program leaves the typed world with no
  warning.
- `Match.exhaustive` (Match.ts, about 900 lines) and the mapped-type assertion in
  `catchTags` rebuild exhaustiveness as library code.
- `Schema.ts` (15,463 lines) exists because the host cannot compute a decoder from a
  type. This is the largest single thing a language of our own buys back.
- Much of `internal/effect.ts` (6,912 lines) is dual surfaces, one data-first and one
  data-last, and other costs that TypeScript imposes.

<a id="d31"></a>
### Interop is paid for at the effect row, once per declaration

Quill pays the cost of interop in data representation, once for each crossing. Pure data
belongs to Quill: exact types, ADTs and exhaustive matching. Everything that touches the
host crosses a typed declaration, so the cost is paid once for each declaration, not
once for each value.

ClojureScript and TypeScript get interop for free because they share JavaScript's data.
PureScript, ReScript and Gleam pay at each crossing. [Type-directed
emission](#d40) and [the JavaScript import rules](#d42) let most shapes cross unchanged.

Judge each part of Effect on its merits. JavaScript causes some of its ugliness (the
string-keyed Context) and some of its good design. Some of its shape is a plain design
choice, such as the variance of Layer.

<a id="d41"></a>
### The goal is to replace Effect-TS in the playground (project lead)

The project lead's words: "a language that compiles to the equivalent effect-ts runtime,
performance, [most] semantics, and all that.. such that, ideally and eventually,
effect-ts in our playground would be replaced with quill".

Quill's [own runtime](#d6) matches Effect 4 in semantics and in
[performance](#d50.1). Quill does not [emit Effect-TS](#d32). The playground, today
TypeScript with Effect 4, is the long-run target program. Its Effect surface, counted by
call sites on 2026-10-02:

- Schema, about 250.
- Predicate, about 37.
- Option and Result, about 50.
- Effect core: sync, mapError, succeed, tryPromise, fn, catch, tap, acquireRelease,
  promise and others.
- Layer, Context and ManagedRuntime, about 12.
- Clock, 2.

<a id="d43"></a>
### The second target program is the noneuclid game (project lead)

Noneuclid, a game by the project lead, holds 29,207 lines of TypeScript in `src/`: engine 8.4k,
game 7.1k, devtool 6.9k, sim 3.2k, ecs 1.2k and server 0.9k, plus a vendored actor
library. It uses Effect 4 throughout: Schema about 655 call sites, Effect 484, Layer 84,
Stream 47, Context 21, PubSub 10 and Schedule 9.

The game adds what the playground does not have: hot numeric loops over typed arrays,
WebGL through the FFI, streams and pub/sub, actors, and a server on Bun and SQLite. The
user: "i want quill to be robust enough that i *could*, it would be a viable candidate
if i wanted".

`program/geometry` ports part of `engine/space`. Its walls are listed in
`program/geometry/DEFECTS.md`, whose numbers D1 to D16 are its own and unrelated to the
labels of this record.

<a id="d44.6"></a>
### WebGL validates the FFI (project lead)

The game's renderer (`engine/gl.ts`) and `examples/webgl` measure the designs for
foreign imports and services. They exercise opaque handles, methods, constants, nullable
returns, overloads, typed arrays, and hundreds of effectful calls per frame.

### The first target program fetches and transforms structured data

The first target program (2026-09-30) has one source that runs on either host. It
parses a nested structure, which needs [recursion](#d35) and [type
parameters](#d38). It has failures of different kinds: network, parse, validation and
IO. Its decoders are written by hand, so it runs before derived decoders exist.

### The acceptance test counts the workarounds a program did not need

Write a target program the way one would write it in a language designed for it. Then
count the Effect workarounds it did not need:

1. Dual, a second calling convention.
2. A string-keyed Context.
3. Type-level programming to get a decoder from a type.
4. Variance lies: R covariant, and E erased at the boundary.

The program passes when it reads as an ordinary program and each workaround was
unnecessary or cheaper. A sound language that is unpleasant to use loses. So ergonomics
is measured on real programs, and no signature may need a row that its reader would not
have written ([rows are inferred](#d9)).

### Quill is Gleam plus a typed effect channel

Gleam is Quill's closest relative: small, Hindley-Milner, a typed FFI, exhaustive
matching and a JavaScript target. It has the parts that make a language pleasant, and it
has declined in writing exactly what Quill is built on: effect tracking, exception-based
errors and linear types (the gleam.run FAQ). Quill is Gleam's instincts for language
design plus one large idea: the typed error channel, the capability row and the checked
boundary. State it that way in any writeup. Gleam's error messages are its most famous
quality, and they set the bar for ours.

<a id="d69"></a>
### The emitter optimises for speed and size first (project lead)

The project lead's words: "readable human-written JS is an ideal not a hard requirement.. the
real goal is maximizing runtime perf and minimizing bundle size while maximizing
readability+writability for quill-written code".

1. <a id="d69.1"></a>**Order.** Readable and writable Quill source comes after speed and
   size. Readable emitted JavaScript comes last: it is an ideal, given up whenever it
   costs speed or size. AGENTS.md carries this as a rule.
2. <a id="d69.2"></a>**Stack safety.** See [stack-safe recursion](#d40b.1).
3. <a id="d69.3"></a>**WebAssembly.** The emitter [produces JavaScript text](#d20) for
   programs. A WebAssembly target is open only where it measurably serves item 1. The
   candidate is kernels that [mutate local state](#d44.2), filed as a proposal.
4. <a id="d69.4"></a>**JavaScript callers.** An exported pure function stays a plain
   JavaScript function at [its type's arity](#d40.2), and it returns a plain value.

---------------------------------------------------------------------------------------
## 2. Method

<a id="d30"></a>
### A requirement is provisional until a program has measured it

Build each feature, use it on a real program, and find where it costs something. If
dropping a feature buys significant performance, drop it as a deliberate decision with
the cost stated. When two designs take about the same effort, prefer the one that opens
more doors. AGENTS.md carries this as "A feature nobody has stress-tested is not
load-bearing" and "A feature needs a program that uses it".

### Derive a grammar change before you apply it

Deriving examples from the grammar's productions found seven grammar defects. It also
showed that two corrections by an agent were wrong: each one changed two
properties of a production at once and derived neither. A grammar amendment therefore
carries its own derivations, and the agent checks them before applying it. [Grammar
rules found by derivation](#grammar-rules-found-by-derivation) lists the results.

### A search that finds nothing is a claim about the search

Before you report that something is absent, confirm that the pattern matches something.
`rg -l` says whether a file matches, not how often. Twice an agent reported that the
noneuclid game used no catchTag, Stream or pipe. It uses all three.

<a id="d13"></a>
### Names change when a real program shows they read wrong

Real programs now exist in `program/` and `examples/`, so a rename is a normal change.

---------------------------------------------------------------------------------------
## 3. Types

<a id="d1"></a>
### Effect has two row arguments

The type is `Effect<R, E, A>`. R is the requirements row, E is the error row and A is
the value. R and E are both row-polymorphic, and Rémy-style row unification unifies
them. `catch` discharges E and `provide` discharges R, and one unifier serves both. A
comes last so that Effect is a Functor and a Monad in A ([protocols](#d39)). ZIO uses
the same order for the same reason. The R argument is written as a [record
type](#d58.2).

<a id="d3"></a>
### R is contravariant where an effect consumes it

R is covariant only where an effect produces it, as a layer produces its services. E is
covariant. Effect-TS marks R covariant everywhere (Effect.ts:117), and it gives Layer
both rows backwards (Layer.ts:54).

<a id="d9"></a>
### All three effect parameters are inferred

A place where a user must write a row by hand is a place where the design has failed.

<a id="d16"></a>
### The parser produces types directly

A type written in source is a `types.Type` value. There is no untyped AST and no
elaboration phase. Inference fills the holes: a parameter type that is not written is a
type variable from the start. One type representation serves the parser, the checker,
the [type-level interpreter](#d4) and the printer. A source type that this
representation cannot express is a design wall, not a reason for a second
representation.

<a id="d17"></a>
### R row variables carry a lacks-set

Binding an R row variable copies the set of labels it must lack into a fresh tail
(Rémy, AlgorithmW_Effects.hs:62-72, 223-232). This stops a capability from appearing
twice. It is a cost of [two row arguments](#d1), accepted knowingly.

<a id="d39a"></a>
### The error row uses scoped labels (project lead)

This is Koka's answer: Leijen 2005, "Extensible records with scoped labels", and Leijen
2013, sections 2.4 and 3.1. E may hold a label more than once. A handler removes one
occurrence, so a handler that re-raises the tag it caught type-checks. The printer shows
E as a set.

R keeps its [lacks-set](#d17). E records what may go wrong, and R is a set of handles on
the world. The two disciplines differ on purpose.

Measured: composing do-block rows by unifying open rows reproduced E and R for 377
corpus bindings. 326 were identical, 39 differed in variable names and 11 had an extra
open tail.

<a id="d62"></a>
### Effect rows open at each use (project lead)

When an Effect type is instantiated, a closed R or E row in it gets a fresh tail
variable. A remaining tail is closed at `main`, in layer dependency graphs, in module
requirement summaries and in public signatures.

Without this rule, a function over two effects that use different services cannot be
typed ("row labels differ"). Every combinator (do, acquireRelease, zipWith, race,
forEach) then had to be a checker rule matched by name. With the rule, they are ordinary
typed functions. Only the [record form of `all`](#d59.2) still needs a rule. Opening at
each use is the instantiation half of [scoped labels](#d39a).

Prior art: Koka `src/Type/Operations.hs` instantiateEx and extend (rev 046254c1), and
unifyLabels (`src/Type/Unify.hs:425-452`).

Measured at 0827930f: all 550 corpus binding types keep their structure. 452 print
identically and 98 differ only in variable names. No binding gained an extra open tail
or changed a label.

<a id="d19"></a>
### Row entries carry variance, and the printer is total

- <a id="d19.2"></a>Every row entry carries the variance of its type, as a constructor
  argument does (`types.Entry.Variance`).
- <a id="d19.3"></a>The unifier decides which row states are forbidden or normalised.
  Print and Equal are total over every row that can be represented, and they never
  normalise without saying so. Equal rows print identically.

<a id="d29"></a>
### A union holds at most one row variable

`(e | f)` parses, and the checker refuses it. A row has one tail, so the union of two
open rows is not a row, and the representation has no other node that could hold it.
The useful form is named cases plus one tail: `(ParseError | f)`.

<a id="d38"></a>
### Type declarations take type parameters

An example: `type Stack<a> = | Empty | Push {...}`. Parameters are rigid in constructor
field types. Quill needs both kinds of polymorphism: a declared type parameter at the
type level, and inferred let-polymorphism. A reserved applied type carries its declared
arity to the parser.

<a id="d39"></a>
### Protocols take higher-kinded parameters (project lead)

These rules hold:

- A protocol (a trait) may have parameters that are type constructors. Kinds are
  inferred in the style of Jones 1995, "A system of constructor classes". A declared
  type states its arity, a type variable applied to n arguments has n arrows, and a kind
  with no constraint defaults to Type. Row is a third kind. Haskell 98 kind inference is
  decidable and cheap. Koka's kind inference was partial because its kinds were tangled
  with effect rows.
- A type parameter may have kind Row, so `Fiber<e, a>` with an error row `e` can be
  written. Today it cannot. That defect blocks the third stage of concurrency work.
- A type constructor applied to fewer arguments than it takes leaves only its trailing
  parameters open, which is Haskell's rule, so unification stays first-order. This is
  partial application at the type level only. [Values are not curried](#d12).
  Placeholder holes such as `Effect<_, E, R>` are parked until a program needs a functor
  over a parameter that is not the last.
- Coherence: there is one implementation for each pair of protocol and type. The orphan
  rule keeps the implementation with the protocol or with the type. No implementation
  abstracts over a capability (see [A capability cannot be abstracted
  over](#a-capability-cannot-be-abstracted-over)).
- Generalisation: a function binding generalises with its constraints. A value binding
  with a constraint does not, as in Haskell's monomorphism restriction.
- `do` desugars through any Monad.
- `fold` works over any Foldable. `foldM` over any Monad covers effectful folds.
- A protocol constraint compiles to a dictionary argument, an ordinary JavaScript
  object, unless the function is [specialised](#d48.1).
- Validation: the target programs, and a standard library written in Quill.

<a id="d39b"></a>
### Protocol declarations are record-shaped (project lead)

Three examples:

- `protocol Functor<f> { map: (f<a>, a -> b) -> f<b> }`
- `protocol Monad<m> requires Functor<m> { ... }`
- `implement Functor<Array> { map = ... }`

Constraints come first, before `=>`: `sum : Foldable<f> => f<int> -> int`. A method is
qualified at the call site: `Functor.map(xs, f)`.

<a id="d44.5"></a>
### An implementation's constraints come before =>

An example: `implement Eq<a> => Eq<Option<a>>`.

<a id="d46.4"></a>
### A bare method is an ordinary binding

There is no form that imports a method. Write `map = (xs, f) -> Functor.map(xs, f)`, or
`map = Functor.map` under a signature. Without a signature, `map = Functor.map` is a
value binding, which is not [generalised](#d39). The diagnostic then says "add a
signature or a parameter".

<a id="d58"></a>
### Braces in a type always mean a record type (project lead)

1. <a id="d58.1"></a>In a type position, `{ x: int | r }` is a record type of value
   kind: the record constructor applied to a row, as PureScript's
   `Record :: Row Type -> Type` is. Only the tail after `|` is a bare row variable.
2. <a id="d58.2"></a>Effect's R argument is a record type: `Effect<{ io: Io | r }, e, a>`.
   The set of capabilities an effect needs is exactly the type of the record that
   [`provide`](#d51.1) supplies. So capability rows and record values are one concept.

<a id="d68"></a>
### Record types are either distinct or aliases (project lead)

1. <a id="d68.1"></a>**Distinct.** `type V4 = { x: float, y: float, z: float, w: float }`
   declares a new type. `V4 { x: ..., ... }` builds a value, and a dot reads a field.
   The declaration is shorthand for a union with one constructor, and the constructor
   takes the type's name. Protocols attach to it: `implement Add<V4>` gives `v + w`. A
   record with the same fields is not a V4.
2. <a id="d68.2"></a>**Namespace.** The type and its constructor share the name. The
   grammar's rule against duplicate declarations allows that pair and no other.
   `import { V4 }` brings both.
3. <a id="d68.3"></a>**Alias.** `alias Name<params> = Type` expands away in the checker.
   An alias cannot be recursive or be the target of an implementation. Error messages
   keep the alias name where the program wrote it. A lowercase `alias name(params) =
   predicate` names a [predicate](#d49.5).
4. <a id="d68.4"></a>**Representation.** See [flat data](#d40.3).
5. <a id="d68.5"></a>**Field defaults.** A field of a record type may have a default
   value, which a construction may omit. The project lead decided the direction, and design
   round for field defaults holds the details. Options bags and the [concurrency
   argument](#d59.3) use it, so there is no separate kind of optional parameter. Prior
   art: Roc's default record fields, Elm's update of a defaults record, and OCaml's
   optional arguments, which the round weighs as the alternative.

Prior art: Haskell `data` and `type`, Rust `struct` and `type`, Elm custom types and type
aliases, Gleam, and OCaml. Rejected: aliases only, which allow no protocols on records
and no protection between types of the same shape. Also rejected: distinct types only,
which leave long row types long.

### A capability cannot be abstracted over

A capability record holds functions that perform, and the world has one of each.
Suppose an implementation is generic over the shape of a capability and is instantiated
twice. One capability then has two handles, and no row can name that. This is unsound,
for the same reason that a [recursive binding is monomorphic](#d35). So higher-kinded
abstraction over [protocols](#d39) is over data types only. Code that is generic over the
surface of a capability at one instantiation is ordinary parametricity, and it is
allowed.

Prior art: Rust keeps trait abstraction coherent with the orphan rule. TC39 protocols
keep one implementation for each capability.

<a id="d4"></a>
### The type level is quoted data, interpreted at check time

Types are data that the compiler stores. Compile-time evaluation is a function in the
host language that interprets that data, not a second type language. So the type level
cannot diverge, its errors are ordinary errors, and there is no second soundness
argument. A reductive spike proved that an interpreter over quoted types can compute,
decide a proposition and stop on false. No interpreter is in the compiler yet. Its first
consumer is the [refinement decider](#d49.2). [Derived decoders](#d44.1) do not need it.

<a id="d49"></a>
### Refinement types and checked facts (project lead)

An example: `type Port = int where p -> p >= 0 and p < 65536`. A *fact* is a predicate
that the checker knows to hold at a point in the program.

1. <a id="d49.1"></a>**A value that is not proven is an error.** The escape is a typed
   check: `Port.check(n) : Option<Port>`. There are no silent casts (Flanagan, POPL
   2006) and no casts that throw.
2. <a id="d49.2"></a>**The decider is our own.** It decides intervals plus difference
   bounds (`i - length(xs) < 0`). It runs in polynomial time with no solver, inside the
   browser compiler, and it covers literals, ranges and array indexes, as the Checker
   Framework's Index Checker does. There is no Z3. The decider lives with the
   [type-level interpreter](#d4).
3. <a id="d49.3"></a>**A refined type is nominal** (project lead). During inference, `Port`
   is its own type. Unifying `Port` with `int` fails, and a refinement inside a type
   argument is invariant: `Array<Port>` is not `Array<int>`. The subtype rule lives in
   one place, *flow*. Every point where a value meets an expected type goes through it:
   an argument, a binding's declared type, a branch, a field, an element and a result.
   Flow lets a refined value widen to its base. Any other value enters a refined type
   only through `R.check`, or, once the decider lands, where the decider proves the
   predicate at that point. At run time, a refined value is its base value.
   Rejected: erasing refinements for inference and checking them in a later pass, as
   Liquid Types does. Every expression form then needs its own rule, and a missing rule
   is a hole. The first implementation leaked through `if` branches and constructor
   fields in exactly that way.
4. <a id="d49.4"></a>**Atoms.** A predicate is `and`, `or` and `not` over atoms. An atom
   is an expression of type `bool`, or an expression of type `Effect<r, e, bool>`. An
   atom of the second kind holds when that effect ran and returned true, and it is
   called a *check*. `policy.isPublic(path)` is a check. The decider decides a pure atom
   inside its fragment statically. Every other atom is known only where a check of it
   ran (item 6). The checker never inserts a check.
5. <a id="d49.5"></a>**Predicate aliases.** `alias mayRead(user, path) =
   policy.isPublic(path) or policy.owns(user, path)` names a predicate. The checker
   expands it, and diagnostics keep its name. So `alias` has two forms, and both are
   names for the checker only that emit nothing. An uppercase name with `<params>` names
   a [type](#d68.3). A lowercase name with `(params)` names a predicate.
6. <a id="d49.6"></a>**Narrowing.** Running a check, `ok <- c`, gives
   `ok : bool where b -> b => c`, joined with any result fact that the type of c
   declares. `if ok` makes the implied facts known in the then-branch. A false result
   proves nothing. `if e` on a pure predicate makes e known in the then-branch and
   `not e` known in the else-branch. Narrowing is the only way to introduce a fact.
7. <a id="d49.7"></a>**Result facts.** A function result may state what a true result
   implies: `(user: string, path: string) -> Effect<r, never, bool where b -> b =>
   mayRead(user, path)>`. The checker holds every path of the body to that statement.
   Prior art: the latent propositions of Typed Racket (Tobin-Hochstadt and Felleisen,
   ICFP 2010), and TypeScript's `x is T` predicates, which TypeScript trusts where Quill
   checks.
8. <a id="d49.8"></a>**Proof values.** `Proof<P>` is `unit where _ -> P`, a value that
   carries a fact, for example as a result or a field. `proof` builds one where P is
   known, and P comes from the expected type. A do step whose result is a `Proof<P>`
   makes P known for the rest of the block, whether or not the step binds a name. A
   demand is never a Proof parameter: a demand is [`requires`](#d18).
   Check-or-fail is a library function:
   `ensure : (check: Effect<r, e, bool>, err: f) -> Effect<r, (e | f), Proof<check>>`.
9. <a id="d49.9"></a>**Implication without case splits.** A demand is met when it
   follows from the known facts by these steps:
   - The same atom after substitution. Two calls are the same atom when their functions
     and their arguments are the same (congruence).
   - An alias name, compared before its expansion and expanded after.
   - `A and B` gives A.
   - A gives `A or B`.
   - Declared result facts.
   - The arithmetic of item 2.
   There is no case split and no solver. A demand that needs more is an error that names
   the facts in hand.
10. <a id="d49.10"></a>**Lifetime.** A fact means that it held when it was checked. It is
   known in its branch or in the rest of its do block, and it leaves that scope only as a
   Proof or a refined value. A type cannot name a variable after the variable's scope
   ends, so an inferred type drops a refinement that names one. A `provide` of a service
   rebinds the service's label, so a fact that names the label is not known inside the
   provide.
11. <a id="d49.11"></a>**Forgery.** Running a check is the only way to introduce a fact.
   A foreign signature, a service member and a derived decoder cannot state an effectful
   fact in a result. A [`requires`](#d18.3) on them is allowed. A derived decoder checks
   pure predicates only.

These wait until a program needs them: lemmas (an unchecked `assume` that one fact
implies another), abstract refinements (a predicate parameter of a data type),
inference of a result fact from a body (as Liquid Haskell does), and case splits in the
decider.

Consequences: decoding a refined type decodes the base and then checks the predicate.
An index proved to be in bounds gives `Array.at(xs, i)` with no Option, for example
inside `fold(range(0, length(xs)))`. The target program for facts is
`program/facts/services.quill`.

Prior art: Aebi and Furia, "Practical Range Refinement Types with Inference" (arXiv
2607.00824). Lehmann and Tanter (POPL 2017). Vazou, Tanter and Van Horn (OOPSLA 2018).
Rondon, Kawaguchi and Jhala, "Liquid Types" (PLDI 2008), for path-sensitive refinement.
Noonan, "Ghosts of Departed Proofs" (Haskell 2018), for facts as erased values.
rauchg/gdp-ts (2026), for "weakening for free" (item 5) and request-scoped proofs
(item 10).

<a id="d18"></a>
### Preconditions are checked (project lead)

1. <a id="d18.1"></a>`requires P` after a function type demands the fact P at every
   call: `measure : (user: string, path: string) -> Effect<r, never, int> requires
   mayRead(user, path)`. P is a predicate over the [parameter names](#d12.1).
   `requires` binds more loosely than `->`, so it applies to the whole function type.
2. <a id="d18.2"></a>At a call, the checker substitutes the arguments into P, and P must
   [follow from the facts](#d49.9) known at the call. An argument that is not a variable
   is bound first, which is A-normal form. [Every call supplies every
   parameter](#d12.2), so the call is the one point where a demand applies.
3. <a id="d18.3"></a>`requires` is the only form of a demand. On a service member or a
   foreign declaration, it demands the fact of the Quill caller and asks nothing of the
   host: `readFile: (user: string, path: string) -> string requires mayRead(user, path)`.

Prior art: Ada 2012 contracts. Moy, Dimoulas and Felleisen, "Effectful Software
Contracts" (POPL 2024). The dependent function types of Liquid Haskell
(`x:Int -> {v:Int | v > x}`).

### Types erase, except in derived implementations and constructor tags

[Derived decoders](#d44.1) and [automatic protocols](#d70.1) are the derived
implementations. Runtime reflection is [not chosen](#d53), because it puts metadata in
every value and costs bundle size in every program. Derived implementations are opt-in,
and dead-code elimination removes the ones a program does not use.

---------------------------------------------------------------------------------------
## 4. Effects, errors and services

<a id="d7"></a>
### The compiler checks every match for exhaustiveness

One algorithm decides every match that is not over an Effect (ADTs, bool and arrays):
Maranget's usefulness algorithm ("Warnings for pattern matching", JFP 2007). It splits
array lengths as Rust's `rustc_pattern_analysis` splits slice patterns. An arm that is
not useful is unreachable.

A wildcard `_` is allowed and free, as in Rust, Elm, Gleam and Haskell (project lead,
2026-10-04). It lands with the patterns design round. Tooling reports a wildcard that
absorbs a newly added constructor. OCaml's warning 4 and clippy's
`wildcard_enum_match_arm` ship that check off by default. A match on Effect errors
removes the cases it handles and leaves the rest of E.

<a id="d8"></a>
### The error boundary is checked

Effect's `runPromise` takes `Effect<R, E, A>` for any E and returns a Promise that has
forgotten E. Quill has no such function. A typed error that a program does not handle
stops the build at [`main`](#d24).

<a id="d24"></a>
### The error row of main must be empty

A file that declares `main` is a program. The rule reads the inferred E of `main`, so
nothing is annotated: [rows are inferred](#d9). `testdata/f-finalized` and
`testdata/g-rejected` are the matched pair.

<a id="d26"></a>
### main is reserved for the main declaration

`main` may be bound only as the head of the main declaration. So a program cannot
satisfy the boundary by binding a `main` that does nothing.

<a id="d22"></a>
### No combinator catches a defect or an interruption

A defect is a bug, and an interruption is cancellation, not an error, so neither is a
failure to recover from. Effect's catchAll and catchAllDefects have no Quill
counterpart. Clojure is the warning: its programmers catch Throwable to feel protected.
A `die` in ordinary code is a finding about the design.

<a id="d2"></a>
### There is no Layer type constructor

A layer is an ordinary value. [A layer is an effect](#d60) gives its shape.

<a id="d60"></a>
### A layer is an effect, and its dependencies travel only in R (project lead)

A layer is `Effect<{ needs }, e, { provides }>`. Everything it needs, whether a sibling
service or a host capability, is in R. `provide` discharges what the other layers give
and leaves the rest in its own R. A sibling service and a host capability are [one
concept](#d58), so they travel in one channel. Prior art: Effect's `Layer.effect`, and
ZIO's `ZLayer` built from an effect.

<a id="d46.1"></a>
### Layers are wired by label and built once per provide (project lead)

The project lead wants services "'memoized' and built once, and this isnt a thing a user has to
worry about". The checker builds the dependency graph from what each layer needs and
provides. It builds the services in dependency order and releases each one with the
scope of its provide. A missing service, two layers that give one service, and a cycle
are compile errors that name the service. Prior art: ZIO 2's `provide`, which is a macro
there and a checker rule here.

<a id="d51"></a>
### Provide works over records (project lead)

1. <a id="d51.1"></a>**Provide is a form over a record:** `provide <record> in <effect>`.

       appLayers = { dbLayer, usersLayer, ordersLayer }
       main = provide appLayers in server
       testMain = provide { ...appLayers, dbLayer: fakeDb } in server

   The use that decides the form is substitution in tests, which needs the set of layers
   to be a value. Wiring by label is a checker rule whatever the syntax, so a special
   form is honest about being special.
2. <a id="d51.2"></a>**Record update is `{ ...base, f: e }`.** An update replaces fields
   that exist and may change their type. It does not add a field, as in PureScript's
   record update. A closed row emits an explicit literal, `{ a: base.a, b: base.b, f: e }`:
   one shape and no iteration over properties. Only an open row copies. Specialising
   row-polymorphic functions at each call site removes most open copies.
3. Field order: see [canonical field order](#d51.3).
4. Decoding of Option fields and DecodeError: see [Option fields](#d51.4) and
   [DecodeError](#d51.5).

<a id="d5"></a>
### A service's runtime key comes from its declaration

No program writes a string key, as Context.ts:68 makes programs do. A declaration
states the label it introduces, so the key cannot be written wrong.

<a id="d34"></a>
### A capability holds a record surface

A row entry's value is a record of functions:
`{ file: { readFile: string -> bytes, sizeOf: bytes -> int } }`. A host provides a
coherent surface. Adding a function does not add a capability.

<a id="d61"></a>
### One service declaration, and the host or Quill may give a default (project lead)

1. <a id="d61.1"></a>A service declaration states a label and its [record
   surface](#d34). Code reads a host service and a Quill service in the same way, and a
   read puts the label in R.
2. <a id="d61.2"></a>A service is supplied by the first of these that exists: a provide
   around the code, the declaration's default, or the host. What `main` still needs is
   the *host contract*. The embedding program passes those services when it runs
   `main`. The contract comes from the R of `main` and is never declared on a service. A
   declaration cannot know which program it ends up in: a library's `db` is supplied by
   the host in one app and provided in Quill in another. Writing the type of `main`
   states the contract, and the checker holds the program to it. Each contract label
   takes its surface from its service declaration, so a label that nothing supplies and
   no declaration names is a compile error. Running `main` without a contract service
   fails at start, and the failure names every missing label.
3. <a id="d61.3"></a>A default is a Quill [layer](#d60) and may depend on other
   services. A default whose implementation comes from the host is a layer over a
   foreign value, and the foreign value [names its host](#d66).
4. <a id="d61.4"></a>A defaulted service stays visible in R, as the [clock](#d47.2)
   does. Effect's `Context.Reference` never appears in R. Quill's type says that the
   code reads the clock.
5. <a id="d61.5"></a>Syntax, from the grammar's service declarations:

       service clock  : { now: unit -> Instant }
       service logger : { log: string -> unit } default consoleLogger

6. <a id="d61.6"></a>**A Quill default is a memoized layer, built on the first read.**
   It is built once per run, the first time a fiber reads the service, and released when
   `main` ends. Concurrent first reads wait on one Deferred, as the MemoMap in Effect
   4.0.0's Layer.ts does. Effect's `Context.Reference` was rejected: its default is a
   synchronous `() => Shape`, which cannot read services, fail or hold a resource.
7. <a id="d61.7"></a>**A service default cannot fail** (project lead). The checker rejects a
   default whose error row is not empty. The author handles the error inside the
   default, makes it a defect explicitly with `orDie`, or supplies the service with
   `provide`, where the layer's error enters the type of the provide. The other choice,
   typing a lazy default's failure on every read, would charge reads that a provide never
   routes to the default.

<a id="d47.2"></a>
### Time is a clock capability

`now`, `sleep` and timeouts need `clock` in R. The host provides a real clock by
default. A test provides a controlled clock and runs timeouts deterministically. Prior
art: Effect's Clock and TestClock.

<a id="d10"></a>
### There are no linear types

Scopes and brackets (acquireRelease) cover what linearity buys in a language with a
garbage collector. Full linearity would break every Effect API worth keeping. Mutation
is [local](#d44.2) instead.

<a id="d44.2"></a>
### Mutation is local

A function may mutate the arrays and typed arrays it creates, in loops. The checker
proves that no mutable value escapes, so callers see a pure function and the emitter
writes a plain JavaScript loop. Long-lived buffers live in Effect state, and a frame
step runs a kernel on them. Prior art: Haskell's ST (`runST`) and Koka's local
variables. Rejected: reusing immutable updates in place, which needs reference counts or
linear types.

<a id="d50.3"></a>
### Kernels are local do blocks

A kernel is `local do { ... }`: a do block in a Local monad, as Haskell's `runST` is,
through do over [any Monad](#d39). Mutable arrays exist only inside it, and the result
must be immutable. A loop is `foldM` over a range. The emitter compiles Local to
straight JavaScript statements and for-loops, never closures. That is a performance
gate.

<a id="d59"></a>
### Concurrency takes Effect 4's semantics (project lead)

The reference is the released effect@4.0.0 tag of the Effect repository. Read it with
`git show effect@4.0.0:<path>`, because a checkout's working tree may be ahead. Cite Effect by
name, not by line number.

1. <a id="d59.1"></a>**Fibers, combinators and Cause:**
   - `forkChild` attaches the child to the parent's scope and interrupts it when the
     parent ends. This is structured concurrency, with prior art in Kotlin, Trio and
     Java. `forkIn(scope)`, `forkScoped` and `forkDetach` opt out. A child's failure
     stays in its exit until `join` or `await` observes it.
   - `Fiber.join`, `Fiber.await`, `Fiber.interrupt` (which waits for finalizers) and
     `interruptAll`.
   - `all` and `forEach` fail fast. On the first failure, they interrupt the effects
     that started and skip the ones that did not. A result mode collects every outcome.
   - `race` settles on the first success and interrupts the losers. It fails only when
     every side fails, and it reports every reason (in Effect 4.0.0
     `internal/effect.ts`, race delegates to raceAll). `raceFirst` settles on the first
     effect to finish. `zipWith` takes a concurrency.
   - `timeout` needs the [clock](#d47.2).
   - `uninterruptible`, `interruptible` and `uninterruptibleMask(restore)` are public.
   - Cause is a flat list of reasons (Fail, Die, Interrupt), so when two children fail
     together, both are reported.
   - There is one thread, with deterministic scheduling. Workers are out of scope.
   - The coordination primitives are Deferred, Queue, Semaphore and Latch, written as
     [library code](#d63).
2. <a id="d59.2"></a>**`all` over different types takes a record**, and a checker rule
   types it: `all { user: fetchUser id, posts: fetchPosts id }` has the type
   `Effect<R1 ∪ R2, E1 ∪ E2, { user: User, posts: Array<Post> }>`. Quill cannot map over
   a row, so the checker types `all` over a closed record, as it types `provide`. The
   list form is an ordinary function. Quill has no tuples.
3. <a id="d59.3"></a>**Concurrency is an argument:** `type Concurrency = | Sequential |
   Bounded { limit: int } | Unbounded | Inherit`. Inherit reads the fiber-scoped default
   that `withConcurrency` sets. Today, array operations take it as their first argument.
   When [record-field defaults](#d68.5) land, it moves into an options record whose
   default is Sequential, as in Effect.
4. <a id="d59.4"></a>**Race takes one value type:** `race : (Effect<r, e, a>,
   Effect<r, e, a>) -> Effect<r, e, a>`. Quill's unions hold named cases only, so
   `A | A2` cannot be written. `raceEither`, which returns a union of two cases, is
   library code over `race` and `map`. Prior art: OCaml Eio's `Fiber.first`, and ZIO's
   `race`.
5. <a id="d59.5"></a>**Effect 4.0.0's concurrency fixes** name the failures that our
   runtime is tested against:
   - #8607: race losers left running when the race ends during startup.
   - #8585: a failure lost during concurrent interruption.
   - Queue: #8412, #8472, #8569, #8568 and #8619. These are a lost wakeup at taker
     registration, parked takers and offers after a yield, batch takes that hang after
     termination, interrupted offers after the end, and the batch-taker wake loop.
   - #8512: disposal kept uninterruptible.
   - #8427: a throwing onExit keeps the original failure.
   - Performance: #8437, no success Exit between continuations. #8443, fibers release
     memory they no longer need. #8457, forked scopes do not register a finalizer only
     to leave it.

<a id="d63"></a>
### The runtime is a kernel, and coordination types are Quill library code (project lead)

Effect 4.0.0 writes `Semaphore.ts` and `Queue.ts` as library modules over a few
internals, and Quill does the same. The runtime keeps these:

- `callback`, which parks a fiber and hands out resume. The registration may return a
  cleanup Effect, which runs on interruption.
- Ref, masks, fork and Scope.
- Deferred. It is native because the lowering of [lazy defaults](#d61.6) needs it
  before a standard library exists.

Semaphore, Latch and Queue are written in Quill, as a standard library that the Go
compiler compiles. The tests and conformance cases of the native versions are their
specification. Measure them against Effect's.

---------------------------------------------------------------------------------------
## 5. Syntax

[`doc/grammar.md`](grammar.md) is the authority. These entries record why.

<a id="d11"></a>
### Quill has its own syntax

Quill takes Effect's types, not TypeScript's grammar. `Effect.fn` is gone, and `do`
replaces generator syntax.

<a id="d12"></a>
### A function takes a parameter list, and there is no currying (project lead)

1. <a id="d12.1"></a>**Function types.** A function type is `(a, b) -> c`. Parameter
   names are optional, and they erase: `(user: string, path: string) -> bool`. A name is
   in scope in the result type and in the [`requires`](#d18) clause. A type with one
   parameter may drop the parentheses, `a -> c`, so `a -> b -> c` is a function that
   returns a function. Parentheses before `->` that hold `,` or `name :` are a parameter
   list. Parentheses that hold `|` are a union.
2. <a id="d12.2"></a>**Lambdas and calls.** A lambda is `(a, b) -> body`, or
   `a -> body` for one parameter. A call is `f(a, b)`, and it supplies every parameter.
   A call with the wrong count is an error that names the missing or the extra argument.
   `f(a)(b)` calls the function that `f(a)` returns. A function of no parameters takes
   `unit` and is called as `f()`. There is one call form. Application by juxtaposition
   (`f x`) does not exist.
3. <a id="d12.3"></a>**No partial application form.** A lambda states it:
   `x -> add(1, x)`. A capture form, such as Gleam's `add(1, _)`, waits for a program
   that needs it. It is settled together with the other uses of `_`: type placeholders
   and partial signatures.
4. <a id="d12.4"></a>**Data first.** A function's main operand is its first parameter:
   `Array.map(xs, f)`, `Map.get(m, k, fallback)`. A pipeline that passes its left side
   as the first argument (Gleam, Elixir, Roc) then reads in order. The pipeline form
   belongs to its own design round.
5. <a id="d12.5"></a>**Emission.** The type's arity is the [JavaScript
   arity](#d40.2). No arity is tested at run time, and no call chain is fused.

Why: currying caused friction in every feature that met it.

- A wrong argument was reported as two function types that failed to unify.
- Under partial application, a [`requires`](#d18) clause had no defined point where it
  applied.
- Facts need parameter names.
- Emission needed extra machinery only to run curried source as uncurried JavaScript:
  arity tests at run time, and fusion of call chains.

Prior art: Roc and Gleam have no currying. Roc's FAQ says that no mainstream language is
curried, and that a first-argument pipe needs data-first functions, which work against
currying. ReScript 11 made uncurried functions its default. PureScript keeps currying
and needs `Fn2`, `EffectFn2`, `mkFn2` and `runFn2` at the JavaScript boundary. Fay
measured the removal of currying as "a huge saving in size and performance". The
PureScript working group: "currying blocks Closure from doing its job".

### Grammar rules found by derivation

These rules are applied in [`doc/grammar.md`](grammar.md):

- <a id="d25"></a>Member names in protocol and service declarations are lower-case
  names. A function type's result is the whole type, so `a -> b -> c` is
  right-associative, and `:` stays the loosest type operator. A type signature is the
  standalone annotation, written once.
- <a id="d27"></a>A braced payload in expression position holds expressions
  (`label: expr`). The declaration form keeps types.
- <a id="d28"></a>The lexer's vocabulary is separate from the operator grammar. Binary
  operators are an explicit set, which excludes `->`.
- [`main` is reserved](#d26) and [a union holds at most one row variable](#d29) were
  also found this way.

<a id="d35"></a>
### Recursion uses let rec, and the binding is monomorphic

The checker infers the body with `f : t` assumed, and then unifies it with the binding.
Generalising a binding whose body performs effects is unsound, because the binding could
then be duplicated at two effect rows. So the small option is the correct one.

<a id="d45.2"></a><a id="d56"></a>
### Operators (project lead)

Application uses the [call form](#d12.2) only. These rules hold for operators:

- Declared symbol operators (`|>`, `<>`, `.*`) are made of punctuation only, never of
  letters. A module may export operators (see [the prelude](#d70.2)), and an importer
  sees what a module exports.
- A function of two parameters may be used infix with backticks: ``a `max` b`` is
  `max(a, b)`, Haskell's form. The default fixity is left-associative at one level, and
  a fixity declaration may change it.
- A bare word is never infix. The reserved words [`and`, `or`, `not`](#d54) and
  [`div`](#d52.2) are the only words that are infix without backticks.

<a id="d48.3"></a>
### Local bindings use let and in, not a braced block

An example: `let a = e, b = f(a) in body`. Braces mean [records](#d50.2), so `{ x }` is
the punned record, not a block. `let rec` gives local recursive helpers.

<a id="d50.2"></a>
### A record value may pun its fields

`{ label: e }` is a record value, and `{ users }` is `{ users: users }`.

<a id="d52"></a>
### Numbers and conditions (project lead)

1. <a id="d52.1"></a>`int` is a JavaScript number that holds an integer, exact to 2^53.
   Bit-level code uses `Int32` and `UInt32`. Their operators wrap as C does
   (`(a + b) | 0`, `Math.imul`, `>>> 0`). They are ordinary types, through the [operator
   protocols](#d48.1).
2. <a id="d52.2"></a>Every operator goes through an operator protocol. Integer `div` and
   `%` (truncating) work on int, Int32, UInt32 and BigInt. `/` is for float only. The
   bitwise operators `&`, `|`, `^`, `<<`, `>>` and `>>>` work on Int32, UInt32 and
   BigInt only, never on plain int. The boolean operators are [words](#d54).
3. <a id="d52.3"></a>`BigInt` is a prelude type: a JavaScript bigint, with literals such
   as `123n` and an explicit conversion from int.
4. <a id="d52.4"></a>`if c then a else b` is sugar for a match on a bool. `else` is
   mandatory.

<a id="d54"></a>
### Boolean operators are words (project lead)

The project lead: "i do prefer words over sigils". `and`, `or` and `not` are keywords. They take
bool only, they short-circuit, and no protocol overloads them, because no protocol can
keep short-circuit evaluation. They are [core language items](#d70.2), because
short-circuit evaluation is control flow, as `if` and `match` are.

Lazy (by-name) parameters stay parked until a program other than `and` and `or` needs
them. A function form would cost a thunk per call. Prior art: Python and Lua.

<a id="d55"></a>
### Evaluation is strict by default and lazy by opt-in (project lead)

Laziness lives in Effect values, in Seq pull iterators, and in lazy parameters if they
arrive. Lazy by default was rejected for three reasons:

- It costs a thunk for each expression that is not evaluated, and allocation is already
  the measured gap.
- It leaks space in the [kernels](#d44.2) Quill targets (foldl against foldl').
- Defects fire where a value is forced rather than where it is written, and that
  includes JavaScript throws at the FFI boundary.

Prior art: Peyton Jones, "Wearing the hair shirt" (POPL 2003): "the next Haskell will be
strict". GHC's StrictData. PureScript, Idris 2, Koka, OCaml and Scala. Reopen this only
with a measurement.

<a id="d44.3"></a>
### Indexing has no syntax

Use `Array.get(xs, i) : Option<a>`, plus [array patterns](#d42.7).
`match Array.get(xs, i)` compiles to a bounds check and allocates no Some. Kernels read
and write with the forms of [local do blocks](#d50.3). A [proved index](#d49) needs no
Option.

<a id="d46.2"></a>
### Loops are folds over ranges

`fold(range(0, n), init, (acc, i) -> ...)` compiles to a JavaScript for-loop. Futhark's
loop is the same fold. Tail recursion covers the loops that a range does not fit. Quill
has no tuples, so a loop with two pieces of state folds over a record.

<a id="d46.3"></a><a id="d70.1"></a>
### Derived and automatic protocols (project lead)

- Eq, Ord, Hash, Show and the test generator are automatic, by structure, for every type
  that holds no function and no foreign value, as in Roc. Equality compares structure
  and is directed by the type, never by the emitted shape. Ordering follows declaration
  order. Printing writes Quill syntax. A module implements the protocol itself to
  override it, for example to keep an opaque type's invariant. The emitter emits an
  instance only where it is used.
- Protocols with choices, Decode and Encode, are derived with a trailing clause:
  `type T = | ... derive (Decode, Encode)`. There is no standalone derive form.

<a id="d70.2"></a>
### The prelude is an ordinary module that a program may omit or replace (project lead)

The project lead: "ideally it be expressed as userland grammar that could be part of a
prelude.. ideally wed modularize this system such that a prelude could be omitted and a
user supplies their own".

`|>` is a prelude operator. The compiler knows only a *core*: the declarations that
syntax or the host boundary gives meaning to, marked as language items. The core holds
the literal types, Array, Effect, succeed, fail, catchTag, JsError, `and`, `or`, `not`,
and the protocols that syntax calls: the operators, `==`, `do`, and the element protocol
of [markup](#d73).

Prior art: Rust's lang items, `no_std` and `no_core`. Haskell's NoImplicitPrelude and
RebindableSyntax. PureScript. The default imports of Gleam and Elm. Until the design
round lands, the grammar's section on the initial environment and
`internal/syntax/prelude.go` fix the names in scope.

<a id="d73"></a>
### Markup is syntax, and the rendering model is a library (project lead, 2026-10-05)

Quill has JSX-style markup, and the compiler knows nothing about reactivity. Prior art:
fibrae (the project lead's JSX renderer: its `docs/design/` and its assessment of
2026-10-03), Solid's
compiler, Svelte 5, Elm's Html and Ur/Web.

1. <a id="d73.1"></a>**Template plus holes.** A markup tree becomes one call of the
   element protocol in scope, with its static HTML and its holes:
   `template("<button>Clicked <!> times</button>", [count])`. A library can then clone a
   prebuilt template, which is where Solid's speed comes from. The element protocol is a
   [language item](#d70.2), so a program may supply its own.
2. <a id="d73.2"></a>**A hole goes through a protocol that the library defines.** The
   library's implementation for a type decides whether a hole is live or static. A
   run-once library binds `Atom<a>` to its DOM position and writes an int once. At a
   known type, the use is a [direct call](#d48.1). This needs protocol emission.
3. <a id="d73.3"></a>**Components.** A capitalised tag calls the function of that name
   in scope with a props record, whose `children` field holds the children. A lowercase
   tag is a host element. Markup starts only where an expression starts, so `a < b`
   stays a comparison. `<>...</>` is a fragment, `{...record}` spreads props, and text
   and whitespace follow JSX.
4. <a id="d73.4"></a>**Host props are records generated from WebIDL.** The handler type
   is a type parameter: `ButtonProps<h>`, with `onClick: h`. Each library fixes h. A
   run-once library uses an [effect callback](#d64.2), and an Elm-style library uses a
   message. Omitted attributes are [record-field defaults](#d68.5), so markup has no rule
   of its own for optional fields.
5. <a id="d73.5"></a>**No control-flow syntax.** `if` and `Array.map` go in holes. Live
   control flow is library components: Show over an `Atom<bool>`, and a keyed For.
6. <a id="d73.6"></a>**A derived live value is written:** `Atom.map(count, c -> c * 2)`.
   No read is tracked implicitly, so `count * 2` on an `Atom<int>` is a type error.
7. <a id="d73.7"></a>**Two libraries, in Quill, on the same markup:**
   - A run-once library, on the fibrae model. Components run once per mount, Quill keeps
     its own atom graph, templates are cloned, and component lifetimes run on fibers and
     scopes.
   - An Elm-style library, with a model, an update, a view that reruns, and diffing.
   The element protocol serves the DOM and HTML strings, and the DOM is built first.
   Hydration and a terminal target are library work, for later.
8. <a id="d73.8"></a>**Measured, not argued** ([method](#d30)). The app of
   js-framework-benchmark is written in both libraries and measured for size and speed
   against its published Solid and Elm numbers. The playground UI is then written in
   Quill, with the library that wins.

Markup is blocked on protocol emission, [record-field defaults](#d68.5), the WebIDL
bindings and the [language items](#d70.2).

---------------------------------------------------------------------------------------
## 6. Modules and the host boundary

### Modules are rows

An import adds the public capability row of the imported module to the importer's row.
So requirements compose across files, and whether two hosts satisfy one program's rows
is a question about the module graph. A module's private use of a capability is not
exported. A module that reads a file internally does not force its importers to provide
one. Module rows are inferred, not declared, because a declared row is a promise that
the compiler does not check against use. The grammar states the import syntax.

<a id="d42"></a>
### Importing JavaScript (project lead)

A declaration is its author's promise that a JavaScript value has a Quill type. The
compiler cannot check JavaScript. A call is direct wherever the JavaScript shape and the
Quill representation agree: numbers, strings, booleans, records, arrays, and functions
at their definition arity. The compiler converts only where the declared type determines
the conversion.

1. <a id="d42.1"></a>**Binding time.** A library is bound at build time with
   `import foreign js "pkg" { ... }`. That is a static import, called directly, with no
   row entry. A [service](#d61) is bound at run time, so it can be tested and swapped. A
   foreign object type may also be a service. The binding time is chosen where a value
   is provided, not where its type is declared.
2. <a id="d42.2"></a>**Syntax:** `import foreign js "date-fns" { type Date, format :
   (Date, string) -> string }`. Opaque JavaScript types are `type Name` members. The
   other member forms are [methods and properties](#d44.4), [`effect`
   members](#d64.1) and [JavaScript names](#d64.4).
3. <a id="d42.3"></a>**Purity is the declared type.** A member declared pure is called
   directly. A member declared to return Effect performs at the call. This is the same
   trust as a `.d.ts` file. Prior art: ReScript, Gleam and PureScript.
4. <a id="d42.4"></a>**Errors are JsError, and the type decides.** JavaScript has one
   failure channel for expected failures and bugs, and Quill has two. A prelude JsError
   carries the name, the message, the stack and the original value. If the declared E
   includes JsError, a throw or a rejection is a typed failure. If E is `never`, it is a
   defect. For synchronous code, `Result<JsError, A>` catches, and a plain return type
   makes a throw a defect. Turning a JsError into a domain error is ordinary Quill code.
   Host services follow the same rule. Prior art: Effect 4's `tryPromise`, and
   wasm-bindgen's `catch`.
5. <a id="d42.5"></a>**Sync or async.** An Effect type does not say which, so the
   boundary tests the result for a thenable once per call, as `await` does. An
   interrupted fiber stops waiting on a Promise and discards its result. AbortSignal
   comes later.
6. <a id="d42.6"></a>**Nullable values.** Option stays tagged, `{ _tag: "Some", value }`,
   as Effect 4's Option is (Option.ts:129). A declared `Option<T>` at the boundary
   converts from null and undefined. A nullable Option would break on
   `Option<Option<a>>` and would diverge from Effect.
7. <a id="d42.7"></a>**The sequence type is an immutable JavaScript array,
   `Array<a>`.** The project lead: "i think we can/should retire/remove List so we dont have two
   types for the same thing".
   - There is no list type. The builtins are `Array.fold`, `map`, `length` and `get`.
     The rest is written with them, with spread and with recursion.
   - A literal is `[1, 2, 3]`, and it may hold spread elements. `[x, ...xs]`,
     `[...xs, x]` and `[...a, ...b]` build a new array by copying, in O(n). The patterns
     are fixed shapes, `[]`, `[x]` and `[x, y]`, which compile to a length test and an
     index. A rest pattern `[x, ...rest]` needs a length of at least the fixed count, and
     `rest` is a copy, `xs.slice(k)`. Element patterns nest, and the [exhaustiveness
     check](#d7) covers them.
   - The idiomatic traversal is fold, map and index. The compiler makes the two
     quadratic rest shapes linear:
     - *Consuming*: `[x, ...rest] -> go(rest)`, with a rest that does not escape, walks
       one array with an offset, as Roc's seamless slices do at run time. The rest may
       also be the scrutinee of a nested match, and several array parameters may each
       carry their own offset.
     - *Building*: `[f(x), ...go(rest)]` in tail position pushes into one output array.
       This is tail recursion modulo cons (OCaml 4.14 `[@tail_mod_cons]`, and Leijen and
       Lorenzen, POPL 2023).
     A rest that escapes is copied once, at the use where it escapes. Measured
     (`bench/RESULTS.md`, Node 26.3.0): at 100,000 elements, sum falls from 12.3 s to
     0.2 ms. Map, filter and remove-first-match finish in about 3 ms, where before they
     ran out of heap. The emit package records each site where neither rewrite applies,
     with its reason. Showing that record to the programmer waits on a warning channel.
   - Rejected: rest as an O(1) view, which needs a wrapper that is not a plain
     JavaScript array.
   - Evidence: ReScript, PureScript and Effect-TS use the array. Gleam's JavaScript lists
     show the cost of converting each value.
8. <a id="d42.8"></a>**Types are written by hand.** Later, a tool on TypeScript 7.1's
   programmatic API drafts declarations from a `.d.ts` for a person to review. The hard
   part is mapping TypeScript types onto Hindley-Milner types.
9. <a id="d42.9"></a>Retired. See [our runtime](#d50.1).
10. <a id="d42.10"></a>**Export.** `pub import foreign js ... { ... }` exports its
    members and its foreign types, and importers name them in an ordinary import list
    (Gleam, PureScript). The JavaScript import is emitted in the declaring module, unless
    a change states a reason to do otherwise.
11. <a id="d42.11"></a>**Host failures.** Host services follow item 4.
12. <a id="d42.12"></a>**Binding time.** See the last sentence of item 1.
13. <a id="d42.13"></a>**A service of foreign type.** `service gl : GL` is legal when GL
    is a foreign type. The service's members are the method and property declarations of
    GL, without the receiver. Libraries carry the declaration, with `pub service gl : GL`
    beside the bindings.
14. <a id="d42.14"></a>**Two forms of use.** `gl.clear(x)` calls through the service.
    `g <- gl` reads the service as a value of type GL, and a dot on a foreign value calls
    its members: `g.clear(g.colorBufferBit)`. Two contexts at once are two values
    (Bluefin's argument).
15. <a id="d42.15"></a>**Value provide.** A provide form supplies a value with no layer,
    sketched as `provide gl = context in e` (Effect's `provideService`, and Haskell's
    `let ?gl = v in`).
16. <a id="d42.16"></a>**Service declarations are not inferred.** The declaration is what
    makes `gl.clear` a service read rather than a misspelled name.

Rejected: a combined block for foreign members and a service, which has no named type
and allows no reuse. Also rejected: a record service that wraps each member, which
duplicated about 80 lines in the WebGL example.

Open, until measured: the cost of a service read on each call, and how it is emitted.
ZIO 2 lists repeated lookups as a cost. `examples/webgl`, which uses items 10, 13, 14 and
15, is the measure.

Prior art read (learnings `-c quill -c ffi`): WIT resources, Gleam externals, the
PureScript FFI, wasm-bindgen's `catch`, Koka's `extern`, Effect.Service, ZIO 2 accessors,
Bluefin and Roc.

<a id="d44.4"></a>
### Methods on opaque JavaScript objects are declared members

`method drawArrays : (GL, int, int, int) -> Effect<...>` emits `gl.drawArrays(a, b, c)`.
`property` declares a read, which is pure when the value is constant and an Effect when
it changes. A method is called receiver-first, or with a [dot on a foreign
value](#d42.14). JavaScript objects are not records, because a Quill field read is pure
and constant, and host properties change.

<a id="d64"></a>
### The FFI architecture (project lead)

1. <a id="d64.1"></a>**An `effect` member returns an Effect value.** A foreign member
   whose type returns Effect performs when it is called. The boundary [captures a
   throw](#d42.4) and [adopts a thenable](#d42.5). A member marked `effect` returns a
   runtime Effect value as it is: `effect fork : Effect<r, e, a> -> Effect<r, never,
   Fiber<e, a>>`. The runtime prelude and adapters use it.
2. <a id="d64.2"></a>**Effect callbacks run scoped, as a dispatcher.** A Quill function
   that returns Effect, passed to JavaScript, runs each call as a fiber. The fiber is
   forked into the scope of the fiber that passed the function, with that fiber's
   services. Its E must be `never`. After that scope closes, a call does nothing. A pure
   function crosses unchanged. Prior art: the cats-effect Dispatcher, and Effect's
   `Runtime.runFork` over a captured context.
3. <a id="d64.3"></a>**The host drives the scheduler, and nothing polls.** When a host
   callback wakes a parked fiber, the scheduler drains synchronously inside that
   callback. Effect 4's `callbackOptions` resumes in the same way, with `fiber.evaluate`
   inside the register callback. A new fork schedules a microtask drain. Run delivers
   the exit when `main` finishes. PARKED_FOREVER means "parked with no host operation
   outstanding", so a deadlock is still a defect. A defect thrown by a resumed fiber
   propagates out of the host's callback. Measured: the direct resume with a one-step
   Adopt took 10,000 serial resolved Promises from 32.36 ms to 10.73 ms, against
   14.16 ms for Effect 4 (interleaved, median of 9).
4. <a id="d64.4"></a>**JavaScript names.** Any member may name its JavaScript target
   with `as "js.name"`, for overloads, reserved words and paths.
   `import foreign js global { cosh : float -> float as "Math.cosh" }` binds globals, and
   a `default` member binds a default export. Prior art: Gleam's
   `@external(javascript, module, name)`, and ReScript's `@val`, `@scope` and `@module`.

`fail` and `catchTag` are [core items](#d70.2) that the compiler knows. No foreign
signature can state how to build an error-union case from a constructor label, or how
to narrow by label.

<a id="d65"></a>
### There is no first-class Effect-TS bridge (project lead)

The project lead: "i dont think the bridge is a great idea.. maybe a potential possibility to
make it simple for users to make adapters/bridges". Interop with Effect-TS, as with any
JavaScript library, is an adapter: a JavaScript module plus an `import foreign`
declaration, written as a library. A sketch: `type EffectTS<a, e, r>`, and
`effect fromEffectTS : EffectTS<a, e, r> -> Effect<r, e, a>`, on [effect
callbacks](#d64.2) and [host scheduling](#d64.3). The language's duty is to make
adapters easy to write, and writing one measures that. Compiling to Effect-TS stays
[rejected](#d32).

<a id="d66"></a>
### A foreign import names its host

The forms are `import foreign js "pkg" { ... }` and `import foreign js global { ... }`.
`js` is the only host, and a second host is not planned. The project lead: "im still not sold on
a second host, but maybe we should do the `import foreign js` thing anyway". The member
forms are shaped by JavaScript and belong to the `js` host. Prior art: Gleam's
`@external(javascript, ...)` and `@external(erlang, ...)`.

<a id="d33"></a>
### The host interface is target-neutral in shape

A service's [record surface](#d34) is almost exactly a WIT interface, and a JavaScript
module is a plain object of functions. So one representation could serve a JavaScript
binding and a WIT binding. JavaScript is the only [binding](#d66). A program can call
Effect-TS through the FFI, and Quill is not compiled into Effect-TS.

---------------------------------------------------------------------------------------
## 7. Data representation

<a id="d40.3"></a>
### Data is flat, with _tag

A constructor is `{ _tag: "Rect", width, height }`. Quill names never start with an
underscore, so `_tag` cannot collide with a field. This is TypeScript's
discriminated-union shape and the convention of Effect-TS. So an Effect-TS
`Data.TaggedError` has the same shape, and a JavaScript library can switch on `_tag`.
Classes are allowed where a change states a reason, such as an error that should capture
a stack, or a runtime type that should show its name in devtools.

Four rules refine the shape:

- <a id="d45.1"></a>A type whose constructors are all nullary is a union of string
  literals: `type Stage = | Load | Call` is `"Load" | "Call"` in JavaScript, and a match
  on it is `switch (x)`. A type that mixes nullary constructors and constructors with
  fields keeps `_tag` objects, so Option is exactly Effect's Option. Reason: TypeScript
  and JavaScript APIs use unions of string literals everywhere, so these values cross
  the FFI and JSON with no conversion.
- <a id="d51.3"></a>Each record type has one canonical field order. Every constructor
  value and every record literal of one type is emitted with its fields in that order,
  so V8 gives them one hidden class and reads stay monomorphic.
- A `type` with one constructor, including a [distinct record type](#d68.1), emits as a
  plain JavaScript object with no `_tag`. An `error` declaration keeps `_tag` whatever
  its count of constructors, because error rows, `catchTag` and JsError match by tag.
- A user record is a plain JavaScript object whose keys are its field names, not
  mangled.

Constructors and records cannot be confused, because equality is [directed by the
type](#d70.1) and a match is compiled from types.

<a id="d44.1"></a>
### Decoders are derived from the type (project lead)

The project lead asked whether we "can do better [than Effect] with our own compiler". Effect's
Schema makes the schema value the source, because TypeScript erases types. Owning the
compiler inverts that. The type declaration is the one source, and the compiler writes
ordinary Decode and Encode implementations. Wire formats and refinements (base64 bytes,
Finite, NonEmptyArray) are small named types with implementations written by hand.
Decoding mostly validates the parsed value in place. Given up: building a schema from
data at run time. Prior art: Rust's serde derive, aeson and ppx_deriving_yojson.

- <a id="d47.1"></a>Decode is pure: `Decode.decode : Unknown -> Result<DecodeError, a>`.
  A prelude type `Unknown` stands for any JavaScript value, and it also types FFI values
  that have no declared type.
- <a id="d51.4"></a>For a decoded Option field, an absent key, undefined and null decode
  to None. Encode writes no key for None. Deriving rejects `Option<Option<a>>` on the
  wire.
- <a id="d51.5"></a>DecodeError lists every failing path, with what was expected and
  what was found.

---------------------------------------------------------------------------------------
## 8. The emitter

<a id="d20"></a>
### The emitter produces JavaScript text

Emitted text imports npm libraries directly, as any JavaScript file does. A wasm
artifact would put a boundary between the program and npm. A `.js` file plus a `.html`
file runs in a browser with no toolchain. WebAssembly is open only [where it measurably
serves speed or size](#d69.3).

<a id="d32"></a>
### Emit ES modules with purity annotations

Mark every top-level call `/* @__PURE__ */`, and let esbuild or rollup remove dead code.
Evidence: PureScript's bundles went from 110K to 82K with uniform pure annotations. In
0.15, PureScript deleted its own bundler, because its ES modules tree-shake better
(purescript#2970: do DCE on the IR, not on JavaScript). Rejected: compiling to
Effect-TS. That forfeits [our runtime](#d6) and [the checked error boundary](#d8), and it
would make the type level a code generator for TypeScript.

<a id="d40"></a>
### Emission is directed by types (project lead)

1. <a id="d40.1"></a>An expression whose type is not Effect emits as plain JavaScript.
   Only Effect-typed expressions build runtime nodes, and effects stay first-class
   values. Prior art: Leijen, "Type directed compilation of row-typed algebraic effects"
   (POPL 2017).
2. <a id="d40.2"></a>**Arity from the type.** `f = (a, b) -> body` emits
   `(a, b) => body`, and the call `f(a, b)` emits `f(a, b)`, whether f is a definition, a
   parameter or a field. A callback that crosses to JavaScript has its type's arity, so
   no adapter is needed at the boundary. Prior art: ReScript 11's uncurried mode, and
   Gleam.
3. Data: see [section 7](#7-data-representation).
4. <a id="d40.4"></a>A do block emits as a generator,
   `gen(function* () { const x = yield* e; ... })`, as `Effect.gen` does, with one step
   per line. A helper drives the generator through FlatMap. Effects are single-shot, so
   the single-shot limit of a generator costs nothing.
5. <a id="d40.5"></a><a id="d40a"></a>**Top level.** Every top-level binding is a plain
   `export const`, in a topological order of the hazard graph. Cycles through functions
   only may come in any order. The checker rejects every group whose hazard graph has a
   cycle through a value, so no const is read before its line runs, and no IIFE is
   needed. `Program.Order` carries the hazard order.
6. Arrays: see [the sequence type](#d42.7).
7. <a id="d40.7"></a>**Validation.** Golden `.js` files, written by hand, that the
   emitter must reproduce, plus metrics over the corpus: runtime helper references,
   nesting depth and size. A golden pins the [fastest and smallest form](#d69), not the
   prettiest.

<a id="d40b.1"></a>
### Recursion is stack-safe (project lead)

This decision applies [speed and size first](#d69). Self tail calls become loops, and the
[linear rest rewrites](#d42.7) make builders into loops. A recursive group that keeps a
non-tail call or a mutual call must not overflow on any host. The stack limit differs by
host, Safari's is the smallest, and a programmer cannot know it. Each function keeps its
signature and its [calling convention](#d40.2).

These candidates were measured on the oracle shaped like the unifier:

- **Mechanical defunctionalisation.** Every call becomes a transition of the driver
  state. Each non-tail call saves its live locals in a tagged frame, and one switch
  dispatches states and return values. `c-machine.mjs` is this translation.
  At Node v26.3.0, with load 2.92, 3.25 and 3.26, it measured these times at depths 300
  and 2,000:
  - consumerAgree: 0.030 and 0.210 ms, which is 0.91 and 0.89 times the matching
    baseline run.
  - consumerRefuse: 0.032 and 0.213 ms, which is 1.00 and 0.99 times baseline.
  - build: 0.004 and 0.027 ms, which is 0.80 and 0.77 times baseline.
  At overflow depths, it takes 1.08 to 1.33 times as long as the hand-optimised state
  machine for consumers, and 2.97 to 4.25 times as long for build. Its byte proxy is 749
  bytes, against 133 for the matching baseline, and the proxy budget of baseline plus
  half is 194 bytes. This does not establish its effect on the size of the program
  corpus.
- **Hand-optimised state machine.** `c-cps.mjs` is an upper bound, not a translation
  that an emitter makes. It merges consumer stages and builds bottom-up in a loop. The
  earlier measurements in `bench/recursion/` stay valid for this upper bound. Its
  measured effect on the corpus was +7%, and +31% on a module heavy in recursion.
- **Plain code, retried on overflow.** The group runs as plain recursion. Its entry
  catches the engine's stack overflow and runs the same call again on the hand-optimised
  machine. This is correct because a pure group has no side effect to repeat, so nothing
  is captured. Shallow calls pay one extra entry frame, and a deep call loses the work
  done before the overflow. It is the same family as js_of_ocaml's double translation,
  which keeps a direct version and a CPS version and chooses at run time. Its
  reliability is settled: the catch works 1000 times out of 1000 in Chromium, Firefox
  and WebKit, including inside `Array.map` and `sort` callbacks and inside getters (see
  `bench/RESULTS.md`).
- **Depth counter and capture** (Stopify, Baxter et al., PLDI 2018). A counter runs at
  each call. At a limit, the frames save themselves to the heap while an exception
  unwinds them, and the call resumes on an empty stack. The measured basic shape, a
  counter plus an iterative slow path without heap capture, costs 0.77 to 1.20 times
  baseline across the workloads at depths 300 and 2,000. Its Firefox test leaves one
  increment without a matching decrement, and nobody has explained which frame's
  `finally` did not run. Its size for each group (+345% against baseline) exceeds the
  budget. The full Stopify capture was not built, because the retry catch passed the
  reliability gate.

**Chosen** (project lead): every recursive group that keeps a non-tail call or a mutual call
emits as the mechanical state machine. It costs no speed (0.77 to 1.00 times baseline at
depths 300 and 2,000), and no group overflows on any host. Its size is the accepted
price. The byte proxy for each group is 749 against 133, and TestEmitCorpusMetrics
measures and reports the corpus change where it lands. The size is not used to reject
the machine. Shrinking a machine toward the hand-optimised bound (merged stages,
bottom-up builders, `c-cps.mjs`) is a later optimisation.

**Measured on a real program.** The machine is built, and the oracle above was a
hand-written shape. The real measurement is `program/compiler/types/types.quill`, the
Quill port of the type unifier, driven by `TestCompilerTypesUnifierOracle` over 34
unification cases. At Node v26.3.0, load 2.8:

- **Execution is at parity.** Two hundred rounds of the heaviest case
  (`sharedChain 500`), in one process and therefore with no module-load term: plain
  recursion 19.08 s (σ 1.00), the machine 18.60 s (σ 0.72). A CPU profile of that run
  puts the hottest machine function at 1.4% of samples; 72% is the runtime's structural
  hashing in `data.js` (`compositeData` 49%, `hashTokens` 15%, `dataTokens` 7%), with the
  value map and GC behind it. The unifier spends its time hashing type data, not
  dispatching states. The machine adds no measurable run-time cost, which is the
  0.77 to 1.00 times baseline the bench predicted.
- **Size, on the whole corpus.** 104 of 107 modules are byte-identical. Three change, each
  because it keeps a non-tail or mutual group: `types.quill` 84,222 to 147,911 bytes
  (+76%), `regress/mutual-functions-accepted.quill` 642 to 1,167, and
  `regress/effect-mutual-recursion.quill` 105 to 783. Compressed, `types.quill` is 12,815
  to 27,407 bytes at `gzip -9` and 10,736 to 19,015 at brotli quality 11. The size lands
  on the bundle and on module instantiation, not on execution: a near-empty case loads
  its emitted module in 41.5 ms plain and 50.4 ms with the machine, and `node --check`
  shows the difference is not parsing.
- **The cost is therefore outside the program.** It appears in the emitter's own build
  time for a large machine (`types.quill` has 11 groups and 202 states) and in loading a
  larger artifact. Both are compiler and load costs. Neither is a reason to change the
  translation, and the run-time claim the choice rested on is now measured rather than
  extrapolated.

Not taken:

- Retry on overflow: 0.94 to 1.17 times baseline, and a deep call pays for the failed
  attempt.
- Plain recursion with a `rec` marker: a deep group without the marker can still
  overflow.

Still rejected:

- Closure trampolines: 1.6 to 2.0 times slower for consumers, and 26 times slower for
  builders.
- Routing pure recursion through the effect runtime: it pays the 13.1 s oracle again.
- Growing the stacks: it works on Node only, and it fails at depth 20,000.
- The depth counter's `try`/`finally`, which was unsound in Firefox.

WebAssembly tail calls cover tail calls only. Wasm stack switching (WasmFX) would give
stacks that grow, and it is not yet standard.

<a id="d48.1"></a>
### Arithmetic operators are protocols, one for each operator

The protocols are Add, Sub, Mul, Div and Neg, as in Rust. At a known type, a use
resolves statically: int and float emit `a + b`, and a user type emits a direct call. The
compiler specialises constrained functions for each type where it can, so numeric code
does not pay for dictionary passing. Haskell's single Num class was rejected.

---------------------------------------------------------------------------------------
## 9. The runtime

<a id="d6"></a>
### Quill does not use Effect's runtime

Quill's runtime has its own fibers, Cause, scopes and scheduler, and it shares no state
with Effect's. [Our runtime against Effect 4](#d50.1) measures it.

<a id="d67"></a>
### runtime/js is the only runtime (project lead)

The project lead: "it seems like baggage we're carrying and maintaining for no real benefit".
`runtime/js` is both the specification and the shipped code. Its contract is
`runtime/conformance/cases.json`, whose cases carry their expected results. An Effect 4
runner is added as an independent oracle only if a disagreement comes up that nobody can
settle.

<a id="d15"></a>
### The compiler is in Go

It compiles the standard library, which is written in [Quill](#d63).

<a id="d50.1"></a>
### The JavaScript target keeps our runtime

This answers the performance half of [the goal](#d41). Measured at 71af592, our runtime
was faster than Effect's on these workloads:

- Recursive effect loops, about 2x.
- Catch by tag, 1.8x.
- Brackets, 2.4x.
- 256 fibers, 1.5x.
- A mixed pipeline, 2.1x.

Its bundle was 25 times smaller: 3.4 KB against 85 KB, minified. It lost on long
FlatMap chains, service lookups and resolved Promises.

Measured again on 2026-10-04 (interleaved, median of 9), after the runtime-steps work,
Quill takes this fraction of Effect 4's time: 0.44 on the FlatMap chain, 0.61 on service
lookup, and 0.76 on resolved Promises. It uses 0.90 times Effect's bytes per step. Each
loss that remains must be fixed before the feature that causes it ships.

---------------------------------------------------------------------------------------
## 10. Deferred and open

<a id="d53"></a>
### Deferred, each until a condition holds

The project lead: "defer all until we have more pressing reasons".

- Fusion and transducers wait until the game's numeric code shows map and filter chains
  that allocate intermediate arrays. A fold over arrays and ranges is already a loop.
- Further derivable protocols (Equivalence, Arbitrary, JSON Schema) wait until a program
  needs one.
- A formatter, a CLI checker, highlighting and an LSP wait until the grammar settles.
- <a id="d48.2"></a>Streams, pub/sub and actors wait until the game port reaches code
  that uses them: Stream 47 call sites, PubSub 10, and effect-machine.
- Runtime reflection is not chosen.

<a id="d72"></a>
### Durable workflows are parked until a program needs them (project lead, 2026-10-04)

Neither target program uses Effect's workflow package (effect@4.0.0
`packages/effect/src/workflow`: Workflow, Activity, DurableClock, DurableDeferred,
DurableQueue and WorkflowEngine). When a program needs workflows, these rules hold:

1. <a id="d72.1"></a>**Determinism is checked through R** (project lead). The R of a
   workflow body may hold only durable labels: activities, durable sleep and durable
   signals. A read of the real clock, of randomness, or of IO outside an activity is a
   type error. This is checkable because a [defaulted service stays visible in
   R](#d61.4). Effect leaves the rule to convention, and Temporal's TypeScript SDK checks
   it in a sandbox at run time.
2. <a id="d72.2"></a>**Recovery is replay from a journal** (project lead). After a crash or a
   suspension, the body runs again from the start, and each activity returns its
   recorded exit, as in Effect, Temporal and Restate. Snapshotting a continuation, as
   Golem does, was not chosen, because a change to the code breaks every execution in
   flight.
3. <a id="d72.3"></a>**The determinism rule is a checker rule at a workflow boundary**,
   as the [error-row rule](#d24) is at `main`. A library signature cannot state it.
   [Rows open at each use](#d62), so `run : Effect<{ durable: Durable }, e, a> -> ...`
   would accept a body that reads the clock.
4. <a id="d72.4"></a>**Derived, not written.** Payloads, results and errors encode
   through [derived Decode and Encode](#d44.1), so there are no schemas. Journal keys
   come from declarations or call positions, so there are no [string names](#d5).
5. <a id="d72.5"></a>The [deterministic single-thread scheduling](#d59.1) is what lets
   replay reproduce concurrency inside a workflow.

These are open:

- Whether the rest is [library code](#d63) with only item 3 in the language, or a
  declaration form for workflows and activities.
- How an activity's own requirements reach the worker without entering the body's row.
  A [row-kinded parameter](#d39) is likely.
- Whether journal keys come from names or from call positions.
- Versioning of executions in flight.
- Compensation.
- Storage: memory and SQLite first, a cluster later.

### Open design questions

These questions have no decision yet. Each gets its own design round:

- Patterns: nested and literal patterns, the wildcard (decided free, see
  [exhaustiveness](#d7)), guards, or-patterns, and decision-tree emission (Maranget
  2008).
- Core and prelude: see [the prelude](#d70.2).
- Record-field defaults: see [field defaults](#d68.5).
- Opaque types, and tests written in Quill.
- Pipe, and the surface of Schedule, Random and Config.
- Observability, authorised.
- Wasm kernels, a proposal under [WebAssembly](#d69.3).
- Lazy parameters and type placeholders, both parked.
- Partial signatures, settled with the other uses of `_`, including a [capture
  form](#d12.3) for partial application.
- A warning channel for array-rest sites that stay quadratic.
- `Fiber<e, a>` with a row-kinded parameter, a known defect.
- Tooling that reports a wildcard which absorbs a newly added constructor.
- Lazy sequences, Seq as a pull iterator.
- An Effect-TS adapter written as a library, authorised.
- Host props generated from WebIDL, for [markup](#d73.4).
- The playground UI written in Quill, after the [markup measurement](#d73.8).

---------------------------------------------------------------------------------------
## 11. Prior art and reading

The entries are grouped by the decision each one settles. Effect-TS 4.0.0
is the semantic reference for [concurrency](#d59),
[services](#d61) and [the FFI](#d64).

- Rows and effects:
  - Leijen, "Koka: Programming with Row-polymorphic Effect Types" (arXiv 1406.2061).
  - Leijen 2005, for [scoped labels](#d39a).
  - The Rémy-style reference implementation AlgorithmW_Effects.hs, for the
    [lacks-set](#d17).
  - Tang and Lindley, "Rows and Capabilities as Modal Effects" (POPL 2026), which treats
    rows and capabilities as one, as [record rows](#d58.2) do.
  - Tang et al., "Modal Effect Types" (OOPSLA 2025).
  - "Backwards-Compatible Row-Based Exceptions in ML" (PLDI 2026), on the cost of
    [variance in row entries](#d19.2).
- Inference and diagnostics:
  - Balik, Jedras and Polesiuk, "Deciding not to Decide" (ESOP 2026).
  - Gordon and Yun, "Error Localization for Sequential Effect Systems" (SAS 2023), for
    checker diagnostics.
  - Poulsen and van der Rest, "Hefty Algebras" (POPL 2023), on what [types from the
    parser](#d16) gave up.
- Contracts and refinements: see [refinement types](#d49) and
  [preconditions](#d18). Noonan's "Ghosts of Departed Proofs" (Haskell 2018, the `gdp`
  package) covers facts that a pure predicate cannot state, such as a database check or
  a relation between two values. It uses names, phantom predicates, and proofs that only
  their own module can make, all erased. Its forerunner is Noonan's
  `justified-containers` (2017), a map lookup with a proved key, which is the proved
  array index of refinement types. Charles, "Who Authorized These Ghosts!?" (2019),
  applies it to authorisation. rauchg/gdp-ts (2026) applies it to TypeScript, with a
  linter in place of a checked boundary. Quill takes it as [checked facts](#d49.4) and
  [preconditions](#d18), with three changes: checks in place of names, narrowing in place
  of proof combinators, and no constructors private to a module.
- Linearity: Tang et al., "Soundly Handling Linearity" (POPL 2024). van Rooij and
  Krebbers, "Affect" (POPL 2025), the closest relative of [no linear types](#d10).
- Scopes: Lee, Xie, Kiselyov and Yallop, "Handling Scope Checks" (POPL 2026).
- Runtimes: OCaml 5 effects (PLDI 2021). "Continuing WebAssembly with Effect Handlers"
  (OOPSLA 2023), for [WebAssembly](#d69.3).
- Languages: Eff (minimal semantics), Effekt (lexical handlers, close to [layers as
  effects](#d60)), Unison (abilities as values), Gleam (section 1), and Roc ([automatic
  protocols](#d70.1), [field defaults](#d68.5)).
- Bibliography: github.com/yallop/effects-bibliography.
- Not taken from Ada: its size (the 2022 manual is about 1100 pages, and this project
  exists to delete work), its lack of inference ([rows are inferred](#d9)) and its
  nominal hierarchy ([two row arguments](#d1)). Taken from Ada: exhaustive variant
  records with `when others`, the ancestor of [exhaustiveness](#d7), and "a name means
  one thing" (the [lacks-set](#d17), and the grammar's rule against duplicate
  declarations).
- Not taken from Clojure: macros, because the [type level](#d4) takes code as data
  without unchecked syntax, and generality that nothing calls for. Its culture of error
  handling is the warning in [no catch for defects](#d22).
- Exhaustiveness of pattern matching ([exhaustiveness](#d7)): Maranget, "Warnings for
  pattern matching" (JFP 2007). Rust's `rustc_pattern_analysis`, which splits slice
  patterns.
- Stack-safe recursion ([stack-safe recursion](#d40b.1)): Stopify (Baxter et al., PLDI
  2018). js_of_ocaml's double translation, which keeps a direct version and a CPS version
  and chooses at run time. Reynolds 1972, defunctionalised continuations.
- Compilation of array patterns ([the sequence type](#d42.7)): Leijen and Lorenzen, POPL
  2023 (OCaml 4.14 `[@tail_mod_cons]`). Roc's seamless slices.
- The rendering model for markup ([markup](#d73)): fibrae's
  `docs/design/`. Solid's compiler, for [template cloning](#d73.1).
  Svelte 5, whose reactive state the compiler knows, was weighed and not taken, because
  [no read is tracked implicitly](#d73.6). Elm's Html, the model for the [Elm-style
  library](#d73.7). Ur/Web, for typed XML, with markup checked by the type system.
- Arity and currying ([parameter lists](#d12), [arity from the type](#d40.2)): Roc and
  Gleam, which have no currying (roc-lang.org/faq, on the first-argument pipe). ReScript
  11, uncurried by default (rescript-lang.org/blog/uncurried-mode). PureScript's
  `Data.Function.Uncurried` (`Fn2`, `mkFn2`, `runFn2`) and `Effect.Uncurried`, which show
  the cost of currying at the JavaScript boundary. Fay, which measured the removal of
  currying as "a huge saving in size and performance". The PureScript working group:
  "currying blocks Closure from doing its job".
- Splitting operators in the lexer (`internal/syntax/parse.go`): rustc splits `>>`, `>=`
  and `>>=` when it expects the closing `>` of a generic type.
- FFI design ([importing JavaScript](#d42)): the binding-time designs of the ReScript,
  Gleam and PureScript FFIs. Effect 4's `tryPromise`. wasm-bindgen's `catch` ([JsError](#d42.4)).
  WIT resources, Gleam externals, Koka's `extern`, Effect.Service, ZIO 2 accessors,
  Bluefin and Roc.
- Scoped dispatch of callbacks ([effect callbacks](#d64.2)): the cats-effect Dispatcher,
  and Effect's `Runtime.runFork` over a captured context.
- Wiring layers by label ([layer wiring](#d46.1)): ZIO 2's `provide`.
- Loops as folds over ranges ([loops](#d46.2)): Futhark's loop.
- Purity annotations on ES modules ([ES modules](#d32)): PureScript's bundles, and
  purescript#2970.
- Decoders derived from types ([derived decoders](#d44.1)): Rust's serde derive, aeson
  and ppx_deriving_yojson.
- Proved array indexes ([refinement types](#d49)): the Checker Framework's Index
  Checker.
- Strict by default ([strict evaluation](#d55)): Peyton Jones, "Wearing the hair shirt"
  (POPL 2003). GHC's StrictData. PureScript, Idris 2, Koka, OCaml and Scala.
- A modular prelude ([the prelude](#d70.2)): Rust's lang items, `no_std` and `no_core`.
  Haskell's NoImplicitPrelude and RebindableSyntax. PureScript. The default imports of
  Gleam and Elm.
- One protocol for each operator ([operator protocols](#d48.1)): Rust.
- Do blocks emitted as generators ([do-block emission](#d40.4)): `Effect.gen`.
- Structured concurrency ([fibers](#d59.1)): Kotlin, Trio and Java.
- Race semantics ([race](#d59.4)): OCaml Eio's `Fiber.first`, and ZIO's `race`.
- Effect 4.0.0's concurrency fixes ([the fix list](#d59.5)): #8607, #8585, #8412, #8472,
  #8569, #8568, #8619, #8512, #8427, #8437, #8443 and #8457.
- Memoized service defaults ([memoized defaults](#d61.6)): the MemoMap in Effect 4.0.0's
  Layer.ts.
- Opening effect rows at each use ([open rows](#d62)): Koka `src/Type/Operations.hs`
  instantiateEx and extend (rev 046254c1), and unifyLabels
  (`src/Type/Unify.hs:425-452`).
- Coherence of trait abstraction ([protocols](#d39)): Rust.

---------------------------------------------------------------------------------------
## Old citations

Code and tests written before a decision changed may cite a label that no longer has an
entry. This table maps each such label to the entry that holds its content
now. A reader of the design does not need it.

| Old label | Now |
|---|---|
| D2 (layer as a function), D19.1 | [A layer is an effect](#d60) |
| D12 curried-canonical emission; D12 curried source semantics | [Arity from the type](#d40.2); [parameter lists](#d12) |
| D40b.2 arity tested at run time | [Emission of parameter lists](#d12.5) and [arity from the type](#d40.2) |
| D57 a space before `(` matters | [One call form](#d12.2) |
| D70.3 call-chain fusion | [No partial application form](#d12.3) |
| <a id="d14"></a>D14 Effect interop by count | [No Effect-TS bridge](#d65) |
| D19.2, D19.3 | kept in [row entries carry variance](#d19) |
| D20's Go runtime as specification | [runtime/js is the only runtime](#d67) |
| <a id="d21"></a>D21 Gleam comparison | [Quill is Gleam plus a typed effect channel](#quill-is-gleam-plus-a-typed-effect-channel) |
| D22 parts 1, 3, 4 (trie rows, no macros, Crockford) | dropped; part 2 is [no catch for defects](#d22) |
| D23 reading list | [Prior art and reading](#11-prior-art-and-reading) |
| D25a, D28a corrections | [Grammar rules found by derivation](#grammar-rules-found-by-derivation) and [Method](#2-method) |
| D26, D29 | [main is reserved](#d26); [one row variable per union](#d29) |
| D36 data representation | [Data is flat](#d40.3) |
| D37 callback arity | [Arity from the type](#d40.2) and [effect callbacks](#d64.2) |
| D40.5 IIFE for recursive groups; D40a | [Top level](#d40.5) |
| D40.6 List across the boundary | [The sequence type](#d42.7) |
| D40b.1 "deep recursion uses the JS stack" | [Stack-safe recursion](#d40b.1) |
| D41.6 Effect bridge | [No Effect-TS bridge](#d65) |
| D42.7 amendments "retired" and "made linear" | [The sequence type](#d42.7) |
| D42.9 which runtime | [Our runtime](#d50.1) |
| D42 amended 2026-10-04 items 1-7 | [Importing JavaScript](#d42), items 10 to 16 |
| D44.6 | [WebGL validates the FFI](#d44.6) |
| D45.3, D45.4 | [Layer wiring](#d46.1), [loops](#d46.2) |
| D45.2, D56 | [Operators](#d45.2) |
| D47.3 structured concurrency | [Fibers](#d59.1) |
| D48.2 streams deferred | [Deferred](#d48.2) |
| D48.4 refinement round | [Refinement types](#d49) |
| D50.4 provide's form | [Provide is a form over a record](#d51.1) |
| D51.2 "adding a field extends the row" | [Record update](#d51.2), which replaces only |
| D51.3, D51.4, D51.5 | [Field order](#d51.3), [Option fields](#d51.4), [DecodeError](#d51.5) |
| D52.2 `&&` and `||` | [Boolean words](#d54) |
| D53 | [Deferred](#d53) |
| D59 amendment (release tag) | [Concurrency](#d59) and [the fix list](#d59.5) |
| D59.4 "not yet decided" | [Race](#d59.4) |
| D61.3 amendment, D61.6, D61.7 | [Defaults](#d61.3), [memoized defaults](#d61.6), [defaults cannot fail](#d61.7) |
| D62 note, D62 measurement | [Open rows](#d62) |
| D64.3 amended | [Host scheduling](#d64.3) |
| D68 and D69 clarified, items 1-5 | [JavaScript callers](#d69.4), [stack-safe recursion](#d40b.1), [WebAssembly](#d69.3), [distinct records](#d68.1) and [section 7](#7-data-representation), [strict evaluation](#d55) |
| D69.2 | [Stack-safe recursion](#d40b.1) |
| D71 sweep | A: [parameter lists](#d12), [stack-safe recursion](#d40b.1), [protocols](#d39), [preconditions](#d18), [our runtime](#d50.1). B1: [host failures](#d42.11). B2: cancelled. B3: [race](#d59.4). B4: [boolean words](#d54). B5: [field defaults](#d68.5) and [concurrency argument](#d59.3). B6, B7: [protocols](#d39). C: [no Effect-TS bridge](#d65), [deferred](#d53) |
| S1 acceptance (three versions), S2 count | [The acceptance test](#the-acceptance-test-counts-the-workarounds-a-program-did-not-need) |
| R1-R5 risks | resolved: the unifier is built and measured (R3, R4), decoders are derived (R5), E rows work on real programs (R2); R1 belongs to [the type level](#d4) |
| Wave 1 plan, process notes, defect narratives | removed; git history holds them |
| "The E row is validated on a real program" | evidence for [two row arguments](#d1) and [scoped labels](#d39a): the noneuclid game uses precise single-tag channels, unions errors generically, declares 18 TaggedErrors, and catches by tag at the edge (main.ts:160, 166) |
| "The remaining self-hosting blocker is stack-safe pure recursion" | [Stack-safe recursion](#d40b.1) |
| "User-requested syntax" | [Operators](#d45.2) |
| "Types erase today" | [Types erase](#types-erase-except-in-derived-implementations-and-constructor-tags) |
| "D18 is dependent on the codegen spike" | [Preconditions](#d18) |
