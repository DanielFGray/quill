# WebGL FFI friction

Source: `~/build/gametests/noneuclid/src/engine/gl.ts` and
`~/build/gametests/noneuclid/src/shell/frame-loop.ts` (read-only). The Quill program
ports context creation, shader compilation/linking/use, static indexed mesh upload and
drawing, plus a recurring requestAnimationFrame render loop.

## F2 — Typed-array values

- **Tag:** can't express
- **Source:** `Mesh` receives `Float32Array` and `Uint32Array` values and uploads them with `bufferData`.
- **Closest:** `makeVertices` and `makeIndices` are declared in `webgl.quill`; `index.html` constructs the typed arrays. The `Mesh` value keeps both arrays, and Quill reads the index count through the declared `length` property.
- **Cost:** the triangle's 33 vertex floats and three indexes live in JavaScript. Quill performs the buffer allocation, binding, four attribute setups, upload calls, and draw, but cannot author the data values itself yet.

## F4 — Nullable input to bindVertexArray

- **Tag:** can't express
- **Source:** `gl.bindVertexArray(null)` unbinds the VAO after setup in `Mesh` construction.
- **Closest:** the demo leaves its single VAO bound during creation and binds it again before every draw. `Option<VertexArrayHandle>` cannot be declared as a foreign argument because Option conversion is only defined for nullable foreign results.
- **Cost:** safe for this one-mesh page, but another mesh builder sharing the context would need an explicit unbind operation or a supported nullable argument representation.

## F5 — Boolean values in expressions

- **Tag:** expressible but longer
- **Source:** `getContext` takes false and true boolean options, and `vertexAttribPointer(..., false, ...)` sets the normalized flag for each mesh attribute.
- **Closest:** `webgl.quill` uses `0 == 1` for false and `0 == 0` for true because `true` and `false` are accepted as patterns but not as expression atoms. The context options are now a Quill record literal, and the stencil-bit minimum is checked in Quill with `getParameter` and `STENCIL_BITS`.
- **Cost:** boolean values take comparisons whose purpose is not obvious at the call site.

## F6 — Nested handling of nullable WebGL resources

- **Tag:** expressible but longer
- **Source:** WebGL creators such as `createShader`, `createProgram`, `createVertexArray`, and `createBuffer` return nullable handles. The TypeScript source uses non-null assertions (`!`) for these handles; `createContext` checks its nullable context and throws if WebGL2 is unavailable.
- **Closest:** the Quill declarations expose creator results as `Effect<{}, never, Option<Handle>>`. `createShaderProgram`, `createMesh`, `createContext`, and `main` then match `Some` and `None` at each level.
- **Cost:** setup becomes nested matches with a `None` branch at each level instead of the TypeScript's direct handle flow and early failures. The Quill demo returns `None`/ends setup without the source's diagnostic exceptions, so the pixel check is the visible failure signal.

## Wins

- **Tag:** better than TS
- **Source:** direct `requestAnimationFrame(frame)` callback with scoped frame work.
- **Closest:** `raf` is declared as taking `float -> Effect<{}, never, unit>`, and `renderFrame(gl, shader, mesh)` is passed partially applied. The check closes the root run after three draws: the fourth browser callback is delivered after closure, but it performs no draw and logs no error. The TypeScript source explicitly stores and cancels its pending rAF handle in an `acquireRelease` finalizer.
- **Cost:** the browser still delivers one queued callback after Scope closure; the scoped dispatcher prevents Quill work from running, so no explicit cancellation finalizer is needed for safety.

- **Tag:** better than TS
- **Source:** `gl.createShader`, `gl.createProgram`, `gl.createBuffer`, and `gl.createVertexArray` can return null.
- **Closest:** each FFI result is declared as `Option<OpaqueHandle>` and becomes Quill's `Some` or `None` at the boundary.
- **Cost:** no non-null assertion is needed for those calls; the setup path handles absence explicitly.

- **Tag:** better than TS
- **Source:** receiver methods such as `gl.compileShader(shader)`, `gl.bufferData(...)`, and `gl.drawElements(...)`.
- **Closest:** `method` declarations take the receiver first and emit the corresponding direct JavaScript method call. The GL handles, numbers, booleans, shader sources, and typed-array objects cross unchanged.
- **Cost:** the declarations are hand-written, but the call sites do not carry conversion wrappers or receiver plumbing.
