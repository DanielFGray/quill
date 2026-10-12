# program/tasks

[effect-smos](../../../effect-smos), a terminal task manager on Effect 4, Solid
and opentui, written in Quill. It is target program 5
(design.md#target-programs): an interactive program with a store, a clock, a
terminal and a UI library, where programs 1 to 4 have none of the four.

It is written against the language Quill should be, and it does not build yet.
`DEFECTS.md` lists each gap and its prog task, and the cost of each design
decision the port followed.

## Files

| Quill | effect-smos | What it holds |
|---|---|---|
| `entry.quill` | `src/entry.ts`, `test/entry.test.ts` | The entry tree, paths into it, calendar days |
| `commands.quill` | `src/commands.ts`, `test/commands.test.ts` | Capture, edit, remove, state changes, snooze, `next`, `agenda` |
| `view.quill` | `src/view.ts`, `test/view.test.ts` | What each screen's lines say |
| `store.quill` | `src/store.ts`, `test/store.test.ts` | The `store` service and its SQLite layer |
| `app.quill` | `src/app.tsx` | Model, Message, `update`, Command, `view`, in the Elm style on quill/fold |
| `stories.quill` | `test/ui.test.ts` | The UI tests, as folds of messages through `update` |
| `main.quill` | `src/index.ts` | The layers, and the run |
| `live.quill` | — | The same screen on quill/live, Solid's model, to show markup is not tied to one library |

## What the port changes

- **Every command is pure.** effect-smos's commands are Effects for two
  reasons: they read the clock, and they fail with `NoSuchEntry`. Here the key
  press carries its instant, and a path carries `within(tree, at)`, so a
  command cannot miss. effect-smos's three `NoSuchEntry` tests are `rejects`
  cases: a path that no check produced does not type.
- **A day is checked once.** effect-smos checks a date in `update`, in capture
  parsing and in the store. Here `IsoDate` is a refined type, so `BadDate` and
  `InvalidEntry` have no case left.
- **The UI tests need no terminal.** effect-smos renders to a mock terminal,
  sleeps 50 ms after each key and polls frames. A story here folds messages
  through `update` and reads the model, the commands and the rendered lines.
  The clock is the `at` on each key, so `@tomorrow` is checked against the
  exact day.
- **The zone is a parameter.** effect-smos reads the host zone inside
  `isoDate`, so its tests see a different "today" east of UTC+6.
- **The store is a service.** effect-smos's UI tests write a database file for
  every case. Here only `store.quill`'s own tests touch a file.
- **A path replaces object identity.** effect-smos finds an entry with
  `indexOf`, so the view must hold the object the tree holds.

## Tests

effect-smos has 62 tests. The port has 17 stories (the 16 UI tests, and one for
a failed save) with 1 `rejects` case, 10 entry tests, 19 commands tests with 4
`rejects` cases, 8 view tests, and 2 store tests with 1 property. The property
stands in for three store tests: round trip, free state names, and sibling
order.
