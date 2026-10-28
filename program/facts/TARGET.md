# Checked facts: what the target program needs

Program: [examples/services/main.quill](../../examples/services/main.quill), with one access rule.
Design: design.md#refinement-types (from fact-atoms to no-forged-facts), design.md#preconditions and design.md#parameter-lists. Each construct
below is one the program uses. The table records which ones Quill supports. The program
runs in the playground e2e with a host that answers `policy`.

## Constructs

| # | Construct | Where the program uses it | Today |
|---|---|---|---|
| C1 | Parameter lists (design.md#parameter-lists): the type `(user: string, path: string) -> bool`, the lambda `(user, path) -> body`, the call that supplies every parameter | every service member, `ensure`, `canRead`, `measure`, `report` | implemented in commit 93b227d; types, lambdas, calls, and emission use parameter lists |
| C2 | `requires P` after a function type, on a binding or a service member | `file.readFile`, `measure` | implemented; `requires` clauses on functions and service members |
| C3 | A predicate alias with parameters: `alias mayRead(user, path) = P` | `mayRead` | implemented; parameterized predicate aliases |
| C4 | A refined `bool` result with implication: `bool where b -> b => P` | `canRead` | implemented; result facts and implications |
| C5 | A call in a predicate names a check: `policy.isPublic(path)` holds when that call returned true | `mayRead`, `canRead` | implemented; effectful check atoms |
| C6 | `Proof<P>` (shorthand for `unit where _ -> P`) and the `proof` value | `ensure` | implemented; `Proof` type and `proof` value |
| C7 | A predicate that names a parameter of Effect type: `Proof<check>`, with the argument substituted at the call | `ensure` | implemented; predicate substitution at calls |
| C8 | Narrowing: `if ok` makes the fact known in the then-branch; a do step whose result is a Proof makes it known for the rest of the block, bound or not | `ensure`, `canRead`, `report` | implemented; boolean and `Proof` narrowing |
| C9 | Implication between facts: `Proof<canRead(u, p)>` meets `requires mayRead(u, p)` because canRead's result implies it; an alias expands to `or` over checks | `report` | implemented; implication between facts |

## Ergonomic costs found by writing it

- F1. Resolved: `canRead` and `measure` use the inferred row variable `r` in their
  signatures. The checker solves it from their bodies; their refinement and `requires`
  clauses remain checked.
- F2. Resolved: `measure` uses the same inferred row variable, so the signature does
  not repeat `readFile` or risk dropping its `requires` clause. Decision: coordinator.
- F3. Every `report` handles `Denied`, through `reportOrDeny`: the checker cannot know
  which user the host allows. This is correct, not a cost to remove.
- F4. A `Proof` parameter and `requires` demanded the same thing. Decision
  (coordinator): `requires` is the only form for a demand; `Proof` is for a value
  that carries a fact (the result of `ensure`, a field, a return value).

## Diagnostics the variants must give

Each variant is based on the services example with one change.

1. `report` without the `ensure` step:
   `measure requires mayRead(user, path), which is not known here. mayRead(user, path) = policy.isPublic(path) or policy.owns(user, path). Check it first, for example: ensure(canRead(user, path), Denied { user: user, path: path })`
2. `ensure(canRead("ana", path), …)` then `measure("bo", path)`:
   `measure requires mayRead("bo", path). Known here: canRead("ana", path), which implies mayRead("ana", path). The users differ.`
3. `ok <- canRead(user, path)` and no test of `ok`:
   `measure requires mayRead(user, path). ok is true only if it holds, but nothing here tests ok. Use if ok then ... or ensure.`
4. `canRead`'s else-branch returns `ok(true)`:
   `canRead's result must imply mayRead(user, path); in this branch nothing is known of policy.isPublic(path) or policy.owns(user, path).`
5. A foreign member whose result states a fact, without `assume`:
   `a foreign signature cannot state mayRead in what it returns unless it is assumed: only running the check makes it true. If the host answers it, write assume on the result; the compiler lists every assume.`
   The same member written with `assume` on a plain refinement of its own result, or on
   a fact its own module owns, is accepted and listed as an unproved result obligation
   (design.md#assume). `assume` of a fact the module does not own is refused:
   `assume of mayRead is legal only in the module that owns it.`
