# Type algorithm port defects

The library is `types.quill`. The Go harness compiles each case with that library.
`run_cases.quill` no longer holds a separate algorithm copy.

## Unifier corpus

The oracle is the 34 test functions in `internal/types/unify_test.go`.

- 30 functions are ported and passing.
- 3 functions have full-size executable assertions but fail in Node:
  - `TestSharedSubtermsUnifyIsLinear`, depth 500.
  - `TestDeepChainUnifies`, depth 2000.
  - `TestPathologicalDoesNotHang`, depths 60 and 20000, with 2000 bindings.
- 1 function is not fully ported:
  - `TestUnifyChecksConstructorContract`. Its three malformed applications are
    tested in both operand forms. Its Go zero-value function and row nodes cannot
    be built with the current Quill `Type` representation.

The three failing assertions remain in `TestCompilerTypesUnifierOracle`. Run:

```sh
./script/safe-go-test.sh ./program/ -run TestCompilerTypesUnifierOracle -v
```

The Node process has a 60-second deadline. Input sizes and expected results are
unchanged. The full test suite is therefore red, not complete.

## Closed gaps

- A `KeyPair` metadata field named `tag` overwrote the emitter's constructor
  discriminant. This caused 27 of the 31 oracle-table functions to throw
  `non-exhaustive match`, and also broke the existing case module. The field is
  now `kind`, matching Go's `nodeIdentity.kind`. The current run has no such
  failures. The general emitter collision remains in `internal/emit/emit.go`:
  its generated helper returns `{ tag, ...fields, Tag() { return tag; } }`.
- Row unification merges shared members, checks both sets of unmatched labels,
  grows open tails, and unifies the resulting tails. It does not use Equal to
  decide whether closed rows unify.
- New input and fresh variables have `UndoForget` trail entries. Rewind removes
  their names. A test reuses both kinds of name as type variables after failure.
- Input registration reserves names before either Effect row can allocate tails.
  Fresh allocation checks for collisions. The collision case uses `rx`, the
  port's first fresh name, in place of Go's first fresh name `r1`.
- Row prefix constraints and declared lacks constraints propagate to tails.
  Row-variable aliases bind the younger variable to the older one.
- The occurs check lowers levels, records undo steps, and prunes older variables.
  Structural nodes and unification pairs are remembered within each walk.
- Resolve rebuilds structural nodes, preserves sharing, and trails compression.
- Mismatch paths name constructor arguments and row labels. Error text reads the
  original operand pair retained by the public unification call.
- Node keys include node form, row label, variance, and constructor claims as well
  as Ref identity. One child store under different headers is not one node.
- The rollback negative control and dual Go/Quill Equal harness still run.

## Remaining language and representation costs

### Stack-safe execution

The first failing operations are port artifacts. They are not all inherent
recursion in the Go algorithm. A separate measurement also demonstrates a limit
on genuine recursive descent in emitted Quill.

| Full-size oracle | Failing input depth | Emitted failure site | Go at the same depth | Classification of the first failure |
| --- | ---: | --- | --- | --- |
| `TestSharedSubtermsUnifyIsLinear` | 500 | `program.mjs:926:74`, `pairSeen` | PASS, 0.00 s at Go's displayed precision | Artifact: recursive list lookup replaces Go's map lookup in `unify.go:162-170`. Recursive unifier descent remains underneath it. |
| `TestDeepChainUnifies` | 2000 | `program.mjs:197:54`, `seenHas` | PASS, 0.01 s | Artifact: recursive list lookup replaces Go's visited-node map access in `unify.go:61-70`. The surrounding `register` descent is recursive in Go too. |
| `TestPathologicalDoesNotHang` | 20000 | `program.mjs:93:32` and `1616:94`, `arrow`/`deepType` | PASS, 0.10 s for both subcases | Artifact: recursive construction replaces the loop in `unify_test.go:602-606`. This input never reaches unification, so its Quill unifier cost is unproven. |

These line numbers are from the full-size oracle modules, not the diagnostic
module below. Go times come from a fresh safe test run and include the original
assertions. The 60-second Quill deadline remains in place. No stack flag, catch,
reduced oracle input, or expected-error replacement is used. No trampoline has
been applied to the production library or oracle.

#### Tail positions and trampoline verdicts

Quill does not optimize plain tail calls. In this direct port, Quill's lack of
maps and loops turns Go map lookup into a recursive list scan, and a scan of
length N retains at least N native call frames, plus match-dispatch frames.

| Case | First failing operation | Structural descent after that operation | Trampoline verdict |
| --- | --- | --- | --- |
| Shared subterms, depth 500 | `pairSeen` calls itself in tail position. Go `seenPair` uses constant-time map access at `unify.go:162-170`, not a scan. | Go registration at `unify.go:90-93` is non-tail: more children and completion work remain. The recursive domain call at `189-191` is non-tail; the codomain return at `192` is tail position. The shared-chain builder is also non-tail. | No as a complete map-port fix: a tail trampoline would remove scan stack growth but leave linear lookup and quadratic aggregate scan cost. Structural descent needs continuation handling, not only tail-call elimination. |
| Deep chain, depth 2000 | `seenHas` calls itself in tail position. Go registration uses the node map at `unify.go:61-70`. | The same non-tail registration at `90-93` remains. This chain grows through the domain, so unification repeatedly takes the non-tail call at `189-191`, not only the tail codomain call at `192`. | No as a complete map-port fix. Tail trampolining helps the scan's stack only. A continuation trampoline could also handle the non-tail structural walk. |
| Pathological input, depth 20000 | `deepType` is non-tail: `arrow(tyBool)(...)` must run after recursion returns. Its Go counterpart is the builder loop at `unify_test.go:602-606`. | Construction fails before registration. If construction succeeds, registration at `unify.go:90-93` still needs completion continuations. The recursive builder grows through the codomain; a function-to-function walk would use the tail return at `192`, after the non-tail domain call at `189-191`. This case binds a variable to the deep type, so that comparison is not proof of its later binding/adjustment cost. | No for a tail-only trampoline. Yes for a continuation trampoline as a stack mechanism, or language iteration for the original builder. Neither fixes map cost or proves the full pathological case passes. |

No second overflow after removing the first failing operation has been measured
in these full-size oracle cases. Their later recursion is classified from source,
not reported as an observed failure. The isolated structural-descent depth below
demonstrates the execution risk; it is not a new depth limit for each oracle.

Go does not guarantee proper tail-call optimization. Its growable goroutine
stack explains why these recursive Go walks can pass without such optimization.

#### Reproducible depth measurements

`recursion_probes.quill` and `TestCompilerTypesRecursionMeasurements` separate
construction, lookup, and descent. The harness runs each diagnostic depth in a
fresh Node process, searches between 0 and 20000, and reruns both sides of the
observed boundary. Stack overflow is an uncaught child-process error. The
original oracle cases still fail the gate normally.

```sh
./script/safe-go-test.sh ./program/ -run TestCompilerTypesRecursionMeasurements -v
```

Round-0 measurements on Node v26.3.0 with default stack settings (emitted line
numbers refer to that diagnostic module):

| Diagnostic operation | Last passing depth | First failing depth | Emitted frame |
| --- | ---: | ---: | --- |
| Shared, same-shape unification | 441 | 442 | `program.mjs:164:42`, key comparison during pair lookup |
| Plain, same-shape unification | 441 | 442 | `program.mjs:164:42`, key comparison during pair lookup |
| Recursive pathological-style construction | 9236 | 9237 | `program.mjs:93:91`, `arrow` |
| Node lookup, with its input built by a host loop | 4637 | 4638 | `program.mjs:180:47`, key comparison |
| Pair lookup, with its input built by a host loop | 2980 | 2981 | `program.mjs:164:42`, key comparison |
| Non-tail structural descent, without building or lookup | 3210 | 3211 | `program.mjs:1502:3`, `walkFunctions` |
| Curried scalar tail recursion | 9631 | 9632 | `program.mjs:1486:63`, `countTail` |
| Uncurried JavaScript scalar tail recursion | 8944 | 8945 | `measure.mjs:7:39` |

The host loops prepare diagnostic inputs or inspect results; they do not replace
any oracle operation. The non-tail descent visits a literal expected number of
function nodes. Its Go counterpart uses the same recursive descent and passes
at depth 20000 in 1.830239 ms in this run.

The numbers depend on Node, emitted call structure, and available stack. They
are measurements, not portable language constants. Two earlier measurements
differed by one frame for scalar recursion and construction. The depth-442
unification boundary was unchanged.

#### What limits the port and the language

The collection scans and input builder add recursion that Go does not have.
Quill has no loop production in grammar P30-P44;
`regress/geo-d3-while.quill` records the parse rejection.
`Checker.installBuiltins` supplies Ref and effect constructors, but no map or
iteration operation. A trampoline changes the calling convention, not the
unifier algorithm. It can remove stack growth without repairing the different
collection cost. Map support and iteration remain needed for a faithful cost
model. These language changes are outside this slice's owned paths.

The existing effect runtime already has a trampoline: `effect.js:35-40`
represents steps and parks, `FlatMap` at `77-88` installs continuations, and
`fiber.js:178-205` advances them without a native call per recursive link.
It can support both tail recursion and non-tail recursion with pending work.
The diagnostic `countTailEffect` and `buildFunctionsEffect` both pass at depth
20000. They take 35.27 ms and 76.80 ms, respectively, including Node startup
in the measured run. The builder retains arrow construction after recursion.
Removing their initial delayed bind makes both diagnostic assertions fail with
stack overflow at that same depth. The delay was restored before reporting.

This proves the mechanism, not an oracle fix. Direct use changes plain return
types to `Effect` and requires callers to sequence them. There is no Quill
builtin that runs an Effect and returns its plain value; the emitter calls
JavaScript `Run` at the program boundary. Using the mechanism transparently for
plain recursion needs compiler-generated continuations and a driver boundary,
or an explicit library-wide effect API change. No such change was made in this
slice. A tail-only trampoline would not handle the builder and registration's
pending work; a continuation trampoline can.

There is also an inherent execution limit. Go `register`, `unifyNodes`, and
`adjustSeen` contain recursive structural descent. Emitted Quill uses native
JavaScript calls for that descent. The isolated depth-3211 failure proves this
limit without the port's builder or collection scans. This part is a limit of
the language as compiled today, not a mistake in the tested recursive algorithm.
A Quill user should expect such a walk to fail at depth 3211 in this measured
environment, while its Go counterpart succeeds at depth 20000. The current
unifier fails earlier, at depth 442, because lookup and descent share the stack.

Currying is not established as the primary cause. The scalar curried and
uncurried controls both overflow; the curried control reaches slightly farther
in this run. Intermediate argument closures return before later arguments run.
Recursive calls and match-dispatch IIFEs retain native frames. These measurements
do not quantify closure allocation or prove that uncurrying the compiler would
fix the unifier.

The necessary language/compiler/runtime work is outside this slice's owned
paths. No unifier algorithm or original oracle assertion was changed to conceal
these limits. The full gate remains red.

### Maps and string ordering

Go uses maps for variables and visited nodes, and sorts row labels. Quill uses
Ref-held lists. Lookup is linear. Shared-member matching uses label lookup rather
than Go's sorted two-pointer merge. Growth sets and substitutions have the same
meaning, but the cost and first diagnostic for multiple bad members can differ.
The test named `TestSharedSubtermsUnifyIsLinear` does not establish linear cost for
this port; it currently fails at the original size.

Print retains spine order. Lacks constraints are sets without a sorted storage
order. Go's printer and lack lists are sorted. Exact sorted diagnostics are not
claimed. Fresh names use repeated `x` characters rather than decimal conversion.

### Missing children

Go's `Func{}`, `RowExtend{}`, and `RowCase{}` hold absent child slices. Quill's
`Ref[Pair]` holds exactly two `Type` values. The malformed states require a
representation decision, not replacement test inputs.

A one-field variant of `Pair` can express a node with one child. It cannot alone
express Go's zero-child nodes. A zero-field variant can express those. Quill
already supports these union variants, so this is a limitation of the port's
current representation, not proof of a language limitation. The cost of adding
them is updating every pair reader, mapper, printer, and validator to handle
missing children and checking that readers stay total while Unify refuses them.

### Other algorithms

Equal and Instantiate are not fully differential-tested. Equal still uses the
earlier left-key recursion memory rather than Go's complete persistent pair map.
Instantiate does not preserve shared structural nodes through a mapper memo and
does not use the unifier's collision-checked fresh allocation. These are separate
remaining gaps, not evidence that all type algorithms now match Go.

Boolean and unit expression atoms remain unavailable; `yes`, `no`, and `seq` are
the existing port conventions. Type and constructor names must differ under S7.
