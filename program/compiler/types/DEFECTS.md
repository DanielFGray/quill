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

Full-size probes fail with `RangeError: Maximum call stack size exceeded`.
The shared unification fails in recursive pair lookup. The deep chain fails in
recursive node lookup. The pathological case fails while constructing the
20,000-level input, before that input reaches the unifier.

The generated JavaScript uses native calls for Quill recursion, including list
scans. A compiler/runtime change for stack-safe execution is outside this slice's
paths. No Node stack flag, smaller input, skipped assertion, or expected-error
replacement is used to make these cases pass.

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
