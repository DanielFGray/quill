# WebGL FFI friction

Source: `~/build/gametests/noneuclid/src/engine/gl.ts` and
`~/build/gametests/noneuclid/src/shell/frame-loop.ts` (read-only). The Quill program
ports context creation, shader compilation/linking/use, static indexed mesh upload and
drawing, plus a recurring requestAnimationFrame render loop.

## F2 — Typed-array values

- **Tag:** can't express
- **Source:** `Mesh` receives `Float32Array` and `Uint32Array` values and uploads them with `bufferData`.
- **Closest:** `makeVertices` and `makeIndices` are imported from `mesh.js`. The `Mesh` value keeps both arrays, and Quill reads the index count through the declared `length` property.
- **Cost:** the triangle's 33 vertex floats and three indexes live in JavaScript. Quill performs the buffer allocation, binding, four attribute setups, upload calls, and draw, but cannot author the data values itself yet.

## F4 — Nullable input to bindVertexArray

- **Tag:** can't express
- **Source:** `gl.bindVertexArray(null)` unbinds the VAO after setup in `Mesh` construction.
- **Closest:** the demo leaves its single VAO bound during creation and binds it again before every draw. `Option<VertexArrayHandle>` cannot be declared as a foreign argument because Option conversion is only defined for nullable foreign results.
- **Cost:** safe for this one-mesh page, but another mesh builder sharing the context would need an explicit unbind operation or a supported nullable argument representation.

## F5 — Boolean values in expressions

- **Tag:** expressible but longer
- **Source:** `getContext` takes false and true boolean options, and `vertexAttribPointer(..., false, ...)` sets the normalized flag for each mesh attribute.
- **Closest:** `main.quill` uses `0 == 1` for false and `0 == 0` for true because `true` and `false` are accepted as patterns but not as expression atoms. The context options are a Quill record literal, and the stencil-bit minimum is checked in Quill with `getParameter` and `STENCIL_BITS`.
- **Cost:** boolean values take comparisons whose purpose is not obvious at the call site.

## F6 — Nested handling of nullable WebGL resources (resolved)

- **Tag:** resolved by `Option.orFail`
- **Source:** WebGL creators such as `createShader`, `createProgram`, `createVertexArray`, and `createBuffer` return nullable handles. The TypeScript source uses non-null assertions (`!`) for these handles; `createContext` checks its nullable context and throws if WebGL2 is unavailable.
- **Closest:** the Quill declarations expose creator results as `Effect<never, never, Option<Handle>>`. `Option.orFail(option, failure)` turns a `None` into a typed error, so `shader <- Option.orFail(made, ShaderCreateFailed { stage: stage })` is one flat step. A bool check (compile status, link status, stencil bits) uses the local helper `failUnless(passed, failure)`.
- **Resolution:** `createShaderProgram` went from nine levels of nesting to a flat `do` block, and no `None -> ok(None)` arm is left. Each function's error row names what can fail (`ShaderCreateFailed`, `ShaderCompileFailed`, `ProgramLinkFailed`, `MissingUniform` and so on), and `main` matches on the whole row once. A missing resource still ends setup and draws nothing, as before. `failUnless` stays local until a second program needs it.

## Wins

- **Tag:** better than TS
- **Source:** direct `requestAnimationFrame(frame)` callback with scoped frame work.
- **Closest:** `nextFrame` returns an Effect that completes on the next rAF callback. Quill draws after each frame and then waits for the next one. The frame sends a heartbeat for each delivered callback, and `main` stays open until the user stops the frame.
- **Cost:** stopping removes the frame, which ends its animation and releases its browser resources.

- **Tag:** better than TS
- **Source:** `gl.createShader`, `gl.createProgram`, `gl.createBuffer`, and `gl.createVertexArray` can return null.
- **Closest:** each FFI result is declared as `Option<OpaqueHandle>` and becomes Quill's `Some` or `None` at the boundary.
- **Cost:** no non-null assertion is needed for those calls; the setup path handles absence explicitly.

- **Tag:** better than TS
- **Source:** receiver methods such as `gl.compileShader(shader)`, `gl.bufferData(...)`, and `gl.drawElements(...)`.
- **Closest:** `method` declarations take the receiver first and emit the corresponding direct JavaScript method call. The GL handles, numbers, booleans, shader sources, and typed-array objects cross unchanged.
- **Cost:** the declarations are hand-written, but the call sites do not carry conversion wrappers or receiver plumbing.
