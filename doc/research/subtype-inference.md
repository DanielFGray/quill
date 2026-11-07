# Subtype inference for Quill: design proposal, version 2

Research date: 2026-11-07. Task ts-aa849a. This note proposes a design. It changes no
code and does not change `doc/design.md`. It states the proposal as it stands now; `git
log` on this file is its history.

## Terms

- A **join** is the type of a place where two values meet: the branches of an `if`, the
  arms of a `match`, the elements of an array literal
  ([design.md#union-joins](design.md#union-joins)).
- **Subtype** `A <: B` means a value of type A may stand where B is expected. Quill has one
  subtype relation: a refined type is below its base
  ([design.md#refined-types-are-nominal](design.md#refined-types-are-nominal)). A **flow**
  is the act of a value meeting an expected type (`flowValue` in the checker).
- A **refinement atom** is a refined type seen as one name: a nominal `R0`, or an inline
  `bool where b -> b => P`. The **base** is the plain type under it.
- An **unknown** is a unification variable that has no type yet.
- **Shape** is a type with every refinement removed. `int -> int` is the shape of
  `R0 -> int`.
- **Qualifier** is the part of a type position that says which atom it carries, if any.
  The **flat set** is the qualifiers of one base: `⊤` (no atom, the plain base) and each
  atom. Every atom is below `⊤`. Two different atoms are not comparable. Write `int^q`
  for a position of shape `int` with qualifier `q`.
- A **qualifier variable** (`q`) is an unknown qualifier. A **bound edge** `a ⊑ b` says the
  qualifier `a` is below `b`.
- **Variance** says which way a type position carries `<:`. **Polarity** is the product of
  the variances on the path from the root of a type to a position; positive means the
  position outputs a value, negative means it takes one in.
- A **demand** is a refinement predicate that must hold for a value at a flow site. A
  **guard** is a successful proof of a demand by the decider at one site, with the facts
  known there (`refinementHolds`, `inlineImplied`).

## 1. The problem, and one correction to its record

`quill check` refuses two well-typed programs. I ran both on 2026-11-07.

**Shape 1.** A lambda with an unknown parameter is joined with a branch that holds a
refined value. The simplest program (ts-8126e0) is

```
(if v16 then (x -> x) else (y -> v16))(true)        -- v16 : bool where b -> b => ok(true)
```

The join unifies the unknown `x` with `v16`'s refined type (`join` and `joinFlowPart`, the
"unknown takes sibling" rule). The later argument `true` does not imply the predicate.
Binding the unknown to the base instead is order-dependent (ts-1b7325).

**Shape 2.** Two lambdas whose results differ by a refinement
(`let g = (if c then (x -> 1) else (x -> p1)) in g(true)`, `p1 : R0`). The one relation
lifts through closed records and tuples and never through a function type, so the join
becomes a union of two functions, and `unifyCase` refuses it: a function has no run-time
tag.

**A correction.** The program printed in ts-3e4b96 for shape 1,

```
let v22 = (if v16 then ((v18, v19) -> { a: v19 }) else ((v20, v21) -> { a: v16 })) in v22(1, 2)
```

is ill typed by shape alone. I replaced `v16`'s type with a plain `bool` and the checker
still refuses it: "v22 expects bool for v19, but 2 has type int". The field `a` is `v19`
in one branch and a `bool` in the other, so `v19` is a `bool` and `2` cannot be passed.
With `true` for the second argument, the plain version checks and the refined version is
refused with the recorded message. So the acceptance program for shape 1 is

```
f0 = p0 -> do { v16 <- do { v4 <- ok(true), ok(v4) },
                v26 <- (let v22 = (if v16 then ((v18, v19) -> { a: v19 })
                                   else ((v20, v21) -> { a: v16 })) in
                        let v25 = v22(1, true) in ok(1)), ok(false) }
```

and the recorded 6,278 inputs use that argument shape: each checks once the do-bound
value is made plain (ts-84b700, a census of all of them).

A third refusal has the same cause: an unknown that flows into an expected refined type
takes it at once (`flowValue`, ts-7d8f60). Section 4 shows that this design changes
what that case does.

## 2. Prior art

I read the sources marked "read". Where I could not open one, the text says so.

**Simple-sub** (Parreaux, ICFP 2020, [doi.org/10.1145/3409006](https://doi.org/10.1145/3409006);
read the preprint at
[infoscience.epfl.ch](https://infoscience.epfl.ch/server/api/core/bitstreams/afe084e0-0050-4542-99c7-c499d2fe1620/content)
and `Typer.scala`, 261 lines, in [LPTK/simple-sub](https://github.com/LPTK/simple-sub)).
- Every type variable has mutable lower and upper bound lists. `constrain(a, b)` asserts
  `a <: b`. Between a variable and a type it adds the bound and re-constrains the
  variable's opposite bounds against it. A function constrains its parameter the other
  way. A cache of constraints already seen stops cycles and keeps the algorithm from
  becoming "exponential in complexity" (paper §3.2.2).
- **Levels** give let-polymorphism, as Quill's unifier has (`variable.level`). A bound that
  would point from a low level to a high level is copied by `extrude`. `freshenAbove`
  copies a scheme **with its bounds** at each use. Quill reuses all three ideas.
- A bounded variable is printed by **coalescing**: at a positive position it becomes the
  union of its lower bounds, at a negative position the intersection of its upper bounds.
- The paper states the whole system fits "in under 500 lines of code" with about 200 of
  them for simplification and printing. It does not model type classes.

**Type qualifiers** (Foster, Fähndrich and Aiken, PLDI 1999,
[doi.org/10.1145/301618.301665](https://doi.org/10.1145/301618.301665); read the copy at
[kelloggm.github.io](https://kelloggm.github.io/martinjkellogg.com/teaching/cs485-sp25/assets/foster99.pdf)).
Types unify as shapes first. The subtype constraints that remain are between lattice
elements only. The paper calls this "an atomic subtyping system, which can be solved in
linear time for a fixed set of qualifiers" (§3.1, citing Henglein, Rehof and Sebastian).
It adds qualifier polymorphism with constrained types, because without it qualifier
information is lost through a polymorphic function (§1, §3.2).

**MLsub** (Dolan and Mycroft, POPL 2017,
[doi.org/10.1145/3093333.3009882](https://doi.org/10.1145/3093333.3009882)). **Not read**:
the copies I tried refused my fetches. What I state comes from Simple-sub's paper (§2).

**Fuh and Mishra** (Theoretical Computer Science 73(2), 1990,
[doi.org/10.1016/0304-3975(90)90144-7](https://doi.org/10.1016/0304-3975(90)90144-7)).
**Not read** (paywall). I draw no claim from it.

**Liquid Types** (Rondon, Kawaguchi and Jhala, PLDI 2008,
[doi.org/10.1145/1375581.1375602](https://doi.org/10.1145/1375581.1375602)). **Not read**
(fetch refused). design.md already cites its shape-then-refinement split.

## 3. The design

### 3.1 Shapes unify as today; qualifiers are solved apart

Every type position has a **qualifier slot**. A declared type fills a slot with a
constant (`⊤` or an atom). Every inferred position gets a fresh `q`. Every unification
variable owns one slot, which becomes the slot of the position it is bound to.

Shape unification ignores slots. It is `Unify` as it is now, with `Refined` and `Inline`
read as their base. Whatever unifies today as shapes still does. Where shapes do not
unify, nothing changes: a join falls to a union as it does now, and a flow is a mismatch.

Qualifiers are never unified. **Nothing binds a `q` by equality.** The solver (section 3.4)
chooses every `q`.

### 3.2 Edges: every flow site adds bounds

A flow of `actual` into `expected` at a site first unifies the shapes, then walks the two
types together and adds, at each position pair, an edge by the variance of the position:

| Position | Edge added |
| --- | --- |
| covariant (function result, closed record field, tuple element, `Effect` success) | `actual ⊑ expected` |
| contravariant (function parameter) | `expected ⊑ actual` |
| invariant (type argument, open row entry) | both edges |

A join of siblings `a`, `b` makes a result with fresh slots and adds `a ⊑ result` and
`b ⊑ result` on covariant positions, and the reverse on contravariant ones.

Both edges on an invariant position give equality as two bounds, not as a binding. The
solver merges the strongly connected components, so `Array<R0>` against `Array<int>`
is still refused: `R0 ⊑ ⊤` holds and `⊤ ⊑ R0` is a demand that nothing guards.

An edge whose upper end is the constant `⊤` always holds and is not stored. An edge
between two constants is decided at once (section 3.3). The rest are stored.

**The sites.** The flow sites in the checker today are: `flow` (17 callers: a call
argument, a binding against its annotation, a function result, a lambda body, a `main`
body, a protocol method body, a condition, an operator operand, a record field of a
constructor), `flowPart` (3: record, tuple and array literal parts), `joinBranches` (5:
`if`, two in `match`, array elements, and `joinEffects` through its success type),
`unifyCovariantInline` (3: the subtype step both `flow` and `join` call), and `flowsTo`.
The 40 `c.unify` calls and 5 `unifyAt` calls are shape equalities for the most part
(patterns, operator protocols, annotations); slice 5 audits each one and moves a call to
a flow where its operands are a value and an expected type.

### 3.3 Constants, demands and guards

An edge `c ⊑ d` between constants holds when `c = d` or `d = ⊤`. Any other case is a
**demand** that the value meets `d`. This is today's rule that a value enters a refined
type only by `R.check`, a derived Decode, or a proof at that point
([design.md#refined-types-are-nominal](design.md#refined-types-are-nominal)). A demand is
met by a **guard**: the decider proves `d`'s predicate for the value at a site, with the
facts known at that site. The checker keeps this as it does today. The demand queue
already exists: `dischargeDemands` replays each queued demand under the `knownFacts`,
`branchFacts`, `bounds` and binding name that were current when the call was typed
(checker.go:2118).

Every stored edge keeps its **site record**: the span, the value expression, and that
same snapshot. A guard on an edge for atom `d` is the decider's answer for `d`'s
predicate at the edge's value under the edge's snapshot. The answer is cached by (edge,
atom).

### 3.4 Solving

Solving runs at the end of a declaration (section 3.6 for schemes). It has two parts.

**Acceptance.** For each atom `d`, find every demand edge `q ⊑ d`, and search backwards
over stored edges from `q`. The search does not cross an edge that is guarded for `d`. If
it reaches a constant `c ≠ d` (a `⊤` source, or another atom), the program is refused
with the path: the source, each unguarded edge, and the demand. If it reaches only `d`
itself or guarded edges, the demand holds. This is breadth-first search, linear in edges
for each atom. A guard is evaluated only for an edge the search reaches.

This rule is sound: a value moves along edges unchanged, so a guard at any site on the
path proves the predicate for that value there.

**Types.** After acceptance, each `q` gets one value, `σ(q)`:

1. Let `U` be the distinct atoms `d` with a demand edge reachable from `q` upward. If
   `U` has exactly one atom, `σ(q)` is that atom.
2. Otherwise `σ(q)` is the join of the constants that reach `q` from below: one atom if
   all are that atom, `⊤` if they differ or include `⊤`, and `⊤` if none reach.

One rule, whatever the polarity of the occurrence. A demand wins because an accepted
demand means every value reaching `q` meets the atom. Rule 2 is the least solution of
the edges when no demand exists. Polarity decides nothing at solve time. It matters for
display (section 3.7) and for simplifying schemes.

Cost, stated now: a `q` below two different atoms gets `⊤`, and each of its demands
must be guarded at some site. Today the first meeting wins. This rule does not depend
on order.

### 3.5 Schemes: edges are kept and copied

Local `let` bindings are monomorphic
([design.md#let-in](design.md#let-in), citing Vytiniotis, Peyton Jones and Schrijvers).
I confirmed it: `let id = (x -> x) in … id(1) … id("s")` is refused today. So a local
`let` has no scheme and its edges stay in the declaration's one edge store. **Only a
top-level declaration has a scheme.** The brief's "let scheme" means that.

A top-level declaration's scheme keeps the edges whose ends include a generalised
position, as `DistinctOver` keeps open union constraints (cases.go:244). The edges keep
their site records. `Instantiate` copies the generalised positions and the kept edges at
each use, as `freshenAbove` copies bounds in Simple-sub. The copy shares nothing with
other uses. A use then adds its own edges, and its declaration's solve decides it.

A `q` that occurs in a protocol predicate of the scheme is **not generalised**: it is
solved at the declaration with `σ`, so the function does not take a dictionary parameter
for a qualifier. The cost is that this position cannot rise to an atom from a caller.
A function that does not dispatch on the position stays polymorphic.

### 3.6 Where solving runs

At the end of each top-level declaration, after its body's shapes are solved and before
`resolvePredicates` and `settlePreconditions`. The existing order is "every body is
inferred and every type is solved, so a call's purity is final" (checker.go:3531). The
qualifier solve runs there and uses the same snapshot discipline.

### 3.7 What the checker prints

After the solve, every shown type is ground: each position is `⊤` or an atom. `inspect`
and hover print it as they do now. A scheme with kept edges prints its coalesced form:
at a positive position the join of the lower constants of its `q`, at a negative position
the meet of its upper constants, else the base. Display may be looser than the scheme. A
diagnostic for a failed demand prints the path of edges (section 3.4). A position still
unsolved inside a declaration prints as its base with a note.

## 4. Worked derivations

Notation: `qx` is the slot of `x`. `P` is the inline atom `b => ok(true)`. A source is a
constant that enters a position, with the value it came from.

### D1. Shape 1, direct application

`(if v16 then (x -> x) else (y -> v16))(true)`, with `v16 : bool^P`.

1. `x : α`, `y : β`, both unknown shapes with slots `qα`, `qβ`. The then-lambda has type
   `α -> α`; its result position `rA` gets the edge `qα ⊑ rA` (the body `x` flows into the
   result). The else-lambda has type `β -> bool^rB`; the body `v16` flows in: `P ⊑ rB`.
2. The join unifies shapes: `α ~ β`, and the results `α ~ bool`. So both are `bool`.
   The result is `Func(jp, jr)` with fresh `jp`, `jr`. Parameters are contravariant:
   `jp ⊑ qα`, `jp ⊑ qβ`. Results are covariant: `rA ⊑ jr`, `rB ⊑ jr`.
3. The call `g(true)` flows `true` into `jp`: the literal has qualifier `⊤`, so `⊤ ⊑ jp`.
   The call's type is `bool^jr`.

| q | below it (sources) | above it (demands) | σ |
| --- | --- | --- | --- |
| `jp` | `⊤` (true) | none | `⊤` |
| `qα`, `qβ` | `⊤` | none | `⊤` |
| `rA` | `⊤` | none | `⊤` |
| `rB` | `P` | none | `P` |
| `jr` | `⊤`, `P` | none | `⊤` |

No demand exists, so the program is accepted. The result is `bool`, as the programmer
expects. Shape 1 failed today because step 2 bound `α := bool^P`.

**Order.** Edges are added in any order and solved at the end. The same graph results.

**A use that needs the atom.** If the program has `needP(x)` inside the then-lambda (an
expected `P`), the edge `qα ⊑ P` is a demand. The backward search from `qα` reaches
`jp`, then the source `true` with constant `⊤ ≠ P`. No edge on the path is guarded: the
decider cannot prove `ok(true)` from `true`. The program is refused, with the path
`true → jp → qα → P`. That is the same refusal today gives, and its place is the
literal, not the `if`.

### D2. Shape 1, let-bound form

`let g = (if v16 then (x -> x) else (y -> v16)) in g(true)`. A local `let` is
monomorphic, so `g` has the join's type with no copy. The graph is the one of D1 with
the call through the name `g`. The solution is the one of D1. If `g` is used twice,
`g(true)` and `g(v16)`, both sources reach `jp`: `⊤` and `P`, and `jp` is `⊤`.

### D3. Shape 2

`let g = (if c then (x -> 1) else (x -> p1)) in g(true)`, `p1 : int^R0`.

1. Shapes: `α1 ~ α2` (unbound), results `int ~ int`. No union is formed.
2. Edges: the literal `1` flows into the then-lambda's result `r1`: `⊤ ⊑ r1`. `p1` flows
   into the else-lambda's result `r2`: `R0 ⊑ r2`. Join: `r1 ⊑ jr`, `r2 ⊑ jr`. Parameters:
   `jp ⊑ q1`, `jp ⊑ q2`. The call: `⊤ ⊑ jp`.

| q | sources | demands | σ |
| --- | --- | --- | --- |
| `r1` | `⊤` | none | `⊤` |
| `r2` | `R0` | none | `R0` |
| `jr` | `⊤`, `R0` | none | `⊤` |
| `jp`, `q1`, `q2` | `⊤` | none | `⊤` |

Accepted. The result of `g(true)` is `int`. Function variance is edge direction: the
result edges point from the branches to the join, and the parameter edges the other way.
This is slice 1 below, and it needs no solver when both ends are constants.

### D4. A top-level function used at two requirements

```
type R0 = int where n -> n > (-1)
keep = (c, x) -> if c then x else 1            -- no annotation; checks today
a1 : (c: bool, p1: R0) -> R0
a1 = (c, p1) -> keep(c, p1)                    -- one use needs the atom
a2 : (c: bool, z: int) -> int
a2 = (c, z) -> keep(c, z) + 1                  -- one use gives the base
```

Today `keep : (bool, int) -> int`, `a2` checks and `a1` is refused: "this value is int,
and R0 needs n > (-1)" (I ran both).

**keep.** `x : int^qx`. The join of `x` and the literal: result slot `qj`, edges
`qx ⊑ qj` and `⊤ ⊑ qj` (source: the value `1`, with the snapshot at that site). `keep` is a
top-level declaration, so its scheme keeps these edges. `qx` and `qj` are generalised. No
protocol predicate mentions them.

**a1.** The use copies the scheme: `qx'`, `qj'`, with the same edges and the same site
records. Edges: `R0 ⊑ qx'` (argument `p1`), then `qj' ⊑ R0` (the call's value flows into
the annotated result `R0`; this is a demand).

| q | sources | demands | σ |
| --- | --- | --- | --- |
| `qx'` | `R0` | `R0` (through `qj'`) | `R0` |
| `qj'` | `R0` (via `qx'`), `⊤` (the `1` in `keep`) | `R0` | `R0` |

The backward search from the demand reaches the source `⊤` (the literal `1`). Its edge
`⊤ ⊑ qj'` is guarded for `R0`: the decider proves `1 > -1` with the facts at that site.
The source `R0` equals the atom. So `a1` is accepted. If `keep` returned `-5` instead of
`1`, the guard fails and `a1` is refused, with the path naming `-5` inside `keep`.

**a2.** A second copy: `qx''`, `qj''`. Edges: `⊤ ⊑ qx''` (argument `z : int`), the copy's
internal edges, and `qj'' ⊑ ⊤` (an operand of `+`, not stored). No demands. Every `σ` is
`⊤`. Accepted. The `R0` of `a1` did not reach `a2`: the copies share nothing.

This is the case a monomorphic `keep` cannot do: it would fix `qj` at the declaration.

### D5. A `q` that is both positive and negative

`qx` in `keep` occurs in the parameter (negative) and, through `qx ⊑ qj`, flows to the
result (positive). The rule has three parts.

- **In a scheme** it stays a variable with its edges. Nothing fixes it at generalisation.
  Each use fixes its own copy (D4).
- **At the end of a declaration** where it is not in a scheme, `σ` of section 3.4 decides
  it, whatever its polarity: the one atom it must reach, else the join of what reaches it.
- **In display**, a positive occurrence prints the join of its lower constants and a
  negative occurrence the meet of its upper constants, else the base. `keep` prints as
  `(bool, int) -> int`. The scheme is more exact than this text.

I considered a polarity rule at solve time (least at positive, greatest at negative) and
rejected it. A position that is both has no consistent choice, and fixing it at the
declaration loses what a caller needs (D4). `σ` depends on what reaches `q` and what `q`
must meet, and both are the same set for every occurrence.

## 5. Protocols and the code that reads types

**Probes** (I ran each; the programs are below).

```
type R0 = int where n -> n > (-1)
protocol Tag<a> { tag: a -> string }
implement Tag<int> { tag = x -> "int" }
implement Tag<R0>  { tag = x -> "r0" }
f = (c, p1) -> Tag.tag(p1)                     -- picks Tag<R0>
k = (c, p1) -> let y = (if c then 1 else p1) in Tag.tag(y)   -- join is int; picks Tag<int>
```

With `implement Tag<int>` alone, `Tag.tag(p1)` for `p1 : R0` is refused: "protocol: no
implementation for Tag<R0>". With both, `f` emits `$dict1` (R0) and `k` emits `$dict0`
(int). So **an instance is looked up by the exact type, refinement included, with no
fallback to the base.** The qualifier is observable at run time. The same holds for a
derived Decode or Encode, which check or skip the predicate by type, and for the
emitter's boundary checks.

**Rule.** Instance lookup, derived-codec choice and every other type-directed step run
**after the solve** and read `σ`. `resolvePredicates` already waits for shapes; it now
also waits for the qualifier solve of its declaration. A predicate over a `q` waits.

**This cannot be proved not to change.** Today the first meeting binds an unknown to an
atom and later flows widen. The type, and so the instance, depends on order. `σ` does
not. Two programs I ran:

```
-- cx: both instances exist
f = (c, p1) -> let h = (x -> Tag.tag(x)) in let a = h(p1) in let b = h(1) in a ++ b
-- today: both calls use Tag<R0> ($dict1): result "r0r0".
-- v2:    qx has sources R0 and ⊤ and no demand, so σ = ⊤; both use Tag<int>: "intint".

-- cx2: only the refined instance exists (no Tag<int>)
-- today: accepted (both calls use Tag<R0>; the guard proves 1 > -1 at h(1)).
-- v2:    σ = ⊤, no Tag<int>: refused "no implementation for Tag<int>".
```

If the two calls are written `h(1)` then `h(p1)`, today gives `Tag<int>` for both, so
today's answer in `cx` is an accident of order. `σ` gives the answer both orders agree
on. The refusal of `cx2` is a real loss. A fix is possible and I list it as a decision
(section 11): when `σ(q)` has no instance and exactly one atom at that base has one, and
every source reaching `q` is guarded for that atom, choose that atom.

## 6. Inline refinements: the boundary with the decider

**What the flat set holds.** One atom per distinct refinement: a nominal atom by module
and name; an inline atom by `types.Equal` on the type (binder-normalised predicate).
Order: atom ⊑ itself, atom ⊑ `⊤`. Nothing else.

**What stays the decider's job.** Everything that needs a value: a base value entering a
nominal atom; one atom entering a different atom; `v` against an inline `b => P`, which
is "does `v => P` follow from the facts"
([design.md#implication](design.md#implication), `inlineImplied`); a proof `Proof<P>`;
the `assume` escape (`takeAsStated`). In this design each is a guard on an edge (section
3.3). Implication is between predicates, not atoms, so the lattice has no way to see it.
Where `P ⇒ Q` holds and `P ≠ Q`, the edge `P ⊑ Q` is a demand, and the guard at its site
proves `Q` for the value, using the fact that the value's own atom `P` states.

**Nested refinements.** The qualifier is on a node, not a wrapper. A `Range`
(`{start: int, end: int} where …`) has an atom on the record node and its own slot on
each field. Widening `Range` to its base record changes the node's slot only. A refined
type inside a type argument is an invariant position: both edges.

**What a deferred demand keeps from its source site.** The site record of section 3.3:
`knownFacts`, `branchFacts`, `bounds` and the binding name (the fields `dischargeDemands`
already restores), the value expression, and the span. It also needs the bindings map
`c.bindings`, which the decider compares names by. It does not keep a fact derived from
the *solved* type of a name, for example "`x` meets `R0`" when `x`'s type was unknown at
its binder. Today such a fact does not exist either, because facts of a type are made at
the binder. Adding them after the solve would be sound and would accept more; I leave it
out so that nothing is claimed that today lacks.

One effect to test: a call is pure when its type, read after unification, is neither an
Effect nor a variable ([design.md#implication](design.md#implication)). A guard run
after the solve reads more resolved types, so it can see more calls as pure than at the
site. That only adds facts. Slice 5 carries a test.

## 7. What the existing machinery gives, and what is new

**Exists.**
- Rollback: the trail and `Transact` (subst.go:428). Edges and `q` values register on the
  trail like union constraints do.
- Suspend and wake on variable binding (cases.go:79-166, 277 lines in all): used to
  re-check a Distinct constraint when a row variable is bound.
- Open constraints kept on a scheme (`DistinctOver`) and copied by instantiation.
- A queue of demands replayed under saved facts (`dischargeDemands`).
- Levels (`variable.level`) for generalisation.

**Not enough by itself.** `cases.go` is a *check*: it re-tests a constraint when a
variable changes. It has no bounds, no propagation, and no choice of a value.

**New work, with estimates in lines of Go** (my estimates, from the size of the nearest
existing code; none is measured):

| Part | Lines |
| --- | --- |
| Slots on positions, skeletons for a flow, shape unify that ignores slots | 300 |
| Edge store on the trail; **pending edges between positions that have no shape yet**, expanded when a shape binds | 200 |
| Acceptance search per atom, `σ`, error paths | 250 |
| Scheme: collect kept edges at generalisation, copy at `Instantiate` | 250 |
| Checker: rewrite `flowValue`, the `joinFlow*` family, `join`, and the flow sites (delete about 250 lines of `joinFlow*`) | 400 changed |
| Guards over saved snapshots, caching | 150 |
| Printing: coalescing for scheme display, path errors | 150 |
| Protocols, derived codecs, emitter boundary read `σ` after the solve | 100 |
| Generator typing judgement (`internal/gen`) | 300 |
| **Total** | **about 2,100, of which about 250 are deleted** |

**The shared-variable case.** Two unknowns that unified as shapes keep two slots. When
the shape appears, each needs its own skeleton of inner slots, because an inner covariant
position of one must be allowed to differ from the other's. So a pending edge between two
shapeless positions must wait and expand into one edge per inner position when the shape
arrives. Suspend and wake give the wake. The expansion is new. For an invariant inner
position the two sides share one slot, which is correct.

## 8. Does anything that checks today fail to check?

**Claim A, acceptance (proved on paper below; not mechanised).** If today's checker
accepts a program, v2 accepts it, with one exception class: a type-directed step whose
result differs (section 5).

Let τ be the final types today's checker assigns to every position of an accepted
program. Shapes: today's unification implies shape unification, so v2's shapes unify.
Where today formed a union because two types did not unify, the shapes did not unify
either, and v2 forms the same union. For each flow site:

1. If τ orders the two ends in the flat set (equal, or atom against `⊤`), the edge holds
   in τ.
2. Otherwise today proved a demand at that site, with the facts and value v2 saved. The
   edge is guarded for the atom `τ(upper)` there, and the decider gives the same answer
   on the same inputs.

Now take any demand edge `q ⊑ d` and a path from a source `c ≠ d` to it. Each edge on the
path is of kind 1 or 2. If all were kind 1, τ would give `c ⊑ … ⊑ d` in the flat set, so
`c = d`: a contradiction. So some edge is of kind 2. Take the **last** one. After it,
every edge is kind 1, so its upper end has `τ = d`. Its guard is for `d`. The search does
not cross it, so the path does not count. By the rule of section 3.4, the demand is met.
∎

The guard in the middle of a path is needed. Example: `if z > -1 then g(z)`, where `z`
was bound to `-5` and `g` demands `R0` of its argument. The source `-5` is not `R0`; the
guard at `g(z)` proves it, and the branch is dead. A rule that checked sources only, or
the final site only, would refuse a program that checks today.

**Claim B, meaning.** The instance, codec or boundary chosen by a type-directed step can
change in a program that checks today, and one such program stops checking. The two
programs are in section 5 (`cx` changes its result; `cx2` is refused). Both need an
unknown that meets a refined value and a plain value that the decider proves. Today the
meaning of such a program depends on the order of its uses. I found no other class.

**New acceptances.** v2 accepts some programs that are refused today: D1, D3, `a1` of
D4, and any chain that today binds an unknown to an atom early and then sees a base
value. This is the intent. The user should confirm that `a1` is wanted, because it
accepts a call whose result is an atom through a generic function.

## 9. Variance, and which hand rules stay

| Position | Variance | Edge |
| --- | --- | --- |
| Function result | covariant | `actual ⊑ expected` |
| Function parameter | contravariant | `expected ⊑ actual` |
| Closed record field, tuple element | covariant | `actual ⊑ expected` |
| `Effect` success `A` | covariant | `actual ⊑ expected` |
| `Array<T>`, `Option<T>`, other type argument | invariant | both edges |
| `Effect` R and E; open record row | rows | rows unify as now; qualifiers inside entries by the entry's variance |

**Replaced.** The "unknown takes sibling" cases in `joinFlowPart` and `join`. The
`joinFlow*` family (`joinFlowParts`, `joinFlowPart`, `joinFlowStructure`,
`joinFlowRecords`, `flowsTo`): the walk that adds edges is the same walk with a different
action, so these functions become the walk and are not kept beside it. The unknown
branch of `flowValue`: it adds an edge and does not bind.
**Stay.** The applied-lambda rule
([design.md#applied-lambda](design.md#applied-lambda)): it gives a parameter its
argument's type before the body, so it avoids a `q` in the common case and is cheaper.
Effect-row opening at each use
([design.md#effect-rows-open-at-each-use](design.md#effect-rows-open-at-each-use)): rows
carry labels and payloads and are not atoms. The union injection rule. The decider.

**ts-1e76e2.** Marking an immutable record field covariant in the polarity walk uses the
same argument as the join through record fields. It is independent of this design.

**ts-7d8f60.** The ruling was that an unknown flowing into an expected refined type takes
it, and a dead branch does not excuse a type. In v2 the unknown does not take the atom;
it gets an edge `q ⊑ R0`. The dead-branch program `(v49 -> if false then f0(v49,0,0) else
false)(-6)` is still refused: the source `-6` reaches the demand, and `-6 > -1` is false.
The ruling's result holds; its mechanism changes.

## 10. Slices

Each slice leaves `script/safe-go-test.sh ./...` green, run serially, then `bun run e2e`
in `playground/`, then the `quill-features` and `quill-gaps` checks of AGENTS.md.

**Slice 1: function variance in the current relation.** Unchanged from version 1. In
`joinFlowPart` and `flowsTo`, add a function case: results by `joinFlowPart`, parameters
by a meet that falls back to unify. Acceptance: D3 checks, and the record form
`x -> { a: 1 }` against `x -> { a: p1 }`. Keep: `TestIfBranchesJoinSymmetrically`,
`TestMatchArmsJoinSymmetrically`, `TestArrayElementsJoinSymmetrically`,
`TestDistinctRefinedTypesDoNotFlowIntoEachOther`, `TestProofWideningRespectsContravariance`,
and every `runtime/conformance/cases.json` case. New: `Array<R0 -> int>` against
`Array<int -> int>` stays refused. It lands alone and is retired by slice 4, which
replaces the relation it extends.

**Slice 2: positions with slots, no behaviour.** Add slots and shape unification that
ignores them, behind the existing types: every slot is a constant, so nothing differs.
Gate: the whole suite unchanged, and `BenchmarkCheckCorpus` (ts-e6b9d2) within noise.
This slice carries the speed question; if the benchmark moves, stop and report.

**Slice 3: the solver, tested alone.** Edge store, trail, pending edges, the acceptance
search, `σ`, guards over saved snapshots, with unit tests on hand-built graphs in
`internal/types`. Include: D1, D3, D4 as graphs; two atoms below one `q`; the guard in
the middle of a path; an aborted `Transact` leaves no edge
(`TestAbortedUnionLeavesNoConstraint` is the model). No checker site calls it yet.

**Slice 4: joins use edges.** Replace the join family and the "unknown takes sibling"
cases. Solve at declaration end. Acceptance: D1 and D2 (the program of section 1) and
the recorded inputs, re-judged with `TestRejudge`.
Keep: `refine_test.go` whole. New, each in both orders: a use before the join and after
it; a use needing the atom (refused, with the path); a use needing the base.

**Slice 5: arguments, returns, annotations, fields, operands.** Move the other flow
sites to edges and remove the unknown branch of `flowValue`. Audit the 40 `c.unify`
calls. Acceptance: `cx` and the dead-branch program of ts-7d8f60 (still refused); the
guard-in-the-middle program; the purity test of section 6. This is the largest slice and
may be cut by site (arguments; then returns and annotations; then literals).

**Slice 6: schemes.** Kept edges at generalisation, copied at `Instantiate`. Acceptance:
D4 with `a1` and `a2`. Gate: `program/**` and `examples/**` check as before; the
`hover` and `inspect` output for a scheme with kept edges is the coalesced form.

**Slice 7: type-directed steps after the solve.** Protocols, derived codecs and the
emitter read `σ`. Acceptance: the probes of section 5, with `cx2` refused (section 12).
Conformance: `runtime/conformance/cases.json` unchanged.

**Slice 8: the generator.** `internal/gen/validate.go:132-141` requires each `if` branch
to equal the wanted type, and `mutate.go:301` calls a position fixed on that basis. The
judgement must model, in order: the union join (ts-92f276); a type that does not depend on
reachability (ts-7d8f60); function variance; and edges: shapes first, then the flat set
by the rules of sections 3 and 6. Acceptance: `TestRejudge` over the fourth run's
findings gives no completeness gap of either shape.

## 11. Risks

- **Speed.** ts-e6b9d2 measures about 40 ms on a 100-node generated program, with
  `Resolve` and `mapType` the hot spots. Slots add a field to every position, and
  `Instantiate` copies kept edges. I have not measured it. Slice 2 is the gate. If it
  fails, slots can sit only on variables and on nodes a flow touches.
- **Size.** About 2,100 lines, with a type representation change that touches 39
  `Refined` and 65 `Inline` uses. This is the cost of "every construct".
- **Principal types.** Within the flat set the scheme with its edges is principal in the
  sense of Simple-sub: it is the most general constraint set. The display type is not.
  A `q` in a protocol predicate is not generalised (section 3.5), which gives up
  principality for dispatching positions.
- **Dispatch changes** (section 8, claim B).
- **Fixed after the solve.** `σ` gives `⊤` below two different atoms. A program that
  today passes one value to two different refined parameters through an unknown relies
  on guards at both sites.
- **Unread sources.** Claims from MLsub, Fuh and Mishra, and Liquid Types are second-hand
  or absent.

## 12. Decisions

Decisions 1, 2 and 4 were put to the user on 2026-11-07 (recorded on ts-aa849a).

1. Build v2, all eight slices, in the order of section 10. Programs refused today that
   v2 accepts (`a1` of D4, D1, D3) become accepted, and the instance chosen in an
   order-dependent program follows `σ` (section 8, B).
2. `cx2` (only the refined instance exists) is refused. The instance follows the solved
   type by one rule; today's acceptance depends on the order of the calls. No rule picks
   an atom because it has an instance.
3. Not put to the user as its own question: a `q` in a protocol predicate is not
   generalised (section 3.5), so such a function gains no dictionary parameter for a
   qualifier. Revisit when a program needs one.
4. Slices 2 and 5 are accepted at the stated size. Slice 2's speed gate stands: if
   `BenchmarkCheckCorpus` moves, work stops and the result goes to the user.
5. The recorded shape-1 inputs are verified (ts-84b700): all 6,278 check once the
   do-bound value is made plain, so each is the join limit and none is a generator fault.
