# The playground

A browser page that compiles Quill with the Go compiler built to WASM, runs the emitted
module in a Worker against runtime/js, and shows the trees, the emitted JavaScript, the
result, and the E and R rows. The design record is the prog epic "Playground: inspect AST,
emitted JS, run result, and the E and R channels".

## Stack, and the priors that are wrong for it

- **Effect 4** (`effect` 4.x). Before writing any Effect code, read
  `node_modules/effect/AGENTS.md` completely and follow its links. For APIs it does not
  cover, read `node_modules/effect/src`. Effect 3 knowledge is a bug source here.
- **Solid 2** (release candidate). Read `node_modules/solid-js/CHEATSHEET.md` before writing
  a component. DOM APIs and JSX types live in `@solidjs/web`, not `solid-js/web`. Solid 1
  and React patterns are both wrong here.
- **TypeScript 7** (the native compiler) patched by `@effect/tsgo`, so `tsc` reports Effect
  diagnostics (a floating Effect, an unhandled error or requirement) as type errors.
- CodeMirror 6, Vite 8, Vitest, oxlint, oxfmt.

## Commands

```bash
bun run typecheck   # tsc with the Effect language service; the gate
bun run lint        # oxlint, type-aware, with @effect/tsgo's recommended Effect rules
bun run fmt         # oxfmt; run on files you changed before you report
bun run test        # vitest; tee the output to a file
bun run build
```

## Shape

- `src/compiler/` loads the WASM compiler. The TypeScript form of the `internal/inspect`
  contract is `@quill/runner-core/contract` (`runner-core/contract.ts`), which the playground
  imports as a workspace package. Go is the source of truth: when the contract changes, it
  changes in `internal/inspect` first.
- `runner-core/` is the DOM-free runner (`@quill/runner-core`): the execute, display, trace
  and host-stub code the Worker and the node CLI share. See `runner-core/AGENTS.md`.
- `src/runner/` runs emitted modules in a Worker against a recording host.
- `src/app/` is the UI.

Each directory that needs build-time files (the WASM, the runtime) exports its own Vite
plugin, and `vite.config.ts` composes them.
