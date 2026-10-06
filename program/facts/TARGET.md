# Checked facts: what the target program needs

Program: `services.quill` beside this file, examples/services with one access rule.
Design: design.md#refinement-types (from fact-atoms to no-forged-facts), design.md#preconditions and design.md#parameter-lists. Each construct
below is one the program uses and Quill cannot yet parse or check. When all of them
land, the program moves to `examples/services/main.quill` and runs in the playground
e2e with a host that answers `policy`.

## Constructs

| # | Construct | Where the program uses it | Today |
|---|---|---|---|
| C1 | Parameter lists (design.md#parameter-lists): the type `(user: string, path: string) -> bool`, the lambda `(user, path) -> body`, the call that supplies every parameter | every service member, `ensure`, `canRead`, `measure`, `report` | source is curried: P22 is `SimpleType "->" Type`, P31 takes one parameter, and juxtaposition is application |
| C2 | `requires P` after a function type, on a binding or a service member | `file.readFile`, `measure` | no syntax |
| C3 | A predicate alias with parameters: `alias mayRead(user, path) = P` | `mayRead` | P14i's `alias` names a type only |
| C4 | A refined `bool` result with implication: `bool where b -> b => P` | `canRead` | design.md#refinement-types has `where`; `=>` is new |
| C5 | A call in a predicate names a check: `policy.isPublic(path)` holds when that call returned true | `mayRead`, `canRead` | design.md#fact-atoms predicates are pure functions |
| C6 | `Proof<P>` (shorthand for `unit where _ -> P`) and the `proof` value | `ensure` | none |
| C7 | A predicate that names a parameter of Effect type: `Proof<check>`, with the argument substituted at the call | `ensure` | design.md#refinement-types lets a predicate name an in-scope variable; substitution at a call is new |
| C8 | Narrowing: `if ok` makes the fact known in the then-branch; a do step whose result is a Proof makes it known for the rest of the block, bound or not | `ensure`, `canRead`, `report` | none |
| C9 | Implication between facts: `Proof<canRead(u, p)>` meets `requires mayRead(u, p)` because canRead's result implies it; an alias expands to `or` over checks | `report` | design.md#refinement-decider's decider has no propositional atoms |

## Ergonomic costs found by writing it

- F1. `canRead` and `measure` write their whole Effect row (`PolicyRows`, `ReadRows`)
  only to state one refinement or one `requires`. Either a signature states a part and
  leaves the row inferred, or the checker infers `canRead`'s result refinement from
  its body (Liquid Haskell does). Open.
- F2. `ReadRows` repeats `readFile`'s surface by hand and drops its `requires`. A row
  written by hand either repeats the clause or names the declared service; which one
  is open. Repeating it is the duplication design.md#capability-record-surface's record surface was meant to avoid.
- F3. Every `report` handles `Denied`, through `reportOrDeny`: the checker cannot know
  which user the host allows. This is correct, not a cost to remove.
- F4. A `Proof` parameter and `requires` demanded the same thing. Decision
  (coordinator): `requires` is the only form for a demand; `Proof` is for a value
  that carries a fact (the result of `ensure`, a field, a return value).

## Diagnostics the variants must give

Each variant is `services.quill` with one change.

1. `report` without the `ensure` step:
   `measure requires mayRead(user, path), which is not known here. mayRead(user, path) = policy.isPublic(path) or policy.owns(user, path). Check it first, for example: ensure(canRead(user, path), Denied { user: user, path: path })`
2. `ensure(canRead("ana", path), …)` then `measure("bo", path)`:
   `measure requires mayRead("bo", path). Known here: canRead("ana", path), which implies mayRead("ana", path). The users differ.`
3. `ok <- canRead(user, path)` and no test of `ok`:
   `measure requires mayRead(user, path). ok is true only if it holds, but nothing here tests ok. Use if ok then ... or ensure.`
4. `canRead`'s else-branch returns `succeed(true)`:
   `canRead's result must imply mayRead(user, path); in this branch nothing is known of policy.isPublic(path) or policy.owns(user, path).`
5. A foreign member whose result states a fact:
   `a foreign signature cannot state mayRead in what it returns: only running the check makes it true.`
