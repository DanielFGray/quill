# What program/posts needs that Quill does not have yet

Found by probing with `go run ./cmd/quill check` (the compiler built from this
checkout) and `quill test`, while writing `SIGNATURES.md`. Each entry gives the
line, the message, and what closes it. A probe that passes is not listed. None of
these has a prog task of its own unless the entry says so.

## Resource-lifetime layers (the example in SIGNATURES.md, section 2)

### P1 — The label shorthand in a layer type does not parse

**Closed:** it parses and expands (design.md#r-is-a-record). The layers in `schema.quill` still fail to check for other reasons, listed under "Found checking the whole program" below.

- **Line:** `Effect<{ audit }, (ConnectFailed), { connection }>`
- **Message:** `expected P21 LabelType: use : here`, at the `}` after `audit`.
- **Also at:** `schema.quill:104` (`{ sql }`), `:114`, `:141`, and the rest of the
  layer types in `schema.quill`.
- **Needs:** the shorthand of the quill task "Module-owned facts, opaque types, and
  assume on foreign declarations": a bare label stands for the label with its
  declared surface.

### P2 — A layer cannot hold its dependency's surface

- **Line:** `c <- connection,` in a layer body, then `c.run(...)` inside a method.
- **Message:** `unbound name connection`.
- **Effect:** a method that uses `connection` must call it as `connection.run(...)`
  at the call, so `connection` is in the R of *each method*. The store's service
  surface has to say so: `titles: unit -> Effect<{ connection: … }, never, Array<string>>`,
  not `titles: unit -> Array<string>`. Every consumer then sees the connection.
- **Compare:** effect-web-template does the same: `yield* KyselyDB` inside each
  method (`server/services/posts.ts:40`). The design wants the layer to read its
  dependency once, as `provide-layers.quill` does for a plain value
  (`dbId <- db.getDb(())`).
- **Needs:** a way to read a service as a value in a layer body, or a rule that a
  layer's methods take the layer's R as their own (design.md#layer-is-an-effect).

### P3 — A service surface must repeat the surface of every service it reads

- **Line:** `service invites : { pending: unit -> Effect<{ connection: …, orgStore: { names: unit -> Effect<{ connection: … }, never, Array<string>> } }, never, int> }`
- **Message** when `orgStore` is left out: `row labels differ: expected none; found orgStore`.
- **Effect:** the label shorthand (P1) would shorten this, but the surface still
  names `orgStore` and `connection`. The service `invites` leaks which services its
  implementation uses.
- **Needs:** the same as P2.

## schema.quill and posts.quill: lines that do not parse today

These are the pieces the quill task "Module-owned facts, opaque types, and assume on
foreign declarations" proposes, plus two library gaps. Parse errors come first, so the
checker has not read these files past them.

### P4 — `opaque type`, `fact` and `assume`

- ~~`schema.quill:52` `opaque type Viewer = …`~~ — closed: it parses and checks (design.md#opaque-types).
- `schema.quill:61`, `:63`, `:68` `fact canSee(who, post) = …` — `expected P17 ValueDecl: use = here`.
- ~~`schema.quill:114`, `:144` `assume postgresStores : …`~~ — closed: it parses and checks (design.md#assume). The file still stops at P1 (label shorthand) and P5 (second spread).
- **Needs:** the three forms of that task.

### P5 — A record update with two spreads

**Closed:** `{ ...p, ...values }` parses, checks and emits (design.md#record-update). `values` must have a known record type at that point; see P10.

- **Line:** `schema.quill:162` `{ ...p, ...values }`
- **Message:** `expected P45b RecordField: use a lower-case field name here`, at the
  second `...`.
- **Needs:** a rule for spreading a second record, or `{ ...p, body: values.body, privacy: values.privacy }`
  in the source.

### P6 — `Effect.forEach` and `Effect.either` as expressions

**Closed by rewriting the program:** `posts.quill` uses `forEach` from `stdlib/concurrency.quill` and an Effect match on `PostNotFound`. The language has no `Effect.forEach` or `Effect.either`.

- **Lines:** `posts.quill:97` `Effect.forEach(readers, reader -> …)` and `:152`
  `Effect.either(editPost(…))`.
- **Message:** `expected P44 Atom: use a name, literal, unit or parenthesised expression`,
  at `Effect`.
- **Needs:** the `Effect` functions of gap D1 in `program/tasks/DEFECTS.md`
  (`either`, `forEach`).

### P7 — A helper that builds a Ref is not annotated

- **Line:** `posts.quill:130` `recording = () -> { let replies = Ref.new([]); … }`
- **Message:** `the type of recording is not fully determined; annotate it (unit -> Effect<…>)`.
- **Effect:** every test helper needs a written type before the elements of the
  `Ref` are known from a later use. The fix is the annotation in the message.
- **Needs:** either the annotation in the source (done in the SIGNATURES.md example)
  or inference that waits for the use.

## Not defects, but seen

- A `provide` puts the typed failure of a layer in the error row, and `main` must
  handle it (`S4: main leaves a typed error unhandled`). The example handles
  `ConnectFailed` in `wiring`. This is the rule working.
- `"a" + "b"` has no implementation (`no implementation for Add<string, string, out>`).
  The example avoids string joining.

## Found checking the whole program (ts-4bf482)

`quill check program/posts/posts.quill` now parses every file. `sql.quill` is a
local, in-memory stand-in for the missing library `quill/sql`: the query builder
(`column`, `eq`, `all`, `matches`) and the `sql` service. The check still fails.
Each entry has its own prog task.

- **P8 — a service with polymorphic members** (`sql.call`): the layer type's surface
  is rigid, the call site's is instantiated, and they do not unify. Task ts-cfef0e.
- **P9 — a layer member that reads another service**: same as P2 above; the
  surface types a member as a plain value, while `sql.select(...)` is an Effect.
  Task ts-dae147.
- **P10 — a layer member lambda gets no expected type**: `values` in
  `{ ...p, ...values }` is unresolved when the spread is checked. Task ts-563010.
- **P11 — a fact with a body cannot run as a boolean**: `canSee(viewer, p)` inside
  `Array.filter` in `memoryStores`. Task ts-99ee18.
- **P12 — a record-braced `type` is nominal**: `type Post = { … }` rejects a record
  literal and an open-row function such as `p -> p.id`. The program is written as if
  it were structural, so every `Post`, `User` and `Fixture` literal and the column
  readers fail. Task ts-af7987.
- **P13 — lambda parameters take no annotation**: `(p: Post) -> …` does not parse.
  Task ts-223ff3.

Changes the program already made to fit the language as it is: the id types use
constructors `UserIdOf`, `PostIdOf` and `OrgIdOf` (a type and a constructor cannot
share a name, S7), `length` is `String.length`, and `posts` columns carry a reader
function because the stand-in cannot look up a field by name.
