# program/signup

A sign-up service in several resource modules, with tests that supply fake
modules in a provide. It is the program that uses the build strategies of
design.md#build-strategies, and the cached-load idiom of design.md#build-failure.

    quill test -runtime runtime/js/index.js program/signup/signup_test.quill

## The modules

| Module | What it is |
|---|---|
| `mail.quill` | `send`, with no body. The host or a provide supplies it. |
| `source.quill` | `fetch` of the known names, with no body. It may fail with `Unavailable`. |
| `directory.quill` | `known(name)`. Its build step holds the fetch as a cached effect, so every lookup reads one load, a failed load included. |
| `report.quill` | `summary`. Its build sends a mail, so a provide that may not read it builds it with `lazy`. |
| `signup.quill` | `register(name)`: a known name fails with `Taken`, and a new name gets a welcome mail. |
| `outbox.quill` | A fake for Mail that keeps each message. |
| `good_source.quill`, `down_source.quill`, `slow_source.quill` | Fakes for Source: one that answers, one that always fails, and one that waits on the clock. Each counts its fetches. |

## What the tests show

- **A module is a fake.** `provide { Mail: Outbox.layer, Outbox: Outbox.layer }` supplies
  Mail's label with Outbox's default layer. The two keys name one layer value,
  so the provide builds it once, and the test reads the messages that `register`
  sent.
- **`fresh(Outbox.layer)`** under Mail is a second build: the Outbox label reads an
  outbox that holds no messages.
- **`lazy(Report.layer)`** builds Report at its first read. A body that never reads it
  sends no "report started" mail.
- **`cached`** in Directory's build step loads the names once for every lookup,
  for lookups that run at the same time, and for a load that fails.
