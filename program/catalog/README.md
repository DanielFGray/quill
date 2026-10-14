# program/catalog

A Quill program that fetches a JSON product catalogue, decodes it into typed
values, groups the products by brand, and prints a fixed-width text report.
Target program 3 of design.md#target-programs: fetches and transforms
structured data, with failures of three kinds (network, decode, domain) in `E`.

## Payload

The shape and constraints mirror the product schema of
[schemabenchmarks.dev](https://github.com/open-circle/schema-benchmarks),
file `schemas/src/data.ts`: nested records (`ImageData`, `RatingData`,
`ProductData`), arrays, an enum (`"jpg" | "png"`), a nullable number
(`discount`), numeric ranges (price 1–10000, quantity 0–10, stars 1–5),
string lengths (title 1–100, brand 1–30, description 1–500, text 1–1000,
tags 1–30 each), a URL and a date. Deliberate differences:

- The catalogue is a top-level **array** of products, so there is something to
  group. Upstream has one product; grouping needs many.
- `created` stays a **string** accepted by `Date.parse`. The fixtures use ISO
  dates; validation also accepts other formats supported by that function.
  JSON has no Date value.
- URLs must use HTTPS, as in the original catalog program.
- Every numeric and length constraint is a refinement in the type. The generated
  decoders check these predicates after validating the base type. Integers must
  be safe JavaScript integers, as Quill's `int` requires. This tightens the old
  helpers for IDs and image sizes outside the safe integer range. Both versions
  reject infinite image sizes. The decoder checks finite floats; this is a
  decoding rule, not a general contract on float arithmetic.

`Image`, `Rating` and `Product` derive Decode. Image fields keep the JSON name
`type`, and the image enum is the string refinement `jpg` or `png`. The discount
key is required: null becomes `NoDiscount`, a valid integer becomes `Discounted`,
and a missing key fails. This uses a custom decoder for `NullableDiscount`;
ordinary `Option` accepts missing keys as well as null.

Unknown keys are stripped. Invalid input reports every failing field, including
failures in multiple products. Paths retain the root name, such as
`catalog[1].images[0].type`. Failure text now names the expected type or predicate;
the successful report and the domain rules are unchanged.

## Domain rules

Decoding accepts every schema-valid catalogue. Two listing rules then apply:

1. A product needs at least one image.
2. The effective price (`price` minus `discount`, 0 when null) must stay >= 1.

`testdata/domain-error.json` breaks rule 2 (price 50, discount 100).

## Layout

- `catalog.quill` contains the constrained types, derived decoders, required
  nullable discount decoder, root array traversal, grouping, report and pipeline.
- `decode.mjs` contains the remaining pure boundary predicates and numeric report
  utilities. Generic field access and nested field validation are generated.
- `host.mjs` — the Bun host: `fetch()`es the URL given on the command line,
  then runs the built program. A non-2xx status or a throw becomes
  `FetchFailed`, the same outcome the test double builds for an unreadable URL.
- `testdata/` — `good.json`, `decode-error.json`, `domain-error.json`.
  The fetch failure is triggered by an unreadable URL
  (`testdata/unreadable.json`, which does not exist).

## Run it

```
go run ./cmd/quill build -runtime <abs path>/runtime/js/index.js -o out program/catalog/catalog.quill
cp program/catalog/decode.mjs program/catalog/host.mjs out/
bun out/host.mjs https://example.com/catalog.json
```

Serve a fixture locally to exercise the real `fetch()` path without leaving
the machine:

```
bun -e 'Bun.serve({ port: 8131, fetch(r) { return new Response(Bun.file("program/catalog/testdata" + new URL(r.url).pathname)); } })' &
bun out/host.mjs http://localhost:8131/good.json
```

Expected output on `good.json`:

```
BRAND            COUNT    TOTAL  AVG-EFF AVG-DISC
Sunny Backyard       2      160       80       10
Alpine Meadows       1      115      115        5
```

Sunny Backyard holds products 252 (90 − 10) and 253 (80 − 0): total 160,
average 80, one discount of 10. Alpine Meadows holds product 99 (120 − 5):
total 115, average 115, one discount of 5. Groups sort by total, descending.

## Tests

`program/catalog_test.go` runs the program on the good fixture (exact report)
and on each failure fixture (failure kind and path). It never touches the
network. It also exercises the product decoder against missing nullable keys,
wrong enum values, nested failures, numeric bounds, URL/date checks, and both
ends of each string-length range.

## Decoder benchmark

Run `node bench/catalog.mjs` from the repository root after installing the
playground dependencies. The script compiles the real product decoder and
compares it with Effect Schema 4.0.2 using the same catalog constraints. It
warms both decoders, alternates their order, consumes each result, and reports
nine samples plus the median for valid and invalid input. It also measures
minified and gzipped decoder-only bundles through the existing bundle tool.

This is a local comparison, not the upstream schema-benchmarks harness. The
catalog keeps dates as strings and permits only HTTPS URLs. Network time and
JSON parsing are outside the timed loop. The recorded local result is in
[`bench/RESULTS.md#catalog-decoding`](../../bench/RESULTS.md#catalog-decoding): Quill medians were
3.30 µs valid and 4.19 µs invalid, compared with Effect's 12.92 and 16.49 µs.
Gzipped decoder bundles were 6,410 and 26,921 bytes, respectively.
