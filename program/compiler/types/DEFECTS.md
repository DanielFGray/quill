# Port defects

This slice cannot satisfy the Go package's behavioral contract in the current
Quill language and checkout. `types.quill` records the recursively shaped data
model, but the following parts are unimplemented because their required
representation or execution path is unavailable.

## Node identity and shared/cyclic graphs

- **Go construct:** `RowExtend.parts`, `RowCase.parts`, `Func.parts`, and
  `Apply.Args` use backing-slice identity through `nodeKey`. `Equal`, `Print`,
  substitution, and unification rely on that identity to distinguish sharing
  from cycles.
- **Closest expressible form:** recursive `List` and ADT fields in
  `types.quill`.
- **Cost:** structural equality cannot implement the Go identity contract;
  cycle-safe printing, graph-preserving substitution, shared-graph traversal,
  and structural-cycle rejection cannot be ported faithfully. An immutable
  recursive value cannot be tied into a self-reference in Quill.

## Mutable unifier state and rollback trail

- **Go construct:** `Unifier.vars`, `trail []func()`, undo closures, mutable
  variable bindings and levels, and transactional `rewind` in `unify.go` and
  `subst.go`.
- **Closest expressible form:** pure recursive functions over immutable ADTs.
- **Cost:** the rollback negative control cannot be met without returning and
  threading the complete substitution and undo state through every recursive
  call. Quill has no mutation or closures over mutable state. No alternative
  state encoding was selected because it would redesign the specified trail.

## Dynamic work collections and error results

- **Go construct:** appendable slices, maps, sorting, and Go error values in
  `types.go`, `unify.go`, and `subst.go`.
- **Closest expressible form:** user-defined recursive lists and error ADTs.
- **Cost:** every accumulator, visited set, memo table, sorted row operation,
  and returned error must be explicitly rebuilt with recursion and ADTs. The
  data model uses lists, but the full algorithms and diagnostics are not
  implemented or measured.

## Executing Quill test programs

- **Go construct:** the task requires running ported Go cases through the Quill
  checker and emitter.
- **Closest available form:** Go packages expose parser, checker, and emitter
  internals; the repository has parse coverage for program files, but no Quill
  compiler command or execution harness.
- **Cost:** there is no available path to run these cases as Quill programs or
  report their behavioral output. Adding such a path is outside this task's
  owned `program/compiler/types/*.quill` scope.
