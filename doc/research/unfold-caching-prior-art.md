# Prior art: limiting, caching and reusing function unfolding

Research date: 2026-10-10. This file answers the open question in
[unfold-sharing.md](unfold-sharing.md#evidence): does a published verifier reuse unfolded
definitions across proof obligations the way the proposed decision-list cache does? It changes
no design. Terms:

- **Unfolding**: replacing a call `f(args)` by the body of `f` with the arguments
  substituted.
- **Fuel**: a counter that caps how many times a verifier may unfold recursive calls.
- **Obligation** (Quill: *demand*): one fact the checker must prove.
- **E-matching trigger**: a pattern that tells an SMT solver when to instantiate a quantified
  axiom. The solver instantiates the axiom each time a term matching the pattern appears.
- **Decision list**: Quill's proposal. The ordered queries an unfolding walk asked of the
  known facts, each with its answer.

Every source below is the owner's paper, manual, or a file at a named commit. Commits were
cloned on 2026-10-10 into `/tmp/claude-1000/-home-dan-build-quill/unfold-research/`. Code was
read, never run. A claim about what code does is my reading of it, and is marked as such.

## Short answer

No system found does what the proposal does. None keys a stored unfolding by the answers the
known facts gave to the unfolding's own queries. The closest mechanism is in Liquid Haskell's
PLE (Proof by Logical Evaluation) engine: it unfolds once at the shared fact prefix of many
obligations and caches guard decisions by guard expression, which is sound only because facts
grow monotonically down its constraint trie. Lean's `simp` cache is the closest in spirit: the
key is the term alone, and the whole cache is dropped when the facts change. Other systems
bound unfolding with fuel or step caps (Dafny, F\*, Verus, Why3, Z3) and cache only ground
evaluation (Verus `compute`) or whole-configuration normal forms (F\*). No system reports a
measured speedup for reusing unfoldings across obligations.

## Liquid Haskell: PLE

**What PLE is.** PLE unfolds each function application in an obligation's hypotheses and goal,
using the definition's cases ("guard normal form": guard `p_i` implies `f(x) = b_i`). A case is
used when the SMT solver proves its guard under the hypotheses. It repeats until the goal is
proved or no new unfolding is enabled. Source: Vazou et al., *Refinement Reflection*, POPL
2018, Sections 2.4 and 6.1, Figure 9
([arXiv:1711.03842](https://arxiv.org/abs/1711.03842),
[doi:10.1145/3158141](https://doi.org/10.1145/3158141)).

1. **Unit.** In the paper, one application term inside one obligation. `Unfold` is run on the
   whole hypothesis set each round, and `PLE(Psi, Phi, p)` is run per obligation (Figure 9).
   In the implementation, the unit is an application candidate at a node of a trie of
   obligations (below).
2. **Key and fact dependence.** The paper has no cache. Guard enabledness is asked of the
   solver under the current hypotheses (`SmtValid(Phi, p_i)`), so every decision depends on
   the facts. In the implementation
   ([`PLE.hs`](https://github.com/ucsd-progsys/liquid-fixpoint/blob/684d0829c19fbee83b892c9f5e20c2598897297c/src/Language/Fixpoint/Solver/PLE.hs),
   liquid-fixpoint commit 684d082) there are two reuse mechanisms.
   - **Prefix sharing.** `mkCTrie` indexes obligations by their ordered binder environments.
     Its comment says the trie lets one "unfold everything in 1, 2, and 3 once (instead of
     twice)". `loopT` and `loopB` carry the accumulated equalities (`icEquals`) down the
     trie, and `ple1` adds only equalities not already known (comment at `ple1`: "new
     equalities only"). The key is the shared environment prefix, not the call.
   - **Guard-decision cache.** `isValidCached` stores, per guard expression, whether the guard
     or its negation was valid (`evSMTCache`). The key is the guard expression alone. It
     does not store "undecided" answers, and it skips storing when the guard mentions a
     lambda-bound variable. By my reading, the cache state travels from a trie node to its
     descendants, not to siblings. A descendant's facts include its ancestor's, so an
     answer found at the ancestor still holds. The key can ignore the facts only because of
     that order.
3. **Soundness.** For the paper's algorithm: Theorem 6.2 (soundness) says PLE only adds
   instances of definitions and treats applications as uninterpreted. Lemmas 6.3 and 6.4
   (monotonicity, fixpoint) say the unfolded set only grows and stops once it repeats. These
   give an order-independent result for the uncapped algorithm. Termination (Theorem 6.16)
   needs a "transparent" environment. The implementation's caches have no separate proof in
   any source I read.
4. **Measured.** Table 1 of the POPL paper compares verification with and without PLE search:
   total 148.76 s without, 150.88 s with, and SMT queries 1,626 versus 4,068. It measures the
   cost of PLE against hand-written proofs (proof lines fall from 1,524 to 638). It does not
   measure any cache. None found for the prefix trie or the guard cache: I read the
   liquid-fixpoint `CHANGES.md` and `README.md` for them, and searched the web for
   "incremental PLE" and PLE performance. I found no paper or note with a number.

**Fuel in PLE.** liquid-fixpoint has an optional per-function fuel (`--fuel N`, "Maximum PLE
fuel (unfold depth)", default none) in
[`Config.hs`](https://github.com/ucsd-progsys/liquid-fixpoint/blob/684d0829c19fbee83b892c9f5e20c2598897297c/src/Language/Fixpoint/Types/Config.hs)
and `useFuel`/`checkFuel` in `PLE.hs`. The paper's PLE has no fuel.

**Same walk as Quill.** `evalApp` substitutes the arguments into the definition body
(`substEq`), then evaluates its `if`s (`evalIte`). When a guard is undecided, it records a
"pending unfolding" instead of unfolding (`evPendingUnfoldings`, used only if
`--ple-with-undecided-guards` is set). This is the same shape as Quill's walk that stops and
reports a discovered condition. The walk is re-run each round for each candidate; I did not
find a cache of its result by call.

**REST.** Grannan, Vazou, Darulova and Summers add term rewriting to this engine
([arXiv:2202.05872](https://arxiv.org/abs/2202.05872)). The code keeps an `ExploredTerms`
structure in the evaluation state to skip rewrite paths already explored. The abstract does
not mention caching, and I did not read the paper body for it. It is a search deduplication
inside one obligation's rewrite search, not reuse across obligations. UNVERIFIED beyond the
code comment.

## Dafny

Dafny's manual says `{:fuel functionName,lowFuel,highFuel}` sets "how many times the verifier
is permitted to unfold" a function. The default for recursive functions is 1,2. More fuel
"may also increase verification time". Fuel 0,0 is "similar to making the definition
opaque, except when used with all literal arguments"
([`Attributes.md`](https://github.com/dafny-lang/dafny/blob/5f717bf447b19d38cad1b69b1bf9a9f102feccfb/docs/DafnyRef/Attributes.md),
section 11.2.8, Dafny commit 5f717bf).

1. **Unit.** A function symbol, per assertion. Every function gets a first parameter of sort
   fuel, written in unary (`$LS($LS($LZ))` is fuel two). An axiom gives a recursive call the
   caller's fuel minus one. Inside an `assert`, calls get fuel of at least 2. The assumption
   that follows a proved assertion gets fuel 1. `{:opaque}` makes two unconstrained fuel
   constants, so the function stays uninterpreted until `reveal` raises them
   ([`Boogie.md`](https://github.com/dafny-lang/dafny/blob/5f717bf447b19d38cad1b69b1bf9a9f102feccfb/docs/Compilation/Boogie.md),
   lines 9 to 20). The FAQ says the same in plain words and suggests a helper function with a
   decreasing `nat` argument to let the caller pick depth
   ([FAQ](https://dafny.org/dafny/HowToFAQ/FAQFunctionUnroll)).
2. **Cache key.** None for unfolding. Fuel is a term in the SMT problem, so it does not
   depend on the facts. Unfolding itself is done by the solver's e-matching of the fuel
   axioms, and I did not find Dafny documentation of any cache there. Dafny has a separate
   verification-result cache (option `/verifySnapshots:<n>` in
   [`Options.txt`](https://github.com/dafny-lang/dafny/blob/5f717bf447b19d38cad1b69b1bf9a9f102feccfb/docs/DafnyRef/Options.txt),
   "verification result caching", levels 0 to 3). Its unit is a whole method or function
   verification across program edits, not an unfolding.
3. **Soundness.** By construction. Fuel only withholds axiom instances, so fewer facts are
   derivable. A low fuel can make a true goal fail (incompleteness), never a false goal pass.
   I found no written argument beyond the encoding.
4. **Measured.** None found. The manual and FAQ say more fuel costs time and give no number.

"Function-by-example" is not a Dafny feature I could find. I searched the reference manual
index and the repository docs for it. Dafny has function-by-method, which is a different
feature (a compiled body for a spec function).

## F\*

1. **Unit.** All recursive functions in scope, per SMT query. Each recursive function gets a
   second, fuel-instrumented symbol. An equation with pattern
   `f_fuel_instrumented (SFuel u) x` unfolds one step and peels one `SFuel`. A fuel-irrelevance
   axiom and a correspondence axiom tie it to `MaxFuel`. `--initial_fuel n` and `--max_fuel m`
   bound `MaxFuel`. F\* retries a failed query with larger values from `n` up to `m`.
   `--fuel n` sets both. Datatype inversion has a separate counter, `ifuel`
   ([book chapter, "Recursive functions and fuel"](https://github.com/FStarLang/FStar/blob/334c989ed27b617e694e1d7db35c242735ecceac/doc/book/PoP-in-FStar/book/under_the_hood/uth_smt.rst),
   lines 496 to 612, F\* commit 334c989). The attribute `[@@"opaque_to_smt"]` hides a
   definition from the solver (same file, line 1613).
2. **Cache key.** For SMT unfolding, none found: each fuel value is a fresh query, so work is
   not shared across fuel retries or obligations at F\*'s level. F\* has a separate cache in
   its normaliser (`norm`, which reduces terms in the type checker). It memoises the normal
   form of environment variables for call-by-need. The memo is reused only when the
   configuration is unchanged, compared by physical equality of the config object, with
   separate cells for strong, weak and weak-head modes. The comment gives the reason: a normalisation request
   can widen the allowed reduction steps, so a memo made inside the request is invalid
   outside it (GitHub issues 2155 and 4394 are named in the comment)
   ([`FStarC.TypeChecker.Normalize.fst`](https://github.com/FStarLang/FStar/blob/334c989ed27b617e694e1d7db35c242735ecceac/src/typechecker/FStarC.TypeChecker.Normalize.fst),
   lines 401 to 445 and 517 to 520). So the key does depend on "what reductions are allowed",
   which plays the role of Quill's facts, but as one whole-config value, not as a list of
   individual decisions.
3. **Soundness.** For fuel: by construction, as in Dafny. For the memo: by the config check
   above. The comment records a past bug where a memo outlived its config.
4. **Measured.** None found. The book says fuel above 2 greatly enlarges the solver search
   space and gives no number.

## Verus

1. **Unit.** A spec function, per proof. `reveal_with_fuel(f, n)` sets how many times a
   recursive function unfolds. The default fuel is 1. The manual states the reason: fuel
   limiting is "necessary to avoid trigger loops" (a trigger loop, also called a matching
   loop, is an axiom whose instance creates a new trigger term, forever)
   ([reveal and fuel reference](https://github.com/verus-lang/verus/blob/65a3c3fc2fbbb93151b0c25ee824a183926b8bb6/source/docs/guide/src/reference-reveal-hide.md),
   [matching loops](https://github.com/verus-lang/verus/blob/65a3c3fc2fbbb93151b0c25ee824a183926b8bb6/source/docs/guide/src/multitriggers.md),
   Verus commit 65a3c3f). Unfolding is an axiom `forall x. f(x) == body`, made visible by
   `reveal` and hidden by `hide` or `#[verifier::opaque]`. Verus rejects some trigger choices
   that could loop. `broadcast` lemmas add ambient quantified facts and need triggers.
2. **Cache key.** The SMT path has none found. Verus's `assert ... by (compute)` is an
   interpreter that evaluates calls on known values. It has a call cache keyed by (function,
   type arguments, value arguments) with no facts, because it only evaluates ground terms. The
   cache is off by default. A function opts in with `#[verifier::memoize]`
   ([`interpreter.rs`](https://github.com/verus-lang/verus/blob/65a3c3fc2fbbb93151b0c25ee824a183926b8bb6/source/vir/src/interpreter.rs),
   cache fields and `lookup_call` at lines 126 to 181, use at line 1777). By my reading, a
   cache hit returns the stored result without adding to the iteration count that bounds the
   run (`max_iterations`), so the cache changes the budget a run spends.
3. **Soundness.** Fuel: by construction. Compute cache: a call on equal ground arguments has
   one result, so no new argument is needed.
4. **Measured.** The compute guide says "Experiments showed this typically hurts
   performance, since it entails traversing the (large) AST nodes representing the
   arguments", and that some examples such as naive Fibonacci need it to finish
   ([guide](https://github.com/verus-lang/verus/blob/65a3c3fc2fbbb93151b0c25ee824a183926b8bb6/source/docs/guide/src/assert_by_compute.md),
   lines 100 to 105). No number. This is the only first-party report found on the cost of
   making cache keys for unfolding, and it matches the "before the cost of making keys" caveat
   in unfold-sharing.md.

## Why3

1. **Unit.** The `compute` transformation unfolds definitions, including recursive ones,
   unless `compute nodef` is used (then only symbols with the `rewrite_def` meta unfold). Its
   step count is capped by the `compute_max_steps` meta, default 1000. On reaching the cap it
   warns and returns the partly reduced goal
   ([`technical.rst`](https://gitlab.inria.fr/why3/why3/-/blob/11c8b2578cfeee305565319ffe0893d0e21cc847/doc/technical.rst),
   lines 313 to 376, Why3 commit 11c8b25). This is the same kind of cap as Quill's 128 steps.
   A cap changes which goals reach the provers. The `inline_goal` and `unfold` transformations
   unfold on request.
2. **Cache key.** None found. I searched the reduction engine
   (`src/transform/reduction_engine.ml`) for cache or memo structures and found none.
   Why3 caches prover results by goal shape in its session files, which is a different unit.
3. **Soundness.** By construction (the transformation rewrites by definitions).
4. **Measured.** None found.

## Z3 recursive functions and Leon

Z3's built-in recursive function support compiles each definition into cases
`A_f_i => f(x) = rhs_i` with guard definitions `A_f_i <=> guard_i`. A call is unfolded when its
case literal becomes true. Termination comes from iterative deepening on the unfold depth. At
the global cap, Z3 reports UNKNOWN. The depth cap produces a conflict clause over the case
literals true on the current trail
([`design_recfuns.md`](https://github.com/Z3Prover/z3/blob/2d08bfcad30cabb7b2819dd2f4c47b7bbf4c377f/doc/design_recfuns.md),
Z3 commit 2d08bfc). The design is inspired by Suter, Köksal and Kuncak
([*Satisfiability Modulo Recursive Programs*, SAS 2011, doi:10.1007/978-3-642-23702-7_23](https://doi.org/10.1007/978-3-642-23702-7_23);
I read the abstract page only, not the full text).

1. **Unit.** A call, with a global depth counter per branch.
2. **Cache key.** The learned conflict clause is keyed by the set of case literals true when
   the cap was hit, which is a record of decisions, not of the whole fact set. It is the
   nearest relative of a decision list, but it prunes a search, it does not store an
   unfolding. This is the only place I found a stored fact keyed by decisions.
3. **Soundness.** Depth-limited unfolding can answer UNKNOWN, never a wrong answer, per the
   design note's stated termination scheme.
4. **Measured.** The note lists "should be very fast and lightweight" as an expected benefit
   with no number.

## Lean 4, Coq, Agda (short)

Lean 4 has two caches that matter here (Lean commit b8182f6, read from the master branch):

- `whnf` (reduce to weak head normal form) keeps a cache keyed by the expression and the
  configuration. It is used only for closed terms with no free local variables or
  metavariables, and not when a custom unfold predicate is set
  ([`WHNF.lean`](https://github.com/leanprover/lean4/blob/b8182f6428135d8de524313001fffe7434bfacad/src/Lean/Meta/WHNF.lean),
  lines 1039 to 1075). Terms with no local variables cannot depend on local facts, so the
  key can ignore facts.
- `simp` keeps a cache from term to result (`Simp.Cache`). A result may opt out with
  `Result.cache := false` when it depends on the parent term. When `simp` is allowed to use
  local hypotheses as lemmas (`contextual` mode) or the discharger is not "well behaved", the
  cache is replaced by a fresh one (`withNewLemmas` calls `withFreshCache`). The comment on
  `Cache` says results are discarded after a discharge
  ([`Types.lean`](https://github.com/leanprover/lean4/blob/b8182f6428135d8de524313001fffe7434bfacad/src/Lean/Meta/Tactic/Simp/Types.lean),
  lines 56 and 74 to 115;
  [`Main.lean`](https://github.com/leanprover/lean4/blob/b8182f6428135d8de524313001fffe7434bfacad/src/Lean/Meta/Tactic/Simp/Main.lean),
  lines 268 to 284 and 672 to 674). Here the key is the term, soundness comes from
  invalidating on any change of the usable facts, and the invalidation is whole-cache.
  Measured gain: none found in these files.

Coq (`cbv`, `lazy`, `cbn`, `simpl`) and Agda: not searched. I did not read their sources, so I
make no claim about them.

## Comparison

| System | Unit limited or cached | Key depends on facts? | Soundness | Measured gain |
|---|---|---|---|---|
| Liquid Haskell PLE (paper) | application term per obligation | no cache; guard checks use the facts | proved: soundness, fixpoint, termination (POPL 2018, 6.1 to 6.3) | none for caching; PLE vs hand proofs: 148.76 s vs 150.88 s total |
| Liquid Haskell PLE (code) | equalities per trie node; guard decision per guard expression | key ignores facts; valid because facts only grow down the trie (my reading) | no separate argument found | none found |
| Dafny | function symbol, fuel per assert | no (fuel is a term, not a cache) | by construction | none found |
| F\* SMT | all recursive functions per query, fuel | no | by construction | none found |
| F\* normaliser | closure of (env, term) | depends on the whole reduction config, by physical equality | config check; past bug (issue 2155) | none found |
| Verus | spec function, fuel; compute cache per (function, args) | no (SMT path); no facts (compute path) | by construction; ground equality | "typically hurts performance", no number |
| Why3 | steps per `compute` call (default 1000) | no cache found | by construction | none found |
| Z3 recfun | call depth; conflict clause over case literals | clause keyed by decisions, not facts | UNKNOWN at cap, never wrong | none found |
| Lean `whnf` | closed term | no, because closed terms have no local facts | by construction | none found |
| Lean `simp` | term to result | no key; cache dropped when usable facts change | invalidate on change; per-result opt-out | none found |
| **Quill proposal** | (definition, call) with decision list | validated by the answers the facts give | argued: walk is a function of definition, arguments, answers | not built: 2.4% of unfoldings repeat across demands (unfold-sharing.md) |

## Pitfalls to design around

1. **A capped result is not reusable as it stands.** Why3 returns a partly reduced goal at its
   cap, and Quill's 128-step cap leaves calls opaque. A cap stops the walk at a point set by
   the budget left on entry, so a stored result from a capped walk answers only for that
   budget. Store only walks that finished within the cap, and reuse one only if the budget
   left now is at least the stored steps. Otherwise run the walk again. This is my
   inference, not a published finding.
2. **Stale memo after the allowed work changes.** F\* recorded a bug in which a memo made
   under a wider set of allowed reductions was used outside it
   (`Normalize.fst`, issue 2155). Quill's analogue is any input to the walk besides the
   definition, the arguments and the decision answers. unfold-sharing.md already names two:
   the `discovered` output and the closure state later rounds read. A hit must reproduce both.
3. **Order dependence.** PLE's guard cache is correct only because a node's facts include its
   ancestors'. A cache keyed without facts and shared between unrelated obligations has no
   such guarantee. Lean avoids the question by dropping the cache when usable facts change.
   A decision-list check avoids it, since each hit is re-validated against the current facts.
   The remaining order effect is which entry a replacement overwrites: keep results the same
   whichever demand ran first (unfold-sharing.md acceptance step 1 tests this).
4. **Budget drift.** Verus's compute cache hit adds no iterations, so a cached run spends less
   budget. If a hit does not charge the stored steps, proofs that failed by cap in a cold run
   can pass in a warm one, and results depend on proof order. Charging the stored steps, as
   proposed, removes this.
5. **Incompleteness from caps is built in.** Fuel and step caps (Dafny, F\*, Verus, Why3, Z3)
   make results depend on the cap. Reusing unfoldings must not move that line. Quill's
   byte-for-byte same-diagnostics test covers this.
6. **Cost of keys.** Verus found that hashing large argument terms made its cache a net loss
   by default. Quill's `structuralExprKey` has the same cost shape, so measure it before
   tuning anything else.
7. **Trigger loops and fuel on the SMT side do not apply.** Quill unfolds by evaluation, not
   by instantiating quantified axioms, so e-matching loops cannot occur. The matching-loop
   literature is relevant only as precedent for why a cap is needed.

## What this means for the Quill proposal

**Has precedent.**

- Capping unfolding by a counter: Dafny, F\*, Verus, Z3, Why3 (`compute_max_steps`).
- Evaluating a body and stopping at an undecided guard: liquid-fixpoint PLE records a
  pending unfolding.
- Reusing unfolding work across obligations that share facts: PLE's trie.
- Memoising evaluation by call and arguments: Verus `compute`, F\* normaliser, Lean `simp`.
- Invalidating a cache when the facts it depended on change: Lean `simp`, F\* config check.
- Storing a record keyed by decisions: Z3's conflict clause over case literals, for a
  different purpose.

**Is new, as far as I found.**

- The cache key: a stored unfolding validated by replaying its own queries against the
  current facts, in order.
- Charging the stored steps on a hit, so the cap still decides which proofs succeed. No system
  I read had a hit that is budget-neutral by design.

**Outcome.** Measurement in [unfold-sharing.md](unfold-sharing.md) ended the proposal before
any cache was built. Repeats across demands are 2.4% of unfoldings, and the demands share no
fact set, so the decision-list cache and a PLE-style prefix carry-down have nothing to save.
The repeats are retries inside one demand: a call that stopped at an undecided branch is tried
again each round. The checker now skips a retry when the base holds the same facts, and
charges the stored steps. That fix needs no key, because the walk is a function of the
facts, and a skip is validated by the fact count alone. The reasons stand as the guidance
for any later cross-demand cache: record the matched term, not its name; charge stored
steps; store only walks that finished within the cap.

## Sources

Papers and manuals:

- Vazou, Tondwalkar, Choudhury, Scott, Newton, Wadler, Jhala. *Refinement Reflection:
  Complete Verification with SMT.* POPL 2018.
  [arXiv:1711.03842](https://arxiv.org/abs/1711.03842),
  [doi:10.1145/3158141](https://doi.org/10.1145/3158141).
- Grannan, Vazou, Darulova, Summers. *REST: Integrating Term Rewriting with Program
  Verification.* [arXiv:2202.05872](https://arxiv.org/abs/2202.05872).
- Suter, Köksal, Kuncak. *Satisfiability Modulo Recursive Programs.* SAS 2011.
  [doi:10.1007/978-3-642-23702-7_23](https://doi.org/10.1007/978-3-642-23702-7_23).
- Dafny FAQ, [function unrolling](https://dafny.org/dafny/HowToFAQ/FAQFunctionUnroll).

Repository files, at the commit read:

- liquid-fixpoint 684d082:
  [`PLE.hs`](https://github.com/ucsd-progsys/liquid-fixpoint/blob/684d0829c19fbee83b892c9f5e20c2598897297c/src/Language/Fixpoint/Solver/PLE.hs),
  [`Config.hs`](https://github.com/ucsd-progsys/liquid-fixpoint/blob/684d0829c19fbee83b892c9f5e20c2598897297c/src/Language/Fixpoint/Types/Config.hs).
- Dafny 5f717bf:
  [`Attributes.md`](https://github.com/dafny-lang/dafny/blob/5f717bf447b19d38cad1b69b1bf9a9f102feccfb/docs/DafnyRef/Attributes.md),
  [`Boogie.md`](https://github.com/dafny-lang/dafny/blob/5f717bf447b19d38cad1b69b1bf9a9f102feccfb/docs/Compilation/Boogie.md),
  [`Options.txt`](https://github.com/dafny-lang/dafny/blob/5f717bf447b19d38cad1b69b1bf9a9f102feccfb/docs/DafnyRef/Options.txt).
- F\* 334c989:
  [`uth_smt.rst`](https://github.com/FStarLang/FStar/blob/334c989ed27b617e694e1d7db35c242735ecceac/doc/book/PoP-in-FStar/book/under_the_hood/uth_smt.rst),
  [`FStarC.TypeChecker.Normalize.fst`](https://github.com/FStarLang/FStar/blob/334c989ed27b617e694e1d7db35c242735ecceac/src/typechecker/FStarC.TypeChecker.Normalize.fst).
- Verus 65a3c3f:
  [`reference-reveal-hide.md`](https://github.com/verus-lang/verus/blob/65a3c3fc2fbbb93151b0c25ee824a183926b8bb6/source/docs/guide/src/reference-reveal-hide.md),
  [`multitriggers.md`](https://github.com/verus-lang/verus/blob/65a3c3fc2fbbb93151b0c25ee824a183926b8bb6/source/docs/guide/src/multitriggers.md),
  [`assert_by_compute.md`](https://github.com/verus-lang/verus/blob/65a3c3fc2fbbb93151b0c25ee824a183926b8bb6/source/docs/guide/src/assert_by_compute.md),
  [`interpreter.rs`](https://github.com/verus-lang/verus/blob/65a3c3fc2fbbb93151b0c25ee824a183926b8bb6/source/vir/src/interpreter.rs).
- Why3 11c8b25:
  [`technical.rst`](https://gitlab.inria.fr/why3/why3/-/blob/11c8b2578cfeee305565319ffe0893d0e21cc847/doc/technical.rst).
- Z3 2d08bfc:
  [`design_recfuns.md`](https://github.com/Z3Prover/z3/blob/2d08bfcad30cabb7b2819dd2f4c47b7bbf4c377f/doc/design_recfuns.md).
- Lean 4 b8182f6 (master when read):
  [`WHNF.lean`](https://github.com/leanprover/lean4/blob/b8182f6428135d8de524313001fffe7434bfacad/src/Lean/Meta/WHNF.lean),
  [`Simp/Types.lean`](https://github.com/leanprover/lean4/blob/b8182f6428135d8de524313001fffe7434bfacad/src/Lean/Meta/Tactic/Simp/Types.lean),
  [`Simp/Main.lean`](https://github.com/leanprover/lean4/blob/b8182f6428135d8de524313001fffe7434bfacad/src/Lean/Meta/Tactic/Simp/Main.lean).

What I searched and did not find: a published measurement of any unfolding or guard cache in
Liquid Haskell, Dafny, F\*, Verus, Why3 or Lean; Dafny "function-by-example"; any system that
validates a stored unfolding by replaying its queries. Not searched: Coq, Agda, Isabelle, Leon
and Inox source, the POPL 2018 appendix beyond Section 6, the REST paper body, the full Suter
paper text.
