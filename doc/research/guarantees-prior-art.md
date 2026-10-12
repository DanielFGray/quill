# Guarantees prior art: records, callbacks, foreign results, effects, syntax

Research date: 2026-10-11. This note supports the task "Blocks with mixed values and
effects, and automatic checked result guarantees". It does not change the Quill design.

Terms used below:

- A **contract** is a pre-condition (what the caller must give) and a post-condition
  (what the function promises). Quill spells them `requires` and `ensures`.
- A **refinement type** is a type with a logic predicate, such as `{v: Int | v > 0}`.
- A **class invariant** is a predicate that every object of a class must satisfy
  between method calls.
- **Blame** is the rule that says which side broke a contract: the caller or the callee.
- A **boundary check** is code that tests a value when it crosses from one language or
  module into another. [ffi-prior-art.md](ffi-prior-art.md) covers Rust, Elm, WebIDL and
  Typed Racket boundary costs. [gdp-fact-lifetime.md](gdp-fact-lifetime.md) covers how
  long a fact stays true. This note does not repeat them.

Each claim cites the page I read. Where a source did not state something, the text says
so. The final section lists what I could not verify.

## 1. Facts about stored records, and mutation

### What the sources say

**Liquid Haskell** puts the predicate on the field. Its
[specification guide](https://ucsd-progsys.github.io/liquidhaskell/specifications/)
says "You can also write invariants for data type definitions together with the types",
and gives `data LL a = BXYZ { size :: {v: Int | v > 0 }, elems :: {v: [a] | (len v) = size } }`.
A later field may name an earlier field. Haskell values are immutable, so the guide has
no mutation rule. The refined-TypeScript work, which has mutable objects, is in
[ffi-prior-art.md](ffi-prior-art.md#refined-typescript): a refinement may mention only
immutable fields.

**Why3** is the closest match to a stored record that can change. A record type can
carry `invariant { b = true -> a >= 0 }`, and a field can be `mutable`
([syntax reference, "Type invariants"](https://www.why3.org/doc/syntaxref.html)). The
rules from that page:

- "In the logic, a type invariant always holds."
- "In programs, a type invariant is assumed to hold at function entry and must be
  restored at function exit. In the middle, the invariant can be temporarily broken."
- Passing the record to another function, or to a logic function or predicate, requires
  the invariant to hold at that point.
- "Accessing the record fields, however, does not require restoring the invariant."
- A type with an invariant must be inhabited. Why3 generates a proof obligation that at
  least one value satisfies it.

**SPARK** (the verified subset of Ada) states the same idea at a package boundary. A
type invariant "express[es] a property that is only guaranteed outside of the immediate
scope of the type bearing the invariant." Inside the package, "variables and parameters
of a subprogram are allowed to break their invariants in the subprogram body." The tool
generates checks so that "no invariant breaking value can leak outside" the package
([user guide, 5.4.4](https://docs.adacore.com/spark2014-docs/html/ug/en/source/type_contracts.html)).
It checks the invariant "even in cases where there is no corresponding run-time check,
for example on global variables that are modified by a subprogram."

**Eiffel** makes the invariant part of every exported routine. It "must be ensured by
every creation procedure" and "maintained by every exported routine"; it "is implicitly
added to both the precondition and postcondition of every exported routine"
([Eiffel Tutorial, Design by Contract](https://www.eiffel.org/doc/eiffel/ET-_Design_by_Contract_%28tm%29%2C_Assertions_and_Exceptions)).
Under the compile option `invariant`, the check runs "on both entry and exit for
qualified calls."

**Dafny** has no built-in class invariant in the reference text I read. The reference
manual presents a user-written predicate: "the standard idiom in Dafny is to declare a
predicate 'Valid()'", and its definition "is what one intuitively would think of as the
'object invariant'". Methods carry `requires this.Valid()` and `ensures this.Valid()`
([Dafny reference, section 1.2 example](https://dafny.org/dafny/DafnyRef/DafnyRef.html)).
Mutation is bounded by frames: a method lists what it may change in `modifies`, and a
function lists what it may read in `reads`. The manual says these let Dafny "work on one
method at a time, because they restrict what would otherwise be arbitrary modifications
of memory" (same page, 7.1.5 and 7.1.6). A fact stated with `reads` survives any write
outside the read set.

**F\* with Pulse** treats a fact about mutable memory as a permission. In
`requires pts_to x 'i`, the logical variable `'i` is "the value held in the ref-cell x
in the initial state". A function that does not name a cell cannot disturb it (frame
rule). See the
[Pulse basics chapter](https://fstar-lang.org/tutorial/book/pulse/pulse_ch1.html).
The fact about the content exists only while the code holds the permission.

### What this suggests for Quill

Quill records are immutable, and `Ref` is the mutable cell (see design.md on `Ref`). A
fact can break in two places only: a value that host JavaScript owns, and a `Ref` cell.

Option A (smallest). A refined field is part of a nominal record type. The checker
proves or checks the field predicate where the record is built. A foreign object enters
only through a derived decoder, which already copies and checks it
(design.md#derived-decoders). Host mutation of the original then cannot reach the Quill
copy. Cost: one copy and one predicate check per crossing. The fact needs no revocation
rule, as the immutable-data sentence in [fact lifetime](../design.md#fact-lifetime)
already says.

Option B (needed only if `Ref<T>` may hold a refined `T`). Treat the refinement as part
of the cell's type. Every `Ref.set` must prove the predicate of the new value. This is
the Why3 "restore before you pass it on" rule with the write as the restore point.
Cost: a proof at each write. Quill's write is one expression, so the "broken in the
middle" state that Why3 allows does not arise.

Option C (rejected by the sources' own costs). Wrap the host object in a checking proxy,
as Racket does for mutable boxes and vectors (section 2). The wrapper cost is in
[ffi-prior-art.md](ffi-prior-art.md#typed-racket-contracts-at-the-module-boundary-and-their-cost).

Open decisions:

1. Does a record condition that relates fields (`low <= high`, `len elems = size`)
   belong on the record type as a Why3-style invariant, or only on single fields as in
   Liquid Haskell?
2. May `Ref<T>` take a refined `T`, with a proof at each `Ref.set`? Or must a refined
   value leave the cell as its base type?
3. May a foreign declaration ever return a record with a refined field? Today the
   answer is no (design.md#no-forged-facts). Is a decoder always the only entry?

## 2. Callbacks, higher-order contracts, and host-supplied functions

### What the sources say

**Findler and Felleisen** ([ICFP 2002 PDF](https://www2.ccs.neu.edu/racket/pubs/icfp2002-ff.pdf))
define contracts for higher-order functions. For a first-order function, "If x is not in
the proper range, f's caller is blamed"; otherwise the function itself is blamed. Their
key step (section 2.2): "postpone contract enforcement until some function receives a
first-order value as an argument or produces a first-order value as a result." So a
contract on a function argument is checked each time the callback is called, not when it
is passed. Section 2.3 explains that blame flips with the position of the arrow: a
contract to the left of an arrow (a callback's argument) puts the fault on the other
party.

**Racket** implements this. `->i` names each argument and the result, and lets
contracts depend on them; it takes `#:pre` and `#:post` clauses
([function contracts](https://docs.racket-lang.org/reference/function-contracts.html)).
A guide example is `[real-sqrt (->i ([argument (>=/c 1)]) [result (argument) (<=/c argument)])]`
([Racket Guide, argument and result dependencies](https://docs.racket-lang.org/guide/contracts-general-functions.html)).
Mutable data is wrapped: a higher-order `vector/c` or `box/c` contract returns "a
chaperone or impersonator of the input for mutable vectors"
([data-structure contracts](https://docs.racket-lang.org/reference/data-structure-contracts.html)).
A chaperone is a wrapper that may only raise errors or check values; an impersonator may
also replace them ([chaperones](https://docs.racket-lang.org/reference/chaperones.html)).
Each later use of the wrapped value runs the check again.

**Effectful contracts.** [Moy, Dimoulas and Felleisen, POPL 2024](https://users.cs.northwestern.edu/~chrdimo/pubs/popl24-mdf.pdf)
(DOI [10.1145/3632930](https://doi.org/10.1145/3632930)) state the gap in their first
page: "a library that parallelizes map computations should enforce—but often does
not—that the function argument to map is pure." Their contracts constrain effects
through effect handlers. I read the introduction only.

**Liquid Haskell abstract refinements** let one type quantify over the refinement of a
callback. [Vazou, Rondon and Jhala, ESOP 2013](https://ranjitjhala.github.io/static/abstract_refinement_types.pdf)
(DOI [10.1007/978-3-642-37036-6_13](https://doi.org/10.1007/978-3-642-37036-6_13); I read
the PDF at the first link) type `foldr` as
`forall <p :: [a] -> b -> Bool>. (xs:[a] -> x:a -> b<p xs> -> <p (x:xs)>) -> b<p []> -> ys:[a] -> b<p ys>`.
The text says it "encodes an induction principle for lists". With it, `length` and
`append` verify by instantiating `p` at each call site. The paper's stated motive is that
it is "unclear how to give foldr a (first-order) refinement type" for this fact. The
quantified relation stays decidable because it is an uninterpreted predicate symbol.

**Dafny** puts the callback's pre-condition and read set into its type. A function value
has three properties: `f.reads(t)`, `f.requires(t)` and its body `f(t)`. A higher-order
function states "`requires forall i :: f.requires(i)`" and "`reads f.reads`"
([Dafny reference, 5.12 and 7.1.5](https://dafny.org/dafny/DafnyRef/DafnyRef.html)).
The manual's list of function-value properties has no post-condition entry. Facts about
a result therefore come from the callee's body only when the call is to a named function.

**F\* / Pulse** puts the full contract in the callback's type. Pulse's `apply` is
polymorphic in `pre` and `post` and takes `f: (x:a -> stt (b x) (pre x) (fun y -> post x y))`,
then states `requires pre x`, `returns y:b x`, `ensures post x y`
([higher-order functions chapter](https://fstar-lang.org/tutorial/book/pulse/pulse_higher_order.html)).

**Eiffel** gives the variance rule for a contract that is replaced by a subtype's. A
redeclared routine may only add `require else` (or-ed with the old pre-condition, so
weaker) and `ensure then` (and-ed with the old post-condition, so stronger)
([Eiffel Tutorial, Inheritance](https://www.eiffel.org/doc/eiffel/ET-_Inheritance)).
That is the same rule a function-type subtype needs: accept more, promise more.

### What this suggests for Quill

The open task on generic higher-order use (a function with `requires` cannot be passed
to `apply`, `map` or `fold`) has three sources of design:

Option A: an unannotated function parameter takes on the argument's `requires`, and
the caller of the generic function owes it per call. This is the Dafny shape
(`f.requires(t)` is a property of the value). It fixes `apply(pass2, k)`. It does not
fix `map`/`fold`, because Quill's logic has no quantifiers (design.md#implication), so the
caller cannot discharge a `requires` for every element.

Option B: let a function type in a signature carry `ensures` and `requires`, with the
Eiffel variance rule at the call: the argument's `requires` must be implied by the
parameter's, and the argument's `ensures` must imply the parameter's. Cost: a function
type needs a syntax for contracts, and unification must compare contracts, not only
shapes.

Option C: abstract refinement (Liquid Haskell). The generic function quantifies over the
callback's result predicate, as `foldr` does. This gives `map` and `fold` real result
facts. Cost: a new kind of type parameter, and a decider that handles an uninterpreted
predicate. The 2013 paper reports it stays within SMT decidability; Quill's decider is
its own (design.md#refinement-decider), so that claim does not transfer.

For a callback that host JavaScript supplies, the checker sees no body, so none of
these gives a fact. Racket's answer is a wrapper that checks every call. Quill's answer
today is that a foreign member states no refined result. A host function passed into
Quill code enters only as its base function type.

Open decisions:

4. Do function-type contracts appear in a signature (Option B), or only as inherited
   from the argument (Option A)?
5. Is abstract refinement (Option C) wanted for `map` and `fold`, or is "the element
   type carries the refinement" enough?
6. Does a Quill function type that takes a callback state that the callback is pure?
   Quill's `Effect` type already shows effects in the type; the Moy et al. gap is
   closed by the type there, not by a contract.
7. A host function passed to a Quill higher-order function: base type only, or an
   optional checked wrapper with blame?

## 3. Validating foreign results at the boundary

### What the sources say

**Manifest contracts.** [Greenberg, Pierce and Weirich, POPL 2010](https://www.cis.upenn.edu/~bcpierce/papers/contracts-popl.pdf)
(DOI [10.1145/1706299.1706341](https://doi.org/10.1145/1706299.1706341); I read the
PDF at the first link) describe two families. In latent contracts, "types and contracts
are orthogonal"; in manifest contracts, "refinement types record the most recent check
that has been applied to each value." In their calculus a check `<{x:Int | pos x}>` on a
value either returns it or produces blame. They also show that a function contract
"wraps" the function and checks each call, as in Findler and Felleisen.

**Gradual refinement types.** [Lehmann and Tanter, POPL 2017](https://pleiad.cl/papers/2017/lehmannTanter-popl2017.pdf)
let a program write `1/<c>(x - y)`: the cast `<c>` "ensures at runtime that the division
is only applied if the value of x - y is not 0". Their related-work section says that
when the prover can neither verify nor refute an implication, one earlier system inserts
a cast, "deferring the check to runtime", and that refinements there "are however not
guaranteed to terminate, jeopardizing soundness." The authors also say their own
dynamic semantics "is intended to serve as a reference, and not as an efficient
implementation", and that an efficient cast calculus "is an open challenge". The paper
gives no run-time measurement.

**Contract at the module boundary.** Racket's `contract-out` is the usual form:
`(provide (contract-out [real-sqrt (->i ...)]))`
([Racket Guide](https://docs.racket-lang.org/guide/contracts-general-functions.html)).
The cost of such wrappers, measured on 12 mixed typed/untyped programs, is in
[ffi-prior-art.md](ffi-prior-art.md#typed-racket-contracts-at-the-module-boundary-and-their-cost):
worst case 114.47x (sieve) under contract wrappers, and a median worst case of 3x when
each module chooses deep or shallow checks.

**Build-mode switches for checks.** Two sources let production code skip contracts:

- Eiffel assertion monitoring is a compile option with levels `no`, `require`,
  `ensure`, `invariant`, `all`; "The default is `require`" (pre-conditions only)
  ([Eiffel Tutorial](https://www.eiffel.org/doc/eiffel/ET-_Design_by_Contract_%28tm%29%2C_Assertions_and_Exceptions)).
- SPARK says "a common idiom is to enable only preconditions (and not other assertions)
  in the production binary, by setting pragma Assertion_Policy as follows:
  `pragma Assertion_Policy (Pre => Check);`"
  ([user guide, subprogram contracts](https://docs.adacore.com/spark2014-docs/html/ug/en/source/subprogram_contracts.html)).

In both, the checked side is the pre-condition, the caller's obligation. A post-condition
is the callee's proof burden, and a static prover can discharge it. A foreign callee has
no prover, so a foreign post-condition is the case the build switch cannot make safe.

**TypeScript decoders.** A decoder is a schema that parses unknown data into a typed
value, or fails.
[io-ts](https://github.com/gcanti/io-ts/blob/master/index.md) returns
`Either<Errors, A>` from `decode` and offers `t.brand(A, predicate, brand)` for a
refinement. [Effect Schema](https://github.com/Effect-TS/effect/blob/main/packages/effect/SCHEMA.md)
has `Schema.brand`, and says "Because branding is type-only, `SchemaRepresentation`
does not preserve it". So a brand is a type-level tag, and the predicate runs in the
decoder, not at the tag. For cost, the
[Zod 4 release notes](https://zod.dev/v4) report, on node v22.13.0 arm64, 24.7 µs per
iteration for `z.string().parse` (14.71x faster than Zod 3), 19.8 µs for array parsing,
and 124 µs for the Moltar `z.object()` `safeParse` benchmark. I did not read the
benchmark bodies, so I cannot say how much work one iteration holds. Treat these as
the library's own relative figures, not as per-field costs.

### What this suggests for Quill

Quill already routes outside values through a derived decoder that tests the predicate
(design.md#derived-decoders). The open question is a foreign function whose result the
author knows to satisfy a fact.

Option A (today): none. A foreign member returns the base type, and the author decodes
the result with `R.check`. Cost: one predicate call per use, written by hand.

Option B: a foreign declaration may say `ensures result -> P`, and the compiler wraps
the call with the check in every build. That is a manifest-contract cast: the fact is
earned by a check that ran. Cost: one predicate call per foreign call, in production.
The design rule against forged facts is kept, because the fact comes from a check.

Option C: the same declaration, checked only in `-checked` builds and trusted in
production. Eiffel and SPARK do this for pre-conditions only. For a post-condition the
production build then holds an unchecked fact, which the design forbids.

Open decisions:

8. Is Option B wanted, or is the derived decoder the only way in?
9. If B: is the failure a `RefinementViolation` throw, a typed error in the Effect, or
   a defect in the Effect's failure channel?
10. Does a foreign result check run for pure foreign functions as well, or only effectful
    ones?

## 4. Post-conditions through effects and monads

### What the sources say

**F\*** has a built-in Hoare form for pure code:
`let rec factorial (x:int) : Pure int (requires x >= 0) (ensures fun r -> r >= 1)`. F*
infers a type "similar to `Pure t pre post`" and subsumes it to the declared type. The
effect `PURE a wp` is "a Dijkstra monad": `wp a = post a -> pre`, with `return_wp` and
`bind_wp` (`fun post -> wp1 (fun x -> wp2 x post)`) ([F\* book, the PURE effect](https://fstar-lang.org/tutorial/book/part4/part4_pure.html)).
So a post-condition survives `bind` because `bind_wp` passes the later post-condition
into the earlier computation's weakest pre-condition. The chapter states that such
effect refinements can be user-defined, such as for state or step counts.
Pulse, F*'s separation-logic language, writes the same as
`fn f (x) requires P returns y:T ensures Q` ([Pulse basics](https://fstar-lang.org/tutorial/book/pulse/pulse_ch1.html)).

**Dafny** attaches a post-condition to a method with a named result:
`method m(i: int) returns (r: int) ensures r > 0`. "If no ensures clause is specified,
then a default implicit clause `ensures true` is used", and several `ensures` clauses
are a conjunction ([Dafny reference, 7.1.2](https://dafny.org/dafny/DafnyRef/DafnyRef.html)).
The reference's section on `ensures` describes success only; I found no failure
post-condition in the sections I read.

**Why3** attaches contracts to functions with `ensures`, and an `any` expression
returns a value that satisfies a contract, with a proof obligation that one exists
([syntax reference, 6.4.9](https://www.why3.org/doc/syntaxref.html)).

**Idris** carries the fact in the result value. `(n : Nat ** Vect n Int)` is a
dependent pair, and `filter : (a -> Bool) -> Vect n a -> (p ** Vect p a)` returns the
length with the vector; the caller reads the pair with a `case` to use both
([Idris 2 tutorial, dependent pairs](https://idris2.readthedocs.io/en/latest/tutorial/typesfuns.html)).
The fact is a value in the result, not a clause beside the type.

**Koka** records which effects a function may perform in its type, with `total` for no
effect ([Koka book](https://koka-lang.github.io/koka/doc/book.html)). I searched that
page for `requires`, `ensures` and pre-/post-condition and found none, so I take Koka's
effect types to state which effects occur, not what holds after them. This is an
absence in the text I read, not a statement from the authors.

### What this suggests for Quill

Quill's `ensures` on an `Effect` refines the success payload (design.md#result-facts).
The nearest relatives are the Idris form (the fact belongs to the result) and the Dafny
form (a clause that talks about the named result). The F* form is more general: it
indexes the effect by a weakest pre-condition, so a post-condition can relate the state
before and after. That generality is what Quill gives up by treating `ensures` as a
payload refinement. The task's cases (a count, a record field, a `bool` implication) are facts about the
result, so the payload form covers them. Cost of the F* form: effect types gain a
logic index, and every `bind` needs a combinator rule.

Open decisions:

11. Does a failure channel need its own guarantee (for instance, "if this effect fails
    with `Denied`, then `mayRead` is false")? The Dafny and F* `Pure` forms I read state
    success only.
12. Does the fact survive a `catch` or `orElse`, where the result may come from the
    handler? None of the sources above addresses this.

## 5. Naming and syntax of contracts

| Language | Pre-condition | Post-condition | Name for the result | Old state |
|---|---|---|---|---|
| [Eiffel](https://www.eiffel.org/doc/eiffel/ET-_Design_by_Contract_%28tm%29%2C_Assertions_and_Exceptions) | `require` | `ensure` | `Result` is a local entity assigned in the body ([Eiffel Tutorial, execution model](https://www.eiffel.org/doc/eiffel/ET-_The_Dynamic_Structure%3A_Execution_Model)) | `old expression`, "valid in postconditions only" |
| [Dafny](https://dafny.org/dafny/DafnyRef/DafnyRef.html) | `requires` | `ensures` | the name in `returns (r: int)` | `old(e)`; "only affect[s] heap dereferences" (9.22) |
| [SPARK](https://docs.adacore.com/spark2014-docs/html/ug/en/source/specification_features.html) | `Pre =>` aspect | `Post =>` aspect | `F'Result`, "Inside Postconditions of functions" | `X'Old`, "values that expressions had at subprogram entry" |
| [Liquid Haskell](https://ucsd-progsys.github.io/liquidhaskell/specifications/) | refined argument type | refined result type | any chosen binder: `{v: Int \| v > x}` | none in the page I read |
| [Racket](https://docs.racket-lang.org/reference/function-contracts.html) | `#:pre (id ...) expr` | `#:post (id ...) expr` | a chosen id in `[result (x y) ctc]` | none in the `->i` grammar I read |
| [F\*](https://fstar-lang.org/tutorial/book/part4/part4_pure.html) | `(requires p)` | `(ensures fun r -> q)` | the lambda binder `r` | none in `Pure`; Pulse uses `'i` ([Pulse basics](https://fstar-lang.org/tutorial/book/pulse/pulse_ch1.html)) |
| [Why3](https://www.why3.org/doc/syntaxref.html) | `requires { }` | `ensures { }` | implicit `result`, or `returns { (a,b) -> ... }` | `old t`, "the value of term t in the pre-state" |

Two facts to note:

- Dafny's `old` changes only heap reads, and "neither form has any effect on the value
  returned for local variables or out-parameters". A pure function has no use for it.
- Why3 allows a pattern for the result: `returns { (a,b) -> a <= b }`, which is the
  closest match to Quill's `ensures result -> P`, where the binder is written before the
  arrow. F*'s `ensures fun r -> r >= 1` is the same shape with `fun`.

### What this suggests for Quill

Quill's `ensures result -> P` names the result binder in the clause, as F* and Why3
do, and unlike Eiffel and SPARK where the name is fixed. This choice gives the author a
free name, which matters for tuple or record results (Why3's pattern form) and for a
nested `Effect<r, e, a>` payload. Dropping the word `result` for a free name
(`ensures n -> n >= 0`) costs nothing in the checker and matches Racket and F*. Keeping
the word `result` as the only name matches Dafny's default feel but fixes the spelling.

Old-state syntax is needed only once a clause must relate two states: a `Ref` update
or a service write. For pure code and for payload refinements, no source needs it.

Open decisions:

13. Is the binder always written (`ensures result -> P`), or may it be omitted (`ensures P`
    with an implicit `result`, as Why3 does)?
14. Is `old` reserved now, so that `Ref` contracts can use it later without a breaking
    change?
15. Should `requires` and `ensures` both be plain keywords, or `Pre`/`Post`-style
    attributes? All the sources except SPARK use keywords or refined types.

## What I could not verify

- Eiffel: I read how `Result` is used in a body. I did not confirm its use inside an
  `ensure` clause at a primary page.
- Liquid Haskell: the specification guide gives no binder rule beyond its examples and
  nothing on `IO` or other monadic refinements. I did not find a primary page on
  refined monads, so section 4 has no Liquid Haskell claim.
- F\* ST and `modifies`: the tutorial pages I read for state are the Pulse chapters. I
  did not read the Low\* `modifies` machinery.
- Dafny class invariants and `reads`/`modifies` on function values: I read the
  manual's text on `old`, `reads`, `modifies`, arrow types and the `Valid()` example. I
  did not read the rule for arrow-type subtyping.
- Greenberg et al.: I read the abstract and introduction of the 6-page PDF, not the
  full formal development.
- Racket: the `->i` grammar I read has no old-state form. I did not search the whole
  reference for one.
- Moy, Dimoulas and Felleisen: I read the first page only.
- Zod: I did not read the benchmark source.
