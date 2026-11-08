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
- **Qualifier** is the set of refinements a type position carries over its shape: nominal
  names (`R0`) and inline predicates (`P`). The plain base is the empty set, written `⊤`.
  The order is **superset is lower**: `a ≤ b` when `b ⊆ a`, so `{R0,P} ≤ {R0} ≤ ⊤`. Two
  sets neither of which contains the other are not comparable. Each refinement is an
  independent two-point qualifier: a position has it or lacks it. The **join** of two
  qualifiers is their intersection, and the **meet** is their union. A refinement
  written over a refined type, `R0 where P`, adds `P` to the set of `R0`: it is `{R0,P}`
  (a **stacked** qualifier). Write `int^q` for a position of shape `int` with qualifier
  `q`.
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

A position's **qualifier slot** is a set of refinements. In slice 2 a slot exists only
where the position carries a refinement: it is the `Slotted` node around the base shape,
and a position with none has no node (the representation is described below, with the
order of `Unify`). A declared type fills a slot with a constant set. From slice 4 a position
a flow touches gets a fresh qualifier variable `q`, an unknown set held as one unknown
two-point value per refinement, by being wrapped in a `Slotted` whose members are
constants plus at most one reference to `q`; a position no flow touches stays without a
node. A unification variable has no slot of its own: its position reads the slot of what
it is bound to.

**Unify in slice 2 keeps today's order.** `unify` decides a pair in this order
(internal/types/unify.go:100-290, before slice 2), with `Refined` and `Inline` as nested wrappers; in slice 2 each is the outer member of a `Slotted` node:

1. An `ApplyVar` whose head is bound is rewritten to its `Apply`.
2. A `Var` or `RowVar` on either side binds to the other side whole. This comes before
   any refinement is read.
3. A union on either side takes the other side as a case (`unifyCase`).
4. `Apply` against `Apply` goes to `unifyApply`.
5. A `Refined` on the left unifies only with a `Refined` of the same name; its base is not
   unified. Any other right is a mismatch. A `Refined` on the right against another left
   is a kind mismatch.
6. An `Inline` on the left unifies with an `Inline` that is `Equal` (structural, base
   included, binding nothing), or with a right that is not inline when the `assumeGap`
   hook allows it, in which case the inline's base unifies with the right. Otherwise it is
   a mismatch. An `Inline` on the right against another left is a mismatch.
7. The structural walk over the parts.

A position's slot is the `Slotted` node around it (internal/types/types.go): a list of
refinements, outermost first, over a base shape that is never itself a `Slotted`. A
position with no refinement has no node and no slot. The `Slotted` node is the wrapper of
today with its stack flattened into one list, and the other node kinds are unchanged, so a
type switch on `Var`, `Apply` or `Func` still skips a refined type, as it does now. Steps 1,
3 (a union *node*), 4 and 7 see a `Slotted` node's base shape only by taking its outer
member off. Step 2 applies to a `Var` or `RowVar` that has no `Slotted` around it, and
binds it to the other side whole. A `Var` under a `Slotted` (`a where P`) is not a
variable for step 2, as `Inline{Base: Var}` is not today (step 2 is a type switch on the
node itself, unify.go:127-141); it goes to step 6. A union on the other side still takes
the `Slotted` node as a case. Steps 5 and 6 read the outermost member, which is what the
outermost wrapper is today; in step 6 the `assumeGap` path unifies the rest (the node
with the outer member removed) with the right. The list is ordered, outermost first, in
slice 2: `Unify` observes the order of a stack, and the solver reads the same list as a
set (section 3.3). This is a re-spelling of the wrappers, not a new rule. Slice 4 relaxes
steps 5 and 6: `Unify` then ignores the members and each flow adds the edges of section
3.2. There is no slot-blind unify beside the slot-reading one at any point.

After slice 4, whatever unifies today as shapes still does. Where shapes do not unify,
nothing changes: a join falls to a union as it does now, and a flow is a mismatch.

A unifier step never binds a `q`: unification does not touch slots in this design after
slice 4, and no flow site sets a `q` equal to another. The solver (section 3.4) chooses
every `q`. Two positions joined by mutual edges (an invariant position) end in one
strongly connected component, which the solver merges and gives one value; that is a
solve result, not a binding.

### 3.2 Edges: every flow site adds bounds

A flow of `actual` into `expected` at a site first unifies the shapes, then walks the two
types together and adds, at each position pair, an edge by the variance of the position:

| Position | Edge added |
| --- | --- |
| covariant (function result, closed record field, tuple element, `Effect` success, a type argument declared covariant such as `Array`'s) | `actual ⊑ expected` |
| contravariant (function parameter) | `expected ⊑ actual` |
| invariant (a type argument declared invariant such as `Ref`'s, open row entry) | both edges |

A join of siblings `a`, `b` makes a result with fresh slots and adds `a ⊑ result` and
`b ⊑ result` on covariant positions, and the reverse on contravariant ones.

Both edges on an invariant position give equality as two bounds, not as a binding. The
solver merges the strongly connected components, so `Ref<R0>` against `Ref<int>`
is still refused. The edge `⊤ ⊑ R0` is a demand with no guard: an edge made under an
invariant position comes from the flow of the whole container, so its site holds the
container expression and no value expression for an element. A guard would have to prove
`R0`'s predicate for every element that is ever written, and the decider proves a
predicate of one expression. So the rule is stated, not derived from the order: an edge
made under an invariant position is never guarded, and the decider is not asked.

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

An edge `c ⊑ d` between constants holds when `d ⊆ c`: `c` has every refinement `d` has.
Each refinement `r` in `d` and not in `c` is a **demand** that the value meets `r`. This
is today's rule that a value enters a refined type only by `R.check`, a derived Decode,
or a proof at that point
([design.md#refined-types-are-nominal](design.md#refined-types-are-nominal)). A demand is
met by a **guard**: the decider proves `r`'s predicate for the value at a site, with the
facts known at that site. The checker keeps this as it does today. The demand queue
already exists: `dischargeDemands` replays each queued demand under the `knownFacts`,
`branchFacts`, `bounds` and binding name that were current when the call was typed
(checker.go:2118).

Every stored edge keeps its **site record**: the span, the value expression, and that
same snapshot. A **guard on an edge** is a set of guards, one for each refinement `r` the
upper end has and the lower end lacks: the decider proves `r`'s predicate over the edge's
value expression, using only the snapshot's facts. Each is cached by (edge, `r`). The
guard on the edge holds when every one of them does. A guard sees no fact about the value's
own refinements beyond what the snapshot holds (section 6), and an edge made under an
invariant position has no value expression and no guard (section 3.2).

The snapshot of a join's sibling is taken where that sibling is typed, so the edge from the
then-branch of an `if` reads the condition and the edge from the else-branch reads its
negation; an arm of a `match` reads its pattern and its guard.

**Only the top edge of a flow is guarded.** A site holds one value expression, the whole
value. An edge at a part of it (a record field, a tuple element, a function parameter or
result, a constructor argument) has no expression for that part, so it is never guarded,
and a demand there is met only by a source that has the refinement. So `{ a: if c then 1
else p }` flowing into `{ a: R0 }` is refused even though the decider could prove `1`: the
field's edge has no guard. A literal's parts are typed against their expected parts one
by one (`flowPart`), so a literal met by its expected type at once proves each part.

### 3.4 Solving

Solving runs at the end of a declaration (section 3.6 for schemes). Each refinement is a
two-point problem, so the solve runs once per refinement `r` that some demand mentions,
and the runs do not depend on each other.

**Acceptance.** For a refinement `r`, find every demand edge `q ⊑ d` with `r` in `d`, and
search backwards over stored edges from `q`. The search does not cross an edge that is
guarded for `r`. If it reaches a constant that lacks `r` (a `⊤` source, or a set without
`r`), the program is refused with the path: the source, each unguarded edge, and the
demand. If it reaches only constants that have `r`, or guarded edges, the demand holds.
This is breadth-first search, linear in edges for each refinement, with a membership test
at each source. A guard is evaluated only for an edge the search reaches. An edge that
mentions a variable position uses the edge of that position for `r`: `(q_a ∪ {P}) ⊑ y`
adds, for `r ≠ P`, the edge `q_a ⊑ y` at `r`, and for `r = P` nothing.

**Why reachability is enough.** The order is a product of two-point orders, so a
constraint on a set is a constraint on each of its refinements separately. Edges compose
by transitivity, so a source meets a demand through an unguarded path exactly when the
source has `r`. This is the shape of the atomic system of Foster et al. for a fixed set
of qualifiers, run once per refinement. That the refinements do not interact follows
from the order being a product; I did not check that their paper states it. The order
test is membership of `r`, and it is defined for a variable position, whose set is
unknown but whose membership of `r` is a variable. No order test waits for the solve to
fix a parent.

This rule is sound: a value moves along edges unchanged, so a guard at any site on the
path proves the predicate for that value there.

**Types.** After acceptance, each `q` gets one set, `σ(q)`. A refinement `r` is in it
when either

1. a demand of `r` is reachable from `q` upward through edges not guarded for `r`, or
2. at least one source reaches `q` from below and every source that does has `r`.

So the demands of `q` are all in `σ(q)`, and otherwise `σ(q)` is the intersection of the
sets that reach it (`⊤` when none reach: a position no source reaches holds no value).

One rule, whatever the polarity of the occurrence. A demand wins because an accepted
demand means every value reaching `q` has `r`. Rule 2 is the least solution of the
edges when no demand exists (an intersection is a least upper bound here). Polarity
decides nothing at solve time. It matters for display (section 3.7) and for simplifying
schemes. An edge whose ends get `σ` values that the order does not relate is a guarded
edge, so the final typing records the guard there, as the checker does today.

Cost, stated now: a `q` that must meet a refinement none of its sources has needs a
guard at some site on every path from such a source, and a `q` below demands of `R0` and
`R1` gets both. Today the first meeting wins. This rule does not depend on order.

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
  it, whatever its polarity: the refinements it must meet, else the intersection of what reaches it.
- **In display**, a positive occurrence prints the join of its lower constants and a
  negative occurrence the meet of its upper constants, else the base. `keep` prints as
  `(bool, int) -> int`. The scheme is more exact than this text.

I considered a polarity rule at solve time (least at positive, greatest at negative) and
rejected it. A position that is both has no consistent choice, and fixing it at the
declaration loses what a caller needs (D4). `σ` depends on what reaches `q` and what `q`
must meet, and both are the same set for every occurrence.

### D6. A stacked qualifier (new in the set order)

D1 to D5 use sets of at most one refinement. In them the join of two different sets is
`{}` (their intersection), which is `⊤`, as the flat set gave, so no table above
changes. Only a stacked qualifier is new. Let `p : int^{R0,P}` (`R0 where P`) and
`q : int^{R0}`.

`t = (c, p, q) -> sink0(if c then p else q)` with `sink0 : R0 -> int`. The join result
`jr` has edges `{R0,P} ⊑ jr`, `{R0} ⊑ jr`; the call adds the demand `jr ⊑ {R0}`. The
refinement `R0` is in both sources, so the demand holds with no guard, and
`σ(jr) = {R0}`, the intersection. Today this is refused (`j2` in section 6). With
`sinki : int -> int` in place of `sink0` there is no demand, and `σ(jr)` is again the
intersection `{R0}`.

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

**The key is the set.** After slice 4 an instance, a derived codec or a boundary check
keys on the solved qualifier as a canonical sorted set, not on the slot list. The order of
a stack carries no meaning for the solver, so two permuted stacks (section 6) pick the
same instance. Before slice 4 the slot list is the key, as the wrapper stack is today.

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
on. The refusal of `cx2` is a real loss. One fix (decision 2 of section 12 rejects it:
no rule picks an atom because it has an instance): when `σ(q)` has no instance and exactly one atom at that base has one, and
every source reaching `q` is guarded for that atom, choose that atom.

## 6. Inline refinements: the boundary with the decider

**What the order holds.** One refinement per distinct meaning: a nominal one by module
and name; an inline one by `types.Equal` on the type (binder-normalised predicate). The
qualifier of a position is the set of refinements it carries over its shape. The order is
superset-is-lower, and nothing more. A stacked wrapper is a set of two, not two
qualifiers in a chain. Join is intersection and meet is union. Each refinement is an
independent two-point qualifier (the position has it or lacks it), so the whole order is
a product of two-point orders.

**What today's checker does with a stack** (probes run 2026-11-07 with `quill check`;
`P` is `v -> v > 5`, `R0 = int where n -> n > (-1)`, `sink0 : R0 -> int`,
`sinki : int -> int`, `sinkP : (int where w -> w > 0) -> int`; a probe passes a value of
the first type where the second is expected, or joins the two in an `if`):

| Probe | Today | Reading |
| --- | --- | --- |
| `int where P` into `int` (b1) | accepted | inline over a plain base reaches its base |
| `int where P` into `R0` (b2) | refused, "Check it: R0.check" | demand, no guard |
| `int where P` into `int where w > 0` (b3) | refused, "must imply" | demand, no guard |
| `R0 where P` into `R0` (p1) | refused, "R0 needs n > (-1)" | the stack does not reach its inner atom |
| `R0 where P` into `int` (p2) | refused, "R0 is a refined type" | nor its base |
| inline over inline into `int` (p3) | refused, "does not unify with int" | nor its base |
| inline over inline into the inner inline (p4) | refused, "must imply" | nor its inner atom |
| `R0` into `R0 where P` (p7, g4) | refused, "does not unify with int" | no entry from the inner atom |
| `int` literal `7` into `R0 where P` (g1) | refused, "R0 ... does not unify with int" | no entry from the base |
| join `int where P` with `int` (b4) | accepted | |
| join `int where P` with `R0` (b5) | refused, "do not unify" | |
| join `R0 where P` with `int` (j1) | accepted | disagrees with p2: the join accepts what the flow refuses |
| join `R0 where P` with `R0` (j2, j3, j5) | refused, "do not unify" | |
| join `R0 where P` with `R0 where P` into `R0` (j4) | refused, "R0 needs n > (-1)" | |

So today a stacked type is an island: it flows to nothing but itself and nothing enters
it, and a join with it disagrees with a flow. The set order (a stacked set below
its inner set below the base) is **not** an order the checker applies. It is sound, since
the stacked value carries the inner refinements by construction, and it only adds acceptances:
every row above that is refused would be accepted by the set order, except the demands
(b2, b3, p7, g1) whose source is not `≤` the demand, which stay demands with a guard.

**Counts.** In `program/`, `examples/`, `stdlib/`, `regress/` and the prelude
(`internal/syntax/core.quill`, which has no `where`), by `rg` over `*.quill`:
- `where` over a nominal refined type: **none**. Every nominal refinement has a plain
  base (`int`, `string`, `float`); `Path` (program/tasks/entry.quill:85) is an `Array<int>`
  alias and `Post`, `Pst`, `Og` are records, so `Path where`, `Post where` and
  `Pst where` (program/posts/*.quill, program/tasks/*.quill, regress/assume-layer-accepted.quill)
  sit on plain bases.
- `where` over a type variable: **2 files, both regress**:
  regress/foreign-proof-named-generic-changing-argument-rejected.quill:10 and
  regress/foreign-proof-named-generic-field-rejected.quill:10 (`value: a where x -> 0 <= 0`).
  No file in `program/`, `examples/` or `stdlib/`.
So no real program makes a stack. The checker builds one only from a generic inline
refinement used at a refined argument (probe `pick`, which printed `R0 where v -> v == v`).

**Today's inconsistency the set order removes.** The join of `R0 where P` with `int` is
accepted (j1) while the flow of `R0 where P` into `int` is refused (p2): the checker
disagrees with itself. Under the set order both hold, because `{R0,P} ⊇ {R0} ⊇ {}`.

**A variable's slot, and `a where P`.** A variable has no slot of its own: the slot of its
position is the slot of what it is bound to, read through the binding as `Resolve` reads
the shape. `a where P` is the node of shape `a` whose slot is the slot of `a` plus `P`.
When `a` binds to `int^{R0}` the node reads `int^{R0,P}`, which is what instantiation
builds today (`mapType` substitutes and the stack then exists). No parent is stored, so
nothing depends on a slot the solve has not fixed: the edge `(q_a ∪ {P}) ⊑ y` asks, for
each refinement `r` of `y`, nothing when `r` is `P` and "`q_a` has `r`" otherwise. Each
refinement is its own two-point problem (section 3.4).

**Unify in slice 2 needs no new rule here.** The probe `id : (x: a where v -> v > 5) -> a`
called with `p : int where v -> v > 5` is refused today and leaves `a` unbound. It
follows from the order of `unify` (section 3.1, step 6): two inline refinements unify
only when `Equal`, which binds nothing, and `a` against `int` is not equal. A slot that
copies that order gives the same answer.

**What slices 4 and 6 change.** Slice 4: a variable's slot becomes a qualifier variable
`q`, so `a where P` is `q_a ∪ {P}`, and `Unify` stops reading slots. Slice 6: a scheme
keeps `q_a ∪ {P}` as it keeps its other slots, and `Instantiate` copies it with them, so
each use fixes its own `q`. Two regress files use `a where P`; no real program does.

**Guards on a stacked qualifier.** One definition serves every case (section 3.3): the
guard for an edge proves the predicate of each refinement the upper end has and the lower
end lacks, and the decider takes their conjunction. A demand for `{R0,P}` from `{}`
proves `R0`'s predicate and `P`; from `{R0}` it proves `P` only. Today no flow reaches a
stacked type (g1 to g5 are refused before the decider runs), so slice 3's guard tests
carry the first check that the decider accepts a conjunction.

**Costs of the set order, stated.**
- *Two nominal refinements over one base* have the meet `{R1,R2}`. That changes one
  refused program: the join is accepted (decision 7).
- *Nominal stays nominal.* `R0` is the element `R0`, found by module and name. A value
  enters `{R0}` from a position that lacks it only by `R0.check`, a derived Decode or a
  proof (section 3.3), as today. An inline predicate equal to `R0`'s is a different
  element.
- *Permuted stacks.* `(int where Q) where P` and `(int where P) where Q` are two
  different stacks that `Equal` and `Unify` refuse today, and slice 2 keeps refusing
  them, because the slot is the stack in order. After slice 4 the solver orders them as
  equal, as the same set. Reaching either needs a generic `a where P` bound to an inline
  type; no program in the repository does.
- *Nominal over nominal* (`type R2 = R0 where …`) is the set `{R2,R0}`. No program in the
  repository declares one.

**What stays the decider's job.** Everything that needs a value: a base value entering a
nominal atom; one atom entering a different atom; `v` against an inline `b => P`, which
is "does `v => P` follow from the facts"
([design.md#implication](design.md#implication), `inlineImplied`); a proof `Proof<P>`;
the `assume` escape (`takeAsStated`). In this design each is a guard on an edge (section
3.3). Implication is between predicates, not atoms, so the order has no way to see it.
Where `P ⇒ Q` holds and `P ≠ Q`, the edge `P ⊑ Q` is a demand, and the guard at its site
is the decider's proof of `Q` over the value expression with the facts in hand at that
site. A guard sees exactly the site snapshot (section 3.3). It sees no fact about the
value's own refinements unless the checker already put one in the snapshot. The checker
puts one there for a parameter whose type is a refinement, nominal or inline (decision 8;
`refinedParameterFacts`, through `refinementFacts`).

**How a value enters a nominal refinement (decision 8).** A value enters a named refined
type `R` by a proof of `R`'s condition over the value expression, from the facts in hand,
whatever the value's own type is. This is what
design.md#refined-types-are-nominal states ("where the decider proves the predicate at
that point"). The checker (`flowValue`, checker.go:866-881, and `refinementHolds`) did
not follow it for an inline-typed value: it added a second condition, that the actual
type be a `Refined` or unify with `R`'s base, and its `refinementFacts` read
`types.Refined` only, so an inline-refined parameter gave no fact. Probed 2026-11-07 with
`sink0 : R0 -> int` and `p : int where v -> v > 5`:
- `u = p -> sink0(p)` was refused, "R0 needs n > (-1). Check it" (probe b2): no fact.
- `t = p -> if p > 5 then sink0(p) else 0` was refused, "an inline refinement does not
  unify with int": the proof held and the second condition failed.
The user decided that the design text wins: both `t` and `u` are accepted, and an
inline-refined parameter's condition is a fact. The checker is fixed first (ts-b04c7f), so
slice 2 copies the corrected behaviour, and the rows of the probe table above that show
these refusals (b2, p7, g1 to g5) describe the checker before that fix. The set order
meets a demand by the proof alone, as the decision says.

**Nested refinements.** The qualifier is on a node, not a wrapper. A `Range`
(`{start: int, end: int} where …`) has an atom on the record node and its own slot on
each field. Widening `Range` to its base record changes the node's slot only. A refined
type inside a type argument takes the edge of that argument's declared variance: covariant
for `Array` and tuples, both edges for `Ref`, `Map` and a parameter with no declaration.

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
| `Slotted` node (slice 2); wrapping the positions a flow touches, shape unify that ignores members (slice 4) | 300 |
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
position the two sides have mutual edges, and the solver merges them into one component (section 3.2), which is correct.

## 8. Does anything that checks today fail to check?

**Claim A, acceptance (proved on paper below; not mechanised).** If today's checker
accepts a program, v2 accepts it, with one exception class: a type-directed step whose
result differs (section 5).

Let τ be the final types today's checker assigns to every position of an accepted
program. Shapes: today's unification implies shape unification, so v2's shapes unify.
Where today formed a union because two types did not unify, the shapes did not unify
either, and v2 forms the same union. For each flow site:

1. If τ orders the two ends (the upper end's set of refinements is within the lower
   end's: equal, or an atom against `⊤`; the order adds stacked sets against their
   members, which today's flows never use), the edge holds in τ.
2. Otherwise today proved a demand at that site, with the facts and value v2 saved. The
   edge is guarded for the atom `τ(upper)` there, and the decider gives the same answer
   on the same inputs.

Now take a refinement `r`, a demand edge `q ⊑ d` with `r` in `τ(d)`, and a path from a
source `c` that lacks `r`. Each edge on the path is of kind 1 or 2. If all were kind 1, τ
would give `c ⊑ … ⊑ d`, so `c` holds every refinement of `τ(d)`, `r` among them: a
contradiction. So some edge is of kind 2. Take the **last** one. After it, every edge is
kind 1, so `r` is in `τ` of its upper end. Today's guard at that site proved the
predicate of every refinement of the expected type that the value lacked, so the edge is
guarded for `r`. The search does not cross it, so the path does not count. By the rule
of section 3.4, the demand is met. ∎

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
D4, D6 and every stacked flow or join that the set order relates (section 6: p1 to p4, and
the joins b5, j2, j3, j4, j5), any chain that today binds an unknown to an atom early and then sees a base
value, an `Array<R1>` passed as `Array<int>` (decision 9), and a `Ref` or `Map` cell made
from a refined value and passed as the plain cell (slice 5). This is the intent. Decision 1 covers `a1` and decision 6 the stacked growth; `a1` is new because it
accepts a call whose result is an atom through a generic function.

## 9. Variance, and which hand rules stay

| Position | Variance | Edge |
| --- | --- | --- |
| Function result | covariant | `actual ⊑ expected` |
| Function parameter | contravariant | `expected ⊑ actual` |
| Closed record field, tuple element | covariant | `actual ⊑ expected` |
| `Effect` success `A` | covariant | `actual ⊑ expected` |
| Type argument | the parameter's declared variance (`Array` and tuples covariant; `Ref`, `Map` and an undeclared parameter invariant) | covariant: `actual ⊑ expected`; invariant: both edges |
| Open record row entry | invariant | both edges |
| `Effect` R and E | rows | rows unify as now; qualifiers inside entries by the entry's variance |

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

**Slice 2: positions with slots, no behaviour.** Replace the `Refined` and `Inline`
wrappers by one node, `Slotted{Members, Base}`: the refinements a position carries,
outermost first, over a base shape (a stack of wrappers becomes one list; a position with
no refinement has no node, and an empty slot is `⊤`). `Unify` keeps its present order and
reads the outermost member as the wrapper it replaces (section 3.1 lists the order, with
line numbers); nothing differs, and no rule is added. A variable has no slot of its own,
and `a where P` is a `Slotted` over `a` with the member `P` (section 6). Callers read a
`Slotted` through `NamedOuter` and `WhereOuter`, which return the outermost member and what
it refines. Slice 4 relaxes the member
rules of `Unify` and wraps the positions a flow touches. Gate: the whole suite unchanged,
and `BenchmarkCheckCorpus` (ts-e6b9d2) within noise. This slice carries the speed
question; if the benchmark moves, stop and report.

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
It also flips `regress/refined-array-invariant-rejected`, whose outcome becomes accepted
(`Array<R1>` passes as `Array<int>`, decision 9), and it changes
[design.md#refined-types-are-nominal](design.md#refined-types-are-nominal) in the same
slice: "never into a type argument" becomes "into a type argument declared covariant".
Done 2026-11-07. Every flow goes through `Unifier.Subtype`: the shapes unify, expected
first, with the slots left out, and each variable bound on the way takes fresh slots
copied from the other side, so an unknown takes edges and not a binding. An edge between
two constants is decided at its own site by the guard the solver uses (`holds`). The
unknown branch of `flowValue`, the widening path and the hand rule that let an assumed
binding's gap through are deleted. Three regress outcomes flip to accepted:
`refined-array-covariant-accepted` (decision 9), and `refine-bound-bool-map-accepted`
and `refine-bound-bool-ref-accepted`, where the cell of `Ref.new(v)` or `Map.new(())` with
`v` refined is an unknown that takes no refinement, so the cell is a plain `Ref<bool>`.
Two results differ from the text above. The dead-branch program
(`refined-dead-branch-demand-proved-accepted`) is accepted: its applied lambda types
the branch value from its argument, so no type depends on the branch, and the branch fact
proves the demand. And `cx` and `cx2` of section 5 change here, not in slice 7: `cx`
uses `Tag<int>` for both calls, and `cx2` is refused
(`protocol-unknown-takes-no-refinement-rejected`), as section 5 predicts for v2. The
audit of the `c.unify` calls (31 remain) is not done. A match reads its scrutinee through
an unsolved qualifier variable to the shape under it (`refined-match-on-unsolved-slot-accepted`):
slice 4 gave a joined result such a variable, slice 5 gives one to every unknown a refined
value flows into, and the re-judge of the fourth run's findings refused 93 inputs (S3)
until the match read through it.

**Slice 6: schemes.** Kept edges at generalisation, copied at `Instantiate`. Acceptance:
D4 with `a1` and `a2`. Gate: `program/**` and `examples/**` check as before; the
`hover` and `inspect` output for a scheme with kept edges is the coalesced form.

**Slice 7: type-directed steps after the solve.** Protocols, derived codecs and the
emitter read `σ`. Acceptance: the probes of section 5, with `cx2` refused (section 12).
Conformance: `runtime/conformance/cases.json` unchanged.

**Slice 8: the generator.** `internal/gen/validate.go:132-141` requires each `if` branch
to equal the wanted type, and `mutate.go:301` calls a position fixed on that basis. The
judgement must model, in order: the union join (ts-92f276); a type that does not depend on
reachability (ts-7d8f60); function variance; and edges: shapes first, then the order of the base
by the rules of sections 3 and 6. Acceptance: `TestRejudge` over the fourth run's
findings gives no completeness gap of either shape.

## 11. Risks

- **Speed.** ts-e6b9d2 measures about 40 ms on a 100-node generated program, with
  `Resolve` and `mapType` the hot spots. Slice 2 replaced the two wrappers by one
  `Slotted` node and added no field to any other node, so a position with no refinement
  costs what it cost. Measured on 2026-11-07 by instruction count, which a shared
  machine does not disturb: the checker test binary, `BenchmarkCheckCorpus` 5 times at
  `-test.cpu 1`, 12 runs of each binary (`hyperfine -N`), base is the commit before
  slice 2.

  | binary | instructions, mean | min | max |
  | ------ | ------------------ | --- | --- |
  | base   | 28.436e9           | 28.325e9 | 28.506e9 |
  | change | 28.439e9           | 28.409e9 | 28.490e9 |

  The change is +0.01% in the mean, inside the 2% gate and inside the spread of the base.
  Wall time and user time were too noisy to use. Slice 4 wraps the positions a flow
  touches, so its cost is one `Slotted` per touched position and one `Instantiate` copy of
  kept edges; slice 4 measures that.
  Slice 4 measured the same way (2026-11-07, base is the commit before slice 4, 12 runs of
  each binary, instructions): base 28.458e9 (28.406e9 to 28.516e9), change 28.533e9
  (28.492e9 to 28.587e9), +0.27%. A first build of slice 4 measured +2.1%, over the gate:
  every join and every lifted flow took the slots out of both types, which copies them. A
  join or flow of two types that hold no slot now unifies them as they are
  (`HoldsSlot`), and the copy is made only when one has a slot.
  Slice 5 measured the same way (base is the commit before slice 5): base 28.539e9
  (28.511e9 to 28.572e9), change 28.637e9 (28.607e9 to 28.683e9), +0.34%.
- **Size.** About 2,100 lines. The type representation change (slice 2) is done: it touched 39
  `Refined` and 65 `Inline` uses, found by the build. This is the cost of "every construct".
- **Principal types.** Within the set order the scheme with its edges is principal in the
  sense of Simple-sub: it is the most general constraint set. The display type is not.
  A `q` in a protocol predicate is not generalised (section 3.5), which gives up
  principality for dispatching positions.
- **Dispatch changes** (section 8, claim B).
- **Fixed after the solve.** For a `q` with demands of refinements no source has, `σ` is
  the demands, and each needs a guard at some site (section 3.4). A program that today
  passes one value to two different refined parameters through an unknown relies on
  guards at both sites.
- **Set size.** A slot is a short sorted list of refinements; nearly every position holds
  none, and the stacked case holds two. Equality and the order test are linear in that
  length. Slice 2's benchmark measures the field and the list; slice 4 measures a `q`
  per inferred position.
- **Unread sources.** Claims from MLsub, Fuh and Mishra, and Liquid Types are second-hand
  or absent.

## 12. Decisions

Decisions 1, 2, 4, 6, 7 and 9 were put to the user on 2026-11-07 (1, 2 and 4 recorded on ts-aa849a, 6 and 7 on ts-ed09e4, 9 on ts-541c31).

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
6. Put to the user, 2026-11-07 (asked by the coordinator, recorded on ts-ed09e4): a
   stacked refinement (`R0 where P`) is used wherever `R0` or its base is expected. The
   qualifier of a position is a set of refinements ordered by superset (sections 3.3,
   3.4, 6). The growth of the accepted set that this brings (stacked flows and joins
   refused today, section 6) is accepted, and decision 1 covers it.
7. Put to the user, 2026-11-07 (asked by the coordinator, recorded on ts-ed09e4), decided:
   the meet of two different nominal refinements over one base is their union, a
   position that needs both `R0` and `R1`. A function that takes `R0` and a function that
   takes `R1` join to a function that takes a value proved to be both, and the call that
   passes such a value is accepted (regress/function-join-parameter-two-atoms-accepted
   from slice 4; before it, the join was refused with "has no tag at run time"). The
   join itself is what changes: regress/function-join-parameter-two-atoms-rejected stays
   refused, with a new message, because its annotation `R0 -> int` asks the joined
   function to take every `R0`, and an `R0` lacks `R1`. The step is sound, since the argument is proved both, and it needs no rule that
   names two nominal refinements.
   Coordinator rulings, not put to the user: `Unify` keeps today's order in slice 2
   (section 3.1). A position's slot is the `Slotted` node around it, one wrapper node
   holding the refinement list, and a position with no refinement has no node. A field on
   every node was rejected: it leaves the 255 type switches on `Var`, `Apply`, `Func` and
   the other node kinds compiling while they match a refined node as a bare shape, which
   no build or test finds. One wrapper node is checked by the compiler (the 113 uses),
   deletes two types and the nesting, and adds one concept. From slice 4 a position a flow
   touches is wrapped, with members that are constants plus at most one reference to a
   qualifier variable; a position no flow touches stays unwrapped. Decision 4's text for
   slice 2 changed as stated in section 10. Decisions 2, 3 and 5 keep their meaning.
8. Put to the user, 2026-11-07 (asked by the coordinator, recorded on ts-ed09e4), decided:
   the design text wins. A value enters a named refined type by a proof of its condition
   whatever its own type is, and an inline-refined parameter's condition is a fact, so
   programs `t` and `u` of section 6 are accepted. The checker is fixed first, in
   ts-b04c7f, so slice 2 copies the corrected behaviour. The set order needs no rule for
   it: a demand for `R0` is met by the proof alone.
9. Put to the user, 2026-11-07 (asked by the coordinator, recorded on ts-541c31), decided:
   a type argument's declared variance decides its edge, for every refinement. `Array` and
   tuples are covariant, so `Array<R1>` passes as `Array<int>`; `Ref`, `Map` and a
   parameter with no declaration are invariant. Today a named refinement is invariant
   inside `Array` (regress `refined-array-invariant-rejected`) while an inline one widens
   there; the set order has one variance per position, so that split has no place.
   That case flips to accepted in slice 5 (`refined-array-covariant-accepted`), and
   `design.md#refined-types-are-nominal` changes in that slice. A solver test pins it
   (`TestSolverCovariantConstructorArgumentWidens`).
