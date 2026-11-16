# What the compiler knows that the playground does not show

Research date: 2026-11-16. Read-only study for ts-bf92be. It changes no code and no design.
Line numbers come from the working tree at HEAD `f5abea8`, with other agents' uncommitted
edits to `internal/checker/checker.go` and `playground/src/app` present, so a checker line
can drift by a few lines. Search by the function name when a number misses.

Terms:

- **inspect.Result** is the JSON the compiler returns to the playground
  (`internal/inspect/inspect.go:94`). `runner-core/contract.ts` is its TypeScript schema.
- **Demand** is a `requires` predicate a caller must meet (design.md#preconditions).
- **Discharge** is the checker's proof that a demand holds at one call site.
- **Wired** means the playground decodes the field and a component shows it.

## The pipeline for every row

1. The checker computes a fact (`internal/checker`, `internal/decider`).
2. `inspect.assemble` (`internal/inspect/inspect.go:186`) copies some of it into
   `inspect.Result`. It copies nothing else: `Result` has `files`, `diagnostics` and
   `obligations` (`inspect.go:94-101`), and each file has `parse`, `checked`, `bindings`,
   `publicRow`, `requirements`, `emitted`, `sourceMap` (`inspect.go:105-117`).
3. `contract.ts` decodes a subset: `Result` has `files` and `diagnostics` only
   (`contract.ts:116-121`).
4. A component in `playground/src/app` shows a subset of that.

The WASM entry (`cmd/quill-wasm/main.go:30`) marshals `inspect.Compile` whole, so a field
that is in `inspect.Result` already reaches the browser as JSON; `contract.ts` drops it.

The playground compiles with `{files, runtime, checkInt: true}` only
(`playground/src/compiler/compiler.ts:47`). It never sets `Tests` or `Checked`, and
`contract.ts` `Input` (`contract.ts:125`) has no key for either.

## Inventory

"In Result?" names the `inspect.Result` field. "In contract?" names the `contract.ts`
field. "Shown?" names the component. Cost is a one-line estimate to wire the item, not a design.

| # | Item | Computed where | In Result? | In contract? | Shown? | Cost to wire |
|---|------|----------------|-----------|--------------|--------|--------------|
| 1 | Each binding's type, including a function's `requires` text | `types/print.go:186-187` prints `T requires P` | `bindings[].type` (`rows.go:14`) as one string | `Binding.type` (`contract.ts:88`) | `Bindings.tsx:48` prints the string; `hover.ts:24` shows it | Done as text; a structured demand needs row 2 |
| 2 | Each `requires` demand as structure: predicate, conjuncts | `checker.go:305-322` `Binding.Requires`, `.Clause`; set at `checker.go:3173-3174`; split at `checker.go:1308` (`demandConjuncts`) | No | No | No | Small: add `requires` (predicate text, conjunct list) to `Binding`; one decode field, one chip row |
| 3 | The fact or check that met each demand at each call site | `checker.go:1206` `dischargePrecondition`; on success it returns at the `len(unproven) == 0` test and records nothing. Facts in hand: `knownFacts`, appended at `checker.go:2081, 2087, 2134, 2191, 4619, 4628, 4637, 4838, 6272`; read by `knownFactsAt` (`checker.go:1837`) | No | No | No | **Medium, checker work:** `expandedDemand.holds[i]` (`checker.go:1259`) already says which conjunct held. Record `{callSite span, callee, conjunct, fact}` where `dischargePrecondition` returns; the fact that proved it is not kept, because `entails` (`unfold.go:41`) and `DecidePredicateEnv` (`decider.go:127`) answer true or false only |
| 4 | Which bindings carry a demand the checked build asserts at entry | `emit/checked.go:16` `demandChecks`: one assertion per refined parameter and per `requires` clause, at the function, not the call site. A demand it cannot test goes to `Module.Refused` (`emit/unlowerable.go:38`, `emit.go:1095`) | No; only the count `Gaps.CheckedRefused` (`gaps.go:17`), which `Result` does not carry | No | No | Small after row 2: this list is exactly the bindings with `Requires != nil` or a refined parameter, minus the refused ones. The "list of discharged demands" the brief expects is **not stored anywhere**; the checked build derives it by walking `Binding.Clause` |
| 5 | Each refinement the decider proved, with its span | `qualifier.go:140` `provedAt` calls `refinementHolds` (`refinement_demand.go:13`) or `inlineImplied`; called from `holds` (`qualifier.go:131`) for each constant edge (`qualifier.go:166` `decideConstantEdges`). A true answer is not recorded; a false answer is `reportRefusal` (`qualifier.go:190`) | No | No | No | **Medium, checker work:** `flowSite` (`qualifier.go`) already carries `span`, `role`, `value`; push `{span, refinement name}` into a `proved` list when `provedAt` returns true |
| 6 | Interval facts the decider used (bounds per name) | `checker.go` `c.bounds` (`map[decider.Key]decider.Interval`), copied per demand at `checker.go:1813`; `decider.ExpressionInterval` (`decider.go:121`) | No | No | No | Large and optional: only worth it if the UI wants "x is in 1..65535 here"; needs a per-span snapshot |
| 7 | `assume` obligations (result facts a module states without proof) | `checker/assume.go:15` `Obligation`; sorted at `checker.go:3243` | `Result.obligations` (`inspect.go:100`; filled at `inspect.go:237-238`; `Declaration` and `Predicate` are dropped) | **No.** `Result` in `contract.ts:116` has no `obligations` | No | Small: add `Obligation` struct (`file, binding, member, fact, span`) and `obligations` to `Result`; list in a pane, or mark spans in the editor with `setDiagnostics` (`Editor.tsx:159`). `cmd/quill/main.go:159-192` already prints the list for `quill check` |
| 8 | Proof-gap counts: assume, opaque-application, foreign-trust, checked-refused | `inspect/gaps.go:5-18` `Gaps`; counted in `assemble` (`inspect.go:242-243, 256-258`) from `program.Assumptions()` (`assume.go:412`), `ForeignTrusted()` (`foreign.go:180`), `UnfollowedApplications` (`checker.go:407`) and `module.Refused` | **No.** `assemble` returns `Gaps` as a second value (`inspect.go:186`); `Compile` discards it (`inspect.go:176-177`). Only `CountGaps` (`gaps.go:24`) reads it | No | No | Small: add `gaps` to `Result` in `compile`. `cmd/quill-gaps` (`main.go`) and `internal/gaps/gaps.go:44` only walk the repository corpus into `doc/gaps.md`; they hold no per-program API the playground can call. `CheckedRefused` is zero unless `Input.Checked` is set, so the count needs a second compile in checked mode (`CountGaps` does this) |
| 9 | Effect rows per binding: A, E, R | `inspect/rows.go:102-143` `effectOf`, `errorRow`, `capabilityRow` | `bindings[].effect` (`rows.go:14-21`) and `checked` node `effect` (`tree.go:21`) | `Effect` (`contract.ts:46`), `Node.effect` (`contract.ts:57`) | `Bindings.tsx:50-62` shows E and R per binding; `HostPane.tsx:15` reads `R`; `AstPane.tsx` shows node types but not `node.effect` | Done for bindings. `Node.effect` is decoded and not shown: small |
| 10 | Module rows: `publicRow`, `requirements` | `checker.go:371-372`; `inspect.go:240-241` | `files[].publicRow`, `.requirements` | `contract.ts:100-115` | `Bindings.tsx:12-15` | Done |
| 11 | Open or closed row (tail variable) | `rows.go:154` `rowMembers` | `ErrorRow.tail`, `CapabilityRow.tail` | `contract.ts:18-44` | `Bindings.tsx` chips with `open` | Done |
| 12 | Which bindings are pure (no Effect after every arrow) | `checker.go:4842` `pureType`; `checker.go:1702` `pureCall` (a call's purity, used by the decider at `checker.go:1560`) | Derivable: `bindings[].effect` is absent exactly when `pureType` is true (`rows.go:102` returns nil when the type does not end in an Effect). Not a field | Derivable from `Binding.effect` | No explicit mark. `run.ts:19` uses `effect?.arity === 0` to pick runnables | Trivial: render "pure" when `effect` is absent. Caveat: a foreign function declared pure is taken as pure with no check (`ForeignTrust`, row 8) |
| 13 | Exhaustiveness and unreachable arms | `checker/usefulness.go:1-30` (Maranget); reported as diagnostics; `Pattern.Tests` set at `checker.go:6790` | Only as `diagnostics[]` on failure. A passing match leaves no record | `Diagnostic` (`contract.ts:77`) | `Panes.tsx:36` `DiagnosticList`; `Editor.tsx:159` lint marks | A "match is exhaustive" success mark needs a new list of `{span, arms, exhaustive}`; small checker change at the `usefulness` call site |
| 14 | A test's determinism (R is empty, so a seeded run replays exactly) | `checker.go:3250` `checkTest`: infers the body against `Effect<{}, E, unit>`. A free service fails to unify at that call, as a diagnostic | No. `Program.Tests` (`checker.go:359`) has `Name, Span, Type, Value, Failure` (`checker.go:331-337`) but `inspect` never reads it | No | No | **Not computed as a report.** design.md#determinism-by-type says "the compiler reports 'this test is deterministic' or lists the services still free"; no code does, because a test with a free service is a type error, so every accepted test is deterministic by construction. Wiring it is: list `Program.Tests` (name, span, E row) in `Result`, and show "deterministic" on each. Small. A "services still free" list would be a different feature, since the checker rejects that test |
| 15 | Test results: passes, fails, `rejects` verdicts | Run: `cmd/quill/test.go:22` `runTests`. Static: `Test.Failure` from `checker/rejects.go:49` `rejectsFailure` | No; `Input.Tests` (`inspect.go:77`) makes the emitter export tests, but `Result` has no test list | No; `Input` lacks `tests` | No; the runner (`runner-core/protocol.ts`) has `RunExit` for a program run, no test run | Medium: playground needs `tests: true`, a test list, and a runner entry that runs them |
| 16 | The checked build's run-time assertions | `emit/checked.go:16`, `emit/assumed.go:22, 140` (`assume` guards), `emit/boundary.go:1-40` (foreign results, host service results) | `Input.Checked` (`inspect.go:80`) switches it on; the output is only JS in `emitted` | No `checked` in `contract.ts:125` | No toggle | Small to toggle; to explain a violation the runtime message names the callee and the arguments (`checked.go:64-70`), but nothing maps it back to a span |
| 17 | The error boundary: what the host can break (foreign results, host service results) | `emit/boundary.go:11-40`; `checker.go:3270` `hostContract` fills `Program.HostServices` (`checker.go:262-265`); `Program.Foreign` (`checker.go:374`, `foreign.go:36`) | `files[].requirements` carries the capability fields, so the host surface is there. `Foreign` and `HostServices` are not | `CapabilityRow` | `HostPane.tsx` generates host stubs from R. No view of which members are foreign, trusted or `assume`d | Small: add `foreign: [{module, name, kind, type, trusted}]` from `Program.Foreign` |
| 18 | Run-time error trace: raised, caught, passed (handled tags) | Runtime: `runtime/js` trace; decoded in `runner-core/trace.ts` | Not compile data | `protocol.ts:94-105` `TraceEvent` | `Output.tsx` through `timeline-text.ts:81-85` | Done for the run. A static "which handler catches which tag" mapping is not computed (the checker unifies rows; it keeps no handler-to-tag edges) |
| 19 | Refined types declared and their predicates | `Program.RefinedTypes` (`checker.go:382`), `Program.Refinements` (`checker.go:387`) | No | No | No | Small: list `{name, base, predicate text, span}`; lets the UI link a use to its predicate |
| 20 | Lemmas and their totality audit | `Program.Lemmas` (`checker.go:356`), `totality.go:128` `auditTotality`, `totality.go:779` | No; only the count of unfollowed applications, folded into `Gaps` (row 8) | No | No | Small to mark which bindings are lemmas; the audit result is a pass or a diagnostic |
| 21 | `let bounded` and `let stacksafe` groups verified | `Program.BoundedGroups` (`checker.go:365`), `bounded.go:27`; `Program.Marked` (`checker.go:369`), `stacksafe.go:38` | No | No | No | Small: two name lists. Shows which functions run without stack growth |
| 22 | Check facts in scope at a point (`ensure`, `if ok`, branch conditions) | `checker.go:1837` `knownFactsAt`; copied per demand and per flow site, then dropped | No | No | No | Large and a design question: a per-span "facts known here" is the data behind a hover, but the checker keeps no per-span table |
| 23 | Dictionaries and protocol instances chosen per use | `ExprInfo.Dictionaries` (`checker.go:21-26`); `Program.Implementations` (`checker.go:351`), derived ones with `Derivation` (`checker.go:451`) | No | No | No | Medium; low value for the edge |
| 24 | Types of every checked expression | `checked` tree (`tree.go`), `Node.type` | `files[].checked` | `Node` (`contract.ts:66`) | `AstPane.tsx:96` and `hover.ts:24` | Done |
| 25 | Emitted JavaScript and source map | `emit/emit.go:43` | `files[].emitted`, `.sourceMap` | `contract.ts:110-114` | Used by the runner; no view of the JS | Done as data |

## Notes the table cannot hold

- **Row 3 is the item the brief asked about.** The brief says the checked build "asserts each
  discharged demand, so a list exists". It does not. The checked build asserts each demand
  where the callee starts (`emit/checked.go:16`), by walking `Binding.Clause`, not from a list
  of call-site discharges. The checker proves a call site and keeps nothing. So "this call
  to `readFile` met its demand because `ensure(canRead(...))` ran above" is not available
  from any existing structure. Row 3 needs a new record in the checker.
- **Row 5 has the same shape.** The checker keeps the refusals and drops the proofs.
- **A third group exists that the brief did not name.** Several facts are computed once and
  thrown away because a diagnostic needs them only on failure: rows 3, 5, 6, 13 and 22.
  They share one fix, a `proved` ledger written at the success branch.
- **`quill-gaps` is a corpus tool, not a per-program one.** It reads `regress/` and
  `program/` (`internal/gaps/gaps.go:44-80`) and writes `doc/gaps.md`. A playground program
  gets counts only from `inspect.CountGaps`, which compiles a second time in checked mode.
- **`Binding.type` already prints `requires`** (`types/print.go:186-187`), so a user sees the
  demand as text today. They do not see it as a demand, and they do not see what met it.
- **The playground compiles without `Checked` or `Tests`.** Rows 4, 15 and 16 need an `Input`
  change in `compiler.ts:47` and `contract.ts:125` before anything else.

## Computed and in inspect.Result, but not decoded or shown (cheapest first)

1. `Result.obligations` (`inspect.go:100`): decoded by nobody. Add `Obligation` and `obligations`
   to `contract.ts:116`; list in a pane or mark the spans. `quill check` already prints the
   same list.
2. `Node.effect` on checked nodes: decoded (`contract.ts:57`) and not shown by `AstPane.tsx`.
3. Pure versus effectful bindings (row 12): derivable from `Binding.effect` being absent;
   shown nowhere.
4. `Binding.type` carries `requires P` as text (row 1): shown as one string, not as a
   demand with conjuncts.
5. `Input.Tests` and `Input.Checked` (`inspect.go:75-80`): switches, unreachable from the
   playground because `contract.ts` `Input` has no key for them.
6. `Gaps` (row 8): computed on every `assemble` and discarded by `Compile`, so it is in
   the Go code but **not** in `Result`. It is one line to put in `Result` (`inspect.go:176`),
   after which it joins list 1.

## Computed but not exported from the checker (or not exported from inspect)

Not in `inspect.Result`; the data is in `checker.Program`:

1. `Program.Tests` (`checker.go:359`), including `Test.Failure` for `rejects` (row 14, 15).
2. `Program.Foreign`, `HostServices`, `DefaultLayers` (`checker.go:374, 378-379`) (row 17).
3. `Program.RefinedTypes`, `Refinements` (`checker.go:382, 387`) (row 19).
4. `Program.Lemmas`, `BoundedGroups`, `Marked`, `ImportedMarked` (`checker.go:356, 365, 369-370`)
   (rows 20, 21).
5. `Binding.Requires`, `.Clause`, `.Lemma` (`checker.go:305-322`) (row 2).
6. `Program.Implementations`, `ExprInfo.Dictionaries` (row 23).
7. `Program.BodilessFacts`, `PrimitiveFacts`, `InlineTests` (`checker.go:391, 395, 398`):
   internal to the checked build.

Not kept anywhere, so exporting needs new checker code (the proof is discarded on success):

1. Which fact discharged each `requires` conjunct at each call site (row 3).
2. Each refinement the decider proved, with its span (row 5).
3. The interval bounds the decider used (row 6).
4. The facts in scope at a point (row 22).
5. An exhaustive match's success record (row 13).
6. A test's "deterministic" verdict as a report (row 14): implied by acceptance, never stated.
7. A handler-to-tag map for the error channel (row 18).
