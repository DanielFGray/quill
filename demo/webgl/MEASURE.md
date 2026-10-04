# WebGL slice size

The measured TypeScript slice is selected by symbol from the read-only game source:

- `engine/gl.ts`: `createContext`, `compile`, `bindStandardAttribs`, the `Shader`
  program field plus its constructor and `use`, and the `Mesh` fields, constructor,
  `draw`, and `dispose`.
- `shell/frame-loop.ts`: the `frame` callback and `start` function inside
  `acquireFrameLoop`. The callback's `onFrame(dt)` is the source's draw hook.

The Quill side is all of `webgl.quill`, including the hand-written foreign signatures.
The browser helpers in `index.html` are excluded from Quill counts: the typed-array
factories work around F2, while the draw-count waiter exists only to bound the browser
check and observe the queued callback after Scope closure.

Run `node demo/webgl/measure.mjs` from the repository root to reproduce the counts.
The script extracts those TypeScript symbols by name, strips line and block comments
outside strings, and counts physical nonblank code lines. Tokens are counted after
comment removal by splitting string literals, identifiers, numeric literals,
multi-character operators, and punctuation into one token each. A written type
annotation is one explicit parameter, return, field, or foreign member type site;
inferred locals and the compiler-generated types are not counted.

| Side | Non-comment lines | Tokens | Written type annotations |
|---|---:|---:|---:|
| Quill | 221 | 1,965 | 59 |
| TypeScript | 112 | 775 | 28 |

The TS slice includes its scoped `start` and `frame` functions, while this page's
loop is intentionally smaller: it draws one mesh and recurs through rAF, without the
source loop's start/stop handle, delta clamp, or frame counter. The browser check
closes the root run after three draws and measures the already queued callback.
Round 2 declares GL state changes and resource creation as performing foreign members;
their `Effect<{}, never, ...>` signatures account for the updated Quill size.
