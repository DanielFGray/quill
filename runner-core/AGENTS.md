# runner-core

Runs an emitted Quill module against recorded host stubs and returns a timeline of calls, prints, faults and trace events. It also holds the compiler contract (`contract.ts`) and the byte-offset helpers (`offsets.ts`). It imports nothing from the DOM, Worker, iframe or service worker, so the playground and node share it.

- `bun runner-core/cli.ts <entry.quill>` builds the program with `go run ./cmd/quill build -entries` (so the module exports `$entry`, design.md#run-entry), runs it against the `host.js` beside the entry (or `examples/services/host.js` stubs when there is none), prints the timeline text and then the result line, and exits 1 when the run fails.
- `cd playground && bun run test` runs this package's tests with the playground's; `bun run lint` and `bun run fmt` cover it too (the scripts reach it as ../runner-core).
- The playground depends on this package as the workspace package `@quill/runner-core`, and imports each module by subpath (`@quill/runner-core/protocol`); the repo root `package.json` lists both workspaces.
- Worker and frame message shapes stay in `playground/src/runner`, which converts core events at the boundary.
