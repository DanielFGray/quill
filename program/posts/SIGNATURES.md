# Signatures: three ways, a resource example, and the unproved obligations

Evidence for the owner's choice of signature syntax. No compiler change. It covers
the layers and three handlers of this program, written in three forms:

- **(a)** Quill today: `Effect<R, E, A>` with record braces, and the label shorthand
  that `schema.quill` already writes (`{ sql }` for a label with its declared
  surface). The shorthand does not parse yet (see `DEFECTS.md`, P1).
- **(b)** A named-slot form: `Effect<needs: {…}, fails: …, gives: …>`.
- **(c)** Effect-TS 4 (`effect@4.0.6`, the version in
  [effect-web-template](../../../effect-web-template)`/package.json:42`):
  `Effect.Effect<A, E, R>` and `Layer.Layer<ROut, E, RIn>`.

Each (c) entry is marked **cited** (the template has the code; file and line are
given) or **by analogy** (the template has no such code; the form is written in the
template's style and nothing is cited for it). Paths in (c) are relative to
`effect-web-template/`.

## 1. Layers and handlers side by side

### signedIn: the session of one request (`schema.quill:104`)

```
(a) signedIn : (sessionId: string) -> Effect<{ sql }, (SqlError | Unauthenticated), { session }>
(b) signedIn : (sessionId: string) -> Effect<needs: {sql}, fails: (SqlError | Unauthenticated), gives: {session}>
(c) signedIn : (sessionId: string) => Layer.Layer<Session, DatabaseError | Unauthenticated, PgRootDB>   // by analogy
```

The template does not build the session as a layer. It resolves it inside
`withAuthContext` (`server/db.ts:156-211`), which is
`<A, E, R>(effect: Effect.Effect<A, E, R>) => Effect.Effect<A, …, R | PgAuthDB | PgRootDB | SessionCookie>`:
the session reaches the handler as a transaction-local Postgres setting
(`db.ts:200-205`), not as a service. The process-wide `Sessions` service is a layer
(`server/services/session.ts:16`, `:153-155`, `Layer.effect(this, this.make).pipe(Layer.provide(PgRootDB.layer))`).

### postgresStores: both stores, per process (`schema.quill:114`)

```
(a) postgresStores : Effect<{ sql }, never, { postStore, orgStore }>
(b) postgresStores : Effect<needs: {sql}, fails: never, gives: {postStore, orgStore}>
(c) Posts.layer         : Layer.Layer<Posts>           // cited: server/services/posts.ts:77
    Organizations.layer : Layer.Layer<Organizations>   // cited: server/services/organizations.ts:321
    Layer.mergeAll(Posts.layer, Organizations.layer, PgRootDB.layer, PgAuthDB.layer, …)
                                                       // cited: server/runtime.ts:27-35
```

In (c) each layer has `RIn = never`. The stores do not name the connection in their
layer type. Each *method* does: `Effect.fnUntraced(function* … { const { db, execute } = yield* KyselyDB … })`
(`posts.ts:39-40`, `:48-50`), so every method returns `Effect.Effect<A, E, KyselyDB>`.
The connection is chosen per call by `Effect.provideService(KyselyDB, trx)`
(`db.ts:208`). In (a) and (b) the layer needs `sql` once and the methods need nothing.

### signedInAs: a test session (`schema.quill:141`)

```
(a) signedInAs : (user: User) -> Effect<never, never, { session }>
(b) signedInAs : (user: User) -> Effect<needs: {}, fails: never, gives: {session}>
(c) signedInAs : (user: User) => Layer.Layer<Session>   // by analogy: Layer.succeed(Session, Session.of({ viewer: () => … }))
```

The template has no in-memory session. Its HTTP tests sign in through the API against
a real database (`server/post.test.ts:24-30`, `server/test/apiHarness.ts`). The only
`Layer.succeed` doubles are for the log level, the rate limiter, the fetch function and
OAuth (`server/runtime.ts:68`, `server/rateLimit.ts:46`, `server/test/apiHarness.ts:37`,
`server/services/oauth.ts:233`).

### memoryStores: both stores in memory (`schema.quill:144`)

```
(a) memoryStores : (fixture: Fixture) -> Effect<never, never, { postStore, orgStore }>
(b) memoryStores : (fixture: Fixture) -> Effect<needs: {}, fails: never, gives: {postStore, orgStore}>
(c) memoryStores : (fixture: Fixture) => Layer.Layer<Posts | Organizations>   // by analogy
```

No in-memory store exists in the template (same evidence as `signedInAs`).

### createPost (`posts.quill:64`)

```
(a) createPost : PostInsert -> Effect<{ session, postStore, http }, never, unit>
(b) createPost : PostInsert -> Effect<needs: {session, postStore, http}, fails: never, gives: unit>
(c) .handle('create', ({ payload }) => Posts.use((posts) => posts.insert(payload).pipe(withAuthContext)))
        // cited: server/api/posts.ts:19-21
    insert : (values: PostInsert) => Effect.Effect<PostRow, InternalError, KyselyDB>
        // cited: server/services/posts.ts:48-59
    whole handler : Effect.Effect<PostRow, InternalError | …, Posts | PgAuthDB | PgRootDB | SessionCookie>
        // R read from withAuthContext (db.ts:156-211); E not traced past InternalError
```

`fromSql` (`db.ts:301-312`) turns every `DatabaseError` into a defect, so the template's
E has no SQL error. That matches `E = never` in (a) and (b). The Quill handler adds the
`http` reply and a proof that the reply holds only posts the viewer may see; the template
returns the row and has no type for that.

### editPost (`posts.quill:71`)

```
(a) editPost : (PostId, PostUpdate) -> Effect<{ session, postStore }, (PostNotFound), unit>
(b) editPost : (PostId, PostUpdate) -> Effect<needs: {session, postStore}, fails: (PostNotFound), gives: unit>
(c) not in the template   // no posts update handler exists in server/api/posts.ts or shared/httpApi.ts
    by analogy : (id: PostId, values: PostUpdate) => Effect.Effect<void, NotFound, Posts | PgAuthDB | PgRootDB | SessionCookie>
```

### billingPortal (`posts.quill:79`)

```
(a) billingPortal : OrgId -> Effect<{ session, orgStore, billing }, (Denied), string>
(b) billingPortal : OrgId -> Effect<needs: {session, orgStore, billing}, fails: (Denied), gives: string>
(c) not in the template   // no billing portal exists
    nearest : transferBillingContact (server/services/organizations.ts:297, server/api/organizations.ts:56)
    by analogy : (orgId: OrgId) => Effect.Effect<string, AccessDenied, Organizations | Billing | PgAuthDB | PgRootDB | SessionCookie>
```

`AccessDenied` is `shared/errors.ts:105-110`. In the template an owner check is a
Postgres policy and a failing `update` gives zero rows; no Effect type holds it.

### What the three forms show

- **R of a layer.** (a) and (b) name the connection once, on the layer. (c) names no
  connection on `Layer.Layer<Posts>`; each method carries `KyselyDB` in its own R.
- **Order of parameters.** (c) reads `A, E, R` for an effect and `ROut, E, RIn` for a
  layer: the result first, the needs last, and `R` and `RIn` default to `never`. (a)
  reads `R, E, A`: needs first. (b) names the three slots, so the order does not
  matter and an omitted slot can default.
- **Braces.** (a) and (b) write a requirement as a record, so a label has a surface.
  (c) writes `Posts | PgAuthDB`, a union of service identifiers with no surface.

## 2. A resource-lifetime layer in Quill

One connection is acquired once and shared by `postStore` and `orgStore`. Acquiring it
can fail with a typed error. It is released after the provided computation. A fourth
service, `invites`, depends on `orgStore`. Saved as a `.quill` file outside this folder, the
source below checks and both tests pass (probed with the compiler built from this checkout):

```
quill check example.quill
quill test -runtime runtime/js/index.js example.quill
ok example.quill: the connection is released after the provided computation
ok example.quill: a failed acquisition is the typed error and releases nothing
```

It is written in the long form, because the label shorthand does not parse. The
comments mark each line that is not the form the program wants (defect numbers are in
`DEFECTS.md`).

```quill
import "quill/prelude"

error ConnectFailed { reason: string }

service connection : { run: string -> Array<string> }
-- P2/P3: a method's surface must name the services its body reads, because a layer
-- cannot hold its dependency's surface. postStore needs `connection` in every method.
service postStore : { titles: unit -> Effect<{ connection: { run: string -> Array<string> } }, never, Array<string>> }
service orgStore : { names: unit -> Effect<{ connection: { run: string -> Array<string> } }, never, Array<string>> }
-- P3: invites reads orgStore, so its surface names orgStore and, through it, connection.
service invites : { pending: unit -> Effect<{ connection: { run: string -> Array<string> }, orgStore: { names: unit -> Effect<{ connection: { run: string -> Array<string> } }, never, Array<string>> } }, never, int> }
service audit : { record: string -> unit }

open : string -> Effect<never, (ConnectFailed), int>
open = url -> if url == "" then err(ConnectFailed { reason: "empty url" }) else ok(1)

-- P1: the wanted type is Effect<{ audit }, (ConnectFailed), { connection }>.
connectionLayer : string -> Effect<{ audit: { record: string -> unit } }, (ConnectFailed), { connection: { run: string -> Array<string> } }>
connectionLayer = url -> do {
  connecting <- audit.record("connecting"),
  handle <- acquireRelease(open(url), (h, exit) -> audit.record("closed")),
  ok({ connection: { run: sql -> [sql] } })
}

-- P1: Effect<never, never, { postStore }>
postStoreLayer : Effect<never, never, { postStore: { titles: unit -> Effect<{ connection: { run: string -> Array<string> } }, never, Array<string>> } }>
postStoreLayer = ok({ postStore: { titles: () -> connection.run("select title from posts") } })

orgStoreLayer : Effect<never, never, { orgStore: { names: unit -> Effect<{ connection: { run: string -> Array<string> } }, never, Array<string>> } }>
orgStoreLayer = ok({ orgStore: { names: () -> connection.run("select name from organizations") } })

invitesLayer : Effect<never, never, { invites: { pending: unit -> Effect<{ connection: { run: string -> Array<string> }, orgStore: { names: unit -> Effect<{ connection: { run: string -> Array<string> } }, never, Array<string>> } }, never, int> } }>
invitesLayer = ok({ invites: { pending: () -> do { names <- orgStore.names(()), ok(Array.length(names)) } } })

program = do {
  posts <- postStore.titles(()),
  orgs <- orgStore.names(()),
  audit.record("used"),
  pending <- invites.pending(()),
  ok(())
}

recording : unit -> Effect<never, never, { log: Ref<Array<string>>, layer: Effect<never, never, { audit: { record: string -> unit } }> }>
recording = () -> {
  let log = Ref.new([]);
  ok({ log, layer: ok({ audit: { record: line -> Ref.set(log, [...Ref.get(log), line]) } }) })
}

-- The typed acquisition failure must be handled here (S4): provide puts it in E.
wiring = url -> match provide { connection: connectionLayer(url), postStoreLayer, orgStoreLayer, invitesLayer } in program {
  ConnectFailed { reason: r } -> audit.record("failed")
}

test "the connection is released after the provided computation" = {
  out <- recording();
  provide { audit: out.layer } in wiring("postgres://localhost/app");
  expect(Ref.get(out.log) == ["connecting", "used", "closed"])
}

test "a failed acquisition is the typed error and releases nothing" = {
  out <- recording();
  provide { audit: out.layer } in wiring("");
  expect(Ref.get(out.log) == ["connecting", "failed"])
}
```

What the tests show: `connecting` appears once although both stores and `invites`
use the connection, so it is acquired once. `closed` comes after `used`, so release
follows the provided computation. With an empty URL, `ConnectFailed` is the error of the
`provide`, the handler runs, and `closed` never appears, so nothing is released that
was not acquired. One layer can also give both stores (`Effect<never, never, { postStore, orgStore }>`
checks), as `postgresStores` does.

### The same in Effect-TS 4

Effect 4.0.6 has no `Layer.scoped`: `Layer.effect` runs its effect in the scope of the
layer (`node_modules/effect/dist/Layer.d.ts:1166-1180`), and the template uses
`Effect.acquireRelease` inside `Layer.effect`. The form below follows the template
(`server/db.ts:89-108` for the acquire and release, `:119-141` for the layer). It is
written by analogy and was not compiled.

```ts
class ConnectFailed extends S.TaggedError<ConnectFailed>()('ConnectFailed', { reason: S.String }) {}

class Connection extends Context.Service<Connection, { readonly run: (sql: string) => Effect.Effect<string[]> }>()('Connection') {}
class PostStore extends Context.Service<PostStore, { readonly titles: Effect.Effect<string[], never, Connection> }>()('PostStore') {}
class OrgStore extends Context.Service<OrgStore, { readonly names: Effect.Effect<string[], never, Connection> }>()('OrgStore') {}
class Invites extends Context.Service<Invites, { readonly pending: Effect.Effect<number, never, Connection | OrgStore> }>()('Invites') {}

const open = (url: string) =>
	url === '' ? Effect.fail(new ConnectFailed({ reason: 'empty url' })) : Effect.succeed(1)

const connectionLayer = (url: string): Layer.Layer<Connection, ConnectFailed> =>
	Layer.effect(Connection, Effect.acquireRelease(open(url), () => Effect.log('closed')).pipe(
		Effect.map(() => ({ run: (sql: string) => Effect.succeed([sql]) }))))

const postStoreLayer: Layer.Layer<PostStore> = Layer.effect(PostStore, Effect.sync(() => ({
	titles: Connection.use((c) => c.run('select title from posts')) })))
const orgStoreLayer: Layer.Layer<OrgStore> = Layer.effect(OrgStore, Effect.sync(() => ({
	names: Connection.use((c) => c.run('select name from organizations')) })))
const invitesLayer: Layer.Layer<Invites> = Layer.effect(Invites, Effect.sync(() => ({
	pending: OrgStore.use((o) => o.names).pipe(Effect.map((names) => names.length)) })))

const wiring = (url: string) =>
	program.pipe(
		Effect.provide(Layer.mergeAll(postStoreLayer, orgStoreLayer, invitesLayer)),
		Effect.provide(connectionLayer(url)),
		Effect.catchTag('ConnectFailed', () => Effect.log('failed')))
```

Differences that matter:

- **Sharing.** Effect memoizes a layer by identity inside one `Effect.provide`. Quill's
  `provide` over a record builds each label once. Both give one connection for the
  three stores.
- **Dependencies.** Effect writes a service's needs in the *method* type
  (`Effect.Effect<string[], never, Connection>`), as the Quill example must at P2/P3.
  The template does the same (`posts.ts:39-40`). Effect keeps this tidy with
  `Connection.use(...)`; Quill has no way to read a service as a value.
- **Release.** Both release after the provided computation. Effect's release callback
  gets the exit as its second argument; so does Quill's `acquireRelease`.
- **Failure.** `Layer.Layer<Connection, ConnectFailed>` and Quill's
  `Effect<…, (ConnectFailed), …>` carry the failure in the same place (`E`).

## 3. Every `assume` in posts, and the unproved obligations

There are two `assume` declarations. `posts.quill` has none. Neither parses today
(`DEFECTS.md`, P4), so no count here comes from the compiler. Each count comes from
reading the result type of each store method.

### The two `assume`s, as written

```quill
-- schema.quill:114
assume postgresStores : Effect<{ sql }, never, { postStore, orgStore }>

-- schema.quill:144
assume memoryStores : (fixture: Fixture) -> Effect<never, never, { postStore, orgStore }>
```

### Methods whose result states a fact

Only three methods of the two services state a fact in their result
(`schema.quill:83`, `:84`, `:94`). The other five (`update`, `delete`, `byIdAsOwner`,
`commentersAsOwner`, `invite`) return a plain value.

| Method | Result states | Declared at |
|---|---|---|
| `postStore.select` | each post `canSee(viewer, p)` | `schema.quill:83` |
| `postStore.insert` | the post `canEdit(viewer, p)` | `schema.quill:84` |
| `orgStore.isOwner` | `true` means `isOwnerOf(viewer, org)` | `schema.quill:94` |

### Count

| Layer | Method | Fact | Body in `schema.quill` | Unproved? | Location |
|---|---|---|---|---|---|
| `postgresStores` | `select` | `canSee` | yes | **yes**, Postgres checked it | `:117` |
| `postgresStores` | `insert` | `canEdit` | yes | **yes**, Postgres checked it | `:118` |
| `postgresStores` | `isOwner` | `isOwnerOf` | no | **yes** | `:125` |
| `memoryStores` | `select` | `canSee` | yes | no, `visible` filters by `canSee` | `:148-152` |
| `memoryStores` | `insert` | `canEdit` | yes | no, `author` is set to the viewer | `:153-159` |
| `memoryStores` | `isOwner` | `isOwnerOf` | no | **yes**, decided from the fixture | `:176-177` |

- **Unproved obligations: 4.** Three in `postgresStores` (`:117`, `:118`, `:125`) and one
  in `memoryStores` (`:176`).
- **Upper bound: 6.** If the checker cannot prove the two memory facts that have bodies
  (`:152`, `:159`), `memoryStores` adds two. The comment at `schema.quill:131-136` says it
  can and that the compiler would list `isOwnerOf` alone. That claim is untested, because
  `assume` does not parse.
- **Not counted:** `http.replyPosts`, `email.newComment` and `billing.portalUrl`
  (`posts.quill:29-38`) state `where` and `requires` clauses on their *arguments*. They
  are demands that a caller must meet, not facts a layer assumes.
