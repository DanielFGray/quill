# Catalog defects: what the language cannot express yet

Program: `program/catalog/catalog.quill`, against the product schema of
[schemabenchmarks.dev](https://github.com/open-circle/schema-benchmarks)
(`schemas/src/data.ts`).

A defect is a place where the source expresses something Quill cannot. For
each: the source construct, the closest expressible thing, and the cost.
`catalog.quill` holds no placeholders: every defect below is worked around in
ordinary code, and the workaround is named.

## D1 — No derived Decode (waits on ts-65f063)

- **Source:** Fifteen constrained fields across three record levels
  (product, rating, image), each with a type, a range or length, and a path.
- **Closest:** Hand-written decoders against `Unknown` plus the foreign
  helpers in `decode.mjs`. Lines 77–379 of `catalog.quill` (303 lines) are
  the decode surface: the `DecodeResult` type, nine `req*` field readers,
  and the image/rating/tag/product/catalog decoders. Sixty-one of those
  lines are identical `DecodeFailed { path: p, message: m }` pass-through
  arms, one per nesting level per decoder.
- **Cost:** A `derive Decode` clause would remove all 303 lines except the
  constraint table. These decoders are the oracle the derived decoders will
  later be compared against, so the verbosity is evidence, not waste.

## D2 — Refinements cover int ranges only

- **Source:** `stars` 1–5 (float), title 1–100 / brand 1–30 / description
  1–500 / text 1–1000 / tag 1–30 (string lengths), URL and date shapes.
- **Closest:** `Price`, `Quantity` and `Discount` are refinement types
  entered through `R.check`, because the decider proves int intervals.
  Everything else is an explicit comparison in the decoders (`stars < 1.0`,
  `strLen(s) > hi`) or a foreign predicate (`isUrl`, `isDateString`).
  The features table already pins the float half:
  `refine-float-strict-bound-rejected`.
- **Cost:** Range and length logic lives in decoder bodies, where a derived
  decoder cannot read it from the types. A predicate the type does not state
  is a check the derivation cannot emit.

## D3 — A one-tag error row has no annotation

- **Source:** A helper that raises exactly one tag, e.g.
  `Unknown -> Effect<r, (DecodeError), string>`.
- **Closest:** No annotation, or a multi-tag union such as
  `Effect<r, (FetchError | DecodeError), Unknown>`. `(DecodeError)` parses
  as the P26 one-member grouping rule, not a row, and
  `(DecodeError | never)` is rejected by S13 ("union members must be named
  cases or one row variable"). The two-tag union form is load-bearing in
  this program only where two tags genuinely occur.
- **Cost:** Single-failure helpers carry no closed signature; their rows
  close through composition into `pipeline` and the final match at `main`.
  A reader cannot see a helper's failure contract in its type.

## D4 — Scoped labels count every raise site

- **Status:** Partly fixed by ts-8cff67: steps of one do block that raise the same tag now merge it (design.md#e-scoped-labels). A tag raised again through an effect-polymorphic helper still duplicates, so the single-raise-site shape is still the safe one.

- **Source:** `DecodeError` raised wherever a check fails (dozens of sites).
- **Closest:** Pure decoders returning `DecodeResult`, with exactly one
  `err` site per error tag in `pipeline`. Each `err(DecodeError { ... })`
  adds one occurrence of the tag to `E` (design.md#e-scoped-labels), one
  handler removes one occurrence, and a second arm for the same tag is
  rejected as a duplicate match case — probed directly while writing this
  program. Funnelling through one site keeps `E` at one occurrence per tag.
- **Cost:** The `DecodeResult`/`GotType` ADTs and their per-level matches
  exist only to carry failures as values to the single raise site. This is
  honest plumbing (it is what a `Result` type is for), but the language
  forces the shape: any second `err(DecodeError ...)` anywhere in the
  program breaks `main` with S4.

## D5 — Service methods cannot return an Effect (known defect)

- **Source:** `service source : { fetchJson: string -> Effect<_, (FetchError), Unknown> }`.
- **Closest:** `FetchOutcome`, an ADT with `Fetched`/`FetchFailed` cases;
  the host builds the node and one `err` site turns `FetchFailed` into the
  typed channel. `regress/service-host-js-error.quill` already pins the
  Effect-returning form as a known defect, so no new task was filed.
- **Cost:** The host hand-builds `{ _tag: ... }` nodes the checker never
  verifies, and fetch failure crosses as data before it becomes a typed
  failure. A service boundary that adopted host rejections into declared `E`
  would remove the ADT and the conversion match.

## D6 — Literal patterns and guards stop the build

- **Source:** `"jpg" -> Jpg` arms for the image-type enum; literal tests
  elsewhere.
- **Closest:** `if s == "jpg" then ... else if ...` chains. The emitter
  reports "literal match patterns are not supported by the emitter" (and the
  same for guarded arms); `quill check` reports it too, so check and build
  agree and nothing was filed.
- **Cost:** `parseImageType` chains comparisons instead of matching. An
  `if` chain has no exhaustiveness: adding `"gif"` to the schema silently
  falls into `BadType` unless a reader notices. Nested wildcard field
  patterns are refused the same way (`Some { value: _ }` does not lower), so
  every matched field must be named even when unused. The checker still
  proves every `match` in the program exhaustive; the enum dispatch is the
  one dispatch it cannot see.

## D7 — No string or number utilities

- **Source:** Lengths, fixed-width padding, `int`/`float` rendering,
  `int`-to-`float`, URL and date validation.
- **Closest:** Seventeen foreign members in `decode.mjs` (field access,
  `isNull`, four type tests, `strLen`, two renderers, `toFloat`, two
  predicates) plus `padEnd`/`padStart` as `method` members over
  `String.prototype`. The language has `++`, `==` and comparisons only.
- **Cost:** Each helper is an unchecked promise about the host. A string
  prelude would delete the whole foreign block and the `.mjs` file.

## D8 — Map has no iteration

- **Source:** Grouping products by brand into an iterated table.
- **Closest:** An association list (`Array<BrandGroup>`) with linear
  `addToGroups`, as in `program/geometry` (its D8).
- **Cost:** Linear lookup per product. Fine for a catalogue fixture; a real
  listing would want the hash table `Map` already is, with iteration.

## D9 — No integer division, no string ordering

- **Source:** Average prices/discounts as numbers; sorting brands by name.
- **Closest:** `toFloat` plus float `/` for averages; insertion sort by
  total, descending. `/` is float-only by P37g, and `"a" < "b"` is rejected
  ("string and int do not unify").
- **Cost:** Averages cannot stay integral, and categories sort by revenue
  only. Name ordering waits on string comparison.

## D10 — The protocols library is not importable

- **Source:** `Functor`/`Foldable` for the decode-result plumbing and the
  grouping folds (brief decision 5).
- **Closest:** Hand-written folds, maps and sorts per type.
  `program/protocols/core.quill` declares no `pub` binding, so S15 admits
  no import of it.
- **Cost:** Every fold is a fresh recursion (`decodeImages`,
  `decodeRatings`, `decodeTags`, `decodeProducts`, `addToGroups`,
  `sortGroups`, `insertByTotal`, `validateCatalog`). A shared `Foldable`
  with an importable surface would collapse them to step functions.

---

## Which construct cost the most

**D1 (derived Decode)** by line count: 303 of the program's 518 lines, with
61 identical pass-through arms, all deleted by one derive clause plus the
constraint table. **D4 (scoped labels)** by shape: it dictates the whole
decoder architecture — pure results plus one raise site per tag — and any
later edit that adds a second `err` of the same tag breaks `main`.

## What was built

| Area | Status |
|------|--------|
| Types mirroring `ProductData`/`RatingData`/`ImageData` with ranges, lengths, enum, nullable discount, URL, date | Written, checked |
| Hand decoders with paths (`catalog[1].images[0].type`) | Written; exact-path test |
| Fetch/decode/domain failures in `E`, one raise site each | Written; kind-and-path tests |
| Group by brand, totals, averages over nullable discounts, sort, fixed-width report | Written; exact-report test |
| `Price`/`Quantity`/`Discount` refinements via `R.check` | Written |
| Bun host with real `fetch()`; test double from fixtures, no network | Written; live run in the task report |
| Derived decoders, string prelude, Effect-returning services, literal patterns, Map iteration, int division, string ordering, importable protocols | Blocked (D1–D10) |
