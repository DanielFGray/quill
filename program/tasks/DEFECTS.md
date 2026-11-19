# What program/tasks needs that Quill does not have yet

Program: `~/build/effect-smos` (read-only), a terminal task manager on Effect 4,
Solid and opentui. The port is target program 5 (design.md#target-programs).

Each `*.quill` file here is written as it would be in the language Quill should
be, so none of them builds yet. Each file's header lists what blocks it. Three
rules decide what a file says when the language says no:

1. **A gap keeps the ideal code.** The file writes what it should be able to
   write, and the gap is listed below with the prog task that closes it.
2. **A decision is followed.** Where the design rules the ideal code out, the
   file follows the design. The cost is listed below, so the decision can be
   weighed again against a real program.
3. **A mistake is fixed.** A form that the language already has under another
   spelling is rewritten. It is not listed.

Find each task's state with `prog show <id>`.

## Gaps

### D1 — The standard library

- **Written:** `String` (join, contains, length, split, words, trim, padStart,
  padEnd, repeat, take, drop, dropEnd, head, chars, lines, replace,
  startsWith, toUpper), `Int` (max, min, parse), `Effect` (map, mapError, catchAll,
  either, forEach, forEachIndexed), and `Option` beyond the built-ins (flatMap,
  toArray, isSome).
- **Now:** `String` and `Int` are in the core (design.md#core-kernels), so
  seventeen of the eighteen `String` members and `Int.max` and `Int.min` check and
  run with no import. `String.padEnd` takes a fill, so the two `view.quill` call
  sites read `String.padEnd(label, 10, " ")` and
  `String.padEnd(state(e) |> Option.getOrElse(""), 9, " ")`. `String.chars`
  counts UTF-16 code units (design.md#code-units), so a character above the basic
  plane is two presses in `stories.quill`; the program needs no handling for
  that. `String.head` and `Int.parse` return `Option`: they are prelude members
  the checker merges into the `String` and `Int` namespaces (design.md#core-kernels),
  with `Int.isNumeral` and `Int.fromNumeral` as the core kernels behind `parse`
  (design.md#int-parse). `Effect` is a keyword, so `Effect.map` does not
  parse. The built-in `Option` has `map`, `getOrElse` and `andThen`. `flatMap` is
  written because the Monad protocol names it (design.md#protocols).
- **Dates and zones are done:** `Date`, `Zone` and `IsoDate` live in `quill/time`
  (design.md#time). The qualified spelling `Date.inZone` and `Zone.utc` is not
  available to a library module, which cannot export an uppercase value, so the
  program imports flat names (`inZone`, `utcDay`, `plusDays`, `utc`) and keeps its
  own `isoDate`, `addDays` and `instant`. `os.timeZone()` is now `timeZone.local(())`.
- **Tasks:** ts-c061c7 (Functor, Monad and Foldable in Quill), ts-5f730b (dates and
  zones).

### D2 — A refinement predicate that calls a function

- **Written:** `type IsoDate = string where s -> isCalendarDay(s)`, and
  `"2026-10-15"` wherever an `IsoDate` is expected, in fixtures and tests.
- **Now:** "unbound name": a type's predicate cannot see value declarations.
  The checker never reads a function's body (design.md#let-equations), so it
  cannot prove a literal is a calendar day either. The task records that open
  point.
- **Task:** ts-8154f6.

### D3 — Facts a module owns

- **Written:** `fact within(tree, at)` in `entry.quill`; `assume` on `locate`
  and `check`; `Located`, `Row` and `AgendaDay`, aliases with a value parameter
  that their refinement names (`alias Located<t: Array<Entry>>`).
- **Now:** the three forms parse and check (design.md#value-parameters,
  design.md#assume). What `quill check entry.quill` still reports is D1 and D5
  (`Date`, `Zone`). `commands.quill` and `view.quill` stop at other gaps first:
  a parse error at `commands.quill:207`, and imports of names `entry.quill` does
  not export (`within`, `locate`, `check`).
- **Task:** ts-513d24, ts-423704. program/posts needs the same three.

### D4 — quill/clock

- **Written:** `clock.now()` and `systemClock` in `main.quill`.
- **Task:** ts-90dd16.

### D5 — quill/sqlite and quill/os

- **Written:** the `sqlite` service (open, run, all with a decoder derived from
  the row type, transaction) and the `os` service (home, exists, makeDirs,
  dirname, tempDir, timeZone, printError, exit), with Bun and Node layers.
- **Task:** ts-739180.

### D6 — Tuples (resolved by ts-9133fb)

- **Written:** `match (head, word) { ... }` in `commands.quill`, `entry.quill`
  and `app.quill`, and tuple values in `stories.quill`.
- **Now:** tuples of two or three elements parse, check and emit, so the
  written `match (head, word)` arms build (design.md#tuples).

### D7 — Puns in constructor payloads and field patterns (resolved by ts-00d075)

- **Written:** `SaveFailed { cause }`, `Pressed { key, at } ->`,
  `Title { value } ->`, `ReadFailed { path, cause } ->`.
- **Now:** puns work in constructor payloads and field patterns
  (design.md#record-puns).

### D8 — A lambda of no parameters (resolved by ts-b10553)

- **Written:** `load: () -> { ... }` for a service method of type
  `unit -> T`, and `Effect.map(() -> None)` over a unit result.
- **Now:** `() -> body` defines a function of no parameters, called `f()`
  (design.md#one-call-form).

### D9 — Markup

- **Written:** `view` in `app.quill` and `Frame` in `live.quill`, in JSX.
  `Frame` is a component, so its name is capitalised.
- **Now:** no markup, and P17 allows only a lower-case value name.
- **Tasks:** ts-4c8f62 (grammar; its log records the capitalised name),
  ts-a1bcfa (hole and element protocols).

### D10 — The UI libraries and a terminal renderer

- **Written:** `quill/fold` (Program, Node, Fold.run), its terminal target
  (box, text, keys, resizes, terminal, opentui, and `lines`, which renders to
  strings for the stories), and `quill/live` (Atom, For, Show).
- **Tasks:** ts-8a31f5 (Elm-style library), ts-1dcd95 (terminal renderer),
  ts-d236b3 (run-once library).

### D11 — `use` bindings

- **Written:** `use db <- sqlite.open(path);` binds a resource for the rest of
  a block and releases it when the block ends.
- **Task:** ts-c0a298.

### D12 — Property tests with derived generators

- **Written:** `property "save then load gives the same tree" = (tree:
  Array<Entry>) -> ...` in `store.quill`. It stands in for effect-smos's
  round-trip, state-name and sibling-order tests.
- **Task:** ts-fd2a1f.

### D13 — Service labels in layer types

- **Written:** `Effect<{ sqlite, os }, never, { store }>`.
- **Task:** ts-93ae60. program/posts needs it too.

### D14 — String ordering (resolved by ts-0150ba, ts-cbf7e0)

- **Written:** `day > today` on two IsoDates, `Array.sortUnique` over days, and
  `key.sequence >= " "`. Remainder is now `%` (design.md#int-division).
- **Now:** string implements `Ord` by UTF-16 code unit, so `<` / `<=` / `>` / `>=`
  work on strings and emit the plain JavaScript operator (design.md#ord);
  int `/` and `%` are operators that demand `b != 0` (design.md#int-division).

### D15 — Annotated binds

- **Written:** `rows : Array<EntryRow> <- sqlite.all(db, ...)`, so the row
  decoder comes from the stated type.
- **Now:** P35b has no annotation on a bind.
- **Task:** ts-824441.

## Costs of decisions

### C1 — `_` is only a capture

design.md#capture. A lambda that ignores an argument that is not unit names
the argument: `subscriptions: ignored -> [...]` in `app.quill`, and
`rebuild(tree, at, ignored -> [])` in `entry.quill`.

### C2 — `provide` takes a record

design.md#provide-over-records. A layer that is a call needs a label that
nothing reads: `provide { store: sqliteStore(path) } in ...`, in `main.quill`
and three tests in `store.quill`.

### C3 — The pipe binds more loosely than a comparison

Grammar P37i. A comparison of a piped value needs parentheses:
`(saved(after.commands) |> Option.map(f)) == Some { value: x }`, in the
assertions in `stories.quill` and `commands.quill`.

### C4 — `let rec` is a top-level declaration

design.md#let-rec. `build` in `store.quill` cannot close over the grouped rows
of `readAll`, so the groups go in as one parameter.

### C5 — The checker never reads a function's body

design.md#let-equations. `locate` and `check` state `within(tree, at)` with
`assume`. Nothing proves that a path they return reaches an entry, and the
compiler lists both assumptions.

## Found checking `entry.quill`

`go run ./cmd/quill check program/tasks/entry.quill` reports the errors listed under
"Open". Fixed in the program, none of them a language gap:

- **E1 — a record-braced `type` is nominal** (design.md#distinct-record-types). `blank`
  builds `Entry { ... }`, `withState` builds `StateChange { ... }`, `Located` is built
  with its constructor, and the tests compare `StateChange` values. A record update
  `{ ...e, history: ... }` of an `Entry` stays an `Entry` (design.md#record-update).
- **E2 — a name the language spells otherwise.** `Array.flatMapIndexed` is
  `Array.flatMap`, whose callback takes the index. `Option.flatMap` is `Option.andThen`.
  `show` is `Int.toString`. `Array.contains(done, x)` is `Array.any(done, d -> d == x)`.
  `Array.last(xs)` is `Array.get(xs, Array.length(xs) - 1)`.
- **E3 — `Array.splice` and the unreachable arm of `rebuild`.** `rebuild` walks every
  sibling with `Array.flatMap` and compares each index with the path's head, so a path
  that reaches nothing leaves the entries as they are. No arm is dead, so there is no
  `unreachable` and no `assume`. `within` has no body, so the decider could not have
  proved an index in range.
- **E4 — a signature on each recursive helper** (`locateUnder`, `entryAt`, `rebuild`),
  `withState` and `stated`, so the checker does not infer a structural record for a
  named one.
- **E5 — a refined `StateName` against a string literal.** `state(e) == Some { value:
  "STARTED" }` does not unify `Option<StateName>` with `Option<string>`; the test maps
  the state to a bool first.

Open (each line is a checker or library wall, not a program mistake):

- **`:20` `unbound name isCalendarDay`** and **`:262`-`:265` a string literal as an
  `IsoDate`** — D2 above, ts-8154f6. The seven literal errors follow from the first:
  while `IsoDate` has no predicate, no literal meets it.
- **`:158`, `:160`, `:166`, `:172`, `:259` `Zone` and `Date`** — D1 above, ts-5f730b
  (proposed). The tests that name `Zone.utc` cannot check until it lands.
- **`:180` `format` states its `IsoDate` result with `assume`** — the parts come from a
  `Date`, so the string is a calendar day, and the module that declares `IsoDate` states
  it. Blocked by D2 (the predicate's `isCalendarDay`) and by `assume` not yet taking a
  named refined result (ts-68a46f).
- **`:100`, `:104` `this value must imply ... within(t, p)` and `:242` `removeAt requires
  within(tree, root.at)`** — `Located<tree>` is never linked to the value `tree`
  (ts-423704, with a minimal repro). `locate` and `check` state the fact with
  `assume(at, within(tree, at))` where the value is built, in place of the earlier
  `assume locate` declaration (design.md#assume: a refinement a constructor demands of its
  argument is not taken from the declaration).
