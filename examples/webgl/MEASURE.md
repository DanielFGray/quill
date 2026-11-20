# WebGL slice size

The measured TypeScript slice is selected by symbol from the read-only game source:

- `engine/gl.ts`: `createContext`, `compile`, `bindStandardAttribs`, the `Shader`
  program field plus its constructor and `use`, and the `Mesh` fields, constructor,
  `draw`, and `dispose`.
- `shell/frame-loop.ts`: the `frame` callback and `start` function inside
  `acquireFrameLoop`. The callback's `onFrame(dt)` is the source's draw hook.

The Quill side is all of `main.quill`, including the hand-written foreign signatures.
`mesh.js` supplies the typed-array data. The playground frame supplies the canvas and
animation-frame host function.

Run `node examples/webgl/measure.mjs` from the repository root to reproduce the counts.
The script extracts those TypeScript symbols by name, strips line and block comments
outside strings, and counts physical nonblank code lines. Tokens are counted after
comment removal by splitting string literals, identifiers, numeric literals,
multi-character operators, and punctuation into one token each. A written type
annotation is one explicit parameter, return, field, or foreign member type site;
inferred locals and the compiler-generated types are not counted.

| Side | Non-comment lines | Tokens | Written type annotations |
|---|---:|---:|---:|
| Quill | 230 | 2,089 | 60 |
| TypeScript | 112 | 775 | 28 |

The TS slice includes its scoped `start` and `frame` functions. The Quill program draws
one lit, rotating mesh and recurs through rAF. The watchdog uses frame heartbeats to stop
unresponsive programs, and the Stop control removes a responsive animation on request.
Round 2 declares GL state changes and resource creation as performing foreign members;
their `Effect<never, never, ...>` signatures account for the updated Quill size.
