# Catalog defects

The catalog's input shape follows the product schema of
[schemabenchmarks.dev](https://github.com/open-circle/schema-benchmarks),
`schemas/src/data.ts`. Its date strings and HTTPS-only URL checks are documented
in `README.md`.

## D1: Derived Decode is connected

Resolved. `Image`, `Rating` and `Product` derive Decode. Their field types state
the ranges, lengths, image enum, URL and date checks. The handwritten nested
field readers and their failure pass-through arms are gone.

`NullableDiscount` has a custom Decode implementation because the key is required
but its value may be null. `Option<Discount>` would also accept a missing key and
would change the input contract. The root array uses `Array.map` and
`Array.flatMap` to decode products once and report every failing path.

## D2: Refinements express the catalog constraints

Resolved for this program. Float ranges and string lengths are named refinements.
`ImageType` is a string refinement accepting exactly `jpg` or `png`. `DateString`
and `HttpsUrl` call the existing pure foreign predicates. Those functions are
available when named refinement declarations are checked.

A refinement calling an ordinary Quill value function is separate unfinished work.
The foreign predicates here do not depend on that feature.

## D4: Error-row duplication

Pure Decode returning `Result` is the language's declared decoder contract, not a
workaround for error-row duplication. The catalog forwards the collected failures
to one `CatalogDecodeError`. Duplicate error labels through effect-polymorphic
helpers remain a separate language issue.

## D5: Effect-returning host services

Resolved in the language. The catalog still uses `FetchOutcome` because the host
fetches the input before it starts Quill. Moving the network call into Quill is not
required to exercise decoding and does not improve this program's current behavior.

## D6: Literal patterns and guards

Resolved. The decoder no longer needs a handwritten enum match. General literal,
nested, guarded and or-pattern emission is implemented.

## D7: Foreign helpers remain

`decode.mjs` now holds null and array tests, the required nullable integer reader,
error-value rendering, numeric report formatting and conversion, and the URL/date
predicates. The generic record field readers and primitive string/float readers
are gone. Derived integer checks reject finite IDs and image sizes outside
Quill's safe integer range, which the old helpers admitted. Both versions
reject infinite image sizes.
The URL check requires HTTPS; the date check deliberately keeps
`Date.parse` acceptance rather than introducing stricter calendar validation.

## D8: Map iteration

Resolved. Grouping folds the products into a `Map<string, BrandGroup>` keyed by brand
and reads the groups back with `Map.values`, in first-insertion order. The report
order uses `Array.sort`, which is stable: brands with equal totals keep first-seen
order, where the old insertion sort put the later brand first.

## D9: Integer division and string ordering

Resolved in the language. The existing report retains float averages and sorts
by total revenue; neither behavior requires a change for the decoder migration.

## D10: Shared collection operations

The catalog uses the core array operations. The new indexed `Array.flatMap`
collects products and failures in linear passes. Group insertion and sorting remain
program functions. A general importable protocols library is separate work.

## Remaining decoder work

- A derived Decode can strip unknown keys, but the recorded strip-or-reject choice
  has no reject mode yet. The default remains strip.
- Generic derivation and tuple derivation remain separate features. This schema
  does not need either one.
- The local catalog benchmark uses this program's constraints. An upstream-harness
  comparison with its Date codec is still a separate measurement.
