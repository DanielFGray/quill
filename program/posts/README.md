# program/posts

The server of [effect-web-template](../../../effect-web-template)'s posts and
organizations, written in Quill, with the template's row-level security (RLS)
policies used from application code. It is the target for the checker's edge
(design.md#checker-knows-effects). It is written against the language Quill
should be, and it does not build yet.

## The split

- **The database owns every rule.** The policies stay in the SQL migrations,
  where effect-web-template keeps them.
- **`schema.quill` names the rules.** It is the module a schema generator would
  emit from introspection (the pg-sourcerer task "Emit a Quill schema module
  from introspection"). It is written by hand until that generator exists.
- **`posts.quill` demands the rules** where a value leaves the database: an
  HTTP reply, an email, a billing link.

Database support is a library and a generator, not a language feature. The
language supplies five things. The quill task "Module-owned facts, opaque
types, and assume on foreign declarations" proposes them:

| Piece | Used for |
|---|---|
| `opaque type` | Only `schema.quill` builds a `Viewer`, so holding one means a session was verified. |
| `fact name(params) [= predicate]` | A predicate the module owns. With a body (`canSee`), other modules can reason with it and narrow on it. Without one (`isOwnerOf`), only the database decides it. |
| `assume` on a signature | The module states a fact on a result that the database checked: rows read on the viewer's connection have `canSee`. It accepts only the facts the checker cannot prove, and the compiler lists each one. |
| owned services | A service whose surface states the module's facts (`postStore`, `orgStore`) is supplied only by that module's layers, so no fake elsewhere can forge a fact. |
| label shorthand in layer types | `Effect<{ sql }, never, { postStore, orgStore }>`: a bare label stands for the label with its declared surface, so a surface is written once. |

The library `quill/sql` supplies the `sql` service (statements run as the
session's user, as `withAuthContext` in the template's `server/db.ts`, or as
the owner, as `PgRootDB`), a Postgres layer for it, and a query builder.

## Services and layers

Handlers depend on services only: `session` (the request's viewer),
`postStore`, `orgStore`, `http`, `email` and `billing`. Nothing in
`posts.quill` names a connection.

| Layer | Supplies | Where |
|---|---|---|
| `signedIn(sessionId)` | `session` | production, per request |
| `postgresStores` | `postStore`, `orgStore` | production, per process |
| `signedInAs(user)` | `session` | tests |
| `memoryStores(fixture)` | `postStore`, `orgStore` | tests |
| `recording()` | `http`, `email`, `billing` | tests, in `posts.quill` |

The memory layer proves `canSee` by filtering, because the fact has a body. It
assumes only `isOwnerOf`, which has none. So a test of authorization in memory
exercises the same rule the database applies to the visible posts, and it
needs no database. It does not test the SQL policies themselves: that stays
with a database test, as in effect-web-template's `server/post.test.ts`.

## Policy map

| SQL (effect-web-template `migrations/current/`) | schema.quill | used in posts.quill |
|---|---|---|
| posts `select public or own or if admin` | `fact canSee`, `postStore.select` | `http.replyPosts`, `notifyCommenters` |
| posts `insert own` (`with check`) | `postStore.insert` result has `canEdit` | `createPost` |
| posts `update own` | `fact canEdit`, `postStore.update` | `editPost` |
| posts `delete own or if admin` | `postStore.delete` | |
| posts `grant insert (body, privacy)`, `update (body, privacy)` | `PostInsert`, `PostUpdate` | no author field to set |
| posts `check (length(body) between 1 and 1500)` | `type Body` | |
| `enum app_public.privacy` | `type Privacy` | |
| organizations `update_owner`, `organizations_current_user_is_owner` | `fact isOwnerOf` (opaque), `orgStore.isOwner` | `billingPortal` |
| `invite_to_organization` | `orgStore.invite` | |
| `current_user_id()` | `opaque type Viewer`, `signedIn`, `session` | every handler |

## What RLS cannot do, and this does

1. **Ask about someone other than the session's user.** `notifyCommenters`
   runs on the owner connection. It still checks `canSee(reader, post)` for each
   recipient, because `email.newComment` requires it.
2. **Guard something that is not a table.** `billing.portalUrl` requires
   `isOwnerOf`, so the billing link needs an owner check that the database
   answered.
3. **Fail at compile time.** The `rejects` cases at the end of `posts.quill` are
   mistakes RLS finds at run time, or never.

## What this program does not use

No lemma, hand-written `Proof`, termination measure, `let bounded`, unfolding,
`ensures` on a general result, or query fragment in the compiler. The facts are
boolean predicates over fields, and checks the database answered. This is
evidence for which checker machinery an application target needs.
