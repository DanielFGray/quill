# Capability surface across two hosts

Program: `~/build/gametests/noneuclid`. Two hosts in production use:

1. **Browser** — WebGL2 play client (`src/main.ts`, `src/shell/*`, `src/engine/*`).
2. **Bun server** — HTML front door, SQLite store, Levels RPC, Vite proxy or static
   play (`src/server/main.ts`).

Quill design.md#capability-record-surface: a capability is a **row label whose value is a record of functions**;
browser and server may provide different implementations of the same surface.

## Where the program crosses a host boundary

### A. Browser page entry ↔ DOM / WebGL / rAF / input

| Need | Where acquired | What is held |
|------|----------------|--------------|
| `#app` mount | `shell/boot.ts:19–23` `document.getElementById` | `HTMLElement` in `AppMount` |
| Boot JSON | `shell/boot.ts:26–42` `#boot-payload` text | `BootPayload` in `AppBoot` |
| Canvas | `shell/view.ts:23–28` `document.createElement('canvas')` | `HTMLCanvasElement` in `AppCanvas` |
| WebGL2+stencil | `shell/view.ts:38–44` → `engine/gl.ts:16–31` `getContext('webgl2', { stencil: true })` | `WebGL2RenderingContext` in `AppGL` |
| Frame clock | `shell/frame-loop.ts:29–50` `requestAnimationFrame` / `cancelAnimationFrame` | imperative loop handle |
| Pointer/keyboard | `engine/input.ts:294+` `window`/`document`/`canvas` listeners, `requestPointerLock` | mutated `Input` object in `AppInput` |
| Fatal UI | `main.ts:27–31`, `:166–169` | writes DOM |

Entry runner: `shell/run.ts` — `Runtime.makeRunMain` with a **no-op exit code sink**
("No process.exit"). That is itself a host policy difference from the server.

### B. Browser ↔ network (to the Bun host)

| Need | Where | What |
|------|-------|------|
| Levels read RPC | `api/rpc-client.ts` `Socket.layerWebSocket` + `location.host` | `LevelsClient` service |
| Levels write RPC | same, `LevelsWriteClient` (devtools) | write client |
| URL | `rpc-client.ts:11–14` `globalThis.location` | `ws:` / `wss:` |

The wire contract is `api/rpc.ts` (`LevelsReadRpcs` / `LevelsWriteRpcs`) — shared
**schemas**, not a shared host capability record.

### C. Bun server ↔ filesystem / SQLite / HTTP

| Need | Where | What |
|------|-------|------|
| Config | `server/main.ts` `Config.*` | ports, paths, `VITE_ORIGIN` |
| FS | `FileSystem.FileSystem` in `main.ts`, `store.ts`, `html.ts`, `seed-export.ts` | Effect platform FS |
| Path | `Path.Path` | dirname/resolve |
| SQLite | `SqliteClient.layer` + `SqlClient` in store/rpc | DB handle |
| HTTP | `BunHttpServer.layer`, `HttpRouter`, static or Vite proxy | server |
| Runtime | `BunRuntime.runMain` | process entry |

`BunServices.layer` bundles platform services; application code mostly asks for
`FileSystem` / `Path` / `SqlClient` / config tags.

### D. What is *not* a cross-host capability

`AppGame` holds a `Game` (`shell/game.ts`) — the whole simulation. That is an
application service, not a host capability. Same for `ServerUpdates`,
`MachineRegistry`, `AppEditor`: in-process Effect services.

## Does this program's shape fit "capability = record of functions"?

### Fits well

**Filesystem / path / config-shaped** server needs map cleanly onto design.md#capability-record-surface:

```quill
foreign bunHost : {
  file: {
    readFileString: string -> string,
    writeFileString: string -> string -> unit,
    makeDirectory: string -> unit,
  },
  path: {
    resolve: string -> string,
    dirname: string -> string,
  },
}
```

Effect's `FileSystem` is already a surface of functions. A Bun vs Node vs test
implementation of the same record is exactly the design.md#target-neutral-host/design.md#capability-record-surface story.

**RPC as pure protocol** is shared without being a host capability: both sides
speak the same schemas. The *transport* differs (browser WebSocket constructor vs
Bun HTTP upgrade) and *would* be host-provided functions.

### Does not fit without stretching

**WebGL2 as used here** is not a closed record of pure functions. The program
stores the live `WebGL2RenderingContext` (`AppGL`) and calls through a large
imperative, stateful API (`engine/gl.ts` `Shader`, buffers, stencil state,
`renderer.ts` hundreds of `gl.*` calls). Capabilities in Quill are records of
functions with types like `string -> bytes`. Encoding WebGL that way means either:

1. A capability record with every GL entry point the engine touches (huge, still
   hiding mutable GPU state behind an opaque world), or
2. An opaque handle (`glContext`) plus a smaller record of operations — but the
   grammar's foreign story is "capability label → record of functions", and the
   handle's *identity* / lifetime is scope territory (design.md#no-linear-types), not illustrated as a
   first-class opaque non-function value in the capability record.

The engine's actual shape is: **service holding a mutable host object**. That is
Effect `Context.Service<AppGL, GL>`, not design.md#capability-record-surface.

Same mismatch, smaller:

- `AppCanvas` / `AppMount` hold DOM nodes.
- `AppInput` holds a mutable input state machine fed by DOM events.
- `acquireFrameLoop` closes over `requestAnimationFrame` (host scheduler), not a
  pure `tick: float -> unit` the program owns.

### Cross-host sameness

design.md#target-neutral-host/design.md#capability-record-surface anticipate **one** capability surface with two host implementations. This
program does **not** share a capability surface across browser and server:

| Concern | Browser | Server |
|---------|---------|--------|
| Graphics | WebGL2 required | absent |
| DOM / rAF / pointer lock | required | absent |
| SQLite | absent | required |
| HTML template / static files | consumes | provides |
| Levels data | RPC client | RPC server + store |

What is shared is the **Levels RPC schema** and level/tunables documents — application
protocol — not a host capability record. The honest reading: target-neutral host
interfaces are real for FS-like services; this engine's two hosts are
**intentionally asymmetric**. A Quill port would declare **different** foreign
rows for the two programs (client main vs server main), not one row implemented
twice.

## What the host must provide (checklist)

### Browser host (client `main`)

- DOM query/create (`getElementById`, `createElement`, textContent / append).
- Canvas + WebGL2 context with stencil (≥8 bits) and the GL call surface used by
  `engine/gl.ts` + `renderer.ts`.
- `requestAnimationFrame` / `cancelAnimationFrame`.
- Window/document events; pointer lock.
- `location` for WebSocket URL; WebSocket constructor.
- No `process.exit` (page fiber teardown is a no-op).

### Bun host (server `main`)

- `FileSystem` + `Path`.
- SQLite client.
- HTTP server + WebSocket upgrade for `/rpc`.
- Env/config.
- Optional outbound HTTP to Vite (`proxy.ts`) in dev.

## Verdict

- **Capability-as-function-record fits** the server FS/path (and would fit a thin
  RPC transport API).
- **It does not fit** the browser graphics/input surface as this program is
  written: those are mutable host objects in Effect services.
- **Two hosts, one surface** is not what this codebase does; it runs two different
  surfaces and shares a schema across the wire.

Weak: a redesigned Quill client might wrap GL behind a tiny capability
(`drawFrame`, `resize`, …) and keep GPU details in the runtime. That would fit
design.md#capability-record-surface but is not this program's shape — unverified as a port strategy, only noted
as an escape hatch.
